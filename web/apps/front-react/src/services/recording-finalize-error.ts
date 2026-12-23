/**
 * finalize 请求的错误分类与有限重试：store 直连路径与 bridge 路径共用，
 * 避免两处分类口径不一致（网络失败/409 幂等在一条路径被误判为失败）。
 */

const HTTP_STATUS = {
  SERVICE_UNAVAILABLE: 503,
  CONFLICT: 409,
  INTERNAL_ERROR: 500,
  BAD_GATEWAY: 502,
  GATEWAY_TIMEOUT: 504,
} as const

const API_ERROR_CODE = {
  SEGMENT_PROCESSING: 100401,
  SEGMENT_EXISTS: 14,
  FFMPEG_UNAVAILABLE: 100407,
} as const

export type FinalizeErrorKind =
  | 'processing' // 分段仍在收口或 finalize 已被接受：进入状态轮询，不是失败
  | 'transient' // 网络抖动 / 5xx：有限重试
  | 'fatal' // 明确业务失败

/**
 * 归类 finalize 错误。判定只看响应结构与文案，不抛错、不弹提示。
 *
 * - HTTP 409：finalize 幂等成功或服务已接受该 job，继续轮询即可。
 * - code 100401/14、文案含「处理中」/finalizing：分段仍在收口。
 * - 无 response（超时/断网）或 5xx：暂时性错误，可重试。
 * - 其余（4xx 参数错误、业务错误等）：fatal。
 */
export function classifyFinalizeError(error: any): FinalizeErrorKind {
  const httpStatus = error?.response?.status
  const errorCode = error?.response?.data?.code
  const errorMsg: string = error?.response?.data?.message || error?.message || ''

  // 明确的业务失败：重试无意义，直接 fatal（由调用方给出友好文案）。
  if (
    error?.__finalizeFatal === true ||
    errorCode === API_ERROR_CODE.FFMPEG_UNAVAILABLE ||
    (httpStatus === HTTP_STATUS.INTERNAL_ERROR && /聚合状态不支持收口/.test(errorMsg))
  ) {
    return 'fatal'
  }

  if (
    httpStatus === HTTP_STATUS.CONFLICT ||
    errorCode === API_ERROR_CODE.SEGMENT_PROCESSING ||
    errorCode === API_ERROR_CODE.SEGMENT_EXISTS ||
    /处理中|finalizing/.test(errorMsg)
  ) {
    return 'processing'
  }

  if (
    !error?.response ||
    httpStatus === HTTP_STATUS.SERVICE_UNAVAILABLE ||
    httpStatus === HTTP_STATUS.INTERNAL_ERROR ||
    httpStatus === HTTP_STATUS.BAD_GATEWAY ||
    httpStatus === HTTP_STATUS.GATEWAY_TIMEOUT
  ) {
    return 'transient'
  }

  return 'fatal'
}

export function getFinalizeErrorMessage(error: any, fallback: string): string {
  return error?.response?.data?.message || error?.message || fallback
}

export interface FinalizeRetryOptions {
  maxAttempts?: number
  baseDelayMs?: number
  onTransient?: (attempt: number, error: any) => void
}

export interface FinalizeAttemptResult {
  kind: FinalizeErrorKind | null // null = 本次 finalize 成功
  error?: any // 最后一次捕获的错误，供调用方决定提示文案
}

/**
 * 执行 finalize，遇到网络抖动/5xx 做指数退避重试。
 * kind=null 成功；'processing' 交给调用方轮询；'transient'（重试耗尽）/'fatal'
 * 由调用方决定提示与恢复策略（暂时性失败要保留 jobId，不能 idle reset 丢数据）。
 */
export async function runFinalizeWithRetry(
  call: () => Promise<unknown>,
  options: FinalizeRetryOptions = {},
): Promise<FinalizeAttemptResult> {
  const maxAttempts = options.maxAttempts ?? 3
  const baseDelayMs = options.baseDelayMs ?? 1000

  let lastError: any
  for (let attempt = 0; attempt < maxAttempts; attempt++) {
    try {
      await call()
      return { kind: null }
    } catch (error) {
      lastError = error
      const kind = classifyFinalizeError(error)
      if (kind !== 'transient' || attempt === maxAttempts - 1) {
        return { kind, error }
      }
      options.onTransient?.(attempt + 1, error)
      await new Promise((resolve) => setTimeout(resolve, baseDelayMs * 2 ** attempt))
    }
  }
  return { kind: 'fatal', error: lastError }
}
