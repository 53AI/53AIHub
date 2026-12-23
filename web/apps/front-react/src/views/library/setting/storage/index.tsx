import { useEffect, useMemo, useState } from 'react'
import { Alert, Button, Card, Progress, Table, Tag, message } from 'antd'
import { ReloadOutlined } from '@ant-design/icons'
import { useParams } from 'react-router-dom'
import { FileIcon, Header, StorageTrendChart } from '@km/shared-components-react'
import { formatFileSize } from '@km/shared-utils'

/** 额度统一按 GB 展示，避免按字节自适应出现 MB/GB 混用；去掉多余的尾随零。 */
const formatQuotaGB = (bytes: number) => {
  if (!bytes || bytes <= 0) return '0 GB'
  return `${Number((bytes / 1024 / 1024 / 1024).toFixed(2))} GB`
}

/** 用量与额度同框时也按 GB；小于 10MB 回退自适应单位，避免显示成 0 GB。 */
const formatUsageGB = (bytes: number) => {
  if (!bytes || bytes <= 0) return '0 GB'
  const gb = bytes / 1024 / 1024 / 1024
  if (gb >= 0.01) return `${Number(gb.toFixed(2))} GB`
  if (gb >= 0.001) return `${Number(gb.toFixed(3))} GB`
  return formatFileSize(bytes)
}
import { t } from '@/locales'
import storageApi, {
  type StorageFileItem,
  type StorageLibraryDetail,
  type StorageTrendPoint,
} from '@/api/modules/storage'

export function LibraryStorageSettingsView() {
  const { id } = useParams()
  const [detail, setDetail] = useState<StorageLibraryDetail | null>(null)
  const [trend, setTrend] = useState<StorageTrendPoint[]>([])
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')
  const [page, setPage] = useState(1)
  const pageSize = 20

  const load = async (nextPage = page) => {
    if (!id) return
    setLoading(true)
    setError('')
    try {
      const [detailRes, trendRes]: any[] = await Promise.all([
        storageApi.library(id, { offset: (nextPage - 1) * pageSize, limit: pageSize }),
        storageApi.libraryTrend(id),
      ])
      setDetail(detailRes)
      setTrend(trendRes || [])
    } catch (err: any) {
      setError(err?.message || t('storage.load_failed'))
    } finally {
      setLoading(false)
    }
  }

  useEffect(() => {
    setPage(1)
    load(1)
  }, [id])

  // 向下取整：99.6% 不应显示成 100%，是否超限只看字节数。
  const percent = useMemo(() => {
    if (!detail || detail.unlimited || !detail.quota_bytes) return 0
    return Math.min(100, Math.floor((detail.used_bytes / detail.quota_bytes) * 100))
  }, [detail])

  const overQuota = useMemo(() => {
    if (!detail || detail.unlimited || !detail.quota_bytes) return false
    return (detail.used_bytes || 0) > detail.quota_bytes
  }, [detail])

  const overBytes = useMemo(() => {
    if (!detail || !overQuota) return 0
    return (detail.used_bytes || 0) - (detail.quota_bytes || 0)
  }, [detail, overQuota])

  const remainingBytes = useMemo(() => {
    if (!detail || detail.unlimited) return 0
    return Math.max(0, (detail.quota_bytes || 0) - (detail.used_bytes || 0))
  }, [detail])

  // 数据统计时间取趋势中最新快照日期（非当天实时值）
  const statDate = useMemo(() => {
    if (!trend.length) return ''
    return trend.reduce((latest, point) => (point.stat_date > latest ? point.stat_date : latest), trend[0].stat_date)
  }, [trend])

  const columns = [
    {
      title: t('storage.file_path'),
      dataIndex: 'path',
      ellipsis: true,
      render: (value: string) => (
        <div className="flex min-w-0 items-center gap-2">
          <FileIcon fileName={value} className="h-5 w-5 flex-none" />
          <span className="truncate" title={value}>{value || '--'}</span>
        </div>
      ),
    },
    {
      title: t('storage.size'),
      dataIndex: 'size',
      width: 120,
      align: 'right' as const,
      render: (value: number) => formatFileSize(value || 0),
    },
    {
      title: t('storage.created_time'),
      dataIndex: 'created_time',
      width: 180,
      render: (value: number) => (value ? new Date(value).toLocaleString() : '--'),
    },
  ]

  return (
    <div className="flex h-screen flex-col overflow-hidden px-[78px]">
      <Header
        className="pt-8 pb-5"
        title={t('storage.title')}
        right={
          <Button icon={<ReloadOutlined />} loading={loading} onClick={() => load()}>
            {t('storage.refresh')}
          </Button>
        }
      />
      <div className="mb-6 flex-1 overflow-y-auto pb-8">
        <div className="max-w-[1000px]">
          <p className="mb-5 text-sm text-[#8c8c8c]">
            {detail?.name || t('storage.current_library')} · {t('storage.subtitle')}
          </p>

          {error && (
            <Alert
              className="mb-4"
              type="error"
              showIcon
              message={error}
              action={
                <Button size="small" onClick={() => load()}>
                  {t('storage.retry')}
                </Button>
              }
            />
          )}

          <div className="mb-4 grid grid-cols-1 gap-4 md:grid-cols-3">
            <Card
              loading={loading && !detail}
              className="h-full"
              title={t('storage.used')}
              extra={
                statDate ? (
                  <span className="text-xs text-[#8c8c8c]">
                    {t('storage.stat_time', { date: statDate })}
                  </span>
                ) : null
              }
            >
              <div className="text-2xl font-semibold">{formatUsageGB(detail?.used_bytes || 0)}</div>
              <div className="mt-2 text-xs text-[#8c8c8c]">
                {detail?.unlimited ? t('storage.unlimited') : `${percent}%`}
              </div>
              <div className="mt-1 text-xs text-[#8c8c8c]">{t('storage.daily_note')}</div>
            </Card>
            <Card loading={loading && !detail} className="h-full">
              <div className="text-sm text-[#8c8c8c]">{t('storage.quota')}</div>
              <div className="mt-1 text-2xl font-semibold">
                {!detail || detail.unlimited ? t('storage.unlimited') : formatQuotaGB(detail.quota_bytes)}
              </div>
              {!detail?.unlimited ? (
                <>
                  <Progress
                    className="mt-2"
                    percent={percent}
                    size="small"
                    status={overQuota || percent >= 100 ? 'exception' : 'normal'}
                  />
                  <div className={`mt-1 text-xs ${overQuota ? 'text-[#ff4d4f]' : 'text-[#8c8c8c]'}`}>
                    {overQuota
                      ? t('storage.over_quota', { size: formatQuotaGB(overBytes) })
                      : t('storage.remaining', { size: formatQuotaGB(remainingBytes) })}
                  </div>
                </>
              ) : (
                <div className="mt-2 text-xs text-[#8c8c8c]">{t('storage.unlimited_tip')}</div>
              )}
              {detail?.rule_name && (
                <div className="mt-2 flex flex-wrap items-center gap-2 text-xs text-[#8c8c8c]">
                  <span>{t('storage.rule')}：{detail.rule_name}</span>
                  {detail.rule_scope === 'personal' && <Tag>{t('storage.personal')}</Tag>}
                </div>
              )}
            </Card>
            <Card loading={loading && !detail} className="h-full">
              <div className="text-sm text-[#8c8c8c]">{t('storage.files')}</div>
              <div className="mt-1 text-2xl font-semibold">{detail?.file_count || 0}</div>
              <div className="mt-2 text-xs text-[#8c8c8c]">{t('storage.includes_recycle')}</div>
            </Card>
          </div>

          <Card title={t('storage.trend_title')} className="mb-4">
            <StorageTrendChart points={trend} height={220} emptyText={t('storage.no_trend')} />
          </Card>

          <Card title={t('storage.file_detail')}>
            <Table
              rowKey="id"
              size="small"
              loading={loading}
              columns={columns}
              dataSource={detail?.files || []}
              locale={{ emptyText: t('storage.no_files') }}
              pagination={{
                current: page,
                pageSize,
                total: detail?.total || 0,
                showSizeChanger: false,
                onChange: next => {
                  setPage(next)
                  load(next)
                },
              }}
            />
          </Card>
        </div>
      </div>
    </div>
  )
}

export default LibraryStorageSettingsView
