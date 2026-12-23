import { FileTextOutlined, ReloadOutlined } from '@ant-design/icons'
import { Button, Drawer, Empty, message, Space, Table, Tag, Typography } from 'antd'
import type { ColumnsType } from 'antd/es/table'
import { useCallback, useEffect, useState } from 'react'
import { type ResearchRun, type ResearchTask, researchApi } from '@/api/modules/research'
import { t } from '@/locales'
import { formatResearchTimestamp, getResearchFailureMessage } from '../utils'
import { ResearchRunDetailDrawer } from './ResearchRunDetailDrawer'

type Props = {
  open: boolean
  task?: ResearchTask
  onClose: () => void
  onOpenReport: (reportId: string) => void
  onOpenRunChat: (run: ResearchRun) => void
}

const statusColor: Record<string, string> = {
  queued: 'default',
  running: 'processing',
  succeeded: 'success',
  success: 'success',
  partial: 'warning',
  no_change: 'blue',
  failed: 'error',
  cancelled: 'default'
}

const getStatusLabel = (status: string): string => {
  const key = `research.run_status_${status}`
  const value = t(key)
  return value === key ? status : value
}

export const ResearchRunsDrawer = ({ open, task, onClose, onOpenReport, onOpenRunChat }: Props) => {
  const [runs, setRuns] = useState<ResearchRun[]>([])
  const [count, setCount] = useState(0)
  const [loading, setLoading] = useState(false)
  const [detailRun, setDetailRun] = useState<ResearchRun>()
  const [retrying, setRetrying] = useState(false)

  const handleRetry = async (): Promise<void> => {
    if (!task?.task_id) return
    setRetrying(true)
    try {
      await researchApi.runTask(task.task_id)
      await loadRuns()
    } catch {
      message.error(t('research.run_failed'))
    } finally {
      setRetrying(false)
    }
  }

  const loadRuns = useCallback(async () => {
    if (!task?.task_id) return
    setLoading(true)
    try {
      const result = await researchApi.listRuns(task.task_id, { offset: 0, limit: 30 })
      setRuns(result.items || [])
      setCount(result.count || 0)
    } catch {
      message.error(t('research.load_runs_failed'))
    } finally {
      setLoading(false)
    }
  }, [task?.task_id])

  useEffect(() => {
    if (open && task) void loadRuns()
  }, [open, task, loadRuns])

  const columns: ColumnsType<ResearchRun> = [
    {
      title: t('research.run_time'),
      dataIndex: 'created_time',
      width: 170,
      render: (value: number, record) =>
        formatResearchTimestamp(record.started_at || record.scheduled_at || value)
    },
    {
      title: t('research.trigger_type'),
      dataIndex: 'trigger_type',
      width: 100,
      render: (value: string) =>
        t(value === 'manual' ? 'research.trigger_manual' : 'research.trigger_auto')
    },
    {
      title: t('research.run_status'),
      dataIndex: 'status',
      width: 110,
      render: (value: string) => (
        <Tag color={statusColor[value] || 'default'}>{getStatusLabel(value)}</Tag>
      )
    },
    {
      title: t('research.duration'),
      dataIndex: 'duration_ms',
      width: 100,
      render: (value: number) => (value > 0 ? `${(value / 1000).toFixed(1)}s` : '—')
    },
    {
      title: t('research.run_failure_reason'),
      dataIndex: 'error_code',
      width: 220,
      render: (_value: string, record) =>
        record.status === 'failed' ? (
          <Typography.Text type="danger">
            {getResearchFailureMessage(
              record.error_code,
              record.error_message,
              Math.max(0, record.attempt - 1)
            )}
          </Typography.Text>
        ) : (
          '—'
        )
    },
    {
      title: t('research.report'),
      dataIndex: 'report_id',
      width: 160,
      render: (value: string, record) => (
        <Space size={0} wrap>
          {value ? (
            <Button
              type="link"
              size="small"
              icon={<FileTextOutlined />}
              onClick={() => onOpenReport(value)}
            >
              {t('research.open_report')}
            </Button>
          ) : record.conversation_id > 0 ? (
            <Button
              type="link"
              size="small"
              icon={<FileTextOutlined />}
              onClick={() => onOpenRunChat(record)}
            >
              {t('research.open_report')}
            </Button>
          ) : null}
          {record.error_code || record.error_message || record.conversation_id > 0 ? (
            <Button type="link" size="small" onClick={() => setDetailRun(record)}>
              {t('research.view_raw_log')}
            </Button>
          ) : null}
          {record.status === 'failed' ? (
            <Button type="link" size="small" loading={retrying} onClick={() => void handleRetry()}>
              {t('research.retry')}
            </Button>
          ) : null}
        </Space>
      )
    }
  ]

  return (
    <Drawer
      title={task ? `${t('research.run_history')} · ${task.name}` : t('research.run_history')}
      open={open}
      onClose={onClose}
      width="min(760px, 100vw)"
      extra={
        <Button icon={<ReloadOutlined />} onClick={() => void loadRuns()} loading={loading}>
          {t('action.refresh')}
        </Button>
      }
    >
      <div className="mb-3 flex items-center justify-between">
        <Typography.Text type="secondary">{t('research.run_count', { count })}</Typography.Text>
      </div>
      <Table
        rowKey="run_id"
        size="middle"
        columns={columns}
        dataSource={runs}
        loading={loading}
        pagination={false}
        locale={{ emptyText: <Empty description={t('research.no_runs')} /> }}
        expandable={{
          expandedRowRender: (record) => (
            <Space direction="vertical" size={8} className="w-full">
              {(record.error_code || record.error_message) && (
                <div>
                  <Typography.Text type="danger" className="mb-0">
                    {getResearchFailureMessage(
                      record.error_code,
                      record.error_message,
                      Math.max(0, record.attempt - 1)
                    )}
                  </Typography.Text>
                </div>
              )}
              <Space wrap size={16}>
                <Typography.Text type="secondary">
                  {t('research.run_id')}: {record.run_id}
                </Typography.Text>
                {record.token_count > 0 ? (
                  <Typography.Text type="secondary">
                    {t('research.token_count')}: {record.token_count}
                  </Typography.Text>
                ) : null}
              </Space>
            </Space>
          ),
          rowExpandable: (record) =>
            Boolean(
              record.error_message ||
                record.error_code ||
                record.token_count > 0 ||
                record.conversation_id > 0
            )
        }}
      />
      <ResearchRunDetailDrawer
        open={Boolean(detailRun)}
        run={detailRun}
        onClose={() => setDetailRun(undefined)}
      />
    </Drawer>
  )
}
