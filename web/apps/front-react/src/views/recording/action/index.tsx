import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Button, Dropdown, Empty, Modal, Space, Table, Tooltip, message } from 'antd'
import type { TableColumnsType } from 'antd'
import { DownOutlined, EyeOutlined } from '@ant-design/icons'
import { getSimpleDateFormatString } from '@km/shared-utils'
import { Tabs } from '@km/shared-components-react'
import recordingActionApi, {
  extractActionErrorMessage,
  type ActionItem,
  type ActionItemCounts,
  type ActionResultAsset,
  type ActionResultCategory,
  type ActionResultSortBy,
} from '@/api/modules/recording/action'
import { t } from '@/locales'
import { ExpandSidebarButton } from '@/components/Layout/ExpandSidebarButton'
import { useRecordingFlutterPanel } from '@/stores/modules/recording-flutter-panel'
import { buildFlutterWebUrl } from '../components/flutter-panel/flutterUrl'
import { useFlutterPanelClosed } from '../components/flutter-panel/useFlutterPanelClosed'
import { useFlutterPanelMutation } from '../components/flutter-panel/useFlutterPanelMutation'
import {
  ACTION_STAGES,
  RESULT_SORT_OPTIONS,
  actionItemFromResultAsset,
  buildStatusParams,
  isTrashView,
  resolveItemTarget,
  sceneLabel,
  sourceTypeLabel,
  stageLabel,
  statusLabel,
  statusOptionsFor,
  statusTone,
  type ActionStage,
} from './constants'
import './index.css'

/** 「全部状态 / 全部场景」下拉项的哨兵 key（不与任何真实取值冲突）。 */
const STATUS_ALL = '__all_status__'
const SCENE_ALL = '__all_scene__'

export interface RecordingActionViewProps {
  /** 页面标题；不传时取语言包 */
  title?: string
  /** 页面描述；不传时取语言包 */
  description?: string
}

/**
 * 安心录「行动」页。
 *
 * 数据全部来自统一事项接口 `GET /api/actions/items`（Flutter 行动中心同一份）：
 * 一个接口同时提供分页、服务端筛选与三阶段计数，因此 tab 角标不需要额外请求。
 *
 * 三阶段的「查看」落点不同（详见 constants.resolveItemTarget）：
 * - 提议 / 行动 → Flutter 录音详情页的该阶段事项抽屉（打开的是整条录音的该阶段列表）；
 * - 成果 → Flutter 成果详情页（能精确落到这一条）。
 *
 * 写操作（回收站 / 恢复 / 彻底删除）只在提议与行动两阶段开放：成果后端没有软删，
 * DELETE 即不可逆，不在这里提供入口。
 */
export function RecordingActionView({ title, description }: RecordingActionViewProps) {
  // 标题 / 描述不写默认参数：语言包在渲染时读取，切换语言后能立即跟随。
  const pageTitle = title ?? t('action_center.title')
  const pageDescription = description ?? t('action_center.description')
  const [stage, setStage] = useState<ActionStage>('proposal')
  const [statusKey, setStatusKey] = useState<string | null>(null)
  const [typeKey, setTypeKey] = useState<string | null>(null)
  // 成果的时间筛选：服务端排序，后端白名单只有 created_time / updated_time
  // （见 model.NormalizeActionResultSortBy），传其它值会被静默回落。
  const [sortBy, setSortBy] = useState<ActionResultSortBy>('created_time')
  const [currentPage, setCurrentPage] = useState(1)
  const [pageSize, setPageSize] = useState(10)

  const [items, setItems] = useState<ActionItem[]>([])
  const [total, setTotal] = useState(0)
  const [counts, setCounts] = useState<ActionItemCounts | null>(null)
  const [loading, setLoading] = useState(true)
  const [loadError, setLoadError] = useState<string | null>(null)
  const [selectedIds, setSelectedIds] = useState<Array<string | number>>([])
  const [batchBusy, setBatchBusy] = useState(false)

  const [categories, setCategories] = useState<ActionResultCategory[]>([])

  // 列表请求 token：切 tab / 切筛选 / 翻页连续触发时，只有最后一次生效，
  // 避免后到先到把旧阶段的数据写回当前 tab。
  const loadTokenRef = useRef(0)

  const openFlutterPanel = useRecordingFlutterPanel((s) => s.open)

  const loadItems = useCallback(async () => {
    const myToken = ++loadTokenRef.current
    setLoading(true)
    setLoadError(null)
    try {
      if (stage === 'result') {
        // 成果走专用接口：只有它支持 sort_by（时间筛选），且已在服务端
        // 排除软删（archived）记录。返回结构适配成 ActionItem 供表格复用。
        const page = await recordingActionApi.listActionResultAssetPage({
          type: typeKey ?? 'all',
          ...(statusKey ? { status: statusKey } : {}),
          sort_by: sortBy,
          page: currentPage,
          page_size: pageSize,
        })
        if (myToken !== loadTokenRef.current) return
        setItems((page.items ?? []).map(actionItemFromResultAsset))
        setTotal(page.total || 0)
        return
      }
      const page = await recordingActionApi.listActionItems({
        stage,
        page: currentPage,
        page_size: pageSize,
        ...buildStatusParams(stage, statusKey),
        ...(typeKey ? { type: typeKey } : {}),
      })
      if (myToken !== loadTokenRef.current) return
      setItems(page.items || [])
      setTotal(page.total || 0)
      setCounts(page.counts ?? null)
    } catch (error) {
      if (myToken !== loadTokenRef.current) return
      setItems([])
      setTotal(0)
      setLoadError(extractActionErrorMessage(error, t('action_center.load_failed')))
    } finally {
      if (myToken === loadTokenRef.current) setLoading(false)
    }
  }, [stage, statusKey, typeKey, sortBy, currentPage, pageSize])

  useEffect(() => {
    void loadItems()
  }, [loadItems])

  /**
   * 只刷新三阶段角标（page_size=1 只为拿 counts）。
   *
   * 只有成果 tab 需要：它的列表走 /api/actions/results（为了 sort_by），
   * 那条路径不带 counts。提议 / 行动 tab 的 loadItems 已经顺带更新了
   * counts，再调一次就是重复请求。
   */
  const refreshCounts = useCallback(async () => {
    try {
      const page = await recordingActionApi.listActionItems({ stage: 'proposal', page: 1, page_size: 1 })
      setCounts(page.counts ?? null)
    } catch {
      // 静默失败：角标不准不该打扰用户，下次加载会纠正
    }
  }, [])

  // 切到成果 tab 时补一次 counts（该 tab 的列表接口不带 counts）。
  // 提议 / 行动 tab 不调 —— 避免与 loadItems 重复请求。
  useEffect(() => {
    if (stage === 'result') void refreshCounts()
  }, [refreshCounts, stage])

  // 场景词表：三阶段共用同一个 opportunity_type 词表，按 stage 拉一次即可。
  // 失败静默 —— 场景筛选是可选增强，不该因为它把整页拖进错误态。
  useEffect(() => {
    let cancelled = false
    recordingActionApi
      .listActionResultCategories(stage)
      .then((list) => {
        if (!cancelled) setCategories(list || [])
      })
      .catch(() => {
        if (!cancelled) setCategories([])
      })
    return () => {
      cancelled = true
    }
  }, [stage])

  // 面板内可能改了事项（标记已读 / 生成方案 / 批准执行 / 移入回收站 / 验收）。
  // 面板关闭时统一重拉一次兜底。
  useFlutterPanelClosed(() => {
    void loadItems()
    if (stage === 'result') void refreshCounts()
  })

  // 面板内行动中心页（跨录音聚合视图）的提议/行动/成果计数变化 → 实时重拉。
  //
  // Flutter 侧 `action_center_host_notifier.dart` 监听聚合计数，变化时发
  // `{ module:'recording', action:'update', scope:'action_items' }`。
  //
  // 与录音详情页的消息区分：那边带 `fileId`（单条录音维度，由预览页消费，
  // 用来刷 Dock 三入口角标）；行动中心页是聚合维度，没有单一文件，故不带
  // `fileId`。这里只认「无 fileId 的 action_items」，避免两条路径互相串扰。
  useFlutterPanelMutation((mutation) => {
    if (
      mutation.module !== 'recording' ||
      mutation.action !== 'update' ||
      mutation.scope !== 'action_items' ||
      mutation.fileId
    ) {
      return
    }
    // loadItems 对提议/行动 tab 已顺带更新 counts（同一响应里的 counts 字段）；
    // 成果 tab 的列表走 /api/actions/results 不带 counts，需单独补一次。
    void loadItems()
    if (stage === 'result') void refreshCounts()
  })

  // 切 tab / 切筛选 / 切页时清空选择：旧选中项已不在当前 dataSource 里，
  // 留着会让「已选 N 条」的按钮点了没反应。
  const resetSelection = () => setSelectedIds([])

  const handleStageChange = (key: string) => {
    setStage(key as ActionStage)
    setStatusKey(null)
    setTypeKey(null)
    setCurrentPage(1)
    resetSelection()
  }

  const handleStatusChange = (key: string | null) => {
    setStatusKey(key)
    setCurrentPage(1)
    resetSelection()
  }

  const handleTypeChange = (key: string) => {
    setTypeKey(key || null)
    setCurrentPage(1)
    resetSelection()
  }

  const openItem = (item: ActionItem) => {
    const target = resolveItemTarget(item)
    if (!target) return
    openFlutterPanel(buildFlutterWebUrl(target.path, target.params))
  }

  // ---- 批量操作 ----
  // 串行会明显卡顿（20 条 × 200ms ≈ 4s），这里并发发起、allSettled 收集结果，
  // 再按成功 / 失败分类提示；部分失败不能报成全部成功。
  const runBatch = async (
    actionLabel: { labelKey: string; successKey: string },
    handler: (item: ActionItem) => Promise<void>,
    selectedItems: ActionItem[],
  ) => {
    setBatchBusy(true)
    try {
      const results = await Promise.allSettled(selectedItems.map(handler))
      const failed = results.filter((r) => r.status === 'rejected').length
      const success = results.length - failed
      if (failed === 0) {
        message.success(t(actionLabel.successKey, { n: success }))
      } else if (success === 0) {
        message.error(t('action_center.batch_failed', { label: t(actionLabel.labelKey), n: failed }))
      } else {
        message.warning(
          t('action_center.batch_partial', {
            label: t(actionLabel.labelKey),
            success,
            failed,
          }),
        )
      }
      resetSelection()
      await loadItems()
      // 删除 / 恢复会改变各阶段条数，角标同步
      void refreshCounts()
    } finally {
      setBatchBusy(false)
    }
  }

  const selectedItems = useMemo(
    () => items.filter((item) => selectedIds.includes(item.item_id)),
    [items, selectedIds],
  )

  const batchTrash = () => {
    if (selectedItems.length === 0) return
    Modal.confirm({
      title: t('action_center.trash_confirm_title'),
      content: t('action_center.trash_confirm_desc', { n: selectedItems.length }),
      okText: t('action_center.trash'),
      cancelText: t('action_center.cancel'),
      onOk: () =>
        runBatch(
          { labelKey: 'action_center.trash', successKey: 'action_center.trash_success' },
          (item) =>
            recordingActionApi.trashActionItem(item as ActionItem & { stage: 'proposal' | 'action' }),
          selectedItems,
        ),
    })
  }

  const batchRestore = () => {
    if (selectedItems.length === 0) return
    Modal.confirm({
      title: t('action_center.restore_confirm_title'),
      content: t('action_center.restore_confirm_desc', { n: selectedItems.length }),
      okText: t('action_center.restore'),
      cancelText: t('action_center.cancel'),
      onOk: () =>
        runBatch(
          { labelKey: 'action_center.restore', successKey: 'action_center.restore_success' },
          (item) =>
            recordingActionApi.restoreActionItem(item as ActionItem & { stage: 'proposal' | 'action' }),
          selectedItems,
        ),
    })
  }

  const batchDelete = () => {
    if (selectedItems.length === 0) return
    Modal.confirm({
      title: t('action_center.delete_confirm_title'),
      content: t('action_center.delete_confirm_desc'),
      okText: t('action_center.delete'),
      okButtonProps: { danger: true },
      cancelText: t('action_center.cancel'),
      onOk: () =>
        runBatch(
          { labelKey: 'action_center.delete', successKey: 'action_center.delete_success' },
          (item) => recordingActionApi.deleteActionItem(item),
          selectedItems,
        ),
    })
  }

  /**
   * 成果批量删除。
   *
   * 后端 `DELETE /api/actions/results/:id` 是软删（status=archived），列表默认
   * 排除已删项，且**没有恢复端点** —— 所以这里文案写「不可恢复」，菜单也不给
   * 「回收站 / 恢复」入口（与提议 / 行动的回收站语义不同）。
   */
  const batchDeleteResults = () => {
    if (selectedItems.length === 0) return
    Modal.confirm({
      title: t('action_center.result_delete_confirm_title'),
      content: t('action_center.result_delete_confirm_desc', { n: selectedItems.length }),
      okText: t('action_center.result_delete'),
      okButtonProps: { danger: true },
      cancelText: t('action_center.cancel'),
      onOk: () =>
        runBatch(
          {
            labelKey: 'action_center.result_delete',
            successKey: 'action_center.result_delete_success',
          },
          (item) => recordingActionApi.deleteActionItem(item),
          selectedItems,
        ),
    })
  }

  // ---- 表格 ----
  const inTrash = isTrashView(stage, statusKey)

  const columns: TableColumnsType<ActionItem> = [
    {
      title: t('action_center.col_title'),
      dataIndex: 'title',
      key: 'title',
      render: (value: string, record) => {
        const clickable = !!resolveItemTarget(record)
        // 不在这里绑 onClick：行的 onRow 已经负责跳转，再绑一次会触发两遍
        // （span 的点击会冒泡到行）。这里只负责光标与置灰样式。
        return (
          <Tooltip title={clickable ? undefined : t('action_center.no_source_tip')}>
            <span
              className={`truncate text-sm ${clickable ? 'cursor-pointer text-[#1D1E1F] hover:text-[#2563EB]' : 'text-[#9CA3AF]'}`}
            >
              {value || '--'}
            </span>
          </Tooltip>
        )
      },
    },
    {
      title: t('action_center.col_type'),
      dataIndex: 'type_label',
      key: 'type_label',
      width: 110,
      // 场景文案统一走 sceneLabel：后端 type_label 优先，缺失时按 wire 类型归一，
      // 不能直接甩原始 type（会显示 deep_research 这类下划线 key）。
      render: (value: string, record) => (
        <span className="truncate text-sm text-[#1D1E1F]">{sceneLabel(record.type, value)}</span>
      ),
    },
    {
      title: t('action_center.col_status'),
      dataIndex: 'progress_status',
      key: 'progress_status',
      width: 110,
      render: (value: string) => (
        <span className={`truncate text-sm ${statusTone(value)}`}>{statusLabel(value)}</span>
      ),
    },
    {
      title: t('action_center.col_source'),
      dataIndex: 'source_type',
      key: 'source_type',
      width: 90,
      render: (value: string) => (
        <span className="truncate text-sm text-[#1D1E1F]">{sourceTypeLabel(value)}</span>
      ),
    },
    {
      title: t('action_center.col_updated'),
      dataIndex: 'updated_time',
      key: 'updated_time',
      width: 160,
      render: (ts: number) => (
        <span className="truncate text-sm text-[#1D1E1F]">
          {ts ? getSimpleDateFormatString({ date: ts, format: 'YYYY-MM-DD hh:mm' }) : '--'}
        </span>
      ),
    },
    // 创建时间：成果是长期资产，创建时间比更新时间更有溯源价值
    ...(stage === 'result'
      ? [
          {
            title: t('action_center.col_created'),
            dataIndex: 'created_time',
            key: 'created_time',
            width: 160,
            render: (ts: number) => (
              <span className="truncate text-sm text-[#1D1E1F]">
                {ts ? getSimpleDateFormatString({ date: ts, format: 'YYYY-MM-DD hh:mm' }) : '--'}
              </span>
            ),
          } satisfies TableColumnsType<ActionItem>[number],
        ]
      : []),
    {
      title: t('action_center.col_actions'),
      key: 'actions',
      width: 90,
      align: 'right',
      render: (_: unknown, record) => {
        const clickable = !!resolveItemTarget(record)
        return (
          <div className="flex items-center gap-1 justify-end visible md:invisible md:group-hover:visible transition-colors">
            <Tooltip title={t('action_center.view')}>
              <Button
                type="text"
                size="small"
                icon={<EyeOutlined />}
                className="!text-[#2563EB]"
                disabled={!clickable}
                onClick={(e) => {
                  e.stopPropagation()
                  openItem(record)
                }}
              />
            </Tooltip>
          </div>
        )
      },
    },
  ]

  const statusOptions = statusOptionsFor(stage)
  // 三个阶段都支持多选：提议 / 行动走回收站语义，成果只有「删除」（软删不可恢复）
  const showBatch = true

  return (
    <div className="flex-1 min-w-0 h-full overflow-auto bg-white text-[#1D1E1F] px-8 pb-12 pt-7">
      <div className="action-content-container max-w-[1200px] mx-auto">
        <div className="action-title-area">
          <h1 className="flex items-center gap-2 text-2xl font-medium text-[#333332]">
            {/* 移动端/侧栏收起时主菜单唯一入口（组件内部自行判断显隐） */}
            <ExpandSidebarButton className="mr-1.5" />
            {pageTitle}
          </h1>
          <p className="mt-1 text-sm text-[#888994]">{pageDescription}</p>
        </div>

        {/* tabs 与筛选 / 批量操作同一行：tab 在左，工具栏靠右。 */}
        <div className="action-toolbar mt-5">
          <Tabs
            variant="segmented"
            className="action-stage-tabs"
            items={ACTION_STAGES.map((key) => ({
              key,
              label: (
                <span className="flex items-center gap-1.5">
                  {stageLabel(key)}
                  {counts && (
                    <span className="text-xs text-[#9CA3AF]">{counts[key] ?? 0}</span>
                  )}
                </span>
              ),
            }))}
            activeKey={stage}
            onChange={handleStageChange}
          />

          <div className="action-toolbar-actions">
            <div className="action-toolbar-filters">
              {/* 状态筛选：提议=未读/已读/回收站，行动=执行中/待验收/回收站。
                  成果不显示状态（只有「场景 + 时间」两个筛选，对齐 Flutter
                  result_asset_list.dart）。 */}
              {statusOptions.length > 0 && (
                <Dropdown
                  menu={{
                    items: [
                      { key: STATUS_ALL, label: t('action_center.status_all') },
                      ...statusOptions.map((option) => ({
                        key: option.key,
                        label: t(option.labelKey),
                      })),
                    ],
                    // 选中项打勾，避免用户看不出当前筛选
                    selectable: true,
                    selectedKeys: [statusKey ?? STATUS_ALL],
                    onClick: ({ key }) => handleStatusChange(key === STATUS_ALL ? null : key),
                  }}
                  trigger={['click']}
                >
                  <Button>
                    {statusKey
                      ? t(statusOptions.find((o) => o.key === statusKey)?.labelKey ?? statusKey)
                      : t('action_center.status_all')}{' '}
                    <DownOutlined />
                  </Button>
                </Dropdown>
              )}
              {/* 场景下拉恒定渲染：categories 为空（该阶段还没有数据）时只显示
                  「全部场景」。之前用 categories.length > 0 兜着，成果阶段没有
                  成果时整个筛选入口会消失，用户以为功能没做。 */}
              <Dropdown
                menu={{
                  items: [
                    // 「全部场景」直接放在下拉里，不再另设「清除场景」按钮
                    { key: SCENE_ALL, label: t('action_center.scene_all') },
                    ...categories.map((category) => ({
                      key: category.type,
                      // 场景文案走 sceneLabel：后端只给 wire 类型串（deep_research 等），
                      // 直接展示会露出下划线 key
                      label: `${sceneLabel(category.type)}（${category.count}）`,
                    })),
                  ],
                  selectable: true,
                  selectedKeys: [typeKey ?? SCENE_ALL],
                  onClick: ({ key }) => handleTypeChange(key === SCENE_ALL ? '' : key),
                }}
                trigger={['click']}
              >
                <Button>
                  {typeKey ? sceneLabel(typeKey) : t('action_center.scene_all')} <DownOutlined />
                </Button>
              </Dropdown>
              {/* 时间筛选只在成果阶段出现：提议 / 行动没有排序需求，且统一
                  事项接口不支持 sort_by（只有 /api/actions/results 支持）。 */}
              {stage === 'result' && (
                <Dropdown
                  menu={{
                    items: RESULT_SORT_OPTIONS.map((option) => ({
                      key: option.key,
                      label: t(option.labelKey),
                    })),
                    selectable: true,
                    selectedKeys: [sortBy],
                    onClick: ({ key }) => {
                      setSortBy(key as ActionResultSortBy)
                      setCurrentPage(1)
                      resetSelection()
                    },
                  }}
                  trigger={['click']}
                >
                  <Button>
                    {t(
                      RESULT_SORT_OPTIONS.find((o) => o.key === sortBy)?.labelKey ??
                        'action_center.sort_created_time',
                    )}{' '}
                    <DownOutlined />
                  </Button>
                </Dropdown>
              )}
            </div>

            {showBatch && (
              <Space.Compact>
                <Button>
                  {t('action_center.selected_prefix')}{' '}
                  <span className="font-medium text-[#2563EB]">{selectedIds.length}</span>{' '}
                  {t('action_center.selected_suffix')}
                </Button>
                <Dropdown
                  placement="bottomRight"
                  disabled={selectedIds.length === 0 || batchBusy}
                  menu={{
                    items:
                      stage === 'result'
                        ? [
                            {
                              key: 'result-delete',
                              label: t('action_center.result_delete'),
                              danger: true,
                              onClick: batchDeleteResults,
                            },
                          ]
                        : inTrash
                          ? [
                              { key: 'restore', label: t('action_center.restore'), onClick: batchRestore },
                              { key: 'delete', label: t('action_center.delete'), danger: true, onClick: batchDelete },
                            ]
                          : [{ key: 'trash', label: t('action_center.trash'), danger: true, onClick: batchTrash }],
                  }}
                >
                  <Button loading={batchBusy}>
                    {t('action_center.batch_action')} <DownOutlined />
                  </Button>
                </Dropdown>
              </Space.Compact>
            )}
          </div>
        </div>

        <section className="bg-white mt-4 p-5 rounded-2xl border border-[#e2e8f0] overflow-hidden shadow-sm">
          {loadError ? (
            // 失败与空态必须视觉可分：只弹 toast 然后留一张空表，用户分不清
            // 是「没数据」还是「挂了」。
            <div className="flex flex-col items-center justify-center gap-3 py-16">
              <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={loadError} />
              <Button onClick={() => void loadItems()}>{t('action_center.reload')}</Button>
            </div>
          ) : (
            <Table
              dataSource={items}
              columns={columns}
              rowKey="item_id"
              scroll={{ x: 900 }}
              rowSelection={
                showBatch
                  ? {
                      selectedRowKeys: selectedIds,
                      onChange: (keys) => setSelectedIds(keys as Array<string | number>),
                    }
                  : undefined
              }
              loading={loading}
              pagination={{
                total,
                pageSize,
                current: currentPage,
                showSizeChanger: true,
                showTotal: (count) => t('action_center.total', { n: count }),
                onChange: (page, size) => {
                  // pageSize 变化时回到第一页，避免 offset 越界拿到空列表。
                  setPageSize(size)
                  setCurrentPage(size === pageSize ? page : 1)
                  resetSelection()
                },
              }}
              onRow={(record) => {
                const clickable = !!resolveItemTarget(record)
                return {
                  onClick: () => clickable && openItem(record),
                  className: clickable
                    ? 'group hover:bg-[#f8fafc] transition-colors cursor-pointer'
                    : 'group',
                }
              }}
              locale={{
                emptyText: (
                  <Empty
                    image={Empty.PRESENTED_IMAGE_SIMPLE}
                    description={t('action_center.empty', { stage: stageLabel(stage) })}
                  />
                ),
              }}
            />
          )}
        </section>
      </div>
    </div>
  )
}

export default RecordingActionView
