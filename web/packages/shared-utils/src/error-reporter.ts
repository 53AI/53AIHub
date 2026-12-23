/**
 * 前端错误采集上报器底座。
 *
 * 职责：统一收集前端错误（window 未捕获异常、未处理 Promise、React 错误边界、
 * 接口错误、手动上报），做脱敏、去重、限流、采样、分批，再发送到可配置的
 * endpoint（接口未定前留空即不发送）。
 *
 * 刻意保持环境无关：不读 import.meta.env，由调用方通过 options 注入 dev、
 * app、getUser、getRoute 等上下文。发送失败硬隔离，绝不递归触发上报。
 */

import { isChunkLoadError, onChunkLoadError } from './chunk-error.js'
import { logger } from './logger.js'

export type ErrorKind = 'window' | 'unhandledrejection' | 'react' | 'api' | 'chunk' | 'manual'
export type ErrorLevel = 'error' | 'warn'
export type ErrorApp = 'front' | 'console'

export type ErrorOperator = {
  userId: string
  username: string
  nickname: string
  eid: string
  role: string
}

export type ErrorApiInfo = {
  method: string
  urlTemplate: string
  status: number
  bizCode: string | number | null
  requestId: string
  durationMs?: number
  responseBody?: string
}

export type ErrorEventPayload = {
  eventId: string
  kind: ErrorKind
  level: ErrorLevel
  app: ErrorApp
  route: string
  pageUrl: string
  operator: ErrorOperator
  message: string
  stack?: string
  repeatCount: number
  api?: ErrorApiInfo
  userAgent: string
  appVersion: string
  timestamp: number
}

export type ErrorSampling = {
  crash: number
  default: number
}

export type ErrorReporterOptions = {
  app: ErrorApp
  /** 上报地址；留空时只入队不发送（接口未定前的占位模式） */
  endpoint?: string
  getUser?: () => ErrorOperator | null
  getRoute?: () => string
  appVersion?: string
  /** 开发模式：只打到本地日志，不排队不发送 */
  dev?: boolean
  sampling?: Partial<ErrorSampling>
  maxQueue?: number
  maxBatchItems?: number
  maxBytesPerBatch?: number
  rateLimitPerMinute?: number
  dedupeWindowMs?: number
  flushIntervalMs?: number
}

export type ErrorApiInput = {
  method: string
  url: string
  status?: number
  bizCode?: string | number | null
  requestId?: string
  durationMs?: number
  responseBody?: unknown
}

export type ErrorReportInput = {
  kind?: ErrorKind
  level?: ErrorLevel
  message?: string
  stack?: string
  error?: unknown
  api?: ErrorApiInput
}

type ResolvedConfig = {
  app: ErrorApp
  endpoint: string
  getUser: (() => ErrorOperator | null) | null
  getRoute: () => string
  appVersion: string
  dev: boolean
  sampling: ErrorSampling
  maxQueue: number
  maxBatchItems: number
  maxBytesPerBatch: number
  rateLimitPerMinute: number
  dedupeWindowMs: number
  flushIntervalMs: number
}

const DEFAULT_SAMPLING: ErrorSampling = { crash: 1, default: 0.2 }
const MAX_MESSAGE = 512
const MAX_STACK = 2048
const MAX_RESPONSE_BODY = 1024
const MAX_UA = 256
const MAX_OPERATOR_FIELD = 128
const MAX_URL = 2048
const MAX_REQUEST_ID = 128
const MAX_QUEUE = 200
const MAX_EARLY_QUEUE = 20
const MAX_BATCH_ITEMS = 10
const MAX_BATCH_BYTES = 48 * 1024
const RATE_WINDOW_MS = 60_000
const RATE_LIMIT = 30
const DEDUPE_WINDOW_MS = 5000
const FLUSH_INTERVAL_MS = 5000

const reporterLogger = logger.createLogger('ErrorReporter')

const SENSITIVE_KEY_RE =
  /(access_?token|refresh_?token|id_?token|token|secret|password|passwd|pwd|cookie|authorization|session|signature|credential|api[_-]?key|access[_-]?key|private[_-]?key|ticket)/i

const BEARER_RE = /\b(Bearer\s+)[A-Za-z0-9._~+/=-]+/gi
const KV_SENSITIVE_RE =
  /\b(access_token|refresh_token|id_token|token|password|passwd|pwd|secret|api[_-]?key|authorization|cookie|session[_-]?id|signature)\b(\s*[:=]\s*)([^&\s;'",]+)/gi
const JWT_RE = /\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\b/g

let config: ResolvedConfig | null = null
const queue: ErrorEventPayload[] = []
const earlyQueue: ErrorReportInput[] = []
const dedupeMap = new Map<string, { at: number; payload: ErrorEventPayload }>()
const rateTimestamps: number[] = []
let flushTimer: ReturnType<typeof setTimeout> | null = null
let handlersInstalled = false
let unsubscribeChunkError: (() => void) | null = null

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

function truncate(text: string, max: number): string {
  if (text.length <= max) return text
  return `${text.slice(0, max - 1)}…`
}

function utf8ByteLength(text: string): number {
  let bytes = 0
  for (let i = 0; i < text.length; i++) {
    const code = text.charCodeAt(i)
    if (code < 0x80) {
      bytes += 1
    } else if (code < 0x800) {
      bytes += 2
    } else if (code >= 0xd800 && code <= 0xdbff && i + 1 < text.length) {
      bytes += 4
      i += 1
    } else {
      bytes += 3
    }
  }
  return bytes
}

function clampRate(rate: number, fallback: number): number {
  if (typeof rate !== 'number' || !Number.isFinite(rate)) return fallback
  return Math.min(1, Math.max(0, rate))
}

function isSensitiveKey(key: string): boolean {
  return SENSITIVE_KEY_RE.test(key)
}

function safeDecode(value: string): string {
  try {
    return decodeURIComponent(value)
  } catch {
    return value
  }
}

/** 文本脱敏：Bearer token、key=value 形式的敏感值、JWT */
function redactText(text: string): string {
  return text
    .replace(KV_SENSITIVE_RE, '$1$2[REDACTED]')
    .replace(BEARER_RE, '$1[REDACTED]')
    .replace(JWT_RE, '[REDACTED]')
}

function sanitizeQueryString(qs: string): string {
  if (!qs) return qs
  return qs
    .split('&')
    .map((pair) => {
      const idx = pair.indexOf('=')
      if (idx < 0) return pair
      const key = pair.slice(0, idx)
      if (isSensitiveKey(safeDecode(key))) return `${key}=[REDACTED]`
      return `${key}=${redactText(pair.slice(idx + 1))}`
    })
    .join('&')
}

function baseUrl(): string {
  if (
    typeof window !== 'undefined' &&
    window.location &&
    window.location.origin &&
    window.location.origin !== 'null'
  ) {
    return window.location.origin
  }
  return 'http://localhost'
}

function sanitizeUrl(raw: string): string {
  if (!raw) return ''
  try {
    const parsed = new URL(raw, baseUrl())
    if (parsed.username || parsed.password) {
      parsed.username = ''
      parsed.password = ''
    }
    if (parsed.search) parsed.search = `?${sanitizeQueryString(parsed.search.slice(1))}`
    if (parsed.hash) {
      const hash = parsed.hash.slice(1)
      const qIndex = hash.indexOf('?')
      if (qIndex >= 0) {
        parsed.hash = `#${hash.slice(0, qIndex + 1)}${sanitizeQueryString(hash.slice(qIndex + 1))}`
      }
    }
    const isAbsolute = /^[a-z][a-z0-9+.-]*:\/\//i.test(raw)
    const out = isAbsolute ? parsed.href : `${parsed.pathname}${parsed.search}${parsed.hash}`
    return truncate(redactText(out), MAX_URL)
  } catch {
    return truncate(redactText(raw), MAX_URL)
  }
}

/** 接口 URL 模板：去掉 query/hash，数字、UUID、长 hex 路径段替换为 :id */
function normalizeUrlTemplate(raw: string): string {
  if (!raw) return ''
  try {
    const parsed = new URL(raw, baseUrl())
    const pathname = parsed.pathname
      .split('/')
      .map((segment) => {
        if (/^\d+$/.test(segment)) return ':id'
        if (/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(segment)) {
          return ':id'
        }
        if (/^[0-9a-f]{24,}$/i.test(segment)) return ':id'
        return segment
      })
      .join('/')
    return truncate(pathname, MAX_URL)
  } catch {
    return truncate(raw.split(/[?#]/)[0], MAX_URL)
  }
}

function sanitizeValue(value: unknown, depth: number): unknown {
  if (value === null || value === undefined) return value
  switch (typeof value) {
    case 'string':
      return redactText(value)
    case 'number':
    case 'boolean':
      return value
  }
  if (value instanceof Error) {
    return {
      name: value.name,
      message: redactText(value.message),
      stack: value.stack ? truncate(redactText(value.stack), MAX_STACK) : undefined
    }
  }
  if (depth >= 4) return '[…]'
  if (Array.isArray(value)) {
    return value.slice(0, 50).map((item) => sanitizeValue(item, depth + 1))
  }
  if (isRecord(value)) {
    const out: Record<string, unknown> = {}
    for (const key of Object.keys(value)) {
      out[key] = isSensitiveKey(key) ? '[REDACTED]' : sanitizeValue(value[key], depth + 1)
    }
    return out
  }
  return String(value)
}

function stringifySafely(value: unknown): string {
  if (typeof value === 'string') return truncate(redactText(value), MAX_RESPONSE_BODY)
  try {
    const json = JSON.stringify(sanitizeValue(value, 0))
    return truncate(json ?? String(value), MAX_RESPONSE_BODY)
  } catch {
    return truncate(redactText(String(value)), MAX_RESPONSE_BODY)
  }
}

function stringifyFallback(value: unknown): string {
  try {
    return JSON.stringify(sanitizeValue(value, 0)) ?? ''
  } catch {
    return ''
  }
}

function describeRecord(record: Record<string, unknown>): { message: string; stack?: string } {
  if (typeof record.message === 'string' && record.message) {
    return {
      message: record.message,
      stack: typeof record.stack === 'string' ? record.stack : undefined
    }
  }
  return { message: stringifyFallback(record) }
}

function describeError(error: unknown): { message: string; stack?: string } {
  if (error instanceof Error) {
    return { message: error.message || error.name, stack: error.stack }
  }
  if (typeof error === 'string') return { message: error }
  if (isRecord(error)) return describeRecord(error)
  if (error === undefined || error === null) return { message: '' }
  return { message: String(error) }
}

function createEventId(): string {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return crypto.randomUUID()
  }
  return `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`
}

function defaultGetRoute(): string {
  if (typeof window === 'undefined') return ''
  const { pathname, hash } = window.location
  if (hash?.startsWith('#/')) return hash.slice(1)
  return pathname
}

function sanitizeRoute(route: string): string {
  const first = route.split('?')[0].split('#')[0]
  return truncate(redactText(first), MAX_URL)
}

function currentPageUrl(): string {
  if (typeof window === 'undefined' || !window.location) return ''
  return window.location.href
}

function currentUserAgent(): string {
  if (typeof navigator === 'undefined' || typeof navigator.userAgent !== 'string') return ''
  return truncate(redactText(navigator.userAgent), MAX_UA)
}

function normalizeOperator(getUser: (() => ErrorOperator | null) | null): ErrorOperator {
  let raw: unknown = null
  if (getUser) {
    try {
      raw = getUser()
    } catch {
      raw = null
    }
  }
  const record = isRecord(raw) ? raw : {}
  const pickString = (key: string): string => {
    const value = record[key]
    if (typeof value === 'string') return truncate(redactText(value), MAX_OPERATOR_FIELD)
    if (typeof value === 'number' || typeof value === 'boolean') {
      return truncate(String(value), MAX_OPERATOR_FIELD)
    }
    return ''
  }
  return {
    userId: pickString('userId'),
    username: pickString('username'),
    nickname: pickString('nickname'),
    eid: pickString('eid'),
    role: pickString('role')
  }
}

function buildApiInfo(api: ErrorApiInput): ErrorApiInfo {
  const info: ErrorApiInfo = {
    method: (api.method || 'GET').toUpperCase(),
    urlTemplate: normalizeUrlTemplate(api.url),
    status: typeof api.status === 'number' ? api.status : 0,
    bizCode: api.bizCode ?? null,
    requestId: truncate(redactText(api.requestId ?? ''), MAX_REQUEST_ID)
  }
  if (typeof api.durationMs === 'number') info.durationMs = api.durationMs
  if (api.responseBody !== undefined) {
    info.responseBody = stringifySafely(api.responseBody)
  }
  return info
}

function resolveRoute(getRoute: () => string): string {
  try {
    return sanitizeRoute(getRoute())
  } catch {
    return ''
  }
}

function buildPayload(
  cfg: ResolvedConfig,
  input: ErrorReportInput,
  now: number
): ErrorEventPayload {
  const kind = input.kind ?? 'manual'
  const described = describeError(input.error)
  const rawMessage = input.message ?? described.message
  const rawStack = input.stack ?? described.stack
  const message = truncate(redactText(rawMessage || 'Unknown error'), MAX_MESSAGE)
  const stackRaw = rawStack ? redactText(rawStack) : ''
  const payload: ErrorEventPayload = {
    eventId: createEventId(),
    kind,
    level: input.level ?? 'error',
    app: cfg.app,
    route: resolveRoute(cfg.getRoute),
    pageUrl: sanitizeUrl(currentPageUrl()),
    operator: normalizeOperator(cfg.getUser),
    message,
    repeatCount: 1,
    userAgent: currentUserAgent(),
    appVersion: cfg.appVersion,
    timestamp: now
  }
  if (stackRaw) payload.stack = truncate(stackRaw, MAX_STACK)
  if (input.api) payload.api = buildApiInfo(input.api)
  return payload
}

function firstFrame(stack: string | undefined): string {
  if (!stack) return ''
  const lines = stack.split('\n')
  for (const line of lines) {
    if (/^\s*at\s+/.test(line)) return line.trim()
  }
  return ''
}

function dedupeKey(payload: ErrorEventPayload): string {
  return [
    payload.kind,
    payload.api?.urlTemplate ?? '',
    payload.api?.status ?? '',
    payload.api?.bizCode ?? '',
    payload.message.slice(0, 80),
    firstFrame(payload.stack)
  ].join('|')
}

function isCriticalEvent(payload: ErrorEventPayload): boolean {
  if (
    payload.kind === 'window' ||
    payload.kind === 'unhandledrejection' ||
    payload.kind === 'react' ||
    payload.kind === 'chunk'
  ) {
    return true
  }
  if (payload.kind === 'api' && payload.api) {
    return payload.api.status === 0 || payload.api.status >= 500
  }
  return false
}

function shouldSample(rate: number): boolean {
  if (rate <= 0) return false
  if (rate >= 1) return true
  return Math.random() < rate
}

function allowByRateLimit(now: number, limit: number): boolean {
  while (rateTimestamps.length > 0 && now - rateTimestamps[0] > RATE_WINDOW_MS) {
    rateTimestamps.shift()
  }
  if (rateTimestamps.length >= limit) return false
  rateTimestamps.push(now)
  return true
}

function devLog(payload: ErrorEventPayload): void {
  const details: unknown[] = [payload.message]
  if (payload.stack) details.push(payload.stack)
  if (payload.api) details.push(payload.api)
  if (payload.level === 'warn') {
    reporterLogger.warn(...details)
  } else {
    reporterLogger.error(...details)
  }
}

function scheduleFlush(cfg: ResolvedConfig): void {
  if (flushTimer !== null) return
  flushTimer = setTimeout(() => {
    flushTimer = null
    flushErrorReporter()
  }, cfg.flushIntervalMs)
}

function getAuthToken(): string {
  try {
    if (typeof localStorage === 'undefined') return ''
    const token = localStorage.getItem('access_token')
    return token ? token.trim() : ''
  } catch {
    return ''
  }
}

function sendBatch(body: string, endpoint: string): void {
  try {
    const token = getAuthToken()
    const headers: Record<string, string> = { 'Content-Type': 'application/json' }
    if (token) headers.Authorization = `Bearer ${token}`
    if (typeof fetch === 'function') {
      fetch(endpoint, {
        method: 'POST',
        headers,
        body,
        keepalive: true
      }).catch(() => {
        // 发送失败不触发上报，避免递归
      })
      return
    }
    if (typeof navigator !== 'undefined' && typeof navigator.sendBeacon === 'function') {
      navigator.sendBeacon(endpoint, new Blob([body], { type: 'application/json' }))
    }
  } catch {
    // 发送失败不触发上报，避免递归
  }
}

function sendQueue(cfg: ResolvedConfig, items: ErrorEventPayload[]): void {
  const stackSize = 64
  let current: ErrorEventPayload[] = []
  let currentBytes = 0
  const batches: ErrorEventPayload[][] = []
  for (const item of items) {
    const size = utf8ByteLength(JSON.stringify(item)) + stackSize
    if (
      current.length > 0 &&
      (current.length >= cfg.maxBatchItems || currentBytes + size > cfg.maxBytesPerBatch)
    ) {
      batches.push(current)
      current = []
      currentBytes = 0
    }
    current.push(item)
    currentBytes += size
  }
  if (current.length > 0) batches.push(current)
  for (const batch of batches) {
    sendBatch(JSON.stringify({ app: cfg.app, events: batch }), cfg.endpoint)
  }
}

function ingest(input: ErrorReportInput): void {
  const cfg = config
  if (!cfg) return
  const now = Date.now()
  const payload = buildPayload(cfg, input, now)
  if (cfg.dev) {
    devLog(payload)
    return
  }
  const key = dedupeKey(payload)
  const existing = dedupeMap.get(key)
  if (existing && now - existing.at <= cfg.dedupeWindowMs && queue.includes(existing.payload)) {
    existing.at = now
    existing.payload.repeatCount += 1
    return
  }
  if (existing) dedupeMap.delete(key)
  const rate = isCriticalEvent(payload) ? cfg.sampling.crash : cfg.sampling.default
  if (!shouldSample(rate)) return
  if (!allowByRateLimit(now, cfg.rateLimitPerMinute)) return
  if (queue.length >= cfg.maxQueue) return
  queue.push(payload)
  dedupeMap.set(key, { at: now, payload })
  scheduleFlush(cfg)
  if (queue.length >= cfg.maxBatchItems) flushErrorReporter()
}

function handleWindowError(event: Event): void {
  const errorEvent = event as ErrorEvent
  const err = errorEvent.error
  if (err == null && !errorEvent.message) return
  // chunk 加载失败由 chunk-error 统一上报（kind='chunk' 并在刷新前 flush），这里跳过避免重复
  if (err instanceof Error && isChunkLoadError(err)) return
  reportError({
    kind: 'window',
    error: err ?? errorEvent.message,
    message: errorEvent.message || undefined,
    stack: err instanceof Error ? err.stack : undefined
  })
}

function handleUnhandledRejection(event: Event): void {
  const reason = (event as PromiseRejectionEvent).reason
  // 同上：chunk 加载失败走 chunk-error 通道，避免重复上报
  if (reason instanceof Error && isChunkLoadError(reason)) return
  reportError({ kind: 'unhandledrejection', error: reason })
}

function handleVisibilityChange(): void {
  if (typeof document !== 'undefined' && document.visibilityState === 'hidden') {
    flushErrorReporter()
  }
}

function handlePageHide(): void {
  flushErrorReporter()
}

function installGlobalHandlers(): void {
  if (handlersInstalled) return
  if (typeof window !== 'undefined') {
    window.addEventListener('error', handleWindowError)
    window.addEventListener('unhandledrejection', handleUnhandledRejection)
    window.addEventListener('pagehide', handlePageHide)
  }
  if (typeof document !== 'undefined') {
    document.addEventListener('visibilitychange', handleVisibilityChange)
  }
  unsubscribeChunkError = onChunkLoadError((error) => {
    reportError({ kind: 'chunk', level: 'error', error })
    // chunk 失败后 500ms 就会整页刷新，必须立刻把队列发出去
    flushErrorReporter()
  })
  handlersInstalled = true
}

function uninstallGlobalHandlers(): void {
  if (!handlersInstalled) return
  if (typeof window !== 'undefined') {
    window.removeEventListener('error', handleWindowError)
    window.removeEventListener('unhandledrejection', handleUnhandledRejection)
    window.removeEventListener('pagehide', handlePageHide)
  }
  if (typeof document !== 'undefined') {
    document.removeEventListener('visibilitychange', handleVisibilityChange)
  }
  unsubscribeChunkError?.()
  unsubscribeChunkError = null
  handlersInstalled = false
}

function clearFlushTimer(): void {
  if (flushTimer !== null) {
    clearTimeout(flushTimer)
    flushTimer = null
  }
}

/**
 * 初始化上报器。会安装全局错误监听（window error / unhandledrejection /
 * visibilitychange / pagehide），并把 init 之前暂存的上报补进队列。
 */
export function initErrorReporter(options: ErrorReporterOptions): void {
  // 重复初始化（如 HMR）时先把旧队列发出去，避免未发送的错误被清空
  if (config?.endpoint) flushErrorReporter()
  clearFlushTimer()
  uninstallGlobalHandlers()
  queue.length = 0
  dedupeMap.clear()
  rateTimestamps.length = 0
  const sampling = { ...DEFAULT_SAMPLING, ...options.sampling }
  config = {
    app: options.app,
    endpoint: options.endpoint ?? '',
    getUser: options.getUser ?? null,
    getRoute: options.getRoute ?? defaultGetRoute,
    appVersion: options.appVersion ?? '',
    dev: options.dev === true,
    sampling: {
      crash: clampRate(sampling.crash, DEFAULT_SAMPLING.crash),
      default: clampRate(sampling.default, DEFAULT_SAMPLING.default)
    },
    maxQueue: options.maxQueue ?? MAX_QUEUE,
    maxBatchItems: options.maxBatchItems ?? MAX_BATCH_ITEMS,
    maxBytesPerBatch: options.maxBytesPerBatch ?? MAX_BATCH_BYTES,
    rateLimitPerMinute: options.rateLimitPerMinute ?? RATE_LIMIT,
    dedupeWindowMs: options.dedupeWindowMs ?? DEDUPE_WINDOW_MS,
    flushIntervalMs: options.flushIntervalMs ?? FLUSH_INTERVAL_MS
  }
  installGlobalHandlers()
  const early = earlyQueue.splice(0, earlyQueue.length)
  for (const input of early) ingest(input)
}

/**
 * 上报一条客户端错误。init 之前调用会进入早期缓冲，init 后回填 app、route、
 * operator 等上下文再走正常流程。
 */
export function reportError(input: ErrorReportInput): void {
  if (!config) {
    if (earlyQueue.length < MAX_EARLY_QUEUE) earlyQueue.push({ ...input })
    return
  }
  ingest(input)
}

/** React 错误边界调用：error 为捕获到的异常，componentStack 来自 ErrorInfo */
export function reportReactError(error: unknown, componentStack?: string): void {
  const described = describeError(error)
  let stack = described.stack
  if (componentStack) {
    stack = [described.stack, 'Component stack:', componentStack].filter(Boolean).join('\n')
  }
  reportError({
    kind: 'react',
    level: 'error',
    error,
    message: described.message,
    stack
  })
}

/** 接口错误上报：4xx 归为 warn，5xx 与网络异常归为 error（后者必采样） */
export function reportApiError(input: ErrorApiInput): void {
  const urlTemplate = normalizeUrlTemplate(input.url)
  const status = input.status
  const level: ErrorLevel = status !== undefined && status >= 400 && status < 500 ? 'warn' : 'error'
  const statusText = status !== undefined ? `status=${status}` : 'failed'
  const bizText =
    input.bizCode !== undefined && input.bizCode !== null ? ` bizCode=${input.bizCode}` : ''
  reportError({
    kind: 'api',
    level,
    message: `API ${(input.method || 'GET').toUpperCase()} ${urlTemplate} ${statusText}${bizText}`,
    api: input
  })
}

/** 立即发送队列里的所有事件（按条数与字节数动态分批） */
export function flushErrorReporter(): void {
  clearFlushTimer()
  const cfg = config
  if (!cfg) return
  if (!cfg.endpoint) return
  if (queue.length === 0) return
  const items = queue.splice(0, queue.length)
  for (const [key, entry] of dedupeMap) {
    if (!queue.includes(entry.payload)) dedupeMap.delete(key)
  }
  sendQueue(cfg, items)
}

/** 重置全部状态，仅供测试使用 */
export function resetErrorReporterForTest(): void {
  clearFlushTimer()
  uninstallGlobalHandlers()
  config = null
  queue.length = 0
  earlyQueue.length = 0
  dedupeMap.clear()
  rateTimestamps.length = 0
}
