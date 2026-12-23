import { useEffect, useMemo, useRef, useSyncExternalStore } from 'react'
import { message } from 'antd'
import { useSso } from '@/hooks/useSso'
import {
  ENTERPRISE_SYNC_FROM,
  type EnterpriseSyncFrom,
} from '@/constants/enterprise'
import getWecomInstance, {
  type WecomFailReason,
  type WecomInitResult,
} from '@/utils/wecom'
import { resolveFrontHomeUrl } from '@/hooks/useEnv'
import { t } from '@/locales'

type OpenDataType = 'userName' | 'memberName' | 'wxUserName' | 'departmentName'

export type OpenDataProps = {
  source?: EnterpriseSyncFrom
  type: OpenDataType
  /** 后端可能返回数字类型的 ID（钉钉 userid 等），内部会统一转字符串处理 */
  openid?: string | number
  text?: string
  prefix?: React.ReactNode
  suffix?: React.ReactNode
}

// JSSDK 初始化是全局一次性的，因此状态放在模块级共享：
// 页面里几十个 OpenData 只触发一次初始化，也只弹一次失败提示。
type OpenDataStatus = 'pending' | 'ready' | 'degraded'

let jssdkStatus: OpenDataStatus = 'pending'
let jssdkStarted = false
let jssdkGeneration = 0
let degradedNotified = false

const statusListeners = new Set<() => void>()

function updateStatus(next: OpenDataStatus) {
  jssdkStatus = next
  for (const listener of statusListeners) listener()
}

/**
 * 失败分类 → 提示文案 + 可执行的下一步动作。
 * 每一类都要给出提示：宁可提示具体原因，也不让真实错误落进兜底。
 */
type FailureNotice = {
  key: string
  /** 右侧动作链接文案；缺省则不显示链接 */
  actionKey?: string
  onAction?: () => void
}

function describeFailure(reason: WecomFailReason): FailureNotice {
  switch (reason) {
    case 'not_login':
      return {
        key: 'internal_user.opendata_not_login',
        actionKey: 'internal_user.opendata_go_login',
        onAction: () => {
          window.open(resolveFrontHomeUrl(), '_blank', 'noopener,noreferrer')
        },
      }
    case 'version':
      return {
        key: 'internal_user.opendata_version',
        actionKey: 'action.retry',
        onAction: () => ensureWecomInit(true),
      }
    case 'signature':
      return {
        key: 'internal_user.opendata_signature',
        actionKey: 'capacity.refresh',
        onAction: () => window.location.reload(),
      }
    case 'network':
      return {
        key: 'internal_user.opendata_network',
        actionKey: 'action.retry',
        onAction: () => ensureWecomInit(true),
      }
    default:
      return {
        key: 'internal_user.opendata_degraded',
        actionKey: 'action.retry',
        onAction: () => ensureWecomInit(true),
      }
  }
}

function subscribeStatus(listener: () => void) {
  statusListeners.add(listener)
  return () => {
    statusListeners.delete(listener)
  }
}

function getStatus() {
  return jssdkStatus
}

/**
 * 拉起 JSSDK 初始化。全局只跑一次；失败后允许通过「重试」重置再跑一次。
 * 用 generation 丢弃被重试取代的旧结果，避免旧 Promise 回写覆盖新状态。
 */
function ensureWecomInit(reset = false) {
  if (reset) {
    jssdkStarted = false
    degradedNotified = false
    updateStatus('pending')
  }
  if (jssdkStarted) return

  jssdkStarted = true
  const generation = ++jssdkGeneration
  void getWecomInstance(reset).then((result: WecomInitResult) => {
    if (generation !== jssdkGeneration) return
    updateStatus(result.status)
    // 名称本来就有 text 兜底，失败只提示一次，避免列表刷屏。
    if (result.status === 'degraded' && !degradedNotified) {
      const notice = describeFailure(result.reason)
      degradedNotified = true
      message.error(
        <span>
          {t(notice.key)}
          {notice.actionKey && (
            <a
              className="ml-2 whitespace-nowrap underline"
              onClick={notice.onAction}
            >
              {t(notice.actionKey)}
            </a>
          )}
        </span>,
      )
    }
  })
}

export function OpenData({
  source = ENTERPRISE_SYNC_FROM.DEFAULT,
  type,
  openid = '',
  text = '',
  prefix,
  suffix,
}: OpenDataProps) {
  const { isSsoSync, loadSyncSetting, syncValue } = useSso()
  const containerRef = useRef<HTMLSpanElement>(null)
  const status = useSyncExternalStore(subscribeStatus, getStatus, getStatus)

  // Parse openid values
  const values = useMemo(() => {
    if (!openid) return []
    // 后端可能返回数字类型的 bind_value（如钉钉 userid），统一转字符串再拆分，避免 "split is not a function"
    const list = String(openid).split(',')
    return type === 'departmentName' ? list.filter((item) => +item > 0) : list
  }, [openid, type])

  const isWecom = syncValue?.value === ENTERPRISE_SYNC_FROM.WECOM
  const shouldRenderOpenData =
    isSsoSync && isWecom && values.length > 0 && status === 'ready'

  // Load sync setting on mount
  useEffect(() => {
    loadSyncSetting()
  }, [loadSyncSetting])

  // 只有企微同步链路才需要 JSSDK，其他同步源不拉脚本
  useEffect(() => {
    if (isSsoSync && isWecom) ensureWecomInit()
  }, [isSsoSync, isWecom])

  // Bind WWOpenData when wecom sync (与 Vue 的 watch 逻辑对齐)
  // 使用 ref 绑定当前组件内的 ww-open-data 元素，而不是全局 querySelector
  useEffect(() => {
    if (!shouldRenderOpenData || !containerRef.current) return
    if (!(window as any).WWOpenData) return
    const elements = containerRef.current.querySelectorAll('ww-open-data')
    if (elements.length > 0) {
      ;(window as any).WWOpenData.bindAll(elements)
    }
  }, [shouldRenderOpenData, openid, source])

  // Render WeCom open data
  if (shouldRenderOpenData) {
    return (
      <span ref={containerRef}>
        {prefix}
        {values.map((value, index) => (
          <span key={value}>
            <ww-open-data type={type} openid={value} />
            {index !== values.length - 1 && ', '}
          </span>
        ))}
        {suffix}
      </span>
    )
  }

  // Default: render text
  return (
    <span ref={containerRef}>
      {prefix}
      {text}
      {suffix}
    </span>
  )
}

export default OpenData
