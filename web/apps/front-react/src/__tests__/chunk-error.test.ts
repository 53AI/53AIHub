import { describe, expect, it } from 'vitest'
import { isChunkLoadError } from '@km/shared-utils'

/**
 * chunk 失效判定的边界。
 *
 * 回归背景：企微内置浏览器里用户卡在「检测到页面已更新，点击立即刷新」界面，
 * 点多少次都好不了。根因是 `isChunkLoadError` 末尾那条兜底正则
 * `/failed to fetch|chunk.*failed|loading chunk|not found/i` 把普通网络错误
 * 也当成「部署更新」，于是弱网下接口 fetch 失败 → 自动刷新 + 追时间戳 →
 * 10s 内再次误判 → 转手动按钮 → 无论如何都是同一个版本，永远出不去。
 *
 * 因此这里严格区分两组样例：真正该刷新的「模块加载失败」，和绝不该刷新的
 * 「业务/网络错误」。
 */
const chunkErrors = [
  'Failed to fetch dynamically imported module: https://x/assets/layout-abc.js',
  // Firefox 措辞（与 Chrome 不同，容易漏）
  'error loading dynamically imported module: https://x/assets/layout-abc.js',
  'Importing a module script failed.',
  'Loading module script failed.',
  'Unable to preload CSS',
  'Failed to resolve module specifier "@/views/x"',
  'Loading chunk 3 failed.',
  'Loading CSS chunk 7 failed.',
  // webpack 多入口的 chunk 名含 `~`
  'Loading chunk vendors~main failed.',
  // webpack 会追加 missing 明细（跨行）
  'Loading chunk 3 failed.\n(missing: https://x/assets/3.js)',
  '/assets/main-abc123.js not found',
  '/assets/main-abc123.css not found',
]

const nonChunkErrors = [
  // 企微弱网 / 代理超时的真实形态：以前全部被误判
  'Failed to fetch',
  'Network Error',
  'Load failed',
  'The operation was aborted',
  'timeout of 10000ms exceeded',
  // 业务报错：任意带 not found 的都不该刷新
  'Not Found',
  'insufficient permission not found',
  'Request failed with status code 404',
  'AxiosError: Request failed with status code 500',
  // 普通运行时错误
  'Cannot read properties of undefined (reading "map")',
  'Maximum update depth exceeded',
]

describe('isChunkLoadError', () => {
  it.each(chunkErrors)('真实 chunk 失效信号应判定为 true：%s', (message) => {
    expect(isChunkLoadError(new Error(message))).toBe(true)
  })

  it.each(nonChunkErrors)('普通网络/业务错误应判定为 false：%s', (message) => {
    expect(isChunkLoadError(new Error(message))).toBe(false)
  })

  it('error.name=ChunkLoadError 时即便 message 为空也判定为 true（webpack）', () => {
    const err = new Error('')
    err.name = 'ChunkLoadError'
    expect(isChunkLoadError(err)).toBe(true)
  })

  it('大小写不敏感（Safari / 自研 WebView 措辞不统一）', () => {
    expect(isChunkLoadError(new Error('IMPORTING A MODULE SCRIPT FAILED'))).toBe(true)
    expect(isChunkLoadError(new Error('loading chunk 12 failed'))).toBe(true)
  })
})
