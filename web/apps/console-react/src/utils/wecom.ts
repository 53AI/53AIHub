/**
 * 企微 JSSDK 初始化
 * 依赖 wecomApi 与 wx 全局对象
 *
 * 初始化结果只有两种终态：ready（agentConfig 成功，可用 ww-open-data）与
 * degraded（任意环节失败，调用方回退到原始数据）。失败时带上分类 reason，
 * 调用方才能给出可操作的提示，而不是一律「加载失败」兜底。
 * Promise 一定会 settle，不会出现等不到结果、又不断重建实例的情况。
 */
import { loadScript, logger, sleep } from '@km/shared-utils'
import { wecomApi } from '@/api/modules/wecom'
import { suite_id } from '@/utils/config'

const userAgent = navigator.userAgent.toLowerCase()
const isInQw = /wxwork|micromessenger/im.test(userAgent)

const openTagList = ['wx-open-launch-weapp']
const jsApiList = ['agentConfig', 'openEnterpriseChat', 'selectEnterpriseContact']

// 企微需要用到
const agentApiList = [
  'getContext',
  'selectExternalContact',
  'openUserProfile',
  'sendChatMessage',
  'getCurExternalContact',
  'getCurExternalChat',
  'shareAppMessage',
  'openEnterpriseChat',
  'openAppManage',
  'openAppPurchase',
  'openThirdAppServiceChat',
  'shareAppMessage',
  'shareWechatMessage',
  'shareToExternalContact',
  'shareToExternalChat',
  'shareToExternalMoments',
]

/**
 * 失败分类：决定调用方给出哪种提示与哪个后续动作。
 * 不按「是否在企微内置浏览器」下结论——桌面浏览器用企微扫码登录后
 * agentConfig 同样能通，真实失败必须按企微返回的错误码归类。
 */
export type WecomFailReason =
  /** 企微登录态缺失/失效（43016、301002 等） */
  | 'not_login'
  /** 企微客户端版本过低，缺 agentConfig 能力 */
  | 'version'
  /** 签名或可信域名校验失败（40001、40048、invalid signature、invalid url domain） */
  | 'signature'
  /** 脚本或配置接口拉不到（网络、CDN、后端 5xx） */
  | 'network'
  /** 未识别的失败，只能兜底文案 */
  | 'unknown'

export type WecomInitResult =
  | { status: 'ready' }
  | { status: 'degraded'; reason: WecomFailReason }

/** 失败发生的环节，用于把「拉不到配置」和「配置被企微拒绝」区分开 */
type WecomStage = 'script' | 'config' | 'wx_config' | 'agent_config'

/** 各环节失败时抛出的统一结构 */
type WecomError = {
  stage: WecomStage
  err: unknown
}

/** 企微签名参数：wx.config 与 agentConfig 用的是同一套字段 */
type WecomSignParams = {
  app_id?: string
  agent_id?: string | number
  timestamp?: number
  nonce_str?: string
  signature?: string
}

/** jssdk-config 接口的响应体 */
type WecomJssdkConfig = WecomSignParams & {
  corp?: WecomSignParams
  corp_config?: WecomSignParams
  agent_config?: WecomSignParams
}

const NOT_LOGIN_CODES = ['43016', '301002']
const SIGNATURE_CODES = ['40001', '40048', '40029', '41002', '41004']
const SIGNATURE_HINTS = ['invalid signature', 'invalid url domain', 'invalid credential']

function pickString(source: unknown, keys: string[]): string {
  if (!source || typeof source !== 'object') return ''
  const record = source as Record<string, unknown>
  for (const key of keys) {
    const value = record[key]
    if (typeof value === 'string' && value) return value
    if (typeof value === 'number') return String(value)
  }
  return ''
}

/** 把企微/axios/浏览器三处不同形状的错误压成可匹配的文案 */
function describeError(err: unknown): { code: string; text: string } {
  const candidates: unknown[] = []
  if (err && typeof err === 'object') {
    const record = err as Record<string, unknown>
    candidates.push(record, record.response, record.data)
    const response = record.response
    if (response && typeof response === 'object') {
      candidates.push((response as Record<string, unknown>).data)
    }
  }

  let code = ''
  let text = ''
  for (const item of candidates) {
    if (!code) code = pickString(item, ['errcode', 'errCode', 'code'])
    if (!text) text = pickString(item, ['errMsg', 'errmsg', 'message', 'msg'])
  }
  if (!text && err instanceof Error) text = err.message
  if (!text && typeof err === 'string') text = err
  return { code, text: text.toLowerCase() }
}

function classifyError(stage: WecomStage, err: unknown): WecomFailReason {
  const { code, text } = describeError(err)

  if (NOT_LOGIN_CODES.includes(code) || /login|登录态|未登录/.test(text)) {
    return 'not_login'
  }
  if (text.includes('function not exist')) return 'version'
  if (
    SIGNATURE_CODES.includes(code) ||
    SIGNATURE_HINTS.some((hint) => text.includes(hint))
  ) {
    return 'signature'
  }
  // 配置接口没拿到响应体、或脚本本身没加载成功，都属于链路问题
  if (stage === 'script' || stage === 'config') return 'network'
  return 'unknown'
}

/** jweixin / jwxwork 注入到 window 上的能力，只声明本文件用到的部分 */
type WxApi = {
  config: (options: Record<string, unknown>) => void
  ready: (callback: () => void) => void
  error: (callback: (err: unknown) => void) => void
  agentConfig: (options: Record<string, unknown>) => void
}

function getWx(): WxApi {
  return (window as unknown as { wx: WxApi }).wx
}

const jssdk = {
  loadScript() {
    return sleep(2).then(() => {
      return Promise.all([
        loadScript('//res.wx.qq.com/open/js/jweixin-1.2.0.js'),
        loadScript('//open.work.weixin.qq.com/wwopen/js/jwxwork-1.0.0.js'),
      ])
    })
  },
  /**
   * 初始化sdk配置
   */
  getConfig(): Promise<WecomJssdkConfig> {
    const { origin, pathname, search } = window.location
    const url = `${origin}${pathname}${search}`
    return wecomApi
      .jssdk_config(suite_id, { url })
      .then((res: { data: WecomJssdkConfig }) => res.data)
  },

  /**
   * 初始化jssdk
   */
  initConfig(data: WecomJssdkConfig) {
    return new Promise<void>((resolve, reject) => {
      const params = data.corp ?? data
      const config = {
        openTagList,
        jsApiList,
        debug: false,
        beta: true,
        appId: params.app_id,
        timestamp: params.timestamp,
        nonceStr: params.nonce_str,
        signature: params.signature,
      }
      const wx = getWx()
      wx.config(config)
      wx.ready(() => {
        resolve()
      })
      wx.error((err: unknown) => {
        reject({ stage: 'wx_config', err } satisfies WecomError)
      })
    })
  },

  /**
   * agentConfig注入的是应用的身份与权限。
   */
  agentConfig(agent: WecomSignParams) {
    return new Promise<void>((resolve, reject) => {
      getWx().agentConfig({
        corpid: agent.app_id,
        agentid: agent.agent_id,
        timestamp: agent.timestamp,
        nonceStr: agent.nonce_str,
        signature: agent.signature,
        jsApiList: agentApiList,
        success() {
          resolve()
        },
        fail(err: unknown) {
          reject({ stage: 'agent_config', err } satisfies WecomError)
        },
      })
    })
  },
}

let instance: Promise<WecomInitResult> | undefined

/**
 * 初始化企业微信 JSSDK。
 * @param reset 为 true 时丢弃缓存重新初始化（供「重试」使用）
 */
export default function getWecomInstance(reset = false): Promise<WecomInitResult> {
  if (reset) instance = undefined

  if (!instance) {
    instance = jssdk
      .loadScript()
      .catch((err) => Promise.reject({ stage: 'script', err } satisfies WecomError))
      .then(() => jssdk.getConfig())
      .catch((err: unknown) => {
        // 已是本模块包装过的错误就原样上抛，避免环节信息被覆盖
        if (err && typeof err === 'object' && 'stage' in err) return Promise.reject(err)
        return Promise.reject({ stage: 'config', err } satisfies WecomError)
      })
      .then((data: WecomJssdkConfig) => {
        if (isInQw) return jssdk.initConfig(data.corp_config ?? data).then(() => data)
        return data
      })
      .then((data: WecomJssdkConfig) => jssdk.agentConfig(data.agent_config ?? data))
      .then((): WecomInitResult => ({ status: 'ready' }))
      .catch((error: unknown): WecomInitResult => {
        const wrapped = error as Partial<WecomError>
        const stage = wrapped?.stage ?? 'agent_config'
        // 桌面浏览器用企微扫码登录后 agentConfig 同样能通，
        // 不能拿 isInQw 当失败判据，否则真实错误码会被兜底吞掉
        const reason = classifyError(stage, wrapped?.err)
        logger.warn('[wecom] JSSDK 初始化失败，回退为原始数据展示', {
          stage,
          reason,
          err: wrapped?.err,
        })
        return { status: 'degraded', reason }
      })
  }
  return instance
}
