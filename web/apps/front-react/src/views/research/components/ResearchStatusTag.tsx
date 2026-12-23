import { Tag } from 'antd'
import { t } from '@/locales'
import type { ResearchRunStatus, ResearchTaskStatus } from '@/api/modules/research'

type ResearchStatusTagProps = {
  status: ResearchTaskStatus | ResearchRunStatus | string
}

const STATUS_PRESENTATION: Record<string, { label: string; color: string }> = {
  active: { label: 'research.status_active', color: 'success' },
  paused: { label: 'research.status_paused', color: 'default' },
  completed: { label: 'research.status_completed', color: 'success' },
  deleted: { label: 'research.status_deleted', color: 'default' },
  queued: { label: 'research.status_queued', color: 'processing' },
  running: { label: 'research.status_running', color: 'processing' },
  succeeded: { label: 'research.status_succeeded', color: 'success' },
  success: { label: 'research.status_succeeded', color: 'success' },
  partial: { label: 'research.status_partial', color: 'warning' },
  no_change: { label: 'research.status_no_change', color: 'default' },
  failed: { label: 'research.status_failed', color: 'error' },
  cancelled: { label: 'research.status_cancelled', color: 'default' },
}

export const ResearchStatusTag = ({ status }: ResearchStatusTagProps) => {
  const presentation = STATUS_PRESENTATION[status] ?? {
    label: 'research.status_unknown',
    color: 'default',
  }

  return <Tag color={presentation.color}>{t(presentation.label)}</Tag>
}
