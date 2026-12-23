import { FilterOutlined, PlusOutlined, SearchOutlined } from '@ant-design/icons'
import { SvgIcon } from '@km/shared-components-react'
import { Button, Dropdown, Empty, Input, Modal, message, Spin, Typography } from 'antd'
import { useCallback, useEffect, useRef, useState } from 'react'
import {
  type ResearchPendingAction,
  type ResearchRun,
  type ResearchTask,
  researchApi
} from '@/api/modules/research'
import { ResponsiveSidebar } from '@/components/Layout/ResponsiveSidebar'
import { MoreDropdown } from '@/components/MoreDropdown'
import { t } from '@/locales'
import { ResearchConversationPanel } from './components/ResearchConversationPanel'
import { ResearchPendingActionsCard } from './components/ResearchPendingActionsCard'
import { ResearchTaskDrawer } from './components/ResearchTaskDrawer'
import {
  getResearchFailureMessage,
  getResearchNextRunLabel,
  getResearchTriggerBadge,
  parseResearchObject
} from './utils'

const EXAMPLE_KEYS = ['competitor', 'policy', 'release', 'customer', 'technology', 'price'] as const
const RUN_PENDING_STATUSES = ['queued', 'running']

const getFullEndpoint = (endpoint: string): string => {
  const trimmed = endpoint.trim()
  if (!trimmed || trimmed === 'undefined' || trimmed === 'null') return ''
  return `${window.location.origin}${trimmed}`
}

const resolveTriggerEndpoint = (
  task: ResearchTask,
  inboundWebhooks: { hook_key: string; bound_task_id?: string; endpoint: string }[]
): string => {
  const config = parseResearchObject(task.trigger_config)
  const direct = typeof config.endpoint === 'string' ? config.endpoint.trim() : ''
  if (direct && direct !== 'undefined' && direct !== 'null') return direct
  const key = config.webhook_key ?? config.binding_key
  const byKey =
    typeof key === 'string' ? inboundWebhooks.find((hook) => hook.hook_key === key) : undefined
  if (byKey?.endpoint) return byKey.endpoint
  const byTask = inboundWebhooks.find((hook) => hook.bound_task_id === task.task_id)
  return byTask?.endpoint || ''
}

const copyText = async (text: string): Promise<void> => {
  try {
    await navigator.clipboard.writeText(text)
    message.success(t('action.copy_success'))
  } catch {
    message.error(t('action.copy_failed'))
  }
}

export const ResearchCenterView = () => {
  const [tasks, setTasks] = useState<ResearchTask[]>([])
  const [count, setCount] = useState(0)
  const [loading, setLoading] = useState(true)
  const [page, setPage] = useState(1)
  const [pageSize, setPageSize] = useState(20)
  const [statusFilter, setStatusFilter] = useState<string>('all')
  const [keyword, setKeyword] = useState('')
  const [selectedTaskId, setSelectedTaskId] = useState<string>()
  const [drawerOpen, setDrawerOpen] = useState(false)
  const [editingTask, setEditingTask] = useState<ResearchTask | undefined>()
  const [initialDescription, setInitialDescription] = useState<string>()
  const [actionTaskId, setActionTaskId] = useState<string>()
  const [latestRun, setLatestRun] = useState<{
    taskId: string
    run?: ResearchRun
    loadFailed?: boolean
  }>()
  const [latestRunLoading, setLatestRunLoading] = useState(false)
  const [pendingQuestion, setPendingQuestion] = useState<{ taskId: string; question: string }>()
  const [inboundWebhooks, setInboundWebhooks] = useState<
    { hook_key: string; bound_task_id?: string; endpoint: string }[]
  >([])
  const [pendingActions, setPendingActions] = useState<ResearchPendingAction[]>([])
  const [pendingActionsBusy, setPendingActionsBusy] = useState(false)
  const loadSequence = useRef(0)
  // 「立即执行」会主动切选中任务，标记这次切换以让下方 effect 跳过清理/重拉，保留乐观消息。
  const runInitiatedTaskRef = useRef<string>()

  const fetchLatestRun = async (taskId: string): Promise<ResearchRun | undefined> => {
    const result = await researchApi.listRuns(taskId, { offset: 0, limit: 1 })
    return result.items?.[0]
  }

  const loadLatestRun = useCallback(async (taskId: string): Promise<void> => {
    const sequence = ++loadSequence.current
    setLatestRunLoading(true)
    // 刷新时保留上一条 run，避免右栏对话在拉取新 run 期间闪成 Spin/空态。
    try {
      const run = await fetchLatestRun(taskId)
      if (sequence !== loadSequence.current) return
      setLatestRun({ taskId, run })
    } catch {
      if (sequence === loadSequence.current) setLatestRun({ taskId, loadFailed: true })
    } finally {
      if (sequence === loadSequence.current) setLatestRunLoading(false)
    }
  }, [])

  // 刚入队的 run 还没有 agent_run_id / conversation_id（会话在 executeRun 时才创建），轮询到出现为止。
  const watchQueuedRun = async (taskId: string, sequence: number): Promise<void> => {
    for (let attempt = 0; attempt < 30; attempt += 1) {
      if (sequence !== loadSequence.current) return
      const run = await fetchLatestRun(taskId)
      if (sequence !== loadSequence.current) return
      setLatestRun({ taskId, run })
      if (
        !run ||
        run.agent_run_id ||
        run.conversation_id ||
        !RUN_PENDING_STATUSES.includes(run.status)
      )
        return
      await new Promise((resolve) => {
        window.setTimeout(resolve, 2000)
      })
    }
  }

  const loadTasks = useCallback(async (): Promise<void> => {
    try {
      const result = await researchApi.listTasks({
        offset: (page - 1) * pageSize,
        limit: pageSize,
        ...(statusFilter === 'active' || statusFilter === 'paused' ? { status: statusFilter } : {})
      })
      setTasks(result.items ?? [])
      setCount(result.count ?? 0)
      if (result.items?.[0]) setSelectedTaskId((current) => current || result.items[0].task_id)
    } catch {
      message.error(t('research.load_tasks_failed'))
    }
  }, [page, pageSize, statusFilter])

  const initialLoad = useRef(true)

  const loadPendingActions = useCallback(async () => {
    try {
      setPendingActions(await researchApi.listPendingActions())
    } catch {
      // 待确认建议加载失败不影响任务中心主流程。
    }
  }, [])

  useEffect(() => {
    void loadPendingActions()
  }, [loadPendingActions])

  useEffect(() => {
    researchApi
      .listInboundWebhooks?.()
      .then((hooks) => setInboundWebhooks(hooks ?? []))
      .catch(() => setInboundWebhooks([]))
  }, [])

  const decidePendingAction = async (id: string, confirm: boolean): Promise<void> => {
    setPendingActionsBusy(true)
    try {
      if (confirm) await researchApi.confirmPendingAction(id)
      else await researchApi.ignorePendingAction(id)
      await loadPendingActions()
    } catch {
      void message.error(t('research.pending_action_failed'))
    } finally {
      setPendingActionsBusy(false)
    }
  }

  useEffect(() => {
    // 只有首次挂载显示整列 Spin；刷新/分页/立即运行都保留旧内容，避免白屏。
    if (initialLoad.current) {
      setLoading(true)
      void loadTasks().finally(() => {
        setLoading(false)
        initialLoad.current = false
      })
    } else {
      void loadTasks()
    }
  }, [loadTasks])

  const handleOpenCreate = (description = ''): void => {
    setEditingTask(undefined)
    setInitialDescription(description)
    setDrawerOpen(true)
  }

  const handleEdit = (task: ResearchTask): void => {
    setEditingTask(task)
    setDrawerOpen(true)
  }

  const handleRunNow = async (task: ResearchTask): Promise<void> => {
    setActionTaskId(task.task_id)
    try {
      const run = await researchApi.runTask(task.task_id)
      // 立即用返回的 run 渲染对话面板（此时还没有会话号），并显示任务说明乐观消息，全程不闪。
      // 同时对被执行的任务切选中，否则右栏 selectedRun 因任务不匹配为空、看起来像断了。
      runInitiatedTaskRef.current = task.task_id
      setSelectedTaskId(task.task_id)
      setPendingQuestion({ taskId: task.task_id, question: task.description || task.name })
      setLatestRun({ taskId: task.task_id, run })
      void loadTasks()
      // 轮询期间面板展示已入队的 run，而不是 loading 转圈；用户切走任务时靠 loadSequence 停掉轮询。
      void watchQueuedRun(task.task_id, loadSequence.current)
    } catch {
      message.error(t('research.run_failed'))
    } finally {
      setActionTaskId(undefined)
    }
  }

  const handlePauseResume = async (task: ResearchTask): Promise<void> => {
    setActionTaskId(task.task_id)
    try {
      if (task.status === 'active') {
        await researchApi.pauseTask(task.task_id)
        message.success(t('research.pause_success'))
      } else {
        await researchApi.resumeTask(task.task_id)
        message.success(t('research.resume_success'))
      }
      await loadTasks()
    } catch {
      message.error(t('research.status_update_failed'))
    } finally {
      setActionTaskId(undefined)
    }
  }

  const handleDelete = (task: ResearchTask): void => {
    Modal.confirm({
      title: t('research.delete_confirm_title'),
      content: t('research.delete_confirm_content'),
      okText: t('research.delete'),
      okButtonProps: { danger: true },
      cancelText: t('action.cancel'),
      onOk: async () => {
        try {
          await researchApi.deleteTask(task.task_id)
          message.success(t('research.delete_success'))
          if (selectedTaskId === task.task_id) setSelectedTaskId(undefined)
          await loadTasks()
        } catch {
          message.error(t('research.delete_failed'))
        }
      }
    })
  }

  const visibleTasks = tasks.filter((task) => {
    const matchesKeyword = `${task.name} ${task.description}`
      .toLowerCase()
      .includes(keyword.toLowerCase())
    const matchesFilter =
      statusFilter === 'all' ||
      (statusFilter === 'failed' ? task.last_run_status === 'failed' : task.status === statusFilter)
    return matchesKeyword && matchesFilter && task.status !== 'deleted'
  })
  const selectedTask = visibleTasks.find((task) => task.task_id === selectedTaskId)
  const webhookEndpoint = selectedTask
    ? getFullEndpoint(resolveTriggerEndpoint(selectedTask, inboundWebhooks))
    : ''
  const selectedRun =
    selectedTask && latestRun?.taskId === selectedTask.task_id ? latestRun.run : undefined
  const selectedLoadFailed =
    selectedTask && latestRun?.taskId === selectedTask.task_id ? latestRun.loadFailed : false
  const selectedFailureMessage =
    selectedRun?.error_code || selectedRun?.error_message
      ? getResearchFailureMessage(
          selectedRun.error_code,
          selectedRun.error_message,
          Math.max(0, selectedRun.attempt - 1)
        )
      : undefined
  // 仅当乐观消息属于当前选中任务时才传给面板，切走任务自然不显示。
  const selectedPendingQuestion =
    pendingQuestion && pendingQuestion.taskId === selectedTask?.task_id
      ? pendingQuestion.question
      : undefined

  useEffect(() => {
    // 「立即执行」发起的选中切换：乐观消息与新 run 已在 handleRunNow 里设好，跳过清理/重拉。
    if (runInitiatedTaskRef.current === selectedTask?.task_id) {
      runInitiatedTaskRef.current = undefined
      return
    }
    setPendingQuestion(undefined)
    if (selectedTask?.task_id) void loadLatestRun(selectedTask.task_id)
    else {
      loadSequence.current += 1
      setLatestRun(undefined)
      setLatestRunLoading(false)
    }
  }, [selectedTask?.task_id, loadLatestRun])

  // 任务条目对齐 agent 条目：圆角方形头像 + 标题 + 副标 + hover 显形的更多菜单。
  const renderTask = (task: ResearchTask, onSelect?: () => void) => (
    <div
      key={task.task_id}
      data-testid="research-task-item"
      className={`group relative flex cursor-pointer items-center gap-2 rounded-lg p-3 transition-all duration-300 ${selectedTaskId === task.task_id ? 'bg-[#F0F5FF]' : 'hover:bg-[#F5F6F7]'}`}
    >
      <button
        type="button"
        className="min-w-0 flex-1 text-left"
        onClick={() => {
          setSelectedTaskId(task.task_id)
          onSelect?.()
        }}
      >
        <div className="flex items-center gap-2">
          <Typography.Text
            ellipsis={{ tooltip: task.name || task.description }}
            className="min-w-0 text-sm font-medium text-primary"
          >
            {task.name || task.description}
          </Typography.Text>
          {task.last_run_status === 'failed' ? (
            <span
              className="size-1.5 flex-none rounded-full bg-[var(--color-error)]"
              title={t('research.filter_failed')}
            />
          ) : null}
        </div>
        <Typography.Text
          ellipsis={{ tooltip: getResearchTriggerBadge(task) || getResearchNextRunLabel(task) }}
          className="mt-0.5 block text-[13px] text-placeholder"
        >
          {getResearchTriggerBadge(task) || getResearchNextRunLabel(task)}
        </Typography.Text>
      </button>
      <div
        className="absolute right-3 top-1/2 -translate-y-1/2 rounded bg-white opacity-0 transition-opacity group-hover:opacity-100"
        onClick={(e) => e.stopPropagation()}
      >
        <MoreDropdown
          size="24px"
          icon="more-h"
          iconSize={14}
          backgroundColor="#ffffff"
          tooltip={t('action.more')}
          items={[
            { key: 'run', icon: 'play-one', label: t('research.run_now') },
            { key: 'edit', icon: 'edit', label: t('research.edit_task') },
            {
              key: 'toggle',
              icon: task.status === 'active' ? 'pause' : 'refresh',
              label:
                task.status === 'active'
                  ? t('research.pause')
                  : task.status === 'completed'
                    ? t('research.reopen')
                    : t('research.resume')
            },
            { key: 'delete', icon: 'delete', label: t('research.delete'), danger: true }
          ]}
          onCommand={(key) => {
            if (key === 'run') void handleRunNow(task)
            if (key === 'edit') handleEdit(task)
            if (key === 'toggle') void handlePauseResume(task)
            if (key === 'delete') handleDelete(task)
          }}
          destroyOnHidden
        />
      </div>
    </div>
  )

  return (
    <div className="flex h-full min-h-0 w-full min-w-0 bg-white">
      <ResponsiveSidebar width={280} className="border-r border-[#E6E6E6]">
        {({ close }) => (
          <>
            <div className="flex-none px-3 pb-2 pt-4">
              <div className="flex h-10 items-center">
                <h2 className="text-sm text-primary">{t('research.title')}</h2>
              </div>
              <Button
                type="primary"
                block
                icon={<PlusOutlined />}
                onClick={() => handleOpenCreate()}
              >
                {t('research.create_task')}
              </Button>
              <Input
                allowClear
                className="mt-2"
                prefix={<SearchOutlined className="text-placeholder" />}
                placeholder={t('research.search_tasks')}
                value={keyword}
                onChange={(event) => setKeyword(event.target.value)}
              />
              <div className="mt-2 flex items-center justify-between">
                <span className="text-[13px] text-secondary">{t('research.status')}</span>
                <Dropdown
                  menu={{
                    selectedKeys: [statusFilter],
                    items: [
                      { key: 'all', label: t('research.filter_all') },
                      { key: 'active', label: t('research.status_active') },
                      { key: 'paused', label: t('research.status_paused') },
                      { key: 'completed', label: t('research.status_completed') },
                      { key: 'failed', label: t('research.filter_failed') }
                    ],
                    onClick: ({ key }) => setStatusFilter(key)
                  }}
                  trigger={['click']}
                  placement="bottomLeft"
                >
                  <div className="flex size-5 cursor-pointer items-center justify-center rounded text-secondary hover:border">
                    <FilterOutlined />
                  </div>
                </Dropdown>
              </div>
            </div>
            <div className="min-h-0 flex-1 overflow-y-auto px-3 pb-4">
              {loading ? (
                <div className="p-4">
                  <Empty description={t('common.loading')} />
                </div>
              ) : visibleTasks.length === 0 ? (
                <Empty className="mt-8" description={t('research.empty_tasks')} />
              ) : (
                <>
                  {(['active', 'paused', 'completed'] as const).map((group) => {
                    const groupTasks = visibleTasks
                      .filter((task) => task.status === group)
                      .sort((a, b) => a.next_run_at - b.next_run_at)
                    if (groupTasks.length === 0) return null
                    return (
                      <div key={group}>
                        <div className="px-3 pb-1 pt-3 text-[13px] text-placeholder">
                          {t(`research.status_${group}`)}
                        </div>
                        {groupTasks.map((task) => renderTask(task, close))}
                      </div>
                    )
                  })}
                </>
              )}
            </div>
            {count > pageSize ? (
              <div className="flex flex-none items-center justify-between border-t border-[#E6E6E6] px-3 py-2">
                <Button disabled={page <= 1} onClick={() => setPage((value) => value - 1)}>
                  ‹
                </Button>
                <Typography.Text>{page}</Typography.Text>
                <Button
                  disabled={page * pageSize >= count}
                  onClick={() => setPage((value) => value + 1)}
                >
                  ›
                </Button>
              </div>
            ) : null}
          </>
        )}
      </ResponsiveSidebar>

      <main className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden">
        <ResearchPendingActionsCard
          actions={pendingActions}
          busy={pendingActionsBusy}
          onConfirm={(id) => void decidePendingAction(id, true)}
          onIgnore={(id) => void decidePendingAction(id, false)}
        />
        {loading ? (
          <div className="flex h-full items-center justify-center">
            <Spin size="large" />
          </div>
        ) : selectedTask ? (
          <>
            <header className="w-full min-w-0 flex-none border-b border-[#E6E6E6] bg-white">
              <div className="flex min-w-0 items-center gap-3 px-6 py-3">
                <div className="flex size-9 flex-none items-center justify-center rounded-lg bg-[#EBF1FF] text-[#2563EB]">
                  <SvgIcon name="agent" size={18} />
                </div>
                <div className="min-w-0 flex-1">
                  <h3
                    className="line-clamp-1 text-base font-medium text-primary"
                    title={selectedTask.name || selectedTask.description}
                  >
                    {selectedTask.name || selectedTask.description.slice(0, 20)}
                  </h3>
                  <p className="line-clamp-1 truncate text-[13px] text-placeholder">
                    {getResearchTriggerBadge(selectedTask) || getResearchNextRunLabel(selectedTask)}
                  </p>
                  {selectedTask.trigger_source === 'webhook' && webhookEndpoint ? (
                    <div className="mt-0.5 flex min-w-0 items-center gap-1.5 text-[13px] text-placeholder">
                      <span className="flex-none whitespace-nowrap">
                        {t('research.webhook_receive_url')}
                      </span>
                      <span
                        className="min-w-0 overflow-x-auto whitespace-nowrap font-mono [scrollbar-width:none] [&::-webkit-scrollbar]:hidden"
                        title={webhookEndpoint}
                      >
                        {webhookEndpoint}
                      </span>
                      <button
                        type="button"
                        className="flex-none whitespace-nowrap text-[#2563EB] hover:underline"
                        onClick={() => copyText(webhookEndpoint)}
                      >
                        {t('action.copy')}
                      </button>
                    </div>
                  ) : null}
                </div>
              </div>
            </header>
            <div className="min-h-0 min-w-0 flex-1">
              {latestRunLoading && !selectedRun ? (
                <div className="flex h-full items-center justify-center">
                  <Spin size="large" />
                </div>
              ) : selectedLoadFailed ? (
                <div className="flex h-full items-center justify-center p-6">
                  <Empty description={t('research.report_load_failed')} />
                </div>
              ) : selectedRun ? (
                <ResearchConversationPanel
                  reportId={selectedRun.report_id || undefined}
                  conversationId={String(selectedRun.conversation_id || '')}
                  failureMessage={selectedFailureMessage}
                  pendingQuestion={selectedPendingQuestion}
                />
              ) : (
                <div className="flex h-full items-center justify-center p-6">
                  <Empty
                    description={
                      selectedTask.trigger_source === 'schedule' || !selectedTask.trigger_source
                        ? t('research.task_first_run_message', {
                            time: getResearchNextRunLabel(selectedTask)
                          })
                        : t('research.task_first_run_event')
                    }
                  />
                </div>
              )}
            </div>
          </>
        ) : (
          <div className="flex min-h-0 flex-1 items-center justify-center px-6 py-16">
            <div className="w-full max-w-3xl text-center">
              <h2 className="text-xl font-medium text-primary">{t('research.arrange_tasks')}</h2>
              <p className="mx-auto mt-2 max-w-xl text-[13px] text-[#6b7280]">
                {t('research.subtitle')}
              </p>
              <div className="mt-8 grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3">
                {EXAMPLE_KEYS.map((key) => (
                  <div
                    key={key}
                    className="cursor-pointer rounded-lg border border-[#E6E6E6] bg-white px-4 py-3 text-left transition-colors duration-200 hover:border-[#C9CDD4]"
                    onClick={() => handleOpenCreate(t(`research.example_description_${key}`))}
                  >
                    <h3 className="text-sm font-medium text-primary">
                      {t(`research.example_${key}`)}
                    </h3>
                  </div>
                ))}
              </div>
            </div>
          </div>
        )}
      </main>

      <ResearchTaskDrawer
        open={drawerOpen}
        task={editingTask}
        initialDescription={initialDescription}
        onClose={() => setDrawerOpen(false)}
        onSaved={(taskId) => {
          if (taskId) setSelectedTaskId(taskId)
          if (page !== 1) setPage(1)
          else void loadTasks()
        }}
      />
    </div>
  )
}
