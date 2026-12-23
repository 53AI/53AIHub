import '@testing-library/jest-dom'
import { cleanup } from '@testing-library/react'
import { afterEach, vi } from 'vitest'

/**
 * shared-business 测试环境垫片。
 *
 * 与 apps/front-react/src/test/setup.ts 保持同一组 DOM 垫片：jsdom 缺
 * matchMedia / ResizeObserver / IntersectionObserver，React 组件与 antd 渲染会直接抛错。
 */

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

afterEach(() => {
  cleanup()
})

Object.defineProperty(window, 'matchMedia', {
  writable: true,
  value: vi.fn().mockImplementation((query: string) => ({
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

global.ResizeObserver = vi.fn().mockImplementation(() => ({
  observe: vi.fn(),
  unobserve: vi.fn(),
  disconnect: vi.fn()
}))

global.IntersectionObserver = vi.fn().mockImplementation(() => ({
  observe: vi.fn(),
  unobserve: vi.fn(),
  disconnect: vi.fn()
}))

window.scrollTo = vi.fn()
