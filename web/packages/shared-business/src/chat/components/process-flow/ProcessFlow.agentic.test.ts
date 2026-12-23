import { describe, expect, it } from 'vitest'
import type { ProcessRecord } from '../../types/message'
import { parseProcessSteps } from './ProcessFlow'

const t = (key: string): string => key

describe('ProcessFlow parseProcessSteps - Agentic multi-round & multimodal & batch', () => {
  it('keeps interleaved thinking and multiple knowledge_search rounds distinct by call_id', () => {
    const records: ProcessRecord[] = [
      { step_code: 'visual_extraction', status: 'start', message: '正在解析图片内容...' },
      {
        step_code: 'visual_extraction',
        status: 'completed',
        message: '图片内容解析完成',
        data: JSON.stringify({
          extracted_summary: 'GB/T 20801.1 试题',
          key_entities: ['GB/T 20801.1']
        })
      },
      {
        step_code: 'llm_delta',
        status: 'streaming',
        data: JSON.stringify({ content: '先查总则定义' })
      },
      {
        step_code: 'tool_execution',
        status: 'start',
        data: JSON.stringify({
          skill_name: '工具',
          tool_calls: [{ id: 'tc1', function: { name: 'search_knowledge_base', arguments: '{}' } }]
        })
      },
      {
        step_code: 'knowledge_search',
        status: 'start',
        message: '第 1 轮检索知识库...',
        data: JSON.stringify({ call_id: 'kb_search_r1', round: 1, queries: ['GB/T 20801.1'] })
      },
      {
        step_code: 'knowledge_search',
        status: 'completed',
        message: '第 1 轮检索完成，命中 2 条证据',
        data: JSON.stringify({
          call_id: 'kb_search_r1',
          round: 1,
          queries: ['GB/T 20801.1'],
          sources: [{ source_key: '[Source:1-1]', file_id: 'f1', file_name: 'GB_T 20801.1.pdf' }]
        })
      },
      {
        step_code: 'llm_delta',
        status: 'streaming',
        data: JSON.stringify({ content: '再精读压力试验条款' })
      },
      {
        step_code: 'document_read',
        status: 'completed',
        message: '已精读《GB_T 20801.5.pdf》3 个连续段落',
        data: JSON.stringify({
          call_id: 'doc_read_r2',
          file_name: 'GB_T 20801.5.pdf',
          chunk_count: 3
        })
      },
      {
        step_code: 'knowledge_search',
        status: 'completed',
        message: '第 3 轮检索完成，命中 1 条证据',
        data: JSON.stringify({
          call_id: 'kb_search_r3',
          round: 3,
          queries: ['GB/T 20801.5 液压试验'],
          sources: [{ source_key: '[Source:2-1]', file_id: 'f2', file_name: 'GB_T 20801.5.pdf' }]
        })
      }
    ]

    const steps = parseProcessSteps(records, true, t)
    expect(steps.map((s) => s.type)).toEqual([
      'visual_extraction',
      'llm_delta',
      'knowledge_search',
      'llm_delta',
      'document_read',
      'knowledge_search'
    ])
    expect(steps[2].id).toBe('knowledge_search_kb_search_r1')
    expect(steps[2].title).toBe('第 1 轮检索完成，命中 2 条证据')
    expect(steps[4].id).toBe('document_read_doc_read_r2')
    expect(steps[5].id).toBe('knowledge_search_kb_search_r3')
  })

  it('preserves legacy single-round knowledge_search overwrite when call_id is absent', () => {
    const records: ProcessRecord[] = [
      { step_code: 'knowledge_search', status: 'start', message: '正在搜索所选知识库...' },
      {
        step_code: 'knowledge_search',
        status: 'completed',
        message: '搜索完成',
        data: JSON.stringify({ sources: [] })
      }
    ]
    const steps = parseProcessSteps(records, true, t)
    expect(steps).toHaveLength(1)
    expect(steps[0].id).toBe('knowledge_search')
    expect(steps[0].status).toBe('completed')
  })

  it('tracks batch_qa_progress updates in place', () => {
    const records: ProcessRecord[] = [
      {
        step_code: 'batch_qa_progress',
        status: 'start',
        message: '已完成 5 / 50 题核对（第 1/10 批）',
        data: JSON.stringify({ total_items: 50, completed_items: 5 })
      },
      {
        step_code: 'batch_qa_progress',
        status: 'completed',
        message: '批量核对完成（共 50 题）',
        data: JSON.stringify({ total_items: 50, completed_items: 50, missing_evidence_count: 2 })
      }
    ]
    const steps = parseProcessSteps(records, true, t)
    expect(steps).toHaveLength(1)
    expect(steps[0].type).toBe('batch_qa_progress')
    expect(steps[0].status).toBe('completed')
    expect(steps[0].title).toBe('批量核对完成（共 50 题）')
  })

  it('keeps multiple batch_qa_progress calls separate when call_id differs instead of overwriting earlier card', () => {
    const records: ProcessRecord[] = [
      {
        step_code: 'batch_qa_progress',
        status: 'start',
        message: '正在并发抽取 3 篇文档的专题内容...',
        data: JSON.stringify({ call_id: 'batch_extract_r3', total_items: 3, completed_items: 0 })
      },
      {
        step_code: 'batch_qa_progress',
        status: 'completed',
        message: '并发专题抽取完成：扫描 3 篇，命中 3 篇',
        data: JSON.stringify({ call_id: 'batch_extract_r3', total_items: 3, completed_items: 3 })
      },
      {
        step_code: 'document_read',
        status: 'completed',
        message: '已精读《2023年年度报告.pdf.md》5 个连续段落',
        data: JSON.stringify({ call_id: 'doc_read_r4', file_name: '2023年年度报告.pdf.md' })
      },
      {
        step_code: 'batch_qa_progress',
        status: 'start',
        message: '正在并发抽取 1 篇文档的专题内容...',
        data: JSON.stringify({ call_id: 'batch_extract_r7', total_items: 1, completed_items: 0 })
      },
      {
        step_code: 'batch_qa_progress',
        status: 'completed',
        message: '并发专题抽取完成：扫描 1 篇，命中 1 篇',
        data: JSON.stringify({ call_id: 'batch_extract_r7', total_items: 1, completed_items: 1 })
      }
    ]

    const steps = parseProcessSteps(records, true, t)
    expect(steps).toHaveLength(3)
    expect(steps.map((s) => s.id)).toEqual([
      'batch_qa_progress_batch_extract_r3',
      'document_read_doc_read_r4',
      'batch_qa_progress_batch_extract_r7'
    ])
    expect(steps[0].title).toBe('并发专题抽取完成：扫描 3 篇，命中 3 篇')
    expect(steps[2].title).toBe('并发专题抽取完成：扫描 1 篇，命中 1 篇')
  })

  it('skips knowledge tool_call history records and finalizes empty-skillName tool_call items without stuck spinners', () => {
    const records: ProcessRecord[] = [
      {
        step_code: 'tool_call',
        status: 'success',
        data: JSON.stringify({
          skill_name: '',
          tool_call_id: 'tc-kb-1',
          tool_name: 'search_knowledge_base',
          arguments: '{"queries":["欧派会议"]}',
          status: 'success',
          result: '[Source:1-1] 纪要'
        })
      },
      {
        step_code: 'tool_call',
        status: 'success',
        data: JSON.stringify({
          skill_name: '',
          tool_call_id: 'tc-kb-batch-1',
          tool_name: 'batch_extract_documents',
          arguments: '{"file_ids":["f1","f2"],"extraction_goal":"提取电梯"}',
          status: 'success',
          result: '【批量专题抽取结果】命中 2 篇'
        })
      },
      {
        step_code: 'tool_call',
        status: 'running',
        data: JSON.stringify({
          skill_name: '',
          tool_call_id: 'tc-custom-1',
          tool_name: 'web_fetch',
          arguments: '{"url":"https://example.com"}',
          status: 'running',
          result: ''
        })
      },
      {
        step_code: 'tool_call',
        status: 'failed',
        data: JSON.stringify({
          skill_name: '',
          tool_call_id: 'tc-custom-2',
          tool_name: 'run_shell',
          arguments: '{"command":"ls"}',
          status: 'failed',
          error_msg: 'permission denied'
        })
      }
    ]

    const steps = parseProcessSteps(records, true, t)
    expect(steps).toHaveLength(1)
    expect(steps[0].type).toBe('tool_execution')
    expect(steps[0].status).toBe('completed')
    const items = (
      steps[0].data as {
        items: Array<{ type: string; toolCall: { name: string; status: string; result?: string } }>
      }
    ).items
    expect(items).toHaveLength(2)
    expect(items.map((i) => i.toolCall.name)).toEqual(['web_fetch', 'run_shell'])
    expect(items.map((i) => i.toolCall.status)).toEqual(['completed', 'completed'])
    expect(items[1].toolCall.result).toBe('permission denied')
  })
})
