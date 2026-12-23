import { t } from '@/locales'
import type {
  ActionItem,
  ActionResultAsset,
  ActionResultSortBy,
} from '@/api/modules/recording/action'

/**
 * 行动页三个业务阶段（与统一事项接口的 `stage` 参数同值）。
 * 顺序对齐 Flutter 行动中心顶栏：提议 → 行动 → 成果。
 */
export type ActionStage = 'proposal' | 'action' | 'result'

export const ACTION_STAGES: ActionStage[] = ['proposal', 'action', 'result']

const STAGE_KEYS: Record<ActionStage, string> = {
  proposal: 'action_center.stage_proposal',
  action: 'action_center.stage_action',
  result: 'action_center.stage_result',
}

export function stageLabel(stage: ActionStage): string {
  return t(STAGE_KEYS[stage])
}

/**
 * 场景（opportunity_type）→ 展示文案。
 *
 * 词表与归一规则对齐 Flutter `ActionCategory.fromWire`（KM-Record
 * lib/models/action_item.dart）：同一个业务类型在不同接口叫法不同
 * （机会侧 `sop` / 成果侧 `policy` / 旧数据 `research` / `solution` /
 * `calculation`），统一收敛到 5 个类别，避免同一场景在提议 / 行动 / 成果
 * 三处文案不一致。
 *
 * 解析链（与 Flutter `wireLabel` 一致）：
 * 1. 后端 `type_label` 非空且不含下划线 → 直接用（服务端文案优先）；
 * 2. 已识别的 wire 类型 → 类别标签；
 * 3. 未识别但非空 → 原样展示（后端新增类型不编造类别名）；
 * 4. 空 → `custom`（日常行动）。
 */
type SceneCategory = 'deep_research' | 'proposal' | 'analysis' | 'policy' | 'custom'

const SCENE_ALIASES: Record<string, SceneCategory> = {
  deep_research: 'deep_research',
  research: 'deep_research',
  // 成果侧的历史 `document` 是深度研究产物（与机会侧 document_generation 不同词表）
  document: 'deep_research',
  proposal: 'proposal',
  solution: 'proposal',
  document_generation: 'proposal',
  analysis: 'analysis',
  calculation: 'analysis',
  policy: 'policy',
  sop: 'policy',
  custom: 'custom',
}

const SCENE_LABEL_KEYS: Record<SceneCategory, string> = {
  deep_research: 'action_center.type_deep_research',
  proposal: 'action_center.type_proposal',
  analysis: 'action_center.type_analysis',
  policy: 'action_center.type_policy',
  custom: 'action_center.type_custom',
}

/** wire 类型串 → 归一后的类别。未识别一律归 custom（与 Flutter 一致）。 */
export function sceneCategoryOf(type?: string | null): SceneCategory {
  const normalized = type?.trim().toLowerCase()
  if (!normalized) return 'custom'
  return SCENE_ALIASES[normalized] ?? 'custom'
}

/**
 * 场景展示文案。
 * @param type 后端 wire 类型串（如 `deep_research` / `sop`）
 * @param backendLabel 后端 `type_label`；有效时优先于本地映射
 */
export function sceneLabel(type?: string | null, backendLabel?: string | null): string {
  const backend = backendLabel?.trim() ?? ''
  const normalized = type?.trim() ?? ''
  // 服务端文案优先；但含下划线、或与 wire 串本身相同（后端没翻译过）时
  // 退回本地映射 —— 否则界面上还是露出 deep_research / analysis 这类 key。
  if (
    backend &&
    !backend.includes('_') &&
    backend.toLowerCase() !== normalized.toLowerCase()
  ) {
    return backend
  }
  const category = sceneCategoryOf(normalized)
  // 未识别的非空类型原样展示，不冒充「日常行动」。
  if (category === 'custom' && normalized && normalized.toLowerCase() !== 'custom') {
    return normalized
  }
  return t(SCENE_LABEL_KEYS[category])
}

/**
 * 列表状态文案。
 *
 * 后端 `progress_status` 是各阶段自己的生命周期值（提议=机会状态，行动=Action
 * 业务状态，成果=成果状态），词表不完全重合，因此按原值直接映射；未命中的
 * 值**原样展示**而不是回落成某个猜测的文案 —— 后端新增状态时前端不该编造。
 */
const STATUS_KEYS: Record<string, string> = {
  // 提议（ActionOpportunityStatus）
  candidate: 'action_center.status_candidate',
  planning: 'action_center.status_planning',
  awaiting_confirmation: 'action_center.status_awaiting_confirmation',
  linked: 'action_center.status_linked',
  dismissed: 'action_center.status_dismissed',
  read: 'action_center.status_read',
  unread: 'action_center.status_unread',
  // 行动（ActionBusinessStatus / ActionLifecycleStatus）
  draft: 'action_center.status_draft',
  ready_to_confirm: 'action_center.status_ready_to_confirm',
  confirmed: 'action_center.status_confirmed',
  executing: 'action_center.status_executing',
  running: 'action_center.status_running',
  awaiting_review: 'action_center.status_awaiting_review',
  needs_attention: 'action_center.status_needs_attention',
  accepted: 'action_center.status_accepted',
  completed: 'action_center.status_completed',
  superseded: 'action_center.status_superseded',
  // 成果（ActionResultAsset.status）
  active: 'action_center.status_active',
  archived: 'action_center.status_archived',
}

export function statusLabel(status: string): string {
  const key = STATUS_KEYS[status]
  return key ? t(key) : status || '--'
}

/** 状态列的配色：仅对"需要注意 / 已完成"这类语义给色调，其余走中性灰。 */
export function statusTone(status: string): string {
  switch (status) {
    case 'awaiting_review':
      return 'text-[#D97706]'
    case 'needs_attention':
      return 'text-[#DC2626]'
    case 'executing':
    case 'running':
      return 'text-[#2563EB]'
    case 'accepted':
    case 'completed':
      return 'text-[#059669]'
    default:
      return 'text-[#1D1E1F]'
  }
}

/** 来源类型文案（后端 source_type 原值 → 文案）。未命中原样展示。 */
const SOURCE_TYPE_KEYS: Record<string, string> = {
  insight: 'action_center.source_insight',
  meeting: 'action_center.source_meeting',
  conversation: 'action_center.source_conversation',
  result: 'action_center.source_result',
  manual: 'action_center.source_manual',
}

export function sourceTypeLabel(sourceType: string): string {
  const key = SOURCE_TYPE_KEYS[sourceType]
  return key ? t(key) : sourceType || '--'
}

/**
 * 各阶段的「状态」筛选项。
 *
 * - 提议：未读 / 已读 / 回收站 —— 走 `read` + `trashed` 参数；
 * - 行动：执行中 / 待验收 / 回收站 —— 走 `status` + `trashed` 参数。
 *   后端是否支持逗号分隔的多值没有验证过，这里**只发单值**，
 *   需要"需要处理"的方案从卡片状态列看，不另开筛选位；
 * - 成果：**没有状态筛选**。成果用「场景 + 时间」两个筛选（对齐 Flutter
 *   result_asset_list.dart）：后端 `DELETE` 是软删（archived）、列表默认已
 *   排除且无恢复端点，给状态筛选只会出现空列表。
 */
export type StatusFilterOption = {
  key: string
  labelKey: string
}

export const PROPOSAL_STATUS_OPTIONS: StatusFilterOption[] = [
  { key: 'unread', labelKey: 'action_center.filter_unread' },
  { key: 'read', labelKey: 'action_center.filter_read' },
  { key: 'trash', labelKey: 'action_center.filter_trash' },
]

export const ACTION_STATUS_OPTIONS: StatusFilterOption[] = [
  { key: 'running', labelKey: 'action_center.filter_running' },
  { key: 'pending_review', labelKey: 'action_center.filter_pending_review' },
  { key: 'trash', labelKey: 'action_center.filter_trash' },
]

export function statusOptionsFor(stage: ActionStage): StatusFilterOption[] {
  if (stage === 'proposal') return PROPOSAL_STATUS_OPTIONS
  if (stage === 'action') return ACTION_STATUS_OPTIONS
  // 成果没有状态筛选：见上方注释
  return []
}

/** 成果「时间」筛选选项：服务端排序白名单，只有这两个值。 */
export type SortByOption = {
  key: ActionResultSortBy
  labelKey: string
}

export const RESULT_SORT_OPTIONS: SortByOption[] = [
  { key: 'created_time', labelKey: 'action_center.sort_created_time' },
  { key: 'updated_time', labelKey: 'action_center.sort_updated_time' },
]

/** 当前 tab 是否处于「回收站」视图（决定批量按钮是 恢复/彻底删除 还是 移入回收站）。 */
export function isTrashView(stage: ActionStage, statusKey: string | null): boolean {
  return stage !== 'result' && statusKey === 'trash'
}



/** 把状态筛选 key 翻译成统一事项接口的查询参数。 */
export function buildStatusParams(
  stage: ActionStage,
  statusKey: string | null,
): { read?: 'read' | 'unread'; status?: string; trashed?: boolean } {
  if (!statusKey) return {}
  if (statusKey === 'trash') return { trashed: true }
  if (stage === 'proposal') return { read: statusKey as 'read' | 'unread' }
  // 行动 / 成果都用 status 过滤（成果：active / archived）
  return { status: statusKey }
}

/**
 * 成果专用接口（`/api/actions/results`）的行 → 表格统一行形状。
 *
 * 为什么成果不走统一事项接口：`/api/actions/items` 不支持 `sort_by`，
 * 而成果需要按创建 / 更新时间排序（见后端 controller/action_item.go 的 filter
 * 与 model.NormalizeActionResultAssetSortBy）。两个接口返回不同结构，这里把
 * 成果适配成 ActionItem 形状，表格与点击逻辑就能共用一套。
 */
export function actionItemFromResultAsset(asset: ActionResultAsset): ActionItem {
  return {
    item_id: asset.result_asset_id,
    opportunity_id: asset.opportunity_id,
    title: asset.title,
    type: asset.result_type,
    // 成果没有 type_label：交给 sceneLabel 按 wire 类型归一
    type_label: '',
    stage: 'result',
    progress_status: asset.status,
    is_read: true,
    is_trashed: asset.status === 'archived',
    source_type: asset.source_links?.[0]?.source_type ?? '',
    // ActionSourceLink 没有 source_id；来源跳转只用 source_meeting_id
    source_id: '',
    source_insight_id: asset.source_insight_id,
    source_meeting_id: asset.source_meeting_id,
    plan_id: asset.plan_id,
    action_id: asset.action_id,
    run_id: asset.run_id,
    result_asset_id: asset.result_asset_id,
    created_time: asset.created_time,
    updated_time: asset.updated_time,
  }
}

/**
 * 行的「查看」跳转目标：Flutter 站内路径 + 查询参数。
 *
 * 全部三个阶段都能**精确落到这一条**：
 * - 提议 / 行动：`/?tab=action&sub=<stage>&item_id=<id>&_t=<nonce>` ——
 *   Flutter 首页解析深链后由 ActionScreen 按 id 单条读取再打开对应抽屉。
 *   此前借道 `/recording/detail/:fileId?action_items=<stage>`，打开的是「该录音
 *   该阶段的事项列表」，语义错位，已废弃。
 * - 成果：独立详情路由 `/action/result/:resultAssetId`，不需要查询参数。
 *
 * 返回 null 表示该行缺少跳转所需字段（成果缺 result_asset_id / 提议行动缺
 * item_id），调用方应禁用点击而不是拼一个坏 URL。
 *
 * 注意：提议 / 行动用 `item_id`（稳定业务事项 ID），不是 source_meeting_id
 * —— 后者在非录音来源（conversation / manual）时为空，而 item_id 恒有值。
 */
export type ItemTarget = {
  path: string
  params: Record<string, string | number>
}

export function resolveItemTarget(item: ActionItem): ItemTarget | null {
  if (item.stage === 'result') {
    if (!item.result_asset_id) return null
    return { path: `/action/result/${item.result_asset_id}`, params: {} }
  }
  if (!item.item_id) return null
  return {
    path: '/',
    params: {
      tab: 'action',
      sub: item.stage,
      item_id: item.item_id,
      // Flutter 靠 nonce 识别「同一页面重复深链」是新的一次请求
      _t: Date.now(),
    },
  }
}
