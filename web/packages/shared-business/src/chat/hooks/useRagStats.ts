import { formatFileInfo } from '@km/shared-utils'
import { useCallback } from 'react'
import type { ChunkType, RagStats } from '../types'
import { parseJson } from './useChatStream'

/** ChunkType 的运行时 source of truth：所有合法 chunk 类型字面量 */
export const validChunkTypes: ChunkType[] = [
  'web_search',
  'web_page',
  'knowledge',
  'knowledge_search',
  'summary',
  'knowledge_map',
  'graph_result',
  'wiki',
  'document',
  'document_full'
]

const SOURCE_CARRYING_STEP_CODES = new Set([
  'knowledge_search',
  'document_read',
  'batch_qa_progress'
])

type ProcessRecordLike = {
  step_code?: string
  status?: string
  data?: unknown
}

type SourceRecordLike = Record<string, unknown>

function collectSourcesFromProcessRecords(processRecords: ProcessRecordLike[]): SourceRecordLike[] {
  const merged: SourceRecordLike[] = []
  const seen = new Set<string>()
  for (const record of processRecords) {
    if (
      !record ||
      !record.step_code ||
      !SOURCE_CARRYING_STEP_CODES.has(record.step_code) ||
      record.status !== 'completed'
    ) {
      continue
    }
    const parsed =
      typeof record.data === 'string'
        ? parseJson<{ sources?: SourceRecordLike[] }>(record.data, { sources: [] })
        : (record.data as { sources?: SourceRecordLike[] } | null)
    const sources = Array.isArray(parsed?.sources) ? parsed.sources : []
    for (const source of sources) {
      if (!source || typeof source !== 'object') continue
      const key = String(source.source_key || source.chunk_id || source.wiki_page_id || '')
      if (key && seen.has(key)) continue
      if (key) seen.add(key)
      merged.push(source)
    }
  }
  return merged
}

/**
 * 把后端返回的 rag_stats + process_records 规范化成渲染层需要的 RagStats。
 * 纯函数，可独立调用，便于在 hook 外（例如历史消息回放）复用。
 */
export function formatRagStats(ragStats: any, processRecords: any[] = []): RagStats | null {
  const allRecordSources = collectSourcesFromProcessRecords(processRecords)
  const knowledgeSearchData = { sources: allRecordSources }

  let chunks: any[] = ragStats ? ragStats.document_search?.chunks || [] : []
  const document_quotations = ragStats ? ragStats.document_quotations || [] : []
  let file_quotations: any[] = ragStats ? ragStats.file_quotations || [] : []
  const wiki_quotations: any[] = ragStats ? ragStats.wiki_page_quotations || [] : []
  const web_page_quotations: string[] = ragStats ? ragStats.web_page_quotations || [] : []

  // 多轮 Agentic 检索或流式进行中尚未收到最终 rag_stats.document_search.chunks 时，
  // 聚合 process_records 中的所有来源（文档/Wiki/网页）并按 source_key 去重，确保引用实时可点击。
  if (allRecordSources.length > 0) {
    const existingKeys = new Set(
      chunks.map((chunk: SourceRecordLike) =>
        String(chunk?.source_key || chunk?.wiki_page_id || chunk?.chunk_id || '')
      )
    )
    const missingFromChunks = allRecordSources.filter((source: SourceRecordLike) => {
      const key = String(source.source_key || source.wiki_page_id || source.chunk_id || '')
      if (!key || existingKeys.has(key)) return false
      // 多轮检索与精读均按 source_key 增量并集保留（不因已有首轮 chunks 而丢弃历史或后续轮次文档）
      const isWiki = source?.chunk_type === 'wiki' || source?.source_type === 'wiki'
      const isDocument = source?.source_type === 'document' || Boolean(source?.file_id)
      const isWeb = source?.chunk_type === 'web_page' || source?.source_type === 'web'
      if (!isWiki && !isDocument && !isWeb) return false
      existingKeys.add(key)
      return true
    })
    if (missingFromChunks.length > 0) {
      chunks = [...chunks, ...missingFromChunks]
    }
  }

  const filesSearch = chunks
    .filter((item: any) => validChunkTypes.includes(item.chunk_type))
    .map((chunk: any) => {
      const isWiki = chunk.chunk_type === ('wiki' as const)
      const file = formatFileInfo(chunk.file_name || chunk.file_path || '')
      const sourceChunk =
        knowledgeSearchData?.sources?.find(
          (source: any) => source.source_key === chunk.source_key
        ) || {}

      return {
        ...chunk,
        ...sourceChunk,
        library_id: String(chunk.library_id ?? chunk.knowledge_base_id ?? ''),
        file_id: String(chunk.file_id ?? chunk.wiki_page_id ?? ''),
        file_name: isWiki
          ? chunk.title || chunk.file_name || chunk.library_name
          : file.fname || chunk.file_name,
        file_icon: file.icon
      }
    })

  const fileIds = [...new Set(filesSearch.map((chunk: any) => chunk.file_id).filter(Boolean))]
  const wikiIds = [...new Set(filesSearch.map((chunk: any) => chunk.wiki_page_id).filter(Boolean))]
  const libraryIds = [...new Set(filesSearch.map((chunk: any) => chunk.library_id).filter(Boolean))]

  const documentQuotations = document_quotations
    .map((chunk_id: any) => filesSearch.find((item: any) => item.chunk_id === String(chunk_id)))
    .filter(Boolean)

  const fileQuotations = file_quotations
    .map((file_id: any) => filesSearch.find((chunk: any) => chunk.file_id === String(file_id)))
    .filter(Boolean)

  const wikiQuotations = wiki_quotations
    .map((page_id: any) => {
      return filesSearch.find((chunk: any) => chunk.wiki_page_id === String(page_id))
    })
    .filter(Boolean)

  const webPageQuotations = web_page_quotations
    .map((url: string) =>
      filesSearch.find((chunk: any) => chunk.url === url || chunk.file_path === url)
    )
    .filter(Boolean)

  const librarySearch = libraryIds
    .map((id: any) => filesSearch.find((chunk: any) => chunk.library_id === id))
    .filter(Boolean)

  const seenFileSearchKeys = new Set<string>()
  const filesSearchResult = [
    ...fileIds
      .map((id: string) => filesSearch.find((chunk: SourceRecordLike) => chunk.file_id === id))
      .filter(Boolean),
    ...wikiIds
      .map((id: string) => filesSearch.find((chunk: SourceRecordLike) => chunk.wiki_page_id === id))
      .filter(Boolean)
  ].filter((chunk: SourceRecordLike) => {
    const key = String(chunk.file_id || chunk.wiki_page_id || chunk.chunk_id || '')
    if (!key || seenFileSearchKeys.has(key)) return false
    seenFileSearchKeys.add(key)
    return true
  })

  return ragStats
    ? {
        ...ragStats,
        chunks: filesSearch,
        library_search: librarySearch,
        files_search: filesSearchResult,
        document_quotations: documentQuotations,
        file_quotations: [...fileQuotations, ...wikiQuotations, ...webPageQuotations]
      }
    : null
}

export function useRagStats() {
  const formatRagStatsCallback = useCallback(
    (ragStats: any, processRecords: any[] = []) => formatRagStats(ragStats, processRecords),
    []
  )

  return { formatRagStats: formatRagStatsCallback }
}

export default useRagStats
