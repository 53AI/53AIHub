import { Button, Tag } from 'antd'
import type { ResearchPendingAction } from '@/api/modules/research'
import { t } from '@/locales'

const CATEGORY_LABELS: Record<string, string> = {
  deep_dive: 'research.pending_category_deep_dive',
  verify: 'research.pending_category_verify',
  observe: 'research.pending_category_observe'
}

type Props = {
  actions: ResearchPendingAction[]
  onConfirm: (actionId: string) => void
  onIgnore: (actionId: string) => void
  busy?: boolean
}

export function ResearchPendingActionsCard({ actions, onConfirm, onIgnore, busy = false }: Props) {
  if (actions.length === 0) return null
  return (
    <div
      className="mb-4 rounded-lg border border-[#E6E6E6] bg-white p-3"
      data-testid="research-pending-actions"
    >
      <div className="mb-1 text-sm font-medium text-primary">
        {t('research.pending_actions_title')}
      </div>
      <div className="mb-2 text-[13px] text-placeholder">{t('research.pending_note')}</div>
      <div className="space-y-2">
        {actions.map((item) => (
          <div key={item.action_id} className="flex items-start gap-2 rounded-md bg-white p-2.5">
            <Tag className="shrink-0">
              {t(CATEGORY_LABELS[item.category] || 'research.pending_category_deep_dive')}
            </Tag>
            <div className="min-w-0 flex-1">
              <div className="whitespace-pre-wrap break-words text-sm text-primary">
                {item.text}
              </div>
            </div>
            <div className="flex shrink-0 gap-1">
              <Button
                size="small"
                type="primary"
                disabled={busy}
                data-testid={`pending-confirm-${item.action_id}`}
                onClick={() => onConfirm(item.action_id)}
              >
                {t('research.pending_confirm')}
              </Button>
              <Button
                size="small"
                disabled={busy}
                data-testid={`pending-ignore-${item.action_id}`}
                onClick={() => onIgnore(item.action_id)}
              >
                {t('research.pending_ignore')}
              </Button>
            </div>
          </div>
        ))}
      </div>
    </div>
  )
}
