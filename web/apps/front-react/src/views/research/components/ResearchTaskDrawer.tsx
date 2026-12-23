import {
  ApiOutlined,
  BellOutlined,
  CopyOutlined,
  MailOutlined,
  NotificationOutlined,
  RightOutlined,
  SlidersOutlined
} from '@ant-design/icons'
import { SvgIcon } from '@km/shared-components-react'
import { eventBus } from '@km/shared-utils'
import {
  Alert,
  Button,
  DatePicker,
  Form,
  Input,
  Modal,
  message,
  Select,
  Switch,
  TimePicker
} from 'antd'
import dayjs, { type Dayjs } from 'dayjs'
import { useEffect, useState } from 'react'
import {
  type EmailAccountResponse,
  type EmailContact,
  emailAccountApi
} from '@/api/modules/email-account'
import {
  type InboundWebhook,
  type OutboundTool,
  type ResearchTaskPayload,
  researchApi
} from '@/api/modules/research'
import { EVENT_NAMES } from '@/constants/events'
import { t } from '@/locales'
import { useUserStore } from '@/stores/modules/user'
import type { ResearchTaskDrawerProps, ResearchTaskFormValues } from '../types'
import {
  formatResearchDateTimeInput,
  getBrowserTimeZone,
  getResearchLookbackHours,
  isResearchFutureDateTime,
  parseResearchObject,
  parseResearchStringArray,
  splitResearchLines
} from '../utils'

const WEEKDAY_OPTIONS = [
  { value: 0, label: 'research.weekday_sunday' },
  { value: 1, label: 'research.weekday_monday' },
  { value: 2, label: 'research.weekday_tuesday' },
  { value: 3, label: 'research.weekday_wednesday' },
  { value: 4, label: 'research.weekday_thursday' },
  { value: 5, label: 'research.weekday_friday' },
  { value: 6, label: 'research.weekday_saturday' }
]

const SCHEDULE_OPTIONS = [
  { value: 'daily', label: 'research.schedule_daily' },
  { value: 'weekly', label: 'research.schedule_weekly' },
  { value: 'once', label: 'research.schedule_once' }
] as const

const TRIGGER_SOURCE_OPTIONS = [
  { value: 'schedule', label: 'research.trigger_source_schedule' },
  { value: 'email', label: 'research.trigger_source_email' },
  { value: 'webhook', label: 'research.trigger_source_webhook' }
] as const

const TIMEZONE_OPTIONS = [
  'Asia/Shanghai',
  'Asia/Tokyo',
  'Asia/Singapore',
  'UTC',
  'America/Los_Angeles',
  'America/New_York',
  'Europe/London'
]

const getToolHostPath = (url: string): string => url.replace(/^https?:\/\//, '').split(/[?#]/)[0]

const getFullEndpoint = (endpoint: string): string => `${window.location.origin}${endpoint}`

const getInitialValues = (task: ResearchTaskDrawerProps['task']): ResearchTaskFormValues => {
  const scheduleConfig = parseResearchObject(task?.schedule_config)
  // 旧数据 schedule_type 可能是空串，隐藏的必填调度字段会拦住 onFinish；归一化到 daily。
  const scheduleType = task?.schedule_type || 'daily'
  const scheduleAt =
    typeof scheduleConfig.at === 'string' ? formatResearchDateTimeInput(scheduleConfig.at) : ''
  const notifyConfig = parseResearchObject(task?.notification_config)
  const inApp = notifyConfig.in_app
  const email = notifyConfig.email
  const emailEnabled =
    email && typeof email === 'object'
      ? Boolean((email as Record<string, unknown>).enabled)
      : Boolean(notifyConfig.email_enabled)

  return {
    name: task?.name ?? '',
    description: task?.description ?? '',
    research_scope: task?.research_scope ?? '',
    focus_topics_text: parseResearchStringArray(task?.focus_topics).join('\n'),
    exclusions_text: parseResearchStringArray(task?.exclusions).join('\n'),
    trigger_source: task?.trigger_source ?? 'schedule',
    trigger_binding_key: (() => {
      const config = parseResearchObject(task?.trigger_config)
      // 兼容旧 binding_key；优先使用语义更明确的 account_id（email）与 webhook_key。
      const raw = config.account_id ?? config.webhook_key ?? config.binding_key
      return typeof raw === 'string' && raw.trim() ? raw : ''
    })(),
    schedule_type: scheduleType,
    schedule_time: typeof scheduleConfig.time === 'string' ? scheduleConfig.time : '07:50',
    schedule_weekday: Number(scheduleConfig.weekday ?? 1),
    schedule_at: scheduleAt,
    // 0 lets the backend choose the schedule-aware default (daily: 24h, weekly: 7d).
    lookback_hours: task ? getResearchLookbackHours(task) : 0,
    notify_in_app:
      inApp && typeof inApp === 'object'
        ? Boolean((inApp as Record<string, unknown>).enabled)
        : Boolean(notifyConfig.in_app_enabled),
    notify_email: emailEnabled,
    // 发信账号 ID 是后端 Hashids 串，原样回填；兼容老数据里存的数字（转成串）与 0（视为未配置）。
    email_account_id: (() => {
      const raw =
        email && typeof email === 'object'
          ? (email as Record<string, unknown>).account_id
          : notifyConfig.email_account_id
      if (raw === undefined || raw === null || raw === '' || raw === 0 || raw === '0')
        return undefined
      const value = String(raw)
      return value === '0' ? undefined : value
    })(),
    email_recipients_text: parseResearchStringArray(
      email && typeof email === 'object'
        ? (email as Record<string, unknown>).recipients
        : notifyConfig.email_recipients
    ).join('\n'),
    webhook_tool_hint_enabled: (() => {
      const hint = notifyConfig.webhook_tool_hint
      return hint && typeof hint === 'object'
        ? Boolean((hint as Record<string, unknown>).enabled)
        : false
    })(),
    webhook_tool_hint_tools: (() => {
      const hint = notifyConfig.webhook_tool_hint
      if (!hint || typeof hint !== 'object') return undefined
      const ids = parseResearchStringArray((hint as Record<string, unknown>).tool_ids)
      return ids[0]
    })()
  }
}

/** 分组：白底表单，细分割线分隔，正常字号标题。 */
const Section = ({
  title,
  desc,
  icon,
  extra,
  children,
  collapsible,
  open = true,
  onToggle
}: {
  title: string
  desc?: string
  icon?: React.ReactNode
  extra?: React.ReactNode
  children: React.ReactNode
  collapsible?: boolean
  open?: boolean
  onToggle?: () => void
}) => (
  <div className="border-b border-[#EEF0F3] pt-5">
    <div className="mb-3 flex items-center justify-between gap-3">
      <div
        className={`flex min-w-0 items-center gap-2 ${collapsible ? 'cursor-pointer select-none' : ''}`}
        onClick={collapsible ? onToggle : undefined}
      >
        {collapsible ? (
          <RightOutlined
            className={`text-[10px] text-[#6b7280] transition-transform ${open ? 'rotate-90' : ''}`}
          />
        ) : icon ? (
          <span className="flex flex-none items-center text-[#6b7280]">{icon}</span>
        ) : null}
        <h4 className="text-sm font-medium text-primary">{title}</h4>
        {desc ? <span className="truncate text-[13px] text-[#6b7280]">{desc}</span> : null}
      </div>
      {extra}
    </div>
    <div hidden={!open}>{children}</div>
  </div>
)

/** 表单字段：13px 标签 + 控件。 */
const Field = ({
  title,
  required,
  children
}: {
  title: string
  required?: boolean
  children: React.ReactNode
}) => (
  <div className="mb-3 last:mb-0">
    <div className="mb-1.5 flex items-center gap-1 text-[13px] font-medium text-primary">
      <span>{title}</span>
      {required ? <span className="text-[#F53F3F]">*</span> : null}
    </div>
    {children}
  </div>
)

/** 行式卡片：白底 + 细线分隔，label 左 / 控件右。 */
const CardGroup = ({ children }: { children: React.ReactNode }) => (
  <div className="divide-y divide-[#EEF0F3] overflow-hidden rounded-xl border border-[#E5E7EB] bg-white px-4">
    {children}
  </div>
)

const CardRow = ({
  label,
  hint,
  hidden,
  children
}: {
  label: string
  hint?: React.ReactNode
  hidden?: boolean
  children: React.ReactNode
}) => (
  <div className={`items-center justify-between gap-3 py-3 ${hidden ? 'hidden' : 'flex'}`}>
    <div className="flex min-w-0 flex-col gap-0.5">
      <span className="text-[13px] text-primary">{label}</span>
      {hint ? <span className="text-xs text-[#6b7280]">{hint}</span> : null}
    </div>
    <div className="flex flex-none items-center">{children}</div>
  </div>
)

/** 通知行：图标 + 标题/说明 + 右侧开关，统一三项通知形态。 */
const NotifyRow = ({
  icon,
  label,
  hint,
  children
}: {
  icon: React.ReactNode
  label: string
  hint: React.ReactNode
  children: React.ReactNode
}) => (
  <div className="flex items-center justify-between gap-3 rounded-lg px-2 py-2 transition-colors hover:bg-[#F7F8FA]">
    <div className="flex min-w-0 items-center gap-2.5">
      <span className="flex flex-none items-center text-[#6b7280]">{icon}</span>
      <div className="min-w-0">
        <div className="text-[13px] font-medium text-primary">{label}</div>
        <div className="truncate text-xs text-[#6b7280]">{hint}</div>
      </div>
    </div>
    {children}
  </div>
)

/** 把 i18n 文案里的 {link} 占位替换成可点击的设置入口按钮。 */
const InlineSettingsLink = ({
  i18nKey,
  label,
  onClick
}: {
  i18nKey: string
  label: string
  onClick: () => void
}) => {
  const marker = '__LINK__'
  const [before = '', after = ''] = t(i18nKey, { link: marker }).split(marker)
  return (
    <>
      {before}
      <Button type="link" size="small" className="!h-auto !px-0 !align-baseline" onClick={onClick}>
        {label}
      </Button>
      {after}
    </>
  )
}

export const ResearchTaskDrawer = ({
  open,
  task,
  initialDescription,
  onClose,
  onSaved
}: ResearchTaskDrawerProps) => {
  const currentUserEmail = useUserStore((state) => state.info.email)
  const [form] = Form.useForm<ResearchTaskFormValues>()
  const [saving, setSaving] = useState(false)
  const [advancedOpen, setAdvancedOpen] = useState(false)
  const [notificationOpen, setNotificationOpen] = useState(false)
  const [sendAccounts, setSendAccounts] = useState<EmailAccountResponse[]>([])
  const [contacts, setContacts] = useState<EmailContact[]>([])
  const [contactsOpen, setContactsOpen] = useState(false)
  const [receiveAccounts, setReceiveAccounts] = useState<EmailAccountResponse[]>([])
  const [inboundWebhooks, setInboundWebhooks] = useState<InboundWebhook[]>([])
  const [outboundTools, setOutboundTools] = useState<OutboundTool[]>([])
  const scheduleType = Form.useWatch('schedule_type', form)
  const triggerSource = Form.useWatch('trigger_source', form)
  const notifyEmail = Form.useWatch('notify_email', form)
  const bindingKey = Form.useWatch('trigger_binding_key', form)
  const webhookToolHintEnabled = Form.useWatch('webhook_tool_hint_enabled', form)
  const triggerBindingSelectValue = typeof bindingKey === 'string' ? bindingKey : ''
  const selectedHookId = triggerSource === 'webhook' ? triggerBindingSelectValue : ''
  const selectedHook = inboundWebhooks.find((hook) => hook.hook_id === selectedHookId)

  useEffect(() => {
    emailAccountApi
      .list()
      .then((accounts) => {
        setSendAccounts(accounts.filter((account) => account.send_enabled))
        setReceiveAccounts(accounts.filter((account) => account.receive_enabled))
      })
      .catch(() => {
        setSendAccounts([])
        setReceiveAccounts([])
      })
    emailAccountApi
      .listContacts()
      .then(setContacts)
      .catch(() => setContacts([]))
    // 触发源与出向工具下拉独立加载，失败静默、不阻断抽屉表单。
    researchApi
      .listInboundWebhooks()
      .then(setInboundWebhooks)
      .catch(() => setInboundWebhooks([]))
    researchApi
      .listOutboundTools()
      .then(setOutboundTools)
      .catch(() => setOutboundTools([]))
  }, [open])

  // 循环风险：收件人含触发接收邮箱（发信账号==接收账号属正常配置，不判定为循环）。
  const triggerAccount =
    triggerSource === 'email'
      ? receiveAccounts.find((account) => account.id === triggerBindingSelectValue)
      : undefined
  const notifyRecipients = Form.useWatch('email_recipients_text', form)
  const loopRisk =
    !!triggerAccount &&
    splitResearchLines(notifyRecipients ?? '').some(
      (addr) => addr.toLowerCase() === triggerAccount.email_address.toLowerCase()
    )

  // 把一个地址追加进收件人列表（去重、保留已有行），供"填入本人邮箱 / 点选联系人"复用。
  const appendRecipient = (addr: string) => {
    const clean = addr.trim()
    if (!clean) return
    const current = splitResearchLines(form.getFieldValue('email_recipients_text') ?? '')
    if (current.some((item) => item.toLowerCase() === clean.toLowerCase())) return
    form.setFieldsValue({ email_recipients_text: [...current, clean].join('\n') })
  }

  const fillSelfEmail = () => {
    if (!currentUserEmail) return
    appendRecipient(currentUserEmail)
  }
  const openEmailSettings = () => {
    eventBus.emit(EVENT_NAMES.OPEN_GENERAL_SETTINGS, 'email')
  }
  const openWebhookSettings = () => {
    eventBus.emit(EVENT_NAMES.OPEN_GENERAL_SETTINGS, 'webhook')
  }
  const copyEndpoint = async (url: string) => {
    try {
      await navigator.clipboard.writeText(url)
      message.success(t('action.copy_success'))
    } catch {
      message.error(t('action.copy_failed'))
    }
  }
  useEffect(() => {
    if (!open) return
    form.resetFields()
    form.setFieldsValue({
      ...getInitialValues(task),
      description: task?.description ?? initialDescription ?? ''
    })
    setAdvancedOpen(false)
    setNotificationOpen(false)
  }, [form, open, task, initialDescription])

  // webhook 下拉的 value 是 hook_id，而任务里存的是 hook_key；异步加载完下拉后再回填映射。
  useEffect(() => {
    if (triggerSource !== 'webhook' || !task || inboundWebhooks.length === 0) return
    const current = form.getFieldValue('trigger_binding_key')
    if (current && inboundWebhooks.some((hook) => hook.hook_id === current)) return
    const config = parseResearchObject(task.trigger_config)
    const key = config.webhook_key ?? config.binding_key
    let match =
      typeof key === 'string' ? inboundWebhooks.find((hook) => hook.hook_key === key) : undefined
    // 旧数据 trigger_config 为空时，hook 仅通过 bound_task_id 与本任务关联。
    if (!match) match = inboundWebhooks.find((hook) => hook.bound_task_id === task.task_id)
    if (match) form.setFieldValue('trigger_binding_key', match.hook_id)
  }, [form, inboundWebhooks, task, triggerSource])

  const handleSubmit = async (values: ResearchTaskFormValues): Promise<void> => {
    const triggerSource = values.trigger_source ?? 'schedule'
    const scheduleType = triggerSource === 'schedule' ? values.schedule_type : 'daily'
    let scheduleConfig: ResearchTaskPayload['schedule_config']
    if (triggerSource !== 'schedule') {
      // 非定时源由事件触发，nextRunAt 后端置 0；schedule 配置仅用于通过后端模型校验。
      scheduleConfig = { time: '09:00' }
    } else if (scheduleType === 'once') {
      const scheduledAt = new Date(values.schedule_at)
      if (!values.schedule_at || Number.isNaN(scheduledAt.getTime())) {
        message.error(t('research.once_time_invalid'))
        return
      }
      // 后端要求严格未来时间；前端提前拦截，避免晦涩的英文 param error。
      if (!isResearchFutureDateTime(values.schedule_at)) {
        message.error(t('research.once_time_required'))
        return
      }
      scheduleConfig = { at: scheduledAt.toISOString() }
    } else if (scheduleType === 'weekly') {
      scheduleConfig = {
        time: values.schedule_time,
        weekday: values.schedule_weekday
      }
    } else {
      scheduleConfig = { time: values.schedule_time }
    }

    // email 源下拉值即接收账号 id（双写 binding_key/account_id 兼容后端两种匹配路径）。
    // webhook 源下拉值是 hook_id，需换成 hook_key 写入 trigger_config；1:1 绑定保存后单独调接口。
    const boundValue = values.trigger_binding_key || ''
    const boundHook = inboundWebhooks.find((hook) => hook.hook_id === boundValue)
    const triggerConfig: Record<string, unknown> =
      triggerSource === 'email'
        ? { binding_key: boundValue, account_id: boundValue }
        : triggerSource === 'webhook'
          ? { binding_key: boundHook?.hook_key ?? '', webhook_key: boundHook?.hook_key ?? '' }
          : {}

    const payload: ResearchTaskPayload = {
      name: values.name.trim() || values.description.trim().slice(0, 20),
      description: values.description.trim(),
      research_scope: values.research_scope.trim(),
      focus_topics: splitResearchLines(values.focus_topics_text),
      exclusions: splitResearchLines(values.exclusions_text),
      trigger_source: triggerSource,
      trigger_config: triggerConfig,
      schedule_type: scheduleType,
      schedule_config: scheduleConfig,
      timezone: values.timezone || task?.timezone || getBrowserTimeZone(),
      time_window_config: { lookback_hours: Number(values.lookback_hours ?? 24) },
      context_config: parseResearchObject(task?.context_config),
      output_config: parseResearchObject(task?.output_config),
      notification_config: {
        ...parseResearchObject(task?.notification_config),
        in_app: { enabled: Boolean(values.notify_in_app) },
        email: {
          enabled: Boolean(values.notify_email),
          // 发信账号 ID 是后端 Hashids 串，原样透传，由后端 researchEmailEnabled 解码。
          account_id: values.email_account_id || '',
          recipients: splitResearchLines(values.email_recipients_text ?? '')
        },
        webhook_tool_hint: {
          enabled: Boolean(values.webhook_tool_hint_enabled),
          tool_ids:
            values.webhook_tool_hint_enabled && values.webhook_tool_hint_tools
              ? [values.webhook_tool_hint_tools]
              : []
        }
      }
    }

    setSaving(true)
    try {
      let savedTaskId = task?.task_id
      if (task) {
        const savedTask = await researchApi.updateTask(task.task_id, payload)
        savedTaskId = savedTask.task_id || task.task_id
        message.success(t('research.update_success'))
      } else {
        const savedTask = await researchApi.createTask(payload)
        savedTaskId = savedTask.task_id
        message.success(t('research.create_success'))
      }
      // webhook 源保存成功后做 1:1 绑定；绑定失败仅提示，不回滚已保存的任务。
      if (triggerSource === 'webhook' && boundHook && savedTaskId) {
        try {
          await researchApi.bindInboundWebhook(boundHook.hook_id, savedTaskId)
        } catch {
          message.warning(t('research.webhook_bind_failed'))
        }
      }
      onSaved(savedTaskId)
      onClose()
    } catch {
      message.error(t('research.save_failed'))
    } finally {
      setSaving(false)
    }
  }

  return (
    <Modal
      title={
        <div className="flex items-center gap-2">
          <SvgIcon name="agent" size={18} className="text-[#6b7280]" />
          <div className="min-w-0 text-base font-medium text-primary">
            {task ? t('research.edit_task') : t('research.create_task')}
          </div>
        </div>
      }
      open={open}
      width={720}
      destroyOnHidden
      onCancel={onClose}
      footer={
        <div className="flex justify-end gap-2">
          <Button className="h-9 rounded-lg px-4" onClick={onClose} disabled={saving}>
            {t('action.cancel')}
          </Button>
          <Button
            type="primary"
            className="h-9 rounded-lg px-5"
            htmlType="submit"
            form="research-task-form"
            loading={saving}
          >
            {t('action.save')}
          </Button>
        </div>
      }
      styles={{ body: { maxHeight: '70vh', overflowY: 'auto', paddingTop: 4 } }}
    >
      <Form
        id="research-task-form"
        form={form}
        layout="vertical"
        onFinish={handleSubmit}
        requiredMark="optional"
        disabled={saving}
        className="[&>div:first-child]:border-t-0 [&>div:first-child]:pt-0"
      >
        <Field title={t('research.task_name')}>
          <Form.Item
            name="name"
            className="!mb-0"
            rules={[{ max: 255, message: t('research.task_name_too_long') }]}
          >
            <Input
              maxLength={255}
              placeholder={t('research.task_name_placeholder')}
              className="rounded-lg bg-white"
            />
          </Form.Item>
        </Field>
        <Field title={t('research.description')} required>
          <Form.Item
            name="description"
            className="!mb-0"
            rules={[
              { required: true, whitespace: true, message: t('research.description_required') }
            ]}
          >
            <Input.TextArea
              rows={4}
              maxLength={2000}
              showCount
              placeholder={t('research.description_example')}
              className="rounded-lg"
              style={{ resize: 'none' }}
            />
          </Form.Item>
        </Field>

        {/* 接入入口：邮箱/Webhook 统一管理，放在显眼处 */}
        <div className="mb-3 flex items-center justify-between gap-3 rounded-xl border border-[#E5E7EB] bg-[#F7F8FA] px-4 py-3">
          <span className="text-[13px] text-[#6b7280]">{t('research.integration_hint')}</span>
          <div className="flex flex-none items-center gap-2">
            <Button size="small" onClick={openEmailSettings}>
              {t('settings.menu_email')}
            </Button>
            <Button size="small" onClick={openWebhookSettings}>
              {t('settings.menu_webhook')}
            </Button>
          </div>
        </div>

        {/* 触发方式 / 邮件 / Webhook / 执行计划合并为同一张行式卡片。
            执行计划用 hidden 保留字段挂载，切换触发源时不丢提交数据。 */}
        <CardGroup>
          <CardRow label={t('research.trigger_source')}>
            <Form.Item name="trigger_source" className="!mb-0">
              <div className="inline-flex rounded-lg bg-[#F3F4F6] p-0.5">
                {TRIGGER_SOURCE_OPTIONS.map((option) => {
                  const active = (triggerSource ?? 'schedule') === option.value
                  return (
                    <button
                      key={option.value}
                      type="button"
                      className={`rounded-md px-3 py-1.5 text-[13px] transition-colors ${active ? 'bg-[#2563EB] text-white' : 'text-[#1F2123] hover:bg-white'}`}
                      onClick={() => {
                        form.setFieldsValue({
                          trigger_source: option.value,
                          trigger_binding_key: ''
                        })
                      }}
                    >
                      {t(option.label)}
                    </button>
                  )
                })}
              </div>
            </Form.Item>
          </CardRow>

          {triggerSource === 'email' ? (
            <CardRow
              label={t('research.trigger_binding_email')}
              hint={t('research.trigger_binding_email_hint')}
            >
              <Form.Item name="trigger_binding_key" className="!mb-0">
                <Select
                  id="trigger_binding_email"
                  aria-label="trigger_binding_email"
                  className="!w-48"
                  placeholder={t('research.trigger_binding_email_placeholder')}
                  allowClear
                  options={receiveAccounts.map((account) => ({
                    value: account.id,
                    label: `${account.name} (${account.email_address})`
                  }))}
                />
              </Form.Item>
            </CardRow>
          ) : null}

          {triggerSource === 'webhook' ? (
            <>
              <CardRow
                label={t('research.trigger_binding_webhook')}
                hint={t('research.trigger_binding_webhook_hint')}
              >
                <Form.Item name="trigger_binding_key" className="!mb-0">
                  <Select
                    id="trigger_binding_webhook"
                    aria-label="trigger_binding_webhook"
                    className="!w-48"
                    placeholder={t('research.trigger_binding_webhook_placeholder')}
                    allowClear
                    options={inboundWebhooks.map((hook) => ({
                      value: hook.hook_id,
                      label: hook.name,
                      // 一个地址只绑定一个任务：被其他任务占用则禁用；当前编辑任务自己的 hook 允许选中。
                      disabled: !!hook.bound_task_id && hook.bound_task_id !== task?.task_id
                    }))}
                    optionRender={(option) => {
                      const hook = inboundWebhooks.find((item) => item.hook_id === option.value)
                      if (!hook) return option.label
                      const occupied = !!hook.bound_task_id && hook.bound_task_id !== task?.task_id
                      const note = occupied
                        ? t('research.webhook_occupied')
                        : hook.bound_task_id
                          ? t('research.webhook_current_task')
                          : ''
                      return (
                        <div className="flex items-center justify-between gap-2">
                          <span>{hook.name}</span>
                          {note ? <span className="text-[13px] text-[#6b7280]">{note}</span> : null}
                        </div>
                      )
                    }}
                  />
                </Form.Item>
              </CardRow>
              {selectedHook ? (
                <div className="py-3">
                  <div className="flex flex-col gap-2 rounded-lg border border-[#E5E7EB] bg-white p-3">
                    <div>
                      <div className="mb-1 flex items-center justify-between gap-2 text-[13px] text-[#6b7280]">
                        <span>{t('research.webhook_endpoint_label')}</span>
                        <Button
                          type="link"
                          size="small"
                          icon={<CopyOutlined />}
                          className="!h-auto !px-0 !text-[13px]"
                          onClick={() => void copyEndpoint(getFullEndpoint(selectedHook.endpoint))}
                        >
                          {t('action.copy')}
                        </Button>
                      </div>
                      <pre className="break-all whitespace-pre-wrap rounded bg-[#F7F8FA] px-2 py-1.5 font-mono text-[13px] text-[#1F2123]">
                        {getFullEndpoint(selectedHook.endpoint)}
                      </pre>
                    </div>
                    <div>
                      <div className="mb-1 flex items-center justify-between gap-2 text-[13px] text-[#6b7280]">
                        <span>{t('webhook.token_label')}</span>
                        <Button
                          type="link"
                          size="small"
                          icon={<CopyOutlined />}
                          className="!h-auto !px-0 !text-[13px]"
                          onClick={() => void copyEndpoint(selectedHook.token)}
                        >
                          {t('action.copy')}
                        </Button>
                      </div>
                      <pre className="break-all whitespace-pre-wrap rounded bg-[#F7F8FA] px-2 py-1.5 font-mono text-[13px] text-[#1F2123]">
                        {selectedHook.token}
                      </pre>
                    </div>
                    <div>
                      <div className="mb-1 text-[13px] text-[#6b7280]">
                        {t('research.webhook_payload_example')}
                      </div>
                      <pre className="break-all whitespace-pre-wrap rounded bg-[#F7F8FA] px-2 py-1.5 font-mono text-[13px] text-[#1F2123]">
                        {selectedHook.payload_example}
                      </pre>
                    </div>
                  </div>
                </div>
              ) : null}
            </>
          ) : null}

          {loopRisk ? (
            <div className="py-3">
              <Alert type="error" showIcon title={t('research.trigger_loop_risk_email')} />
            </div>
          ) : null}

          <CardRow
            label={t('research.schedule_type')}
            hidden={(triggerSource ?? 'schedule') !== 'schedule'}
          >
            <Form.Item
              name="schedule_type"
              className="!mb-0"
              rules={[{ required: true, message: t('research.schedule_required') }]}
            >
              <div className="inline-flex rounded-lg bg-[#F3F4F6] p-0.5">
                {SCHEDULE_OPTIONS.map((option) => {
                  const active = scheduleType === option.value
                  return (
                    <button
                      key={option.value}
                      type="button"
                      className={`rounded-md px-3 py-1.5 text-[13px] transition-colors ${active ? 'bg-[#2563EB] text-white' : 'text-[#1F2123] hover:bg-white'}`}
                      onClick={() => form.setFieldValue('schedule_type', option.value)}
                    >
                      {t(option.label)}
                    </button>
                  )
                })}
              </div>
            </Form.Item>
          </CardRow>

          <CardRow
            label={t('research.once_time')}
            hidden={(triggerSource ?? 'schedule') !== 'schedule' || scheduleType !== 'once'}
          >
            <Form.Item
              name="schedule_at"
              className="!mb-0"
              rules={[{ required: true, message: t('research.once_time_required') }]}
              getValueProps={(value: string) => ({ value: value ? dayjs(value) : null })}
              normalize={(value: Dayjs | null) => value?.format('YYYY-MM-DDTHH:mm') ?? ''}
            >
              <DatePicker showTime format="YYYY-MM-DD HH:mm" minDate={dayjs()} className="w-48" />
            </Form.Item>
          </CardRow>

          <CardRow
            label={t('research.weekday')}
            hidden={(triggerSource ?? 'schedule') !== 'schedule' || scheduleType !== 'weekly'}
          >
            <Form.Item
              name="schedule_weekday"
              className="!mb-0"
              rules={[{ required: true, message: t('research.weekday_required') }]}
            >
              <Select
                className="w-48"
                options={WEEKDAY_OPTIONS.filter((item) => item.value > 0)
                  .concat(WEEKDAY_OPTIONS[0])
                  .map((item) => ({ value: item.value, label: t(item.label) }))}
              />
            </Form.Item>
          </CardRow>

          <CardRow
            label={t('research.schedule_time')}
            hidden={(triggerSource ?? 'schedule') !== 'schedule' || scheduleType === 'once'}
          >
            <Form.Item
              name="schedule_time"
              className="!mb-0"
              rules={[{ required: true, message: t('research.schedule_time_required') }]}
              getValueProps={(value: string) => {
                const [hour, minute] = value ? value.split(':').map(Number) : []
                return {
                  value:
                    Number.isInteger(hour) && Number.isInteger(minute)
                      ? dayjs().hour(hour).minute(minute).second(0)
                      : null
                }
              }}
              normalize={(value: Dayjs | null) => value?.format('HH:mm') ?? ''}
            >
              <TimePicker format="HH:mm" className="w-48" />
            </Form.Item>
          </CardRow>
        </CardGroup>

        <Section
          title={t('research.notification_settings')}
          icon={<NotificationOutlined />}
          collapsible
          open={notificationOpen}
          onToggle={() => setNotificationOpen((value) => !value)}
        >
          <NotifyRow
            icon={<BellOutlined />}
            label={t('research.notify_in_app')}
            hint={t('research.notify_in_app_hint')}
          >
            <Form.Item name="notify_in_app" valuePropName="checked" className="!mb-0">
              <Switch id="notify_in_app" />
            </Form.Item>
          </NotifyRow>

          <NotifyRow
            icon={<MailOutlined />}
            label={t('research.notify_email')}
            hint={t('research.email_hint')}
          >
            <Form.Item name="notify_email" valuePropName="checked" className="!mb-0">
              <Switch id="notify_email" disabled={sendAccounts.length === 0} />
            </Form.Item>
          </NotifyRow>
          {notifyEmail && (
            <div className="mb-2 ml-9 border-l-2 border-[#EEF0F3] pl-3">
              <Field title={t('research.email_account')}>
                <Form.Item name="email_account_id" className="!mb-0">
                  <Select
                    id="email_account_id"
                    className="w-full"
                    placeholder={t('research.email_account_placeholder')}
                    allowClear
                    disabled={sendAccounts.length === 0}
                    options={sendAccounts.map((account) => ({
                      value: account.id,
                      label: `${account.name} (${account.email_address})`
                    }))}
                  />
                </Form.Item>
              </Field>
              <Field title={t('research.email_recipients')}>
                <Form.Item name="email_recipients_text" className="!mb-0">
                  <Input.TextArea
                    rows={2}
                    placeholder={t('research.email_recipients_placeholder')}
                    className="rounded-lg"
                    style={{ resize: 'none' }}
                  />
                </Form.Item>
                <div className="mt-2 flex flex-wrap items-center gap-2">
                  <Button
                    type="link"
                    size="small"
                    className="!px-0"
                    aria-label={t('research.email_fill_self')}
                    onClick={fillSelfEmail}
                  >
                    {t('research.email_fill_self')}
                  </Button>
                  <Button
                    type="link"
                    size="small"
                    className="!px-0"
                    aria-label={t('research.email_pick_contact')}
                    onClick={() => setContactsOpen((open) => !open)}
                  >
                    {t('research.email_pick_contact')}
                  </Button>
                </div>
                {contactsOpen && (
                  <div className="mt-2 rounded-lg border border-[#E5E7EB] bg-white p-2">
                    {contacts.length === 0 ? (
                      <div className="px-1 py-1 text-[13px] text-[#6b7280]">
                        <InlineSettingsLink
                          i18nKey="research.email_no_contacts"
                          label={`${t('settings.title')} → ${t('settings.menu_email')}`}
                          onClick={openEmailSettings}
                        />
                      </div>
                    ) : (
                      <div className="flex flex-wrap gap-2">
                        {contacts.map((contact) => (
                          <button
                            key={contact.id}
                            type="button"
                            className="rounded-full bg-[#F2F3F5] px-3 py-1 text-[13px] text-[#1F2123] transition-colors hover:bg-[#E1E2E3]"
                            onClick={() => appendRecipient(contact.email)}
                          >
                            {contact.email}
                          </button>
                        ))}
                      </div>
                    )}
                  </div>
                )}
              </Field>
            </div>
          )}

          <NotifyRow
            icon={<ApiOutlined />}
            label={t('research.notify_webhook_tool')}
            hint={t('research.webhook_tool_hint')}
          >
            <Form.Item name="webhook_tool_hint_enabled" valuePropName="checked" className="!mb-0">
              <Switch id="webhook_tool_hint_enabled" />
            </Form.Item>
          </NotifyRow>
          {webhookToolHintEnabled ? (
            <div className="mb-2 ml-9 border-l-2 border-[#EEF0F3] pl-3">
              <Form.Item name="webhook_tool_hint_tools" className="!mb-0">
                <Select
                  id="webhook_tool_hint_tools"
                  aria-label="webhook_tool_hint_tools"
                  className="w-full"
                  placeholder={t('research.webhook_tool_hint_tools_placeholder')}
                  allowClear
                  options={outboundTools.map((tool) => ({
                    value: tool.tool_id,
                    label: tool.name
                  }))}
                  optionRender={(option) => {
                    const tool = outboundTools.find((item) => item.tool_id === option.value)
                    if (!tool) return option.label
                    const sub = tool.description || `${tool.method} ${getToolHostPath(tool.url)}`
                    return (
                      <div title={tool.description || undefined}>
                        <div className="text-sm text-primary">{tool.name}</div>
                        <div className="truncate text-[13px] text-[#6b7280]">{sub}</div>
                      </div>
                    )
                  }}
                />
              </Form.Item>
              <div className="mt-1.5 text-[13px] text-[#6b7280]">
                {t('research.webhook_tool_hint_hint')}
              </div>
            </div>
          ) : null}
        </Section>
        <Section
          title={t('research.advanced')}
          icon={<SlidersOutlined />}
          collapsible
          open={advancedOpen}
          onToggle={() => setAdvancedOpen((value) => !value)}
        >
          <Field title={t('research.research_scope')}>
            <Form.Item name="research_scope" className="!mb-0">
              <Input.TextArea
                rows={2}
                maxLength={4000}
                showCount
                placeholder={t('research.research_scope_placeholder')}
                className="rounded-lg"
                style={{ resize: 'none' }}
              />
            </Form.Item>
          </Field>
          <Field title={t('research.focus_topics')}>
            <Form.Item name="focus_topics_text" className="!mb-0">
              <Input.TextArea
                rows={2}
                placeholder={t('research.focus_topics_placeholder')}
                className="rounded-lg"
                style={{ resize: 'none' }}
              />
            </Form.Item>
          </Field>
          <Field title={t('research.exclusions')}>
            <Form.Item name="exclusions_text" className="!mb-0">
              <Input.TextArea
                rows={2}
                placeholder={t('research.exclusions_placeholder')}
                className="rounded-lg"
                style={{ resize: 'none' }}
              />
            </Form.Item>
          </Field>
          <Field title={t('research.timezone')}>
            <Form.Item
              name="timezone"
              initialValue={task?.timezone || getBrowserTimeZone()}
              className="!mb-0"
            >
              <Select
                showSearch
                className="w-full"
                options={TIMEZONE_OPTIONS.map((value) => ({
                  value,
                  label: value === 'Asia/Shanghai' ? t('research.timezone_beijing') : value
                }))}
              />
            </Form.Item>
            <div className="mt-1.5 text-[13px] text-[#6b7280]">{t('research.timezone_note')}</div>
          </Field>
        </Section>
      </Form>
    </Modal>
  )
}
