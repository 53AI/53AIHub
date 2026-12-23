import { Button, Col, Collapse, Drawer, Form, Input, InputNumber, Row, Select, Switch } from 'antd'
import { useEffect, useMemo } from 'react'
import type { EmailAccountPayload, EmailAccountResponse } from '@/api/modules/email-account'
import { t } from '@/locales'
import {
  isKnownProvider,
  presetForProvider,
  providerOptions,
  withPresetFallback
} from './emailAccountShared'

export type EmailFormValues = EmailAccountPayload

type Props = {
  open: boolean
  editing: EmailAccountResponse | null
  initialValues: Partial<EmailFormValues>
  submitting: boolean
  onCancel: () => void
  onSubmit: (values: EmailFormValues) => void
}

export function EmailAccountFormModal({
  open,
  editing,
  initialValues,
  submitting,
  onCancel,
  onSubmit
}: Props) {
  const [form] = Form.useForm<EmailFormValues>()
  const options = useMemo(() => providerOptions(), [])
  const provider = Form.useWatch('provider', form)
  const emailAddress = Form.useWatch('email_address', form)
  const receiveEnabled = Form.useWatch('receive_enabled', form)

  useEffect(() => {
    if (!open) return
    form.resetFields()
    form.setFieldsValue({ ...initialValues, auth_code: '' })
  }, [open, editing, form, initialValues])

  const addressChanged =
    Boolean(editing) &&
    ((emailAddress !== undefined && emailAddress !== editing?.email_address) ||
      (provider !== undefined && provider !== editing?.provider))
  const authRequired = !editing || addressChanged
  // 主流服务商的服务器参数与账号由预设/邮箱地址自动兜底，高级区不再必填。
  // 用 initialValues 兜底，避免 useWatch 首帧为 undefined 时误判为 custom 而要求必填。
  const effectiveProvider = provider || initialValues.provider || ''
  const knownProvider = isKnownProvider(effectiveProvider)

  const handleOk = () => {
    void form.validateFields().then((values) => {
      onSubmit(withPresetFallback(values) as EmailFormValues)
    })
  }

  const handleProviderChange = (value: string) => {
    const preset = presetForProvider(value)
    if (preset) form.setFieldsValue(preset)
  }

  return (
    <Drawer
      open={open}
      title={editing ? t('email.edit_title') : t('email.add_title')}
      onClose={onCancel}
      size={580}
      destroyOnHidden
      styles={{ body: { paddingBottom: 80 } }}
      footer={
        <div className="flex justify-end gap-2">
          <Button onClick={onCancel} disabled={submitting}>
            {t('email.cancel')}
          </Button>
          <Button type="primary" loading={submitting} onClick={handleOk}>
            {editing ? t('email.save') : t('email.add')}
          </Button>
        </div>
      }
    >
      {editing && <p className="text-xs text-amber-600 mb-3">{t('email.edit_hint')}</p>}
      <Form form={form} layout="vertical" requiredMark={false}>
        <Row gutter={12}>
          <Col span={12}>
            <Form.Item
              name="provider"
              label={t('email.provider_label')}
              rules={[{ required: true }]}
            >
              <Select options={options} onChange={handleProviderChange} />
            </Form.Item>
          </Col>
          <Col span={12}>
            <Form.Item name="name" label={t('email.name')} rules={[{ required: true }]}>
              <Input placeholder={t('email.name_placeholder')} />
            </Form.Item>
          </Col>
        </Row>
        <Row gutter={12}>
          <Col span={14}>
            <Form.Item
              name="email_address"
              label={t('email.address')}
              rules={[{ required: true, type: 'email' }]}
            >
              <Input placeholder="you@example.com" />
            </Form.Item>
          </Col>
          <Col span={10}>
            <Form.Item name="from_name" label={t('email.from_name')}>
              <Input placeholder={t('email.from_name_placeholder')} />
            </Form.Item>
          </Col>
        </Row>
        <Form.Item
          name="auth_code"
          label={t('email.auth_code')}
          rules={authRequired ? [{ required: true, message: t('email.auth_code_required') }] : []}
          extra={
            addressChanged
              ? t('email.auth_code_changed')
              : editing
                ? t('email.auth_code_keep')
                : undefined
          }
        >
          <Input.Password
            autoComplete="new-password"
            placeholder={editing ? t('email.auth_code_keep') : undefined}
          />
        </Form.Item>
        <p className="-mt-2 mb-4 text-xs leading-relaxed text-gray-400">
          {t('email.auth_code_tip')}
        </p>

        <Collapse
          items={[
            {
              key: 'advanced',
              label: t('email.advanced'),
              forceRender: true,
              children: (
                <>
                  <p className="text-xs text-gray-400 mb-3">{t('email.advanced_hint')}</p>
                  <Row gutter={12}>
                    <Col span={12}>
                      <Form.Item
                        name="smtp_host"
                        label={t('email.smtp_host')}
                        rules={[{ required: !knownProvider }]}
                      >
                        <Input />
                      </Form.Item>
                    </Col>
                    <Col span={6}>
                      <Form.Item
                        name="smtp_port"
                        label={t('email.smtp_port')}
                        rules={[{ required: !knownProvider }]}
                      >
                        <InputNumber min={1} max={65535} className="w-full" />
                      </Form.Item>
                    </Col>
                    <Col span={6}>
                      <Form.Item name="smtp_use_tls" label={t('email.tls')} valuePropName="checked">
                        <Switch />
                      </Form.Item>
                    </Col>
                  </Row>
                  {!knownProvider && (
                    <Form.Item
                      name="smtp_user"
                      label={t('email.smtp_user')}
                      rules={[{ required: true }]}
                    >
                      <Input />
                    </Form.Item>
                  )}
                  <Row gutter={12}>
                    <Col span={12}>
                      <Form.Item
                        name="imap_host"
                        label={t('email.imap_host')}
                        rules={receiveEnabled && !knownProvider ? [{ required: true }] : []}
                      >
                        <Input />
                      </Form.Item>
                    </Col>
                    <Col span={6}>
                      <Form.Item
                        name="imap_port"
                        label={t('email.imap_port')}
                        rules={receiveEnabled && !knownProvider ? [{ required: true }] : []}
                      >
                        <InputNumber min={1} max={65535} className="w-full" />
                      </Form.Item>
                    </Col>
                    <Col span={6}>
                      <Form.Item name="imap_use_tls" label={t('email.tls')} valuePropName="checked">
                        <Switch />
                      </Form.Item>
                    </Col>
                  </Row>
                  {!knownProvider && (
                    <Form.Item name="imap_user" label={t('email.imap_user')}>
                      <Input />
                    </Form.Item>
                  )}
                </>
              )
            }
          ]}
          defaultActiveKey={provider === 'custom' ? ['advanced'] : []}
          destroyInactivePanel={false}
        />

        <div className="mt-3 grid grid-cols-1 gap-x-5 gap-y-3 rounded-lg bg-gray-50 px-4 py-4 sm:grid-cols-3">
          <Form.Item
            name="send_enabled"
            label={t('email.send_enabled')}
            valuePropName="checked"
            extra={<span className="text-xs text-gray-400">{t('email.send_enabled_hint')}</span>}
            className="!mb-0"
          >
            <Switch />
          </Form.Item>
          <Form.Item
            name="receive_enabled"
            label={t('email.receive_enabled')}
            valuePropName="checked"
            extra={<span className="text-xs text-gray-400">{t('email.receive_enabled_hint')}</span>}
            className="!mb-0"
          >
            <Switch />
          </Form.Item>
          <Form.Item
            name="is_default"
            label={t('email.is_default')}
            valuePropName="checked"
            extra={<span className="text-xs text-gray-400">{t('email.is_default_hint')}</span>}
            className="!mb-0"
          >
            <Switch />
          </Form.Item>
        </div>
      </Form>
    </Drawer>
  )
}

export default EmailAccountFormModal
