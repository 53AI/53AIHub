import {
  CopyOutlined,
  DeleteOutlined,
  ImportOutlined,
  ReloadOutlined,
  ThunderboltOutlined
} from '@ant-design/icons'
import {
  Button,
  Drawer,
  Form,
  Input,
  InputNumber,
  Modal,
  message,
  Select,
  Tag,
  Typography
} from 'antd'
import { useCallback, useEffect, useState } from 'react'
import {
  type InboundWebhook,
  type OutboundTool,
  type OutboundToolPayload,
  researchApi
} from '@/api/modules/research'
import { t } from '@/locales'

const { Text } = Typography

type InboundFormValues = { name: string }
type BindFormValues = { hook_id: string; task_id: string }
type ToolFormValues = Omit<OutboundToolPayload, 'secrets'> & { secrets?: string }

export function WebhookToolsPanel() {
  const [hooks, setHooks] = useState<InboundWebhook[]>([])
  const [tools, setTools] = useState<OutboundTool[]>([])
  const [tasks, setTasks] = useState<{ task_id: string; name: string }[]>([])
  const [hookForm] = Form.useForm<InboundFormValues>()
  const [bindForm] = Form.useForm<BindFormValues>()
  const [toolForm] = Form.useForm<ToolFormValues>()

  const [hookDrawer, setHookDrawer] = useState(false)
  const [bindDrawer, setBindDrawer] = useState(false)
  const [toolDrawer, setToolDrawer] = useState(false)
  const [submitting, setSubmitting] = useState(false)
  const [testingToolId, setTestingToolId] = useState<string | null>(null)

  const loadHooks = useCallback(async () => {
    try {
      setHooks(await researchApi.listInboundWebhooks())
    } catch {
      message.error(t('webhook.inbound_list_failed'))
    }
  }, [])

  const loadTools = useCallback(async () => {
    try {
      setTools(await researchApi.listOutboundTools())
    } catch {
      message.error(t('webhook.outbound_list_failed'))
    }
  }, [])

  const loadTasks = useCallback(async () => {
    try {
      const res = await researchApi.listTasks()
      setTasks(res.items.map((item) => ({ task_id: item.task_id, name: item.name })))
    } catch {
      setTasks([])
    }
  }, [])

  useEffect(() => {
    void loadHooks()
    void loadTools()
    void loadTasks()
  }, [loadHooks, loadTools, loadTasks])

  const handleCreateHook = async () => {
    const values = await hookForm.validateFields()
    setSubmitting(true)
    try {
      await researchApi.createInboundWebhook(values.name.trim())
      message.success(t('webhook.inbound_created'))
      setHookDrawer(false)
      await loadHooks()
    } catch {
      message.error(t('webhook.inbound_create_failed'))
    } finally {
      setSubmitting(false)
    }
  }

  const openBind = (hook: InboundWebhook) => {
    bindForm.setFieldsValue({ hook_id: hook.hook_id, task_id: hook.bound_task_id || '' })
    setBindDrawer(true)
  }

  const handleBind = async () => {
    const values = await bindForm.validateFields()
    setSubmitting(true)
    try {
      await researchApi.bindInboundWebhook(values.hook_id, values.task_id.trim())
      message.success(t('webhook.bind_success'))
      setBindDrawer(false)
      await loadHooks()
    } catch {
      message.error(t('webhook.bind_failed'))
    } finally {
      setSubmitting(false)
    }
  }

  const handleResetToken = (hook: InboundWebhook) => {
    Modal.confirm({
      title: t('webhook.reset_token_title'),
      content: t('webhook.reset_token_confirm'),
      okText: t('webhook.reset_token_ok'),
      cancelText: t('webhook.cancel'),
      onOk: async () => {
        try {
          await researchApi.resetInboundWebhookToken(hook.hook_id)
          message.success(t('webhook.reset_token_success'))
          await loadHooks()
        } catch {
          message.error(t('webhook.reset_token_failed'))
        }
      }
    })
  }

  const handleDeleteHook = (hook: InboundWebhook) => {
    Modal.confirm({
      title: t('webhook.delete_hook_title'),
      content: t('webhook.delete_hook_confirm', { name: hook.name }),
      okText: t('webhook.delete'),
      okButtonProps: { danger: true },
      cancelText: t('webhook.cancel'),
      onOk: async () => {
        try {
          await researchApi.deleteInboundWebhook(hook.hook_id)
          message.success(t('webhook.delete_success'))
          await loadHooks()
        } catch {
          message.error(t('webhook.delete_failed'))
        }
      }
    })
  }

  const handleCopy = async (hook: InboundWebhook) => {
    const url = `${window.location.origin}${hook.endpoint}`
    const text = `${t('webhook.endpoint')}: POST ${url}\n${t('webhook.token_header_label')}: ${hook.token}`
    try {
      await navigator.clipboard.writeText(text)
      message.success(t('webhook.copy_success'))
    } catch {
      message.error(t('webhook.copy_failed'))
    }
  }

  const openToolCreate = () => {
    toolForm.resetFields()
    toolForm.setFieldsValue({ method: 'POST', timeout_sec: 10, script_lang: 'python' })
    setToolDrawer(true)
  }

  const handleCreateTool = async () => {
    const values = await toolForm.validateFields()
    let secrets: Record<string, string> = {}
    const secretsText = values.secrets?.trim() ?? ''
    if (secretsText) {
      try {
        const parsed: unknown = JSON.parse(secretsText)
        if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
          message.error(t('webhook.secrets_invalid'))
          return
        }
        secrets = parsed as Record<string, string>
      } catch {
        message.error(t('webhook.secrets_invalid'))
        return
      }
    }
    setSubmitting(true)
    try {
      await researchApi.createOutboundTool({
        name: values.name.trim(),
        method: values.method,
        url: values.url.trim(),
        timeout_sec: values.timeout_sec,
        description: values.description.trim(),
        param_schema: values.param_schema.trim(),
        example_args: values.example_args.trim(),
        script: values.script?.trim() ?? '',
        script_lang: values.script_lang,
        secrets
      })
      message.success(t('webhook.outbound_created'))
      setToolDrawer(false)
      await loadTools()
    } catch {
      message.error(t('webhook.outbound_create_failed'))
    } finally {
      setSubmitting(false)
    }
  }

  const handleDeleteTool = (tool: OutboundTool) => {
    Modal.confirm({
      title: t('webhook.delete_tool_title'),
      content: t('webhook.delete_tool_confirm', { name: tool.name }),
      okText: t('webhook.delete'),
      okButtonProps: { danger: true },
      cancelText: t('webhook.cancel'),
      onOk: async () => {
        try {
          await researchApi.deleteOutboundTool(tool.tool_id)
          message.success(t('webhook.delete_success'))
          await loadTools()
        } catch {
          message.error(t('webhook.delete_failed'))
        }
      }
    })
  }

  const handleTestTool = async (tool: OutboundTool) => {
    setTestingToolId(tool.tool_id)
    try {
      const res = await researchApi.testOutboundTool(tool.tool_id)
      if (res.ok) message.success(t('webhook.test_success'))
      else message.error(t('webhook.test_failed'))
      await loadTools()
    } catch {
      message.error(t('webhook.test_failed'))
    } finally {
      setTestingToolId(null)
    }
  }

  const renderTestStatus = (status: string) => {
    if (!status) return <Tag className="!m-0">{t('webhook.not_tested')}</Tag>
    const ok = /^(ok|success|2\d\d(\s|$))/i.test(status.trim())
    return (
      <Tag className="!m-0" color={ok ? 'success' : 'error'}>
        {ok ? t('webhook.test_status_ok') : t('webhook.test_status_failed')}
      </Tag>
    )
  }

  return (
    <div className="flex flex-col gap-8">
      <section className="flex flex-col">
        <div className="flex items-center justify-between gap-3 mb-4">
          <div>
            <h3 className="text-xl font-medium text-[#1D1E1F] mb-1">{t('webhook.inbound_title')}</h3>
            <p className="text-sm text-[#6B7280]">{t('webhook.inbound_subtitle')}</p>
          </div>
          <Button type="primary" onClick={() => setHookDrawer(true)}>
            {t('webhook.inbound_add')}
          </Button>
        </div>
        {hooks.length === 0 ? (
          <div className="flex flex-col items-center justify-center rounded-xl border border-dashed border-gray-300 bg-gray-50/50 px-6 py-12 text-center">
            <div className="mb-3 flex size-12 items-center justify-center rounded-full bg-[#EBF1FF] text-[#2563EB]">
              <ImportOutlined className="text-2xl" />
            </div>
            <p className="text-sm text-gray-500">{t('webhook.inbound_empty')}</p>
          </div>
        ) : (
          <div className="flex flex-col gap-3">
            {hooks.map((hook) => (
              <div
                key={hook.hook_id}
                className="rounded-lg border border-[#E5E7EB] p-4 transition-colors hover:border-[#C9CDD4]"
              >
                <div className="flex items-center justify-between gap-3">
                  <div className="flex min-w-0 items-center gap-2">
                    <ImportOutlined className="flex-none text-[#6b7280]" />
                    <Text strong className="truncate text-[15px] !text-primary">
                      {hook.name}
                    </Text>
                    <Tag className="!m-0" color={hook.bound_task_id ? 'success' : 'default'}>
                      {hook.bound_task_id ? t('webhook.bound_task') : t('webhook.unbound')}
                    </Tag>
                  </div>
                  <div className="flex flex-none gap-1.5">
                    <Button
                      size="small"
                      icon={<CopyOutlined />}
                      onClick={() => void handleCopy(hook)}
                    >
                      {t('webhook.copy_endpoint_token')}
                    </Button>
                    <Button
                      size="small"
                      icon={<ReloadOutlined />}
                      onClick={() => handleResetToken(hook)}
                    >
                      {t('webhook.reset_token')}
                    </Button>
                    <Button
                      size="small"
                      danger
                      icon={<DeleteOutlined />}
                      onClick={() => handleDeleteHook(hook)}
                    >
                      {t('webhook.delete_hook')}
                    </Button>
                  </div>
                </div>
                <div className="mt-3 flex flex-col gap-2 rounded-lg bg-[#F7F8FA] p-3">
                  <div className="flex items-center gap-2">
                    <span className="flex-none text-[13px] text-[#6b7280]">
                      {t('webhook.endpoint')}
                    </span>
                    <Tag className="!m-0" color="blue">
                      POST
                    </Tag>
                    <code className="break-all font-mono text-[13px] text-[#1F2123]">
                      {`${window.location.origin}${hook.endpoint}`}
                    </code>
                  </div>
                  <div className="flex items-center gap-2">
                    <span className="flex-none text-[13px] text-[#6b7280]">
                      {t('webhook.token_label')}
                    </span>
                    <code className="break-all font-mono text-[13px] text-[#1F2123]">
                      {hook.token}
                    </code>
                  </div>
                  <div className="text-[13px] text-[#6b7280]">{t('webhook.token_header_hint')}</div>
                </div>
                <div className="mt-2 flex items-center justify-end">
                  <Button size="small" type="link" className="!px-0" onClick={() => openBind(hook)}>
                    {t('webhook.bind_task')}
                  </Button>
                </div>
              </div>
            ))}
          </div>
        )}
      </section>

      <section className="flex flex-col">
        <div className="flex items-center justify-between gap-3 mb-4">
          <div>
            <h3 className="text-xl font-medium text-[#1D1E1F] mb-1">{t('webhook.outbound_title')}</h3>
            <p className="text-sm text-[#6B7280]">{t('webhook.outbound_subtitle')}</p>
          </div>
          <Button type="primary" onClick={openToolCreate}>
            {t('webhook.outbound_add')}
          </Button>
        </div>
        {tools.length === 0 ? (
          <div className="flex flex-col items-center justify-center rounded-xl border border-dashed border-gray-300 bg-gray-50/50 px-6 py-12 text-center">
            <div className="mb-3 flex size-12 items-center justify-center rounded-full bg-[#EBF1FF] text-[#2563EB]">
              <ThunderboltOutlined className="text-2xl" />
            </div>
            <p className="text-sm text-gray-500">{t('webhook.outbound_empty')}</p>
          </div>
        ) : (
          <div className="flex flex-col gap-3">
            {tools.map((tool) => (
              <div
                key={tool.tool_id}
                className="rounded-lg border border-[#E5E7EB] p-4 transition-colors hover:border-[#C9CDD4]"
              >
                <div className="flex items-start justify-between gap-3">
                  <div className="flex min-w-0 items-center gap-2">
                    <ThunderboltOutlined className="flex-none text-[#6b7280]" />
                    <Text strong className="truncate text-[15px] !text-primary" title={tool.name}>
                      {tool.name}
                    </Text>
                  </div>
                  <div className="flex flex-none gap-1.5">
                    <Button
                      size="small"
                      icon={<ThunderboltOutlined />}
                      loading={testingToolId === tool.tool_id}
                      onClick={() => void handleTestTool(tool)}
                    >
                      {t('webhook.test_call')}
                    </Button>
                    <Button
                      size="small"
                      danger
                      icon={<DeleteOutlined />}
                      onClick={() => handleDeleteTool(tool)}
                    >
                      {t('webhook.delete_tool')}
                    </Button>
                  </div>
                </div>
                <div className="mt-1 text-[13px] text-[#6b7280]">{tool.description}</div>
                <div className="mt-2 flex flex-wrap items-center gap-2 text-[13px] text-[#6b7280]">
                  <Tag className="!m-0" color="blue">
                    {tool.method}
                  </Tag>
                  <span className="break-all">{tool.url}</span>
                  <span className="flex-none">
                    {t('webhook.timeout', { sec: tool.timeout_sec })}
                  </span>
                  {tool.script_lang ? (
                    <Tag className="!m-0" color="purple">
                      {t('webhook.script_configured', { lang: tool.script_lang })}
                    </Tag>
                  ) : null}
                </div>
                <div className="mt-3 text-[13px] text-[#6b7280]">{t('webhook.example_args')}</div>
                <pre className="mt-1 mb-2 overflow-x-auto rounded-lg bg-[#F7F8FA] p-2 text-[13px] text-[#1F2123]">
                  {tool.example_args}
                </pre>
                <div className="flex items-center gap-2 text-[13px] text-[#6b7280]">
                  <span>{t('webhook.last_test')}</span>
                  {renderTestStatus(tool.last_test_status)}
                </div>
              </div>
            ))}
          </div>
        )}
      </section>

      <Drawer
        open={hookDrawer}
        title={t('webhook.inbound_add_title')}
        onClose={() => setHookDrawer(false)}
        size={580}
        footer={
          <div className="flex justify-end gap-2">
            <Button onClick={() => setHookDrawer(false)}>{t('webhook.cancel')}</Button>
            <Button type="primary" loading={submitting} onClick={() => void handleCreateHook()}>
              {t('webhook.generate')}
            </Button>
          </div>
        }
      >
        <Form
          form={hookForm}
          layout="vertical"
          requiredMark={false}
          className="[&_.ant-form-item-label>label]:text-[13px]"
        >
          <Form.Item
            name="name"
            label={t('webhook.hook_name')}
            rules={[{ required: true, message: t('webhook.hook_name_required') }]}
          >
            <Input
              aria-label={t('webhook.hook_name')}
              placeholder={t('webhook.hook_name_placeholder')}
            />
          </Form.Item>
        </Form>
      </Drawer>

      <Drawer
        open={bindDrawer}
        title={t('webhook.bind_task_title')}
        onClose={() => setBindDrawer(false)}
        size={580}
        footer={
          <div className="flex justify-end gap-2">
            <Button onClick={() => setBindDrawer(false)}>{t('webhook.cancel')}</Button>
            <Button type="primary" loading={submitting} onClick={() => void handleBind()}>
              {t('webhook.bind')}
            </Button>
          </div>
        }
      >
        <Form
          form={bindForm}
          layout="vertical"
          requiredMark={false}
          className="[&_.ant-form-item-label>label]:text-[13px]"
        >
          <Form.Item name="hook_id" hidden>
            <Input />
          </Form.Item>
          <Form.Item
            name="task_id"
            label={t('webhook.task_id')}
            rules={[{ required: true, message: t('webhook.task_id_required') }]}
            extra={t('webhook.task_id_hint')}
          >
            {tasks.length > 0 ? (
              <Select
                aria-label={t('webhook.task_id')}
                placeholder={t('webhook.task_id_placeholder')}
                showSearch
                optionFilterProp="label"
                options={tasks.map((task) => ({ value: task.task_id, label: task.name }))}
              />
            ) : (
              <Input
                aria-label={t('webhook.task_id')}
                placeholder={t('webhook.task_id_placeholder')}
              />
            )}
          </Form.Item>
        </Form>
      </Drawer>

      <Drawer
        open={toolDrawer}
        title={t('webhook.outbound_add_title')}
        onClose={() => setToolDrawer(false)}
        size={580}
        footer={
          <div className="flex justify-end gap-2">
            <Button onClick={() => setToolDrawer(false)}>{t('webhook.cancel')}</Button>
            <Button type="primary" loading={submitting} onClick={() => void handleCreateTool()}>
              {t('webhook.add')}
            </Button>
          </div>
        }
      >
        <Form
          form={toolForm}
          layout="vertical"
          requiredMark={false}
          className="[&_.ant-form-item-label>label]:text-[13px]"
        >
          <Form.Item
            name="name"
            label={t('webhook.tool_name')}
            rules={[{ required: true, message: t('webhook.tool_name_required') }]}
          >
            <Input
              aria-label={t('webhook.tool_name')}
              placeholder={t('webhook.tool_name_placeholder')}
            />
          </Form.Item>
          <Form.Item name="method" label={t('webhook.method')} rules={[{ required: true }]}>
            <Select
              aria-label={t('webhook.method')}
              options={[
                { value: 'POST', label: 'POST' },
                { value: 'PUT', label: 'PUT' }
              ]}
            />
          </Form.Item>
          <Form.Item
            name="url"
            label={t('webhook.url')}
            rules={[{ required: true, message: t('webhook.url_required') }]}
          >
            <Input aria-label={t('webhook.url')} placeholder={t('webhook.url_placeholder')} />
          </Form.Item>
          <Form.Item
            name="timeout_sec"
            label={t('webhook.timeout_label')}
            rules={[{ required: true }]}
          >
            <InputNumber
              aria-label={t('webhook.timeout_label')}
              min={3}
              max={30}
              className="w-full"
            />
          </Form.Item>
          <Form.Item
            name="description"
            label={t('webhook.description')}
            rules={[{ required: true, message: t('webhook.description_required') }]}
          >
            <Input.TextArea
              aria-label={t('webhook.description')}
              rows={2}
              placeholder={t('webhook.description_placeholder')}
            />
          </Form.Item>
          <Form.Item
            name="param_schema"
            label={t('webhook.param_schema')}
            extra={t('webhook.param_schema_hint')}
            rules={[{ required: true, message: t('webhook.param_schema_required') }]}
          >
            <Input.TextArea
              aria-label={t('webhook.param_schema')}
              rows={5}
              placeholder={t('webhook.param_schema_placeholder')}
            />
          </Form.Item>
          <Form.Item
            name="example_args"
            label={t('webhook.example_args_label')}
            extra={t('webhook.example_args_hint')}
            rules={[{ required: true, message: t('webhook.example_args_required') }]}
          >
            <Input.TextArea
              aria-label={t('webhook.example_args_label')}
              rows={5}
              placeholder={t('webhook.example_args_placeholder')}
            />
          </Form.Item>
          <Form.Item
            name="script_lang"
            label={t('webhook.script_lang')}
            extra={t('webhook.script_lang_hint')}
          >
            <Select
              aria-label={t('webhook.script_lang')}
              options={[
                { value: 'python', label: 'Python' },
                { value: 'nodejs', label: 'Node.js' },
                { value: 'bash', label: 'Bash' }
              ]}
            />
          </Form.Item>
          <Form.Item name="script" label={t('webhook.script')} extra={t('webhook.script_hint')}>
            <Input.TextArea
              aria-label={t('webhook.script')}
              rows={8}
              placeholder={t('webhook.script_placeholder')}
            />
          </Form.Item>
          <Form.Item name="secrets" label={t('webhook.secrets')} extra={t('webhook.secrets_hint')}>
            <Input.TextArea
              aria-label={t('webhook.secrets')}
              rows={3}
              placeholder={t('webhook.secrets_placeholder')}
            />
          </Form.Item>
        </Form>
      </Drawer>
    </div>
  )
}

export default WebhookToolsPanel
