import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const apiMocks = vi.hoisted(() => ({
  list: vi.fn(),
  listContacts: vi.fn(),
  addContact: vi.fn(),
  removeContact: vi.fn(),
  listInboundWebhooks: vi.fn(),
  listOutboundTools: vi.fn(),
  bindInboundWebhook: vi.fn(),
  createTask: vi.fn(),
  updateTask: vi.fn()
}))

vi.mock('@/api/modules/research', () => ({
  researchApi: {
    createTask: apiMocks.createTask,
    updateTask: apiMocks.updateTask,
    listInboundWebhooks: apiMocks.listInboundWebhooks,
    listOutboundTools: apiMocks.listOutboundTools,
    bindInboundWebhook: apiMocks.bindInboundWebhook
  }
}))
vi.mock('@/api/modules/email-account', () => ({ emailAccountApi: apiMocks }))
vi.mock('@/stores/modules/user', () => ({
  useUserStore: (selector: (state: { info: { email: string } }) => unknown) =>
    selector({ info: { email: 'me@example.com' } })
}))

import type { EmailAccountResponse } from '@/api/modules/email-account'
import {
  type InboundWebhook,
  type OutboundTool,
  type ResearchTask,
  type ResearchTaskPayload,
  researchApi
} from '@/api/modules/research'
import { t } from '@/locales'
import { ResearchTaskDrawer } from './ResearchTaskDrawer'

localStorage.setItem('default_lang', 'zh-cn')

vi.mock('antd', async () => {
  const actual = await vi.importActual<typeof import('antd')>('antd')
  return {
    ...actual,
    Switch: ({
      checked,
      onChange,
      disabled,
      'aria-label': ariaLabel,
      id
    }: {
      checked?: boolean
      onChange?: (value: boolean) => void
      disabled?: boolean
      'aria-label'?: string
      id?: string
    }) => (
      <input
        id={id}
        type="checkbox"
        checked={!!checked}
        disabled={disabled}
        onChange={(e) => onChange?.(e.target.checked)}
        aria-label={ariaLabel ?? id}
      />
    ),
    Select: ({
      value,
      onChange,
      disabled,
      options,
      'aria-label': ariaLabel,
      id
    }: {
      value?: string
      onChange?: (value: string) => void
      disabled?: boolean
      options?: { value: string; label: string; disabled?: boolean }[]
      'aria-label'?: string
      id?: string
    }) => (
      <select
        id={id}
        aria-label={ariaLabel ?? id}
        data-value={String(value ?? '')}
        value={value ?? ''}
        disabled={disabled}
        onChange={(e) => onChange?.(e.target.value)}
      >
        {(options ?? []).map((option) => (
          <option key={option.value} value={option.value} disabled={option.disabled}>
            {option.label}
          </option>
        ))}
      </select>
    )
  }
})

const accountId = 'JgaEBg'
const sendAccount: EmailAccountResponse = {
  id: accountId,
  name: '工作邮箱',
  email_address: 'sender@example.com',
  provider: 'qq',
  from_name: '我',
  is_default: true,
  send_enabled: true,
  receive_enabled: false
}
const receiveAccount: EmailAccountResponse = {
  ...sendAccount,
  id: 'Recv1',
  name: '接收邮箱',
  email_address: 'inbox@example.com',
  send_enabled: false,
  receive_enabled: true
}

const freeHook: InboundWebhook = {
  hook_id: 'hook-1',
  name: '空闲 Hook',
  hook_key: 'wh-key-1',
  token: 'tok-1',
  bound_task_id: '',
  endpoint: 'https://km.test/in/wh-key-1',
  payload_example: '{"query":"..."}'
}
const occupiedHook: InboundWebhook = {
  ...freeHook,
  hook_id: 'hook-2',
  name: '已占用 Hook',
  hook_key: 'wh-key-2',
  bound_task_id: 't-other'
}

const outboundTool: OutboundTool = {
  tool_id: 'tool-1',
  name: '推送到 CRM',
  method: 'POST',
  url: 'https://crm.test/push',
  timeout_sec: 10,
  description: '把报告推送到 CRM',
  param_schema: '{}',
  example_args: '{}',
  last_test_status: ''
}

// mock 调用记录在用例间隔离，避免 createTask 的 calls[0] 拿到上一条用例的参数。
beforeEach(() => {
  vi.clearAllMocks()
  apiMocks.list.mockResolvedValue([sendAccount])
  apiMocks.listContacts.mockResolvedValue([])
  apiMocks.listInboundWebhooks.mockResolvedValue([])
  apiMocks.listOutboundTools.mockResolvedValue([])
  apiMocks.bindInboundWebhook.mockResolvedValue(undefined)
  apiMocks.createTask.mockResolvedValue({ task_id: 't-1' })
  apiMocks.updateTask.mockResolvedValue({ task_id: 't-1' })
})

const baseProps = {
  open: true,
  onClose: vi.fn(),
  onSaved: vi.fn()
}

const fillDescriptionAndSave = async () => {
  fireEvent.change(screen.getByPlaceholderText(t('research.description_example')), {
    target: { value: '测试任务' }
  })
  const saveBtn = Array.from(document.querySelectorAll('button')).find(
    (b) => b.textContent?.replace(/\s/g, '') === t('action.save')
  )!
  fireEvent.click(saveBtn)
  await waitFor(() => expect(researchApi.createTask).toHaveBeenCalled())
  return vi.mocked(researchApi.createTask).mock.calls[0][0] as ResearchTaskPayload & {
    notification_config: {
      in_app: { enabled?: boolean }
      email: { enabled?: boolean; account_id?: string; recipients?: string[] }
    }
  }
}

// P0 站内信通知开关：默认关闭（存量任务不打扰），开启后 payload 带 in_app.enabled=true。
describe('ResearchTaskDrawer notification opt-in', () => {
  it('defaults in-app notification to off and sends enabled=false', async () => {
    render(<ResearchTaskDrawer {...baseProps} />)
    const toggle = screen.getByLabelText('notify_in_app') as HTMLInputElement
    expect(toggle.checked).toBe(false)

    const payload = await fillDescriptionAndSave()
    expect(payload.notification_config?.in_app?.enabled).toBe(false)
  })

  it('sends in_app.enabled=true when the switch is turned on', async () => {
    render(<ResearchTaskDrawer {...baseProps} />)
    fireEvent.click(screen.getByLabelText('notify_in_app'))

    const payload = await fillDescriptionAndSave()
    expect(payload.notification_config.in_app.enabled).toBe(true)
  })
})

// P0-F1 邮件通知：开关 + 发信账号 + 额外收件人写入 notification_config.email。
describe('ResearchTaskDrawer email notification', () => {
  it('submits the selected account and extra recipients when email is enabled', async () => {
    render(<ResearchTaskDrawer {...baseProps} />)

    fireEvent.click(screen.getByLabelText('notify_email'))
    fireEvent.change(await screen.findByLabelText('email_account_id'), {
      target: { value: String(accountId) }
    })
    fireEvent.change(screen.getByPlaceholderText(t('research.email_recipients_placeholder')), {
      target: { value: 'a@x.com\nb@y.com' }
    })

    const payload = await fillDescriptionAndSave()
    expect(payload.notification_config.email).toEqual({
      enabled: true,
      account_id: accountId,
      recipients: ['a@x.com', 'b@y.com']
    })
  })

  it('submits email.enabled=false when the email switch stays off', async () => {
    render(<ResearchTaskDrawer {...baseProps} />)

    const payload = await fillDescriptionAndSave()
    expect(payload.notification_config.email.enabled).toBe(false)
  })

  it('shows a placeholder instead of 0 when editing a task whose email account is missing', async () => {
    apiMocks.list.mockResolvedValue([])
    render(
      <ResearchTaskDrawer
        {...baseProps}
        task={
          {
            task_id: 't1',
            name: '旧任务',
            description: '',
            status: 'active',
            schedule_type: 'daily',
            notification_config: { email: { enabled: true, account_id: 0 } }
          } as ResearchTask
        }
      />
    )
    const select = (await screen.findByLabelText('email_account_id')) as HTMLSelectElement
    await waitFor(() => {
      // 缺失账号应是空值（显示 placeholder），而不是 0
      expect(select.getAttribute('data-value')).toBe('')
      expect(Array.from(select.options).some((o) => o.value === '0')).toBe(false)
    })
  })

  it('shows setup guidance when no send-enabled account is available', async () => {
    apiMocks.list.mockResolvedValue([])

    render(<ResearchTaskDrawer {...baseProps} />)

    expect(await screen.findByText(t('research.email_no_account'))).toBeTruthy()
  })
})

describe('ResearchTaskDrawer layout', () => {
  it('leads with a task brief card instead of raw form rows', () => {
    render(<ResearchTaskDrawer {...baseProps} />)

    // 说明输入放在浅灰圆角卡片里，卡片标题用正常字号（Modal 走 portal，查 document）。
    const briefCard = Array.from(document.querySelectorAll('div')).find((element) => {
      const className = String(element.className)
      return className.includes('border-t') && className.includes('border-[#EEF0F3]')
    })
    expect(briefCard).toBeTruthy()
    const cardTitle = Array.from(document.querySelectorAll('h4')).find(
      (element) => element.textContent === t('research.common_settings')
    )
    expect(cardTitle).toBeTruthy()
  })

  it('picks the repeat mode with pill buttons instead of a dropdown', () => {
    render(<ResearchTaskDrawer {...baseProps} />)

    // 重复方式用胶囊按钮切换，不再是 Select 下拉。
    const pills = Array.from(document.querySelectorAll('button')).filter((button) =>
      [
        t('research.schedule_daily'),
        t('research.schedule_weekly'),
        t('research.schedule_once')
      ].includes(button.textContent || '')
    )
    expect(pills).toHaveLength(3)
    expect(pills.every((button) => button.className.includes('rounded-md'))).toBe(true)
  })

  it('shows common fields (name, description, schedule) expanded by default', () => {
    render(<ResearchTaskDrawer {...baseProps} />)

    // 常规设置默认展开：任务名称、说明、执行计划都直接可见。
    expect(screen.getByText(t('research.task_name'))).toBeTruthy()
    expect(screen.getByText(t('research.description'))).toBeTruthy()
    expect(screen.getByText(t('research.schedule'))).toBeTruthy()
  })

  it('collapses advanced settings (scope fields and timezone) by default and expands on click', () => {
    render(<ResearchTaskDrawer {...baseProps} />)

    // 高级设置默认收起：字段仍挂载在 Form 中（保证提交有值），但处于 hidden 容器内。
    const inHidden = (label: string) => screen.getByText(label).closest('[hidden]') !== null
    expect(inHidden(t('research.research_scope'))).toBe(true)
    expect(inHidden(t('research.focus_topics'))).toBe(true)
    expect(inHidden(t('research.exclusions'))).toBe(true)
    expect(inHidden(t('research.timezone'))).toBe(true)

    // 点击「高级设置」后展开，字段脱离 hidden 容器。
    fireEvent.click(screen.getByText(t('research.advanced')))
    expect(inHidden(t('research.research_scope'))).toBe(false)
    expect(inHidden(t('research.focus_topics'))).toBe(false)
    expect(inHidden(t('research.exclusions'))).toBe(false)
    expect(inHidden(t('research.timezone'))).toBe(false)
  })

  it('renders a task avatar in the modal title area', () => {
    render(<ResearchTaskDrawer {...baseProps} />)

    expect(document.querySelector('.ant-modal-title svg')).toBeTruthy()
  })

  it('can save without opening advanced settings', async () => {
    vi.mocked(researchApi.createTask).mockResolvedValue({ task_id: 't-1' } as never)
    render(<ResearchTaskDrawer {...baseProps} />)

    // 高级设置保持收起，只填必填的「任务说明」，然后点保存。
    const textarea = document.querySelector('textarea')
    fireEvent.change(textarea!, { target: { value: '每日跟踪竞品动态' } })
    const saveBtn = Array.from(document.querySelectorAll('button')).find(
      (b) => b.textContent?.replace(/\s/g, '') === t('action.save')
    )!
    fireEvent.click(saveBtn)

    // 不应因高级字段 undefined 而报错，createTask 应被调用。
    await waitFor(() => {
      expect(researchApi.createTask).toHaveBeenCalled()
    })
    const payload = vi.mocked(researchApi.createTask).mock.calls[0][0]
    expect(payload.description).toBe('每日跟踪竞品动态')
    expect(payload.research_scope).toBe('')
    expect(payload.focus_topics).toEqual([])
    expect(payload.exclusions).toEqual([])
  })
})

// TK-0129 收件人体验：本人邮箱按需填入 + 联系人点选 + 文案改为"收件人"。
describe('ResearchTaskDrawer recipients UX', () => {
  it('has a button to fill in my own email address from the logged-in user', async () => {
    render(<ResearchTaskDrawer {...baseProps} />)
    fireEvent.click(screen.getByLabelText('notify_email'))
    fireEvent.click(screen.getByRole('button', { name: t('research.email_fill_self') }))

    const recipients = screen.getByPlaceholderText(
      t('research.email_recipients_placeholder')
    ) as HTMLTextAreaElement
    expect(recipients.value).toContain('me@example.com')
  })

  it('lists known contacts and appends a picked one into recipients', async () => {
    apiMocks.listContacts.mockResolvedValue([{ id: 1, email: 'contact@x.com', created_at: 1 }])
    render(<ResearchTaskDrawer {...baseProps} />)
    fireEvent.click(screen.getByLabelText('notify_email'))
    fireEvent.change(await screen.findByLabelText('email_account_id'), {
      target: { value: String(accountId) }
    })

    const picker = await screen.findByRole('button', { name: t('research.email_pick_contact') })
    fireEvent.click(picker)
    fireEvent.click(await screen.findByText('contact@x.com'))

    const recipients = screen.getByPlaceholderText(
      t('research.email_recipients_placeholder')
    ) as HTMLTextAreaElement
    expect(recipients.value).toContain('contact@x.com')
  })

  it('renames the field to plain recipients (no more "additional")', async () => {
    render(<ResearchTaskDrawer {...baseProps} />)
    fireEvent.click(screen.getByLabelText('notify_email'))
    expect(await screen.findByText(t('research.email_recipients'))).toBeTruthy()
    expect(screen.queryByText('额外收件人')).toBeNull()
  })
})

// BUG 探针：编辑一个已配置邮件通知的任务时，发件选择框应存在并回填已保存的账号。
describe('ResearchTaskDrawer edit mode account select', () => {
  it('renders the account select and restores a saved account id when editing', async () => {
    render(
      <ResearchTaskDrawer
        {...baseProps}
        task={
          {
            task_id: 't-edit',
            name: '编辑任务',
            description: '',
            status: 'active',
            schedule_type: 'daily',
            notification_config: {
              email: { enabled: true, account_id: accountId, recipients: ['a@x.com'] },
              in_app: { enabled: false }
            }
          } as ResearchTask
        }
      />
    )

    // 邮件通知开关应为开启（DB 里 enabled=true）
    const toggle = (await screen.findByLabelText('notify_email')) as HTMLInputElement
    await waitFor(() => expect(toggle.checked).toBe(true))

    // 发件选择框必须渲染，且回填成已保存的账号
    const select = (await screen.findByLabelText('email_account_id')) as HTMLSelectElement
    expect(select).toBeTruthy()
    expect(select.value).toBe(String(accountId))
  })
})

// 触发源三选一：默认定时、邮件源绑定邮箱、编辑回填。
describe('ResearchTaskDrawer trigger source', () => {
  it('defaults to schedule and shows schedule controls', async () => {
    render(<ResearchTaskDrawer {...baseProps} />)
    const schedulePill = screen.getByText(t('research.trigger_source_schedule'))
    expect(schedulePill.className).toContain('bg-[#2563EB]')
    const pills = Array.from(document.querySelectorAll('button')).filter((button) =>
      [
        t('research.schedule_daily'),
        t('research.schedule_weekly'),
        t('research.schedule_once')
      ].includes(button.textContent || '')
    )
    expect(pills).toHaveLength(3)

    const payload = await fillDescriptionAndSave()
    expect(payload.trigger_source).toBe('schedule')
    expect(payload.trigger_config).toEqual({})
  })

  it('shows a receiving-account dropdown for email source and submits account_id + binding_key', async () => {
    apiMocks.list.mockResolvedValue([sendAccount, receiveAccount])
    render(<ResearchTaskDrawer {...baseProps} />)
    fireEvent.click(screen.getByText(t('research.trigger_source_email')))

    // 真实下拉：选项是 receive_enabled 的账号（而非自由文本输入框）
    const select = (await screen.findByLabelText('trigger_binding_email')) as HTMLSelectElement
    expect(Array.from(select.options).some((o) => o.value === receiveAccount.id)).toBe(true)
    expect(Array.from(select.options).some((o) => o.value === sendAccount.id)).toBe(false)
    fireEvent.change(select, { target: { value: String(receiveAccount.id) } })

    const frequencyPills = Array.from(document.querySelectorAll('button')).filter((button) =>
      [
        t('research.schedule_daily'),
        t('research.schedule_weekly'),
        t('research.schedule_once')
      ].includes(button.textContent || '')
    )
    expect(frequencyPills[0].closest('[hidden]')).toBeTruthy()

    const payload = await fillDescriptionAndSave()
    expect(payload.trigger_source).toBe('email')
    expect(payload.trigger_config).toEqual({
      binding_key: receiveAccount.id,
      account_id: receiveAccount.id
    })
    expect(payload.schedule_type).toBe('daily')
    expect(payload.schedule_config).toEqual({ time: '09:00' })
  })

  it('backfills the email account dropdown from trigger_config.account_id when editing', async () => {
    apiMocks.list.mockResolvedValue([receiveAccount])
    render(
      <ResearchTaskDrawer
        {...baseProps}
        task={
          {
            task_id: 't-email',
            name: '邮件任务',
            description: '',
            status: 'active',
            trigger_source: 'email',
            trigger_config: { account_id: receiveAccount.id },
            schedule_type: 'daily',
            notification_config: {}
          } as ResearchTask
        }
      />
    )
    const select = (await screen.findByLabelText('trigger_binding_email')) as HTMLSelectElement
    await waitFor(() => expect(select.value).toBe(String(receiveAccount.id)))
  })
})

// 入向 Webhook：真实下拉、1:1 占用禁用、提交 trigger_config + 保存后绑定。
describe('ResearchTaskDrawer webhook trigger', () => {
  it('disables hooks already bound to another task and previews the selected hook details', async () => {
    apiMocks.listInboundWebhooks.mockResolvedValue([freeHook, occupiedHook])
    render(<ResearchTaskDrawer {...baseProps} />)
    fireEvent.click(screen.getByText(t('research.trigger_source_webhook')))

    const select = (await screen.findByLabelText('trigger_binding_webhook')) as HTMLSelectElement
    const occupiedOption = Array.from(select.options).find((o) => o.value === occupiedHook.hook_id)!
    expect(occupiedOption.disabled).toBe(true)
    const freeOption = Array.from(select.options).find((o) => o.value === freeHook.hook_id)!
    expect(freeOption.disabled).toBe(false)

    fireEvent.change(select, { target: { value: freeHook.hook_id } })
    expect(await screen.findByText(`${window.location.origin}${freeHook.endpoint}`)).toBeTruthy()
    expect(screen.getByText(freeHook.token)).toBeTruthy()
    expect(screen.getByText(freeHook.payload_example)).toBeTruthy()
  })

  it('reloads the webhook list when the drawer is reopened after a hook was created elsewhere', async () => {
    // 首次挂载时还没有 hook（用户在设置页创建之前打开了页面）。
    apiMocks.listInboundWebhooks.mockResolvedValueOnce([])
    const { rerender } = render(<ResearchTaskDrawer {...baseProps} open={false} />)
    expect(researchApi.listInboundWebhooks).toHaveBeenCalledTimes(1)

    // 用户在设置页创建了一个 hook，然后重新打开抽屉。
    apiMocks.listInboundWebhooks.mockResolvedValue([freeHook])
    rerender(<ResearchTaskDrawer {...baseProps} open={true} />)
    fireEvent.click(screen.getByText(t('research.trigger_source_webhook')))

    const select = (await screen.findByLabelText('trigger_binding_webhook')) as HTMLSelectElement
    const options = Array.from(select.options).map((o) => o.value)
    expect(options).toContain(freeHook.hook_id)
    expect(researchApi.listInboundWebhooks).toHaveBeenCalledTimes(2)
  })

  it('submits webhook trigger_config and binds the hook to the saved task', async () => {
    apiMocks.listInboundWebhooks.mockResolvedValue([freeHook])
    apiMocks.createTask.mockResolvedValue({ task_id: 't-created' })
    render(<ResearchTaskDrawer {...baseProps} />)
    fireEvent.click(screen.getByText(t('research.trigger_source_webhook')))
    fireEvent.change(await screen.findByLabelText('trigger_binding_webhook'), {
      target: { value: freeHook.hook_id }
    })

    const payload = await fillDescriptionAndSave()
    expect(payload.trigger_source).toBe('webhook')
    expect(payload.trigger_config).toEqual({
      binding_key: freeHook.hook_key,
      webhook_key: freeHook.hook_key
    })
    await waitFor(() =>
      expect(apiMocks.bindInboundWebhook).toHaveBeenCalledWith(freeHook.hook_id, 't-created')
    )
  })

  it('backfills the webhook dropdown from trigger_config.webhook_key and allows its own occupied hook', async () => {
    // 当前任务编辑态：该 hook 绑定到本任务，不应被禁用。
    apiMocks.listInboundWebhooks.mockResolvedValue([
      { ...occupiedHook, bound_task_id: 't-webhook' }
    ])
    render(
      <ResearchTaskDrawer
        {...baseProps}
        task={
          {
            task_id: 't-webhook',
            name: 'Webhook 任务',
            description: '',
            status: 'active',
            trigger_source: 'webhook',
            trigger_config: { webhook_key: occupiedHook.hook_key },
            schedule_type: 'daily',
            notification_config: {}
          } as ResearchTask
        }
      />
    )
    const select = (await screen.findByLabelText('trigger_binding_webhook')) as HTMLSelectElement
    await waitFor(() => expect(select.value).toBe(String(occupiedHook.hook_id)))
    // 当前任务占用的 hook 不应被禁用（1:1 属于自己）
    const option = Array.from(select.options).find((o) => o.value === occupiedHook.hook_id)!
    expect(option.disabled).toBe(false)
  })

  it('backfills the receiving webhook from bound_task_id when trigger_config is empty', async () => {
    // 真实数据：任务 trigger_source=webhook 且 trigger_config={}，hook 通过 bound_task_id 绑定（TK-0168）。
    const ownHook: InboundWebhook = {
      ...freeHook,
      hook_id: 'hook-wescrm',
      name: 'Wescrm公海流入→客户调研',
      hook_key: 'whk_wescrm',
      bound_task_id: 't-wescrm'
    }
    apiMocks.listInboundWebhooks.mockResolvedValue([ownHook])
    render(
      <ResearchTaskDrawer
        {...baseProps}
        task={
          {
            task_id: 't-wescrm',
            name: 'Wescrm公海客户调研',
            description: '',
            status: 'active',
            trigger_source: 'webhook',
            trigger_config: {},
            schedule_type: '',
            notification_config: {}
          } as ResearchTask
        }
      />
    )
    const select = (await screen.findByLabelText('trigger_binding_webhook')) as HTMLSelectElement
    await waitFor(() => expect(select.getAttribute('data-value')).toBe(ownHook.hook_id))
  })

  it('saves an edited webhook task whose legacy schedule_type is empty', async () => {
    // 真实数据：Wescrm 任务 schedule_type=''，隐藏的必填调度字段使 onFinish 永不触发（TK-0169）。
    apiMocks.updateTask.mockResolvedValue({ task_id: 't-wescrm' })
    render(
      <ResearchTaskDrawer
        {...baseProps}
        task={
          {
            task_id: 't-wescrm',
            name: 'Wescrm公海客户调研',
            description: '',
            status: 'active',
            trigger_source: 'webhook',
            trigger_config: {},
            schedule_type: '',
            notification_config: {}
          } as ResearchTask
        }
      />
    )
    fireEvent.change(screen.getByPlaceholderText(t('research.description_example')), {
      target: { value: 'edited' }
    })
    const saveBtn = Array.from(document.querySelectorAll('button')).find(
      (b) => b.textContent?.replace(/\s/g, '') === t('action.save')
    )!
    fireEvent.click(saveBtn)
    await waitFor(() => expect(apiMocks.updateTask).toHaveBeenCalled())
    const payload = vi.mocked(researchApi.updateTask).mock.calls[0][1] as ResearchTaskPayload & {
      schedule_type: string
    }
    expect(payload.schedule_type).toBe('daily')
  })
})

// 出向工具提示：勾选后写入 notification_config.webhook_tool_hint。
describe('ResearchTaskDrawer webhook tool hint', () => {
  it('submits enabled + selected tool_ids when the outbound tool hint is enabled', async () => {
    apiMocks.listOutboundTools.mockResolvedValue([outboundTool])
    render(<ResearchTaskDrawer {...baseProps} />)

    fireEvent.click(await screen.findByLabelText('webhook_tool_hint_enabled'))
    fireEvent.change(await screen.findByLabelText('webhook_tool_hint_tools'), {
      target: { value: outboundTool.tool_id }
    })

    const payload = await fillDescriptionAndSave()
    expect(payload.notification_config.webhook_tool_hint).toEqual({
      enabled: true,
      tool_ids: [outboundTool.tool_id]
    })
  })

  it('defaults to disabled when the hint is never enabled', async () => {
    render(<ResearchTaskDrawer {...baseProps} />)
    const payload = await fillDescriptionAndSave()
    expect(payload.notification_config.webhook_tool_hint).toEqual({
      enabled: false,
      tool_ids: []
    })
  })

  it('does not warn when the sending account matches the trigger receiving account but recipients are unrelated', async () => {
    const bothAccount: EmailAccountResponse = {
      ...sendAccount,
      id: 'Both1',
      receive_enabled: true
    }
    apiMocks.list.mockResolvedValue([bothAccount])
    render(
      <ResearchTaskDrawer
        {...baseProps}
        task={
          {
            task_id: 't-loop',
            name: '循环风险任务',
            description: '',
            status: 'active',
            trigger_source: 'email',
            trigger_config: { account_id: bothAccount.id },
            schedule_type: 'daily',
            notification_config: {
              email: { enabled: true, account_id: bothAccount.id, recipients: [] }
            }
          } as ResearchTask
        }
      />
    )
    // 等待账号异步加载进下拉，确保 loopRisk 已基于完整数据计算。
    await screen.findAllByText(`${bothAccount.name} (${bothAccount.email_address})`)
    expect(screen.queryByText(t('research.trigger_loop_risk_email'))).toBeNull()
  })

  it('still warns when a recipient is the trigger receiving email', async () => {
    apiMocks.list.mockResolvedValue([sendAccount, receiveAccount])
    render(
      <ResearchTaskDrawer
        {...baseProps}
        task={
          {
            task_id: 't-loop',
            name: '循环风险任务',
            description: '',
            status: 'active',
            trigger_source: 'email',
            trigger_config: { account_id: receiveAccount.id },
            schedule_type: 'daily',
            notification_config: {
              email: {
                enabled: true,
                account_id: sendAccount.id,
                recipients: [receiveAccount.email_address]
              }
            }
          } as ResearchTask
        }
      />
    )
    await screen.findByText(t('research.trigger_loop_risk_email'))
  })
})
