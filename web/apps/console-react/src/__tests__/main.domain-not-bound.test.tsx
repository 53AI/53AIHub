import { waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { DOMAIN_NOT_BOUND_EVENT } from '../utils/domain-not-bound'

const mocks = vi.hoisted(() => {
  const root = { render: vi.fn() }
  return {
    root,
    createRoot: vi.fn(() => root),
    App: vi.fn(() => null),
    DomainNotBound: vi.fn(() => null),
    ensureDevSsoLogin: vi.fn().mockResolvedValue(undefined)
  }
})

vi.mock('react-dom/client', () => ({ default: { createRoot: mocks.createRoot } }))
vi.mock('@km/shared-utils', () => ({
  initErrorReporter: vi.fn(),
  setLogLevel: vi.fn(),
  setupChunkErrorHandler: vi.fn()
}))
vi.mock('../App', () => ({ App: mocks.App }))
vi.mock('../global', () => ({ setupGlobalConfig: vi.fn() }))
vi.mock('../stores', () => ({ useUserStore: { getState: () => ({ info: {} }) } }))
vi.mock('../locales', () => ({}))
vi.mock('../views/exception/DomainNotBound', () => ({ DomainNotBound: mocks.DomainNotBound }))
vi.mock('@/utils/config', () => ({ api_host: 'https://tenant.test' }))
vi.mock('@/utils/dev-sso', () => ({ ensureDevSsoLogin: mocks.ensureDevSsoLogin }))

function renderedChild(index = -1) {
  const element = mocks.root.render.mock.calls.at(index)?.[0]
  return element?.props.children
}

describe('console bootstrap domain binding response', () => {
  const domainListeners: EventListenerOrEventListenerObject[] = []

  beforeEach(() => {
    vi.resetModules()
    document.body.innerHTML = '<div id="root"></div>'
    const originalAddEventListener = window.addEventListener.bind(window)
    vi.spyOn(window, 'addEventListener').mockImplementation((type, listener, options) => {
      if (type === DOMAIN_NOT_BOUND_EVENT) domainListeners.push(listener)
      originalAddEventListener(type, listener, options)
    })
  })

  afterEach(() => {
    for (const listener of domainListeners) {
      window.removeEventListener(DOMAIN_NOT_BOUND_EVENT, listener)
    }
    domainListeners.length = 0
    vi.restoreAllMocks()
    vi.unstubAllGlobals()
    vi.clearAllMocks()
  })

  it('启动探测返回 404/code 18 时跳过 SSO 并渲染未绑定提示页', async () => {
    vi.stubGlobal('requestIdleCallback', vi.fn())
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue({
        status: 404,
        json: async () => ({ code: 18, message: '当前网址不存在企业，请检查网址' })
      })
    )

    await import('../main')
    await waitFor(() => expect(mocks.root.render).toHaveBeenCalledTimes(1))
    expect(renderedChild().type).toBe(mocks.DomainNotBound)
    expect(mocks.ensureDevSsoLogin).not.toHaveBeenCalled()
  })

  it('启动后任一 API 返回 404/code 18 时切换到未绑定提示页', async () => {
    vi.stubGlobal('requestIdleCallback', vi.fn())
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ json: async () => ({ code: 0 }) }))

    await import('../main')
    await waitFor(() => expect(mocks.root.render).toHaveBeenCalledTimes(1))
    expect(renderedChild().type).toBe(mocks.App)
    expect(mocks.ensureDevSsoLogin).toHaveBeenCalledOnce()

    const { service } = await import('../api/config')
    const originalAdapter = service.defaults.adapter
    service.defaults.adapter = async (config) => {
      throw Object.assign(new Error('Request failed with status code 404'), {
        config,
        response: {
          status: 404,
          data: { code: 18, message: '当前网址不存在企业，请检查网址' },
          config
        }
      })
    }

    try {
      await expect(service.get('/api/enterprises/current')).rejects.toMatchObject({
        response: { status: 404, data: { code: 18 } }
      })
      await waitFor(() => expect(mocks.root.render).toHaveBeenCalledTimes(2))
      expect(renderedChild().type).toBe(mocks.DomainNotBound)
    } finally {
      service.defaults.adapter = originalAdapter
    }
  })
})
