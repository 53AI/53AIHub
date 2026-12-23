import { describe, expect, it } from 'vitest'
import type { Message } from '../types/message'
import { processStreamDataItem } from './useChatStream'
import { formatRagStats } from './useRagStats'

describe('formatRagStats - multi-round Agentic RAG & document_read aggregation', () => {
  it('merges and deduplicates sources across multiple knowledge_search and document_read steps', () => {
    const processRecords = [
      {
        step_code: 'knowledge_search',
        status: 'completed',
        data: JSON.stringify({
          call_id: 'kb_search_r1',
          sources: [
            {
              source_type: 'document',
              chunk_type: 'document',
              chunk_id: 'c1',
              file_id: 'f1',
              file_name: 'GB_T 20801.1.pdf',
              library_id: 'lib1',
              source_key: '[Source:1-1]'
            }
          ]
        })
      },
      {
        step_code: 'document_read',
        status: 'completed',
        data: JSON.stringify({
          call_id: 'doc_read_r2',
          sources: [
            {
              source_type: 'document',
              chunk_type: 'document',
              chunk_id: 'c1',
              file_id: 'f1',
              file_name: 'GB_T 20801.1.pdf',
              library_id: 'lib1',
              source_key: '[Source:1-1]'
            },
            {
              source_type: 'document',
              chunk_type: 'document',
              chunk_id: 'c2',
              file_id: 'f2',
              file_name: 'GB_T 20801.5.pdf',
              library_id: 'lib1',
              source_key: '[Source:2-1]'
            }
          ]
        })
      }
    ]

    const formatted = formatRagStats({}, processRecords)
    expect(formatted).not.toBeNull()
    expect(formatted!.chunks).toHaveLength(2)
    expect(formatted!.files_search.map((f: { file_id?: string }) => f.file_id)).toEqual([
      'f1',
      'f2'
    ])
  })

  it('preserves round-1 [Source:1-1] when round-2 SSE knowledge_search arrives', () => {
    const msg = {
      id: 'm1',
      answer: '',
      content: '',
      process_records: []
    } as unknown as Message

    processStreamDataItem(
      {
        object: 'process.step',
        process_step: {
          step_code: 'knowledge_search',
          status: 'completed',
          message: '第 1 轮检索完成',
          data: {
            call_id: 'kb_search_r1',
            sources: [
              {
                source_type: 'document',
                chunk_type: 'document',
                chunk_id: 'c1',
                file_id: 'f1',
                file_name: 'GB_T 20801.1.pdf',
                library_id: 'lib1',
                source_key: '[Source:1-1]'
              }
            ]
          }
        }
      },
      msg,
      formatRagStats
    )

    processStreamDataItem(
      {
        object: 'process.step',
        process_step: {
          step_code: 'knowledge_search',
          status: 'completed',
          message: '第 2 轮检索完成',
          data: {
            call_id: 'kb_search_r2',
            sources: [
              {
                source_type: 'document',
                chunk_type: 'document',
                chunk_id: 'c2',
                file_id: 'f2',
                file_name: 'GB_T 20801.5.pdf',
                library_id: 'lib1',
                source_key: '[Source:2-1]'
              }
            ]
          }
        }
      },
      msg,
      formatRagStats
    )

    const sourceKeys = (msg.rag_stats?.chunks || []).map(
      (c: { source_key?: string }) => c.source_key
    )
    expect(sourceKeys).toEqual(['[Source:1-1]', '[Source:2-1]'])
    expect(msg.rag_stats?.files_search.map((f: { file_id?: string }) => f.file_id)).toEqual([
      'f1',
      'f2'
    ])
  })
})
