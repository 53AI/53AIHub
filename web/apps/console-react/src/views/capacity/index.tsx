import { useEffect, useMemo, useState } from 'react'
import {
  Alert,
  Button,
  Card,
  Descriptions,
  Form,
  Input,
  InputNumber,
  Modal,
  Popconfirm,
  Progress,
  Segmented,
  Select,
  Space,
  Table,
  Tabs,
  Tag,
  message,
} from 'antd'
import { PlusOutlined, ReloadOutlined } from '@ant-design/icons'
import { PageLayoutContent } from '@/components/PageLayout'
import { StorageTrendChart } from '@km/shared-components-react'
import { t } from '@/locales'
import { formatFileSize } from '@km/shared-utils'
import { LibraryPickerField } from './LibraryPicker'
import storageApi, {
  type StorageLibraryUsage,
  type StorageOverview,
  type StorageRule,
  type StorageRulePayload,
  type StorageTrendPoint,
} from '@/api/modules/storage'

const scopeLabel: Record<string, string> = {
  all: 'capacity.scope_all',
  personal: 'capacity.scope_personal',
  libraries: 'capacity.scope_libraries',
}

const scopeColor: Record<string, string> = {
  all: 'blue',
  personal: 'purple',
  libraries: 'cyan',
}

/** 额度统一按 GB 展示，与「额度（GB）」输入框单位保持一致；去掉多余的尾随零。 */
function formatQuotaGB(bytes: number) {
  if (!bytes || bytes <= 0) return '0 GB'
  const gb = bytes / 1024 / 1024 / 1024
  return `${Number(gb.toFixed(2))} GB`
}

function quotaText(unlimited: boolean, bytes: number) {
  return unlimited ? t('capacity.unlimited') : formatQuotaGB(bytes)
}

/**
 * 用量与额度同框展示时也按 GB，避免「512.00MB / 0.50 GB」这种混排。
 * 小于 1MB 的极小值（GB 下会显示成 0）回退到自适应单位，避免丢失信息。
 */
function formatUsageGB(bytes: number) {
  if (!bytes || bytes <= 0) return '0 GB'
  const gb = bytes / 1024 / 1024 / 1024
  if (gb >= 0.01) return `${Number(gb.toFixed(2))} GB`
  if (gb >= 0.001) return `${Number(gb.toFixed(3))} GB`
  return formatFileSize(bytes)
}

/**
 * 展示用百分比：向下取整，避免 99.6% 显示成 100% 让人误以为已超限。
 * 是否超限只看字节数，不看取整后的百分比。
 */
function percentOf(usedBytes: number, quotaBytes: number) {
  if (quotaBytes <= 0) return 0
  return Math.min(100, Math.floor((usedBytes / quotaBytes) * 100))
}

function isOverQuota(usedBytes: number, quotaBytes: number) {
  return quotaBytes > 0 && usedBytes > quotaBytes
}

function usageStatus(percent: number, overQuota = false) {
  return overQuota || percent >= 100 ? ('exception' as const) : ('normal' as const)
}

function SummaryItem({
  label,
  value,
  hint,
  danger,
}: {
  label: string
  value: string
  hint?: string
  danger?: boolean
}) {
  return (
    <div className="min-w-0">
      <div className="text-[13px] text-[#8c8c8c]">{label}</div>
      <div className={`mt-1 truncate text-[28px] font-semibold leading-9 ${danger ? 'text-[#ff4d4f]' : ''}`}>{value}</div>
      {hint && <div className="mt-1 text-[12px] text-[#8c8c8c]">{hint}</div>}
    </div>
  )
}

export function CapacityPage() {
  const [loading, setLoading] = useState(false)
  const [overview, setOverview] = useState<StorageOverview | null>(null)
  const [libraries, setLibraries] = useState<StorageLibraryUsage[]>([])
  const [rules, setRules] = useState<StorageRule[]>([])
  const [features, setFeatures] = useState<Array<{ feature_key: string; value: unknown }>>([])
  const [activeTab, setActiveTab] = useState<string | null>(null)
  const [libraryFilter, setLibraryFilter] = useState<'all' | 'personal' | 'enterprise'>('all')
  const [libraryKeyword, setLibraryKeyword] = useState('')
  const [ruleKeyword, setRuleKeyword] = useState('')
  /** 数据在前端过滤，分页也只在前端做，但仍需受控：筛选变化要回到第 1 页。 */
  const [libraryPage, setLibraryPage] = useState(1)
  const [libraryPageSize, setLibraryPageSize] = useState(10)
  const [rulePage, setRulePage] = useState(1)
  const [rulePageSize, setRulePageSize] = useState(10)
  const [trendDays, setTrendDays] = useState<7 | 30>(30)
  const [ruleOpen, setRuleOpen] = useState(false)
  const [editingRule, setEditingRule] = useState<StorageRule | null>(null)
  const [saving, setSaving] = useState(false)
  const [loadError, setLoadError] = useState('')
  const [form] = Form.useForm()

  const isSaaS = overview?.mode === 'saas'
  const scope = Form.useWatch('scope', form)
  const mode = Form.useWatch('mode', form)
  const quota = overview?.quota
  const usedBytes = overview?.usage.used_bytes || 0
  const quotaBytes = quota?.unlimited ? 0 : quota?.bytes || 0
  const percent = percentOf(usedBytes, quotaBytes)
  const overQuota = isOverQuota(usedBytes, quotaBytes)
  const overBytes = overQuota ? usedBytes - quotaBytes : 0
  const remainingBytes = quotaBytes > 0 ? Math.max(0, quotaBytes - usedBytes) : 0

  const loadAll = async () => {
    setLoading(true)
    setLoadError('')
    try {
      const [overviewRes, librariesRes, rulesRes, featureRes]: any[] = await Promise.all([
        storageApi.overview(),
        storageApi.libraries(),
        storageApi.rules(),
        storageApi.features().catch(() => []),
      ])
      setOverview(overviewRes)
      setLibraries(librariesRes || [])
      setRules(rulesRes || [])
      setFeatures(featureRes || [])
    } catch (error: any) {
      setLoadError(error?.message || t('capacity.load_failed'))
    } finally {
      setLoading(false)
    }
  }

  useEffect(() => {
    loadAll()
  }, [])

  const filteredLibraries = useMemo(() => {
    const keyword = libraryKeyword.trim().toLowerCase()
    return libraries.filter(item => {
      const typeMatched =
        libraryFilter === 'all'
          ? true
          : libraryFilter === 'personal'
            ? item.is_personal
            : !item.is_personal
      const keywordMatched = !keyword || item.name.toLowerCase().includes(keyword)
      return typeMatched && keywordMatched
    })
  }, [libraries, libraryFilter, libraryKeyword])

  const filteredRules = useMemo(() => {
    const keyword = ruleKeyword.trim().toLowerCase()
    if (!keyword) return rules
    return rules.filter(rule => rule.name.toLowerCase().includes(keyword))
  }, [rules, ruleKeyword])

  const trendPoints = useMemo<StorageTrendPoint[]>(() => {
    const points = overview?.trend || []
    return trendDays === 7 ? points.slice(-7) : points
  }, [overview?.trend, trendDays])

  /** 删除规则或筛选后总数变少时，把展示页码收敛回有效范围，避免空表。 */
  const clampPage = (page: number, total: number, pageSize: number) =>
    Math.min(Math.max(1, page), Math.max(1, Math.ceil(total / pageSize)))

  const openCreate = () => {
    setEditingRule(null)
    form.resetFields()
    form.setFieldsValue({ scope: 'all', mode: 'limit', quota_gb: 10, library_ids: [] })
    setRuleOpen(true)
  }

  const openEdit = (rule: StorageRule) => {
    setEditingRule(rule)
    form.setFieldsValue({
      name: rule.name,
      scope: rule.scope,
      mode: rule.mode,
      // unlimited 规则的 quota_gb 是 0，别回填成假额度：与新建默认值保持一致。
      quota_gb: rule.mode === 'limit' ? rule.quota_gb || 10 : 10,
      library_ids: rule.library_ids,
    })
    setRuleOpen(true)
  }

  const submitRule = async () => {
    const values = await form.validateFields()
    const payload: StorageRulePayload = {
      name: values.name,
      scope: values.scope,
      mode: values.mode,
      quota_gb: values.mode === 'limit' ? values.quota_gb : undefined,
      library_ids: values.scope === 'libraries' ? values.library_ids : undefined,
    }
    setSaving(true)
    try {
      if (editingRule) {
        await storageApi.updateRule(editingRule.id, payload)
      } else {
        await storageApi.createRule(payload)
      }
      message.success(t('capacity.save_success'))
      setRuleOpen(false)
      await loadAll()
    } finally {
      setSaving(false)
    }
  }

  const removeRule = async (rule: StorageRule) => {
    await storageApi.deleteRule(rule.id)
    message.success(t('capacity.delete_success'))
    await loadAll()
  }

  const libraryColumns = [
    {
      title: t('capacity.library_name'),
      dataIndex: 'name',
      render: (name: string, record: StorageLibraryUsage) => (
        <div className="min-w-0">
          <div className="truncate font-medium" title={name}>{name}</div>
          {record.is_personal && <div className="mt-1 text-[12px] text-[#8c8c8c]">{t('capacity.personal')}</div>}
        </div>
      ),
    },
    {
      title: t('capacity.library_type'),
      dataIndex: 'is_personal',
      width: 120,
      render: (isPersonal: boolean) => (
        <Tag color={isPersonal ? 'purple' : 'blue'}>
          {isPersonal ? t('capacity.library_type_personal') : t('capacity.library_type_enterprise')}
        </Tag>
      ),
    },
    {
      title: t('capacity.used'),
      dataIndex: 'used_bytes',
      width: 130,
      align: 'right' as const,
      sorter: (a: StorageLibraryUsage, b: StorageLibraryUsage) => (a.used_bytes || 0) - (b.used_bytes || 0),
      render: (value: number) => formatUsageGB(value || 0),
    },
    {
      title: t('capacity.quota'),
      dataIndex: 'quota_bytes',
      width: 130,
      align: 'right' as const,
      sorter: (a: StorageLibraryUsage, b: StorageLibraryUsage) => (a.quota_bytes || 0) - (b.quota_bytes || 0),
      render: (_: number, record: StorageLibraryUsage) => quotaText(record.unlimited, record.quota_bytes),
    },
    {
      title: t('capacity.usage'),
      dataIndex: 'usage_percent',
      width: 200,
      sorter: (a: StorageLibraryUsage, b: StorageLibraryUsage) => (a.usage_percent || 0) - (b.usage_percent || 0),
      render: (value: number, record: StorageLibraryUsage) =>
        record.unlimited ? (
          <span className="text-[#8c8c8c]">--</span>
        ) : (
          <Progress
            percent={Math.min(100, value || 0)}
            size="small"
            status={usageStatus(value || 0, (record.quota_bytes || 0) > 0 && (record.used_bytes || 0) > (record.quota_bytes || 0))}
          />
        ),
    },
    {
      title: t('capacity.rule'),
      dataIndex: 'rule_name',
      width: 180,
      render: (value: string, record: StorageLibraryUsage) =>
        value ? (
          <div className="flex min-w-0 items-center gap-1">
            <span className="truncate" title={value}>{value}</span>
            <Tag className="flex-none" color={scopeColor[record.rule_scope] || 'blue'}>
              {t(scopeLabel[record.rule_scope] || 'capacity.scope_all')}
            </Tag>
          </div>
        ) : (
          <span className="text-[#8c8c8c]">{t('capacity.default_unlimited')}</span>
        ),
    },
  ]

  const ruleColumns = [
    { title: t('capacity.rule_name'), dataIndex: 'name' },
    {
      title: t('capacity.scope'),
      dataIndex: 'scope',
      width: 140,
      render: (value: string) => (
        <Tag color={scopeColor[value] || 'blue'}>{t(scopeLabel[value] || 'capacity.scope_all')}</Tag>
      ),
    },
    {
      title: t('capacity.mode'),
      dataIndex: 'mode',
      width: 120,
      render: (value: string, record: StorageRule) =>
        value === 'unlimited' ? t('capacity.unlimited') : formatQuotaGB(record.quota_bytes),
    },
    {
      title: t('capacity.updated_by'),
      dataIndex: 'updater_name',
      width: 140,
      render: (value: string) => value || '--',
    },
    {
      title: t('capacity.action'),
      width: 140,
      render: (_: unknown, record: StorageRule) => (
        <Space>
          <Button type="link" size="small" onClick={() => openEdit(record)}>
            {t('action.edit')}
          </Button>
          <Popconfirm title={t('capacity.delete_confirm')} onConfirm={() => removeRule(record)}>
            <Button type="link" size="small" danger>
              {t('action.delete')}
            </Button>
          </Popconfirm>
        </Space>
      ),
    },
  ]

  const featureItems = [
    { key: 'storage_capacity', label: t('capacity.feature_storage') },
    { key: 'library_count', label: t('capacity.feature_library') },
    { key: 'document_count', label: t('capacity.feature_document') },
    { key: 'space_count', label: t('capacity.feature_space') },
  ].map(row => {
    const found = features.find(item => item.feature_key === row.key)
    const value = Number(found?.value)
    let text: string
    if (Number.isNaN(value) || value === -1) {
      text = t('capacity.unlimited')
    } else if (row.key === 'storage_capacity') {
      text = formatQuotaGB(value * 1024 * 1024)
    } else {
      text = String(value)
    }
    return {
      key: row.key,
      label: row.label,
      children: <span className="font-medium">{text}</span>,
    }
  })

  const tabs = [
    ...(isSaaS
      ? [
          {
            key: 'usage',
            label: t('capacity.tab_rules'),
            children: (
              <div className="space-y-4">
                <Alert showIcon type="info" message={t('capacity.rules_tip')} />
                <div className="flex flex-wrap items-center justify-between gap-3">
                  <Space>
                    <Input.Search
                      allowClear
                      value={ruleKeyword}
                      onChange={event => {
                        setRuleKeyword(event.target.value)
                        setRulePage(1)
                      }}
                      placeholder={t('capacity.search_rule')}
                      className="w-[240px]"
                    />
                    <span className="text-[13px] text-[#8c8c8c]">
                      {t('capacity.rule_count', { count: filteredRules.length })}
                    </span>
                  </Space>
                  <Button type="primary" icon={<PlusOutlined />} onClick={openCreate}>
                    {t('capacity.create_rule')}
                  </Button>
                </div>
                <Table
                  rowKey="id"
                  columns={ruleColumns}
                  dataSource={filteredRules}
                  loading={loading}
                  pagination={{
                    current: clampPage(rulePage, filteredRules.length, rulePageSize),
                    pageSize: rulePageSize,
                    total: filteredRules.length,
                    showTotal: total => t('table_footer_text', { total }),
                    onChange: (page, pageSize) => {
                      setRulePage(page)
                      setRulePageSize(pageSize)
                    },
                  }}
                  locale={{ emptyText: t('capacity.no_rules') }}
                />
              </div>
            ),
          },
        ]
      : []),
    {
      key: 'libraries',
      label: t('capacity.tab_libraries'),
      children: (
        <div className="space-y-4">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <Space>
              <Segmented
                value={libraryFilter}
                onChange={value => {
                  setLibraryFilter(value as typeof libraryFilter)
                  setLibraryPage(1)
                }}
                options={[
                  { value: 'all', label: t('capacity.library_type_all') },
                  { value: 'personal', label: t('capacity.library_type_personal') },
                  { value: 'enterprise', label: t('capacity.library_type_enterprise') },
                ]}
              />
              <Input.Search
                allowClear
                value={libraryKeyword}
                onChange={event => {
                  setLibraryKeyword(event.target.value)
                  setLibraryPage(1)
                }}
                placeholder={t('capacity.search_library')}
                className="w-[240px]"
              />
            </Space>
            <span className="text-[13px] text-[#8c8c8c]">
              {t('capacity.library_result_count', { count: filteredLibraries.length })}
            </span>
          </div>
          <Table
            rowKey="library_id"
            columns={libraryColumns}
            dataSource={filteredLibraries}
            loading={loading}
            pagination={{
              current: clampPage(libraryPage, filteredLibraries.length, libraryPageSize),
              pageSize: libraryPageSize,
              total: filteredLibraries.length,
              showTotal: total => t('table_footer_text', { total }),
              onChange: (page, pageSize) => {
                setLibraryPage(page)
                setLibraryPageSize(pageSize)
              },
            }}
            locale={{ emptyText: t('capacity.no_libraries') }}
          />
        </div>
      ),
    },
    {
      key: 'benefits',
      label: t('capacity.tab_benefits'),
      children: (
        <div className="space-y-4">
          <Alert
            showIcon
            type={isSaaS ? 'info' : 'warning'}
            message={isSaaS ? t('capacity.benefits_saas_tip') : t('capacity.benefits_local_tip')}
          />
          <Descriptions bordered column={2} items={featureItems} />
        </div>
      ),
    },
  ]

  return (
    <PageLayoutContent header={t('capacity.title')}>
      <div className="space-y-4 pb-6">
        {loadError && (
          <Alert
            type="error"
            showIcon
            message={loadError}
            action={
              <Button size="small" icon={<ReloadOutlined />} onClick={loadAll}>
                {t('capacity.retry')}
              </Button>
            }
          />
        )}

        <Card
          loading={loading && !overview}
          title={t('capacity.overview')}
          extra={
            <Button type="text" size="small" icon={<ReloadOutlined />} onClick={loadAll} loading={loading}>
              {t('capacity.refresh')}
            </Button>
          }
        >
          <div className="grid grid-cols-1 gap-6 md:grid-cols-3">
            <SummaryItem
              label={t('capacity.used')}
              value={formatUsageGB(usedBytes)}
              hint={t('capacity.library_count', { count: overview?.usage.library_count || 0 })}
            />
            <SummaryItem
              label={t('capacity.enterprise_quota')}
              value={quota?.unlimited ? t('capacity.unlimited') : formatQuotaGB(quotaBytes)}
              hint={t('capacity.file_count', { count: overview?.usage.file_count || 0 })}
            />
            <SummaryItem
              label={t('capacity.remaining')}
              value={
                quota?.unlimited
                  ? t('capacity.unlimited')
                  : overQuota
                    ? t('capacity.over_quota', { size: formatQuotaGB(overBytes) })
                    : formatQuotaGB(remainingBytes)
              }
              hint={quota?.unlimited ? t('capacity.unlimited_tip') : `${percent}%`}
              danger={overQuota}
            />
          </div>
          {!quota?.unlimited && (
            <div className="mt-5 rounded-lg bg-[#F8F9FA] px-4 py-3">
              <div className="mb-2 flex items-center justify-between text-[13px]">
                <span>{t('capacity.usage')}</span>
                <span className={overQuota ? 'text-[#ff4d4f]' : 'text-[#8c8c8c]'}>
                  {formatUsageGB(usedBytes)} / {formatQuotaGB(quotaBytes)}
                </span>
              </div>
              <Progress percent={percent} status={usageStatus(percent, overQuota)} />
            </div>
          )}
          {quota?.unlimited && (quota.license_bytes || 0) > 0 && (
            <div className="mt-3 text-[13px] text-[#8c8c8c]">
              {t('capacity.license_only', { size: formatFileSize((quota.license_bytes || 0) * 1024 * 1024) })}
            </div>
          )}
        </Card>

        <Card
          title={t('capacity.trend_title')}
          extra={
            <Segmented
              size="small"
              value={trendDays}
              onChange={value => setTrendDays(value as 7 | 30)}
              options={[
                { value: 7, label: t('capacity.range_7d') },
                { value: 30, label: t('capacity.range_30d') },
              ]}
            />
          }
        >
          <StorageTrendChart
            points={trendPoints}
            height={230}
            emptyText={t('capacity.no_trend')}
          />
        </Card>

        <Tabs
          activeKey={tabs.some(item => item.key === activeTab) ? activeTab : tabs[0].key}
          onChange={setActiveTab}
          items={tabs}
        />
      </div>

      <Modal
        open={ruleOpen}
        title={editingRule ? t('capacity.edit_rule') : t('capacity.create_rule')}
        onCancel={() => setRuleOpen(false)}
        onOk={submitRule}
        confirmLoading={saving}
        width={560}
        destroyOnHidden
      >
        <Form form={form} layout="vertical">
          <Form.Item name="name" label={t('capacity.rule_name')}>
            <Input maxLength={100} placeholder={t('capacity.rule_name_placeholder')} />
          </Form.Item>
          <Form.Item
            name="scope"
            label={t('capacity.scope')}
            rules={[{ required: true }]}
            extra={t('capacity.scope_help')}
          >
            <Select
              options={[
                { value: 'all', label: t('capacity.scope_all') },
                { value: 'personal', label: t('capacity.scope_personal') },
                { value: 'libraries', label: t('capacity.scope_libraries') },
              ]}
            />
          </Form.Item>
          {scope === 'libraries' && (
            <Form.Item
              name="library_ids"
              label={t('capacity.libraries')}
              rules={[
                {
                  validator: (_, value: string[]) =>
                    value && value.length > 0
                      ? Promise.resolve()
                      : Promise.reject(new Error(t('capacity.picker_placeholder'))),
                },
              ]}
            >
              <LibraryPickerField libraries={libraries} />
            </Form.Item>
          )}
          <Form.Item name="mode" label={t('capacity.mode')} rules={[{ required: true }]}>
            <Select
              options={[
                { value: 'limit', label: t('capacity.mode_limit') },
                { value: 'unlimited', label: t('capacity.mode_unlimited') },
              ]}
            />
          </Form.Item>
          {mode === 'limit' && (
            <Form.Item
              name="quota_gb"
              label={t('capacity.quota_gb')}
              rules={[{ required: true, message: t('capacity.quota_required') }]}
            >
              <InputNumber min={0.01} max={10240} precision={2} step={1} className="w-full" addonAfter="GB" />
            </Form.Item>
          )}
        </Form>
      </Modal>
    </PageLayoutContent>
  )
}

export default CapacityPage
