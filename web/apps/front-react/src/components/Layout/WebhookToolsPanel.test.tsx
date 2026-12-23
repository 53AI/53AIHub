import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { Modal, message } from 'antd'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { InboundWebhook, OutboundTool } from '@/api/modules/research'

const apiMocks = vi.hoisted(() => ({
  listInboundWebhooks: vi.fn(),
  createInboundWebhook: vi.fn(),
  bindInboundWebhook: vi.fn(),
  resetInboundWebhookToken: vi.fn(),
  deleteInboundWebhook: vi.fn(),
  listOutboundTools: vi.fn(),
  createOutboundTool: vi.fn(),
  deleteOutboundTool: vi.fn(),
  testOutboundTool: vi.fn(),
  listTasks: vi.fn()
}))

const confirmMock = vi.hoisted(() => vi.fn((opts: { onOk: () => void }) => opts.onOk()))
const clipboardMock = vi.hoisted(() => vi.fn(() => Promise.resolve()))

vi.mock('@/api/modules/research', () => ({ researchApi: apiMocks }))

vi.mock('antd', async (importOriginal) => {
  const actual = await importOriginal<typeof import('antd')>()
  return {
    ...actual,
    message: { ...actual.message, success: vi.fn(), error: vi.fn(), info: vi.fn() },
    Modal: { ...actual.Modal, confirm: confirmMock },
    Select: ({
      value,
      onChange,
      options,
      'aria-label': ariaLabel
    }: {
      value?: string
      onChange?: (value: string) => void
      options?: { value: string; label: string }[]
      'aria-label'?: string
    }) => (
      <select
        aria-label={ariaLabel}
        value={value ?? ''}
        onChange={(e) => onChange?.(e.target.value)}
      >
        {(options ?? []).map((option) => (
          <option key={option.value} value={option.value}>
            {option.label}
          </option>
        ))}
      </select>
    )
  }
})

import { t } from '@/locales'
import { WebhookToolsPanel } from './WebhookToolsPanel'

localStorage.setItem('default_lang', 'zh-cn')

Object.defineProperty(navigator, 'clipboard', {
  configurable: true,
  value: { writeText: clipboardMock }
})

const hook: InboundWebhook = {
  hook_id: 'h1',
  name: '日报 Hook',
  hook_key: 'key-1',
  token: 'tok-123',
  bound_task_id: '',
  endpoint: 'https://km.example.com/api/research/inbound/key-1',
  payload_example: '{"title":"hi"}'
}

const tool: OutboundTool = {
  tool_id: 't1',
  name: '推送报告',
  method: 'POST',
  url: 'https://example.com/hook',
  timeout_sec: 10,
  description: '研究结束后推送报告',
  param_schema: '{"type":"object"}',
  example_args: '{"report":"..."}',
  script_lang: '',
  last_test_status: ''
}

describe('WebhookToolsPanel', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    apiMocks.listInboundWebhooks.mockResolvedValue([hook])
    apiMocks.listOutboundTools.mockResolvedValue([tool])
    apiMocks.createInboundWebhook.mockResolvedValue(hook)
    apiMocks.bindInboundWebhook.mockResolvedValue(undefined)
    apiMocks.resetInboundWebhookToken.mockResolvedValue({ token: 'tok-new' })
    apiMocks.deleteInboundWebhook.mockResolvedValue(undefined)
    apiMocks.createOutboundTool.mockResolvedValue(tool)
    apiMocks.deleteOutboundTool.mockResolvedValue(undefined)
    apiMocks.testOutboundTool.mockResolvedValue({ ok: true, status: '200' })
    apiMocks.listTasks.mockResolvedValue({ count: 0, items: [] })
  })

  it('renders both sections with inbound hooks and outbound tools from the API', async () => {
    render(<WebhookToolsPanel />)

    expect(
      await screen.findByText(
        (_, node) =>
          node?.tagName === 'CODE' &&
          node.textContent === `${window.location.origin}${hook.endpoint}`
      )
    ).toBeTruthy()
    expect(screen.getByText(hook.token)).toBeTruthy()
    expect(screen.getByText(t('webhook.unbound'))).toBeTruthy()
    expect(screen.getByText(tool.name)).toBeTruthy()
    expect(screen.getByText(tool.url)).toBeTruthy()
    expect(screen.getByText(tool.example_args)).toBeTruthy()
    expect(screen.getByText(t('webhook.not_tested'))).toBeTruthy()
  })

  it('creates an inbound hook via the generate form', async () => {
    render(<WebhookToolsPanel />)
    await screen.findByText(
      (_, node) =>
        node?.tagName === 'CODE' && node.textContent === `${window.location.origin}${hook.endpoint}`
    )

    fireEvent.click(screen.getByRole('button', { name: /新建接收地址/ }))
    fireEvent.change(await screen.findByLabelText(t('webhook.hook_name')), {
      target: { value: '新 Hook' }
    })
    fireEvent.click(screen.getByRole('button', { name: /^生\s*成$/ }))

    await waitFor(() => expect(apiMocks.createInboundWebhook).toHaveBeenCalledWith('新 Hook'))
    expect(apiMocks.listInboundWebhooks).toHaveBeenCalled()
  })

  it('copies the endpoint and token to the clipboard', async () => {
    render(<WebhookToolsPanel />)
    fireEvent.click(await screen.findByRole('button', { name: /复制调用地址/ }))

    await waitFor(() => expect(clipboardMock).toHaveBeenCalled())
    expect(clipboardMock.mock.calls[0][0]).toContain(`${window.location.origin}${hook.endpoint}`)
    expect(clipboardMock.mock.calls[0][0]).toContain(hook.token)
    expect(message.success).toHaveBeenCalled()
  })

  it('binds an inbound hook to a task', async () => {
    render(<WebhookToolsPanel />)
    fireEvent.click(await screen.findByRole('button', { name: '绑定任务' }))
    fireEvent.change(await screen.findByLabelText('研究任务 ID'), {
      target: { value: 'task-9' }
    })
    fireEvent.click(screen.getByRole('button', { name: /^绑\s*定$/ }))

    await waitFor(() => expect(apiMocks.bindInboundWebhook).toHaveBeenCalledWith('h1', 'task-9'))
  })

  it('resets the token of an inbound hook', async () => {
    render(<WebhookToolsPanel />)
    fireEvent.click(await screen.findByRole('button', { name: /重置 Token/ }))

    await waitFor(() => expect(apiMocks.resetInboundWebhookToken).toHaveBeenCalledWith('h1'))
  })

  it('deletes an inbound hook after confirmation', async () => {
    render(<WebhookToolsPanel />)
    fireEvent.click(await screen.findByRole('button', { name: /删除接收地址/ }))

    await waitFor(() => expect(apiMocks.deleteInboundWebhook).toHaveBeenCalledWith('h1'))
    expect(confirmMock).toHaveBeenCalled()
  })

  it('creates an outbound tool with all form fields', async () => {
    render(<WebhookToolsPanel />)
    await screen.findByText(tool.name)

    fireEvent.click(screen.getByRole('button', { name: /新增 Webhook/ }))
    fireEvent.change(await screen.findByLabelText(t('webhook.tool_name')), {
      target: { value: '新工具' }
    })
    fireEvent.change(screen.getByLabelText(t('webhook.method')), { target: { value: 'PUT' } })
    fireEvent.change(screen.getByLabelText(t('webhook.url')), {
      target: { value: 'https://new.example.com' }
    })
    fireEvent.change(screen.getByLabelText(t('webhook.timeout_label')), { target: { value: '15' } })
    fireEvent.change(screen.getByLabelText(t('webhook.description')), {
      target: { value: '描述文本' }
    })
    fireEvent.change(screen.getByLabelText(t('webhook.param_schema')), {
      target: { value: '{"type":"object"}' }
    })
    fireEvent.change(screen.getByLabelText(t('webhook.example_args_label')), {
      target: { value: '{"a":1}' }
    })
    fireEvent.click(screen.getByRole('button', { name: /^新\s*增$/ }))

    await waitFor(() =>
      expect(apiMocks.createOutboundTool).toHaveBeenCalledWith({
        name: '新工具',
        method: 'PUT',
        url: 'https://new.example.com',
        timeout_sec: 15,
        description: '描述文本',
        param_schema: '{"type":"object"}',
        example_args: '{"a":1}',
        script: '',
        script_lang: 'python',
        secrets: {}
      })
    )
  })

  it('submits the request script and parsed secrets when creating an outbound tool', async () => {
    render(<WebhookToolsPanel />)
    await screen.findByText(tool.name)

    fireEvent.click(screen.getByRole('button', { name: /新增 Webhook/ }))
    fireEvent.change(await screen.findByLabelText(t('webhook.tool_name')), {
      target: { value: '脚本工具' }
    })
    fireEvent.change(screen.getByLabelText(t('webhook.url')), {
      target: { value: 'https://script.example.com' }
    })
    fireEvent.change(screen.getByLabelText(t('webhook.description')), {
      target: { value: '脚本描述' }
    })
    fireEvent.change(screen.getByLabelText(t('webhook.param_schema')), {
      target: { value: '{"type":"object"}' }
    })
    fireEvent.change(screen.getByLabelText(t('webhook.example_args_label')), {
      target: { value: '{"a":1}' }
    })
    fireEvent.change(screen.getByLabelText(t('webhook.script_lang')), {
      target: { value: 'nodejs' }
    })
    fireEvent.change(screen.getByLabelText(t('webhook.script')), {
      target: { value: 'console.log("hi")' }
    })
    fireEvent.change(screen.getByLabelText(t('webhook.secrets')), {
      target: { value: '{"appkey":"abc","app_secret":"xyz"}' }
    })
    fireEvent.click(screen.getByRole('button', { name: /^新\s*增$/ }))

    await waitFor(() =>
      expect(apiMocks.createOutboundTool).toHaveBeenCalledWith({
        name: '脚本工具',
        method: 'POST',
        url: 'https://script.example.com',
        timeout_sec: 10,
        description: '脚本描述',
        param_schema: '{"type":"object"}',
        example_args: '{"a":1}',
        script: 'console.log("hi")',
        script_lang: 'nodejs',
        secrets: { appkey: 'abc', app_secret: 'xyz' }
      })
    )
  })

  it('rejects invalid secrets JSON without calling the create API', async () => {
    render(<WebhookToolsPanel />)
    await screen.findByText(tool.name)

    fireEvent.click(screen.getByRole('button', { name: /新增 Webhook/ }))
    fireEvent.change(await screen.findByLabelText(t('webhook.tool_name')), {
      target: { value: '脚本工具' }
    })
    fireEvent.change(screen.getByLabelText(t('webhook.url')), {
      target: { value: 'https://script.example.com' }
    })
    fireEvent.change(screen.getByLabelText(t('webhook.description')), {
      target: { value: '脚本描述' }
    })
    fireEvent.change(screen.getByLabelText(t('webhook.param_schema')), {
      target: { value: '{"type":"object"}' }
    })
    fireEvent.change(screen.getByLabelText(t('webhook.example_args_label')), {
      target: { value: '{"a":1}' }
    })
    fireEvent.change(screen.getByLabelText(t('webhook.secrets')), {
      target: { value: '{not json}' }
    })
    fireEvent.click(screen.getByRole('button', { name: /^新\s*增$/ }))

    await waitFor(() => expect(message.error).toHaveBeenCalledWith(t('webhook.secrets_invalid')))
    expect(apiMocks.createOutboundTool).not.toHaveBeenCalled()
  })

  it('shows a script language tag on outbound tools configured with a script', async () => {
    apiMocks.listOutboundTools.mockResolvedValue([{ ...tool, script_lang: 'python' }])
    render(<WebhookToolsPanel />)

    expect(await screen.findByText(t('webhook.script_configured', { lang: 'python' }))).toBeTruthy()
  })

  it('tests an outbound tool and reports success', async () => {
    render(<WebhookToolsPanel />)
    fireEvent.click(await screen.findByRole('button', { name: /发送测试请求/ }))

    await waitFor(() => expect(apiMocks.testOutboundTool).toHaveBeenCalledWith('t1'))
    expect(message.success).toHaveBeenCalled()
    expect(apiMocks.listOutboundTools).toHaveBeenCalled()
  })

  it('treats status text like "200 OK" as a passed test', async () => {
    apiMocks.listOutboundTools.mockResolvedValue([{ ...tool, last_test_status: '200 OK' }])
    render(<WebhookToolsPanel />)

    expect(await screen.findByText(t('webhook.test_status_ok'))).toBeTruthy()
  })

  it('deletes an outbound tool after confirmation', async () => {
    render(<WebhookToolsPanel />)
    await screen.findByText(tool.name)
    fireEvent.click(
      screen
        .getAllByRole('button')
        .find((button) => (button.textContent || '').replace(/\s/g, '') === '删除')!
    )

    await waitFor(() => expect(apiMocks.deleteOutboundTool).toHaveBeenCalledWith('t1'))
  })
})
