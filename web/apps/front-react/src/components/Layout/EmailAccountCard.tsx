import type { MenuProps } from 'antd'
import { Button, Dropdown, Tag } from 'antd'
import type { EmailAccountResponse } from '@/api/modules/email-account'
import { t } from '@/locales'
import { providerLabel } from './emailAccountShared'

export type EmailTestResult = { ok: boolean; at: string }

type Props = {
  account: EmailAccountResponse
  testing: boolean
  testResult?: EmailTestResult
  onEdit: () => void
  onTest: () => void
  onDelete: () => void
}

export function EmailAccountCard({
  account,
  testing,
  testResult,
  onEdit,
  onTest,
  onDelete
}: Props) {
  const moreItems: MenuProps['items'] = [
    { key: 'edit', label: t('email.edit'), onClick: onEdit },
    { key: 'delete', label: t('email.delete'), danger: true, onClick: onDelete }
  ]

  return (
    <div className="rounded-xl border border-gray-200/80 bg-white px-4 py-3 shadow-[0_1px_2px_rgba(0,0,0,0.03)] transition-shadow hover:shadow-[0_2px_8px_rgba(0,0,0,0.06)]">
      <div className="flex items-start justify-between gap-4">
        <div className="min-w-0 flex-1">
          <div className="flex items-center gap-2 flex-wrap">
            <span className="text-[15px] font-medium text-[#1D1E1F]">{account.name}</span>
            {account.is_default && (
              <Tag color="blue" className="!mb-0">
                {t('email.default')}
              </Tag>
            )}
            <Tag className="!mb-0">{providerLabel(account.provider)}</Tag>
          </div>
          <div className="mt-1.5 text-sm text-[#4B5563] truncate">
            {account.email_address}
            {account.from_name ? ` · ${t('email.from_name')} ${account.from_name}` : ''}
          </div>
          <div className="mt-2 flex flex-wrap items-center gap-2">
            <Tag color={account.send_enabled ? 'green' : 'default'} className="!mb-0">
              {account.send_enabled ? t('email.send_on') : t('email.send_off')}
            </Tag>
            <Tag color={account.receive_enabled ? 'green' : 'default'} className="!mb-0">
              {account.receive_enabled ? t('email.receive_on') : t('email.receive_off')}
            </Tag>
            <span
              className={`text-xs ${account.has_auth_code ? 'text-green-600' : 'text-amber-600'}`}
            >
              {account.has_auth_code ? t('email.code_ready') : t('email.code_missing')}
            </span>
            {testResult && (
              <span className={`text-xs ${testResult.ok ? 'text-green-600' : 'text-red-500'}`}>
                {testResult.ok ? t('email.test_success') : t('email.test_failed')} · {testResult.at}
              </span>
            )}
          </div>
        </div>
        <div className="flex flex-shrink-0 items-center gap-1">
          <Button type="text" size="small" loading={testing} onClick={onTest}>
            {t('email.test')}
          </Button>
          <Dropdown menu={{ items: moreItems }} trigger={['click']}>
            <Button type="text" size="small">
              {t('email.more')}
            </Button>
          </Dropdown>
        </div>
      </div>
    </div>
  )
}

export default EmailAccountCard
