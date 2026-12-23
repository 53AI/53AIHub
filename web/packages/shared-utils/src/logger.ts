/**
 * 统一日志出口。
 *
 * 为什么需要它：业务代码里有 600+ 处裸 console.*，直接调浏览器 API。
 * 生产环境既无法统一关闭（用户控制台裸奔），也无法统一上报到监控。
 * biome 的 noConsole 设为 error 之后，业务代码只能走这里。
 *
 * 环境判断刻意不放在这里：shared-utils 由 tsc 编译，拿不到 Vite 的
 * import.meta.env。由调用方（各 app 入口）显式 setLogLevel 决定，
 * shared-utils 保持环境无关，mobile 端也能复用。
 *
 * 默认 debug 全开，行为等价于直接 console，避免静默改变现有测试断言。
 */

export type LogLevel = 'debug' | 'info' | 'warn' | 'error'

/** 自定义出口：接了它就不再写 console，用于上报监控或测试断言 */
export type LogSink = (level: LogLevel, scope: string, args: unknown[]) => void

const LEVEL_WEIGHT: Record<LogLevel, number> = {
  debug: 10,
  info: 20,
  warn: 30,
  error: 40
}

let minLevel: LogLevel | 'silent' = 'debug'
let sink: LogSink | null = null

/** 设置最低输出级别；'silent' 表示全关（生产环境建议用它） */
export function setLogLevel(level: LogLevel | 'silent'): void {
  minLevel = level
}

export function getLogLevel(): LogLevel | 'silent' {
  return minLevel
}

/** 接管输出（例如上报到监控平台）。传 null 恢复 console 输出 */
export function setLogSink(next: LogSink | null): void {
  sink = next
}

function writeToConsole(level: LogLevel, scope: string, args: unknown[]): void {
  const prefix = scope ? `[${scope}]` : ''
  switch (level) {
    case 'debug':
      console.debug(prefix, ...args)
      break
    case 'info':
      console.info(prefix, ...args)
      break
    case 'warn':
      console.warn(prefix, ...args)
      break
    case 'error':
      console.error(prefix, ...args)
      break
  }
}

function emit(level: LogLevel, scope: string, args: unknown[]): void {
  if (minLevel === 'silent' || LEVEL_WEIGHT[level] < LEVEL_WEIGHT[minLevel]) return
  if (sink) {
    sink(level, scope, args)
    return
  }
  writeToConsole(level, scope, args)
}

export type Logger = {
  debug: (...args: unknown[]) => void
  info: (...args: unknown[]) => void
  warn: (...args: unknown[]) => void
  error: (...args: unknown[]) => void
  /** 派生子 logger，输出带 [scope] 前缀 */
  createLogger: (scope: string) => Logger
}

function buildLogger(scope: string): Logger {
  return {
    debug: (...args) => emit('debug', scope, args),
    info: (...args) => emit('info', scope, args),
    warn: (...args) => emit('warn', scope, args),
    error: (...args) => emit('error', scope, args),
    createLogger: (child) => buildLogger(scope ? `${scope}:${child}` : child)
  }
}

export const logger: Logger = buildLogger('')
