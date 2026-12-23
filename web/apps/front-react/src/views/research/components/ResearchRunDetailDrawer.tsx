import { Alert, Drawer, Empty, Spin, Tag, Typography } from 'antd'
import { useEffect, useState } from 'react'
import conversationApi from '@/api/modules/conversation'
import type { ResearchRun } from '@/api/modules/research'
import { t } from '@/locales'
import { getResearchFailureMessage } from '../utils'

type ToolCall = {
  toolName: string
  status: string
  turnNumber: number
  durationMs: number
  errorMsg: string
  arguments: string
}

const getToolStatusLabel = (status: string): string => {
  if (status === 'success' || status === 'succeeded') return t('research.run_tool_status_success')
  if (status === 'failed') return t('research.run_tool_status_failed')
  if (status === 'running') return t('research.run_tool_status_running')
  return status ? t('research.run_tool_status_unknown') : '—'
}

const parseData = (data: unknown): Record<string, any> => {
  if (typeof data === 'string') {
    try {
      return JSON.parse(data)
    } catch {
      return {}
    }
  }
  return (data && typeof data === 'object' ? data : {}) as Record<string, any>
}

export const extractResearchToolCalls = (rows: any[]): ToolCall[] =>
  (rows || []).flatMap((row) =>
    (row?.process_records || [])
      .filter((record: any) => record?.step_code === 'tool_call')
      .map((record: any) => {
        const data = parseData(record.data)
        return {
          toolName: data.tool_name || data.function_name || record.message || '',
          status: String(data.status || record.status || ''),
          turnNumber: Number(data.turn_number || 0),
          durationMs: Number(data.duration_ms || 0),
          errorMsg: String(data.error_msg || ''),
          arguments: String(data.arguments || '')
        }
      })
  )

type Props = { open: boolean; run?: ResearchRun; onClose: () => void }

export const ResearchRunDetailDrawer = ({ open, run, onClose }: Props) => {
  const [calls, setCalls] = useState<ToolCall[]>([])
  const [loading, setLoading] = useState(false)

  useEffect(() => {
    if (!open || !run?.conversation_id) {
      setCalls([])
      return
    }
    let cancelled = false
    setLoading(true)
    conversationApi
      .messasges(String(run.conversation_id), { offset: 0, limit: 100, direction: 'asc' } as any)
      .then((response: any) => {
        if (cancelled) return
        const payload = response?.data?.data ?? response?.data
        const rows = Array.isArray(payload) ? payload : (payload?.messages ?? payload?.items ?? [])
        setCalls(extractResearchToolCalls(Array.isArray(rows) ? rows : []))
      })
      .catch(() => {
        if (!cancelled) setCalls([])
      })
      .finally(() => {
        if (!cancelled) setLoading(false)
      })
    return () => {
      cancelled = true
    }
  }, [open, run?.conversation_id])

  const failedCount = calls.filter((call) => call.status === 'failed').length

  return (
    <Drawer
      title={t('research.run_detail_title')}
      open={open}
      onClose={onClose}
      width="min(760px, 100vw)"
    >
      {(run?.error_code || run?.error_message) && (
        <Alert
          type="error"
          showIcon
          message={t('research.run_failed_title')}
          description={
            <>
              <div>
                {getResearchFailureMessage(
                  run.error_code,
                  run.error_message,
                  Math.max(0, (run.attempt || 1) - 1)
                )}
              </div>
              {run.error_code ? (
                <div className="mt-1 text-[13px] text-placeholder">
                  {t('research.error_code_line', { code: run.error_code })}
                </div>
              ) : null}
            </>
          }
          className="mb-4"
        />
      )}

      <div className="mb-3 flex items-center justify-between">
        <Typography.Text strong>{t('research.tool_chain_title')}</Typography.Text>
        {failedCount > 0 ? (
          <Tag color="error">{t('research.tool_failed_count', { count: failedCount })}</Tag>
        ) : null}
      </div>

      {loading ? (
        <Spin />
      ) : calls.length === 0 ? (
        <Empty description={t('research.tool_chain_empty')} />
      ) : (
        <div className="flex flex-col gap-2">
          {calls.map((call, index) => {
            const failed = call.status === 'failed'
            return (
              <div
                key={`${call.turnNumber}-${index}`}
                data-testid={failed ? `tool-failed-${index}` : undefined}
                className={`rounded border p-3 ${failed ? 'border-red-400 bg-red-50' : 'border-[var(--ant-color-border-secondary)]'}`}
              >
                <div className="flex items-center justify-between gap-2">
                  <Typography.Text strong type={failed ? 'danger' : undefined}>
                    {call.turnNumber
                      ? t('research.run_step', { n: call.turnNumber, tool: call.toolName })
                      : call.toolName}
                  </Typography.Text>
                  <Tag color={failed ? 'error' : call.status === 'success' ? 'success' : 'default'}>
                    {getToolStatusLabel(call.status)}
                  </Tag>
                </div>
                {call.durationMs > 0 ? (
                  <Typography.Text type="secondary">
                    {t('research.run_tool_duration', { sec: (call.durationMs / 1000).toFixed(1) })}
                  </Typography.Text>
                ) : null}
                {call.errorMsg ? (
                  <Typography.Paragraph type="danger" className="mb-0 whitespace-pre-wrap">
                    {call.errorMsg}
                  </Typography.Paragraph>
                ) : null}
              </div>
            )
          })}
        </div>
      )}
    </Drawer>
  )
}
