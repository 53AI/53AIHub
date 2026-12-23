import '@testing-library/jest-dom'
import { cleanup } from '@testing-library/react'
import { afterEach, beforeAll, vi } from 'vitest'

function createStorageMock(): Storage {
  const store = new Map<string, string>()

  return {
    get length() {
      return store.size
    },
    clear: vi.fn(() => store.clear()),
    getItem: vi.fn((key: string) => store.get(key) ?? null),
    key: vi.fn((index: number) => Array.from(store.keys())[index] ?? null),
    removeItem: vi.fn((key: string) => {
      store.delete(key)
    }),
    setItem: vi.fn((key: string, value: string) => {
      store.set(key, String(value))
    })
  }
}

function hasStorage(name: 'localStorage' | 'sessionStorage'): boolean {
  const descriptor = Object.getOwnPropertyDescriptor(globalThis, name)
  return Boolean(descriptor && 'value' in descriptor && descriptor.value)
}

if (!hasStorage('localStorage')) {
  Object.defineProperty(globalThis, 'localStorage', {
    configurable: true,
    value: createStorageMock()
  })
}

if (!hasStorage('sessionStorage')) {
  Object.defineProperty(globalThis, 'sessionStorage', {
    configurable: true,
    value: createStorageMock()
  })
}

// Cleanup after each test
afterEach(() => {
  cleanup()
})

// 生产代码在 main.tsx 里挂载 window 全局方法（$getPublicPath / $t 等），
// 单测不经过 main.tsx，这里补上，避免组件用到 window.$getPublicPath 时报 not a function。
beforeAll(async () => {
  const { setupGlobalMethods } = await import('@/global/methods')
  setupGlobalMethods()
})

// Mock window.matchMedia
Object.defineProperty(window, 'matchMedia', {
  writable: true,
  value: vi.fn().mockImplementation((query) => ({
    matches: false,
    media: query,
    onchange: null,
    addListener: vi.fn(),
    removeListener: vi.fn(),
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
    dispatchEvent: vi.fn()
  }))
})

// 全局垫片。
//
// 这里必须用真正的 class 而不是 vi.fn().mockImplementation(...)：
// 用例里一旦调用 vi.restoreAllMocks()（例如 RecordingFlutterPanel / Chat 系列用例），
// mock 实现的返回值会被恢复成 undefined，后续 new Observer().observe() 直接抛
// 「observer.observe is not a function」。用 class 不受 restore 影响。
class ResizeObserverStub implements ResizeObserver {
  observe(): void {}
  unobserve(): void {}
  disconnect(): void {}
}

class IntersectionObserverStub implements IntersectionObserver {
  readonly root = null
  readonly rootMargin = ''
  readonly thresholds: ReadonlyArray<number> = []
  observe(): void {}
  unobserve(): void {}
  disconnect(): void {}
  takeRecords(): IntersectionObserverEntry[] {
    return []
  }
}

global.ResizeObserver = ResizeObserverStub as unknown as typeof ResizeObserver
global.IntersectionObserver = IntersectionObserverStub as unknown as typeof IntersectionObserver

// Mock scrollTo
window.scrollTo = vi.fn()

// Mock getSelection
window.getSelection = vi.fn().mockImplementation(() => ({
  rangeCount: 0,
  getRangeAt: vi.fn(),
  removeAllRanges: vi.fn(),
  addRange: vi.fn()
}))

// jsdom 不支持 CSS `:has()`：antd Form 会注入
// `.ant-form-item-control-input-content:has(> .ant-switch:only-child, > .ant-rate:only-child)`，
// user-event 读取计算样式时 jsdom 会用它做元素匹配，nwsapi 生成非法选择器并抛错，
// 导致「渲染了 antd Form 的用例一旦交互就崩」。这里在该规则真的触发报错时把它从样式表里删掉后重试。
const stripUnsupportedHasRules = (): number => {
  let removed = 0
  for (const sheet of Array.from(document.styleSheets)) {
    let rules: CSSRule[] = []
    try {
      rules = Array.from(sheet.cssRules)
    } catch {
      continue
    }
    for (let i = rules.length - 1; i >= 0; i--) {
      const selectorText = (rules[i] as CSSStyleRule).selectorText
      if (typeof selectorText === 'string' && selectorText.includes(':has(')) {
        try {
          sheet.deleteRule(i)
          removed += 1
        } catch {
          // 忽略无法删除的规则
        }
      }
    }
  }
  return removed
}

const nativeGetComputedStyle = window.getComputedStyle.bind(window)
window.getComputedStyle = ((element: Element, pseudoElt?: string | null) => {
  // jsdom 不实现伪元素：传入非空 pseudoElt 会走 notImplemented 刷 stderr 噪声
  // （antd 的 measureScrollbarSize 会传 '::-webkit-scrollbar'），
  // 且伪元素样式在 jsdom 中本就取不到，这里直接忽略该参数。
  if (pseudoElt !== undefined && pseudoElt !== null && pseudoElt !== '') {
    return nativeGetComputedStyle(element)
  }
  try {
    return nativeGetComputedStyle(element)
  } catch (error) {
    if (stripUnsupportedHasRules() === 0) throw error
    return nativeGetComputedStyle(element)
  }
}) as typeof window.getComputedStyle
