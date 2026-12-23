import { SvgIcon } from '@km/shared-components-react'
import { Button, Modal, message } from 'antd'
import { useCallback, useEffect, useState } from 'react'
import {
  type EmailAccountPayload,
  type EmailAccountResponse,
  emailAccountApi,
  type PendingEmailSend
} from '@/api/modules/email-account'
import { t } from '@/locales'
import { EmailAccountCard, type EmailTestResult } from './EmailAccountCard'
import { EmailAccountFormModal, type EmailFormValues } from './EmailAccountFormModal'
import { providerOptions } from './emailAccountShared'

export function EmailAccountsPanel() {
  const [accounts, setAccounts] = useState<EmailAccountResponse[]>([])
  const [loading, setLoading] = useState(false)
  const [editing, setEditing] = useState<EmailAccountResponse | null>(null)
  const [modalOpen, setModalOpen] = useState(false)
  const [initialValues, setInitialValues] = useState<Partial<EmailFormValues>>({})
  const [submitting, setSubmitting] = useState(false)
  const [testingId, setTestingId] = useState<string | null>(null)
  const [testResults, setTestResults] = useState<Record<string, EmailTestResult>>({})
  const [pendingSends, setPendingSends] = useState<PendingEmailSend[]>([])
  const [resolvingId, setResolvingId] = useState<string | null>(null)

  const load = useCallback(async () => {
    setLoading(true)
    try {
      setAccounts(await emailAccountApi.list())
    } catch {
      message.error(t('email.list_failed'))
    } finally {
      setLoading(false)
    }
  }, [])

  const loadPendingSends = useCallback(async () => {
    try {
      setPendingSends(await emailAccountApi.listPendingSends())
    } catch {
      message.error(t('email.pending_list_failed'))
    }
  }, [])

  useEffect(() => {
    void load()
    void loadPendingSends()
  }, [load, loadPendingSends])

  const handleResolve = async (item: PendingEmailSend, decision: 'confirmed' | 'ignored') => {
    setResolvingId(item.pending_id)
    try {
      await emailAccountApi.resolvePendingSend(item.pending_id, decision)
      setPendingSends((list) => list.filter((send) => send.pending_id !== item.pending_id))
      message.success(decision === 'confirmed' ? t('email.confirmed_msg') : t('email.ignored_msg'))
    } catch {
      message.error(decision === 'confirmed' ? t('email.confirm_failed') : t('email.ignore_failed'))
    } finally {
      setResolvingId(null)
    }
  }

  const openCreate = () => {
    const options = providerOptions()
    setEditing(null)
    setInitialValues({
      provider: options[0]?.value ?? 'qq',
      smtp_port: 587,
      smtp_use_tls: true,
      imap_port: 993,
      imap_use_tls: true,
      is_default: false,
      send_enabled: true,
      receive_enabled: true
    })
    setModalOpen(true)
  }

  const openEdit = (account: EmailAccountResponse) => {
    setEditing(account)
    setInitialValues({
      name: account.name,
      email_address: account.email_address,
      provider: account.provider,
      from_name: account.from_name,
      is_default: account.is_default,
      send_enabled: account.send_enabled,
      receive_enabled: account.receive_enabled
    })
    setModalOpen(true)
  }

  const handleSubmit = async (values: EmailFormValues) => {
    const payload: EmailAccountPayload = {
      name: values.name,
      email_address: values.email_address,
      provider: values.provider,
      from_name: values.from_name,
      smtp_host: values.smtp_host,
      smtp_port: Number(values.smtp_port),
      smtp_user: values.smtp_user,
      smtp_use_tls: Boolean(values.smtp_use_tls),
      imap_host: values.imap_host,
      imap_port: Number(values.imap_port),
      imap_user: values.imap_user || values.smtp_user,
      imap_use_tls: Boolean(values.imap_use_tls),
      auth_code: values.auth_code ?? '',
      is_default: Boolean(values.is_default),
      send_enabled: Boolean(values.send_enabled),
      receive_enabled: Boolean(values.receive_enabled)
    }
    setSubmitting(true)
    try {
      if (editing) {
        await emailAccountApi.update(editing.id, payload)
        message.success(t('email.update_success'))
      } else {
        await emailAccountApi.create(payload)
        message.success(t('email.add_success'))
      }
      setModalOpen(false)
      await load()
    } catch {
      message.error(editing ? t('email.update_failed') : t('email.add_failed'))
    } finally {
      setSubmitting(false)
    }
  }

  const handleTest = async (account: EmailAccountResponse) => {
    setTestingId(account.id)
    const at = new Date().toLocaleTimeString()
    try {
      await emailAccountApi.test(account.id)
      setTestResults((r) => ({ ...r, [account.id]: { ok: true, at } }))
      message.success(t('email.test_success'))
    } catch {
      setTestResults((r) => ({ ...r, [account.id]: { ok: false, at } }))
      message.error(t('email.test_failed'))
    } finally {
      setTestingId(null)
    }
  }

  const handleDelete = (account: EmailAccountResponse) => {
    Modal.confirm({
      title: t('email.delete_title'),
      content: t('email.delete_confirm', { name: account.name }),
      okText: t('email.delete_ok'),
      cancelText: t('email.cancel'),
      okButtonProps: { danger: true },
      onOk: async () => {
        try {
          await emailAccountApi.remove(account.id)
          await load()
        } catch {
          message.error(t('email.delete_failed'))
        }
      }
    })
  }

  return (
    <div className="flex flex-col h-full">
      <div className="flex items-center justify-between mb-4">
        <div>
          <h2 className="text-xl font-medium text-[#1D1E1F] mb-1">{t('email.title')}</h2>
          <p className="text-sm text-[#6B7280]">{t('email.subtitle')}</p>
        </div>
        <Button type="primary" onClick={openCreate}>
          {t('email.add')}
        </Button>
      </div>

      <div className="flex-1 overflow-y-auto">
        {loading ? (
          <div className="text-gray-400 py-8 text-center">{t('email.loading')}</div>
        ) : accounts.length === 0 ? (
          <div className="flex flex-col items-center justify-center rounded-xl border border-dashed border-gray-300 bg-gray-50/50 px-6 py-12 text-center">
            <div className="mb-3 flex size-12 items-center justify-center rounded-full bg-[#EBF1FF] text-[#2563EB]">
              <SvgIcon name="email-circle" size={24} />
            </div>
            <p className="text-sm text-gray-500">{t('email.no_accounts')}</p>
          </div>
        ) : (
          <div className="flex flex-col gap-3">
            {accounts.map((account) => (
              <EmailAccountCard
                key={account.id}
                account={account}
                testing={testingId === account.id}
                testResult={testResults[account.id]}
                onEdit={() => openEdit(account)}
                onTest={() => void handleTest(account)}
                onDelete={() => handleDelete(account)}
              />
            ))}
          </div>
        )}
      </div>

      {pendingSends.length > 0 && (
        <div className="mt-6">
          <h2 className="text-lg font-medium text-[#1D1E1F] mb-1">{t('email.pending_title')}</h2>
          <p className="text-sm text-[#6B7280] mb-3">{t('email.pending_desc')}</p>
          <div className="flex flex-col gap-3">
            {pendingSends.map((item) => (
              <div
                key={item.pending_id}
                className="border border-gray-200 rounded-xl px-4 py-3 flex items-center justify-between gap-4"
              >
                <div className="min-w-0">
                  <div className="font-medium text-[#1D1E1F] truncate">
                    {item.subject || t('email.no_subject')}
                  </div>
                  <div className="text-sm text-gray-500 mt-1">
                    {t('email.pending_recipient')}
                    {item.to}
                  </div>
                  <div className="text-xs text-gray-400 mt-1 truncate">{item.body}</div>
                </div>
                <div className="flex items-center gap-2 flex-shrink-0">
                  <Button
                    type="primary"
                    size="small"
                    loading={resolvingId === item.pending_id}
                    onClick={() => void handleResolve(item, 'confirmed')}
                  >
                    {t('email.confirm_send')}
                  </Button>
                  <Button
                    size="small"
                    loading={resolvingId === item.pending_id}
                    onClick={() => void handleResolve(item, 'ignored')}
                  >
                    {t('email.ignore')}
                  </Button>
                </div>
              </div>
            ))}
          </div>
        </div>
      )}

      <EmailAccountFormModal
        open={modalOpen}
        editing={editing}
        initialValues={initialValues}
        submitting={submitting}
        onCancel={() => setModalOpen(false)}
        onSubmit={(values) => void handleSubmit(values)}
      />
    </div>
  )
}

export default EmailAccountsPanel
