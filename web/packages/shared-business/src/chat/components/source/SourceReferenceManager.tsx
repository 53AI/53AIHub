// packages/shared-business/src/chat/components/source/SourceReferenceManager.tsx

import { forwardRef, useCallback, useImperativeHandle, useRef } from 'react'
import type { ChunkItem, Message, SourceReferenceData } from '../../types/message'
import Chunk, { type ChunkProps, type ChunkRef } from './popups/Chunk'
import Graph, { type GraphRef } from './popups/Graph'

export interface SourceReferenceManagerRef {
  /** 处理源引用标记点击 */
  handleSourceReferenceClick: (data: SourceReferenceData, msg: Message) => void
  /** 处理源引用点击（从 ProcessFlow） */
  handleSourceClick: (source: ChunkItem, msg: Message) => void
}

export interface SourceReferenceManagerProps {
  /** 获取 chunk 详情回调 */
  fetchChunkDetail?: ChunkProps['fetchChunkDetail']
  /** 获取 wiki 页面详情回调（动态知识：/api/spaces/{space_id}/wiki/pages/{slug}） */
  fetchWikiPageDetail?: ChunkProps['fetchWikiPageDetail']
  /** Markdown 渲染回调 */
  renderMarkdown?: ChunkProps['renderMarkdown']
  /** 打开文档回调 */
  onOpenLibrary?: ChunkProps['onOpenLibrary']
  /** 查看图谱回调 */
  onGraphView?: (info: ChunkItem) => void
  /** 未找到 chunk 时的回调 */
  onChunkNotFound?: (data: SourceReferenceData) => void
  /** 仅展示命中切片，不跳转原文档 */
  publicSnippetOnly?: boolean
}

const SourceReferenceManager = forwardRef<SourceReferenceManagerRef, SourceReferenceManagerProps>(
  (
    {
      fetchChunkDetail,
      fetchWikiPageDetail,
      renderMarkdown,
      onOpenLibrary,
      onGraphView,
      onChunkNotFound,
      publicSnippetOnly = false
    },
    ref
  ) => {
    const chunkRef = useRef<ChunkRef>(null)
    const chunkSourceRef = useRef<HTMLDivElement | null>(null)
    const graphRef = useRef<GraphRef>(null)
    const graphSourceRef = useRef<HTMLDivElement | null>(null)

    // 处理源引用点击 - 打开弹窗
    const handleSourceClick = useCallback((source: ChunkItem, msg: Message) => {
      if (source.chunk_type === ('graph_result' as const)) {
        graphSourceRef.current = null
        graphRef.current?.setLibraryInfo(source, msg.rag_stats?.type)
      } else {
        chunkSourceRef.current = null
        chunkRef.current?.setLibraryInfo(source, msg.rag_stats?.type)
      }
    }, [])

    // 处理源引用标记点击（如 [1], [2]）
    const handleSourceReferenceClick = useCallback(
      (data: SourceReferenceData, msg: Message) => {
        const chunks = msg.rag_stats?.chunks || []
        const key = `[Source:${data.sourceType}-${data.sourceNumber}]`

        // 先尝试通过 source_key 匹配
        let chunk = chunks.find((item: ChunkItem) => item.source_key === key || item.source === key)

        // 如果没找到，尝试通过索引匹配
        if (!chunk) {
          const index = data.sourceNumber - 1
          chunk = chunks[index]
        }

        if (chunk) {
          // 根据类型打开对应的弹窗
          if (chunk.chunk_type === ('graph_result' as const)) {
            graphSourceRef.current = data.element || null
            graphRef.current?.setLibraryInfo(chunk, msg.rag_stats?.type)
          } else {
            chunkSourceRef.current = data.element || null
            chunkRef.current?.setLibraryInfo(chunk, msg.rag_stats?.type)
          }
        } else {
          onChunkNotFound?.(data)
        }
      },
      [onChunkNotFound]
    )

    useImperativeHandle(ref, () => ({
      handleSourceReferenceClick,
      handleSourceClick
    }))

    return (
      <>
        <Chunk
          ref={chunkRef}
          virtualRef={chunkSourceRef}
          fetchChunkDetail={fetchChunkDetail}
          fetchWikiPageDetail={fetchWikiPageDetail}
          renderMarkdown={renderMarkdown}
          onOpenLibrary={onOpenLibrary}
          publicSnippetOnly={publicSnippetOnly}
        />
        <Graph ref={graphRef} virtualRef={graphSourceRef} onView={onGraphView} />
      </>
    )
  }
)

SourceReferenceManager.displayName = 'SourceReferenceManager'

/**
 * 创建源引用点击处理器
 * 用于直接传递给 ChatMessages 的 onSourceReferenceClick
 */
export function createSourceReferenceHandler(
  ref: React.RefObject<SourceReferenceManagerRef | null>
) {
  return (data: SourceReferenceData, msg: Message) => {
    ref.current?.handleSourceReferenceClick(data, msg)
  }
}

/**
 * 创建源点击处理器
 * 用于直接传递给 ChatMessages 的 onSourceClick
 */
export function createSourceClickHandler(ref: React.RefObject<SourceReferenceManagerRef | null>) {
  return (source: ChunkItem, msg: Message) => {
    ref.current?.handleSourceClick(source, msg)
  }
}

export default SourceReferenceManager
