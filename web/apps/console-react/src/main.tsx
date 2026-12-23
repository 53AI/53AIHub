import { initErrorReporter, setLogLevel, setupChunkErrorHandler } from '@km/shared-utils'
import React from 'react'
import ReactDOM, { type Root } from 'react-dom/client'
import { App } from './App'
import { setupGlobalConfig } from './global'
import { useUserStore } from './stores'
import { DOMAIN_NOT_BOUND_EVENT, isDomainNotBoundResponse } from './utils/domain-not-bound'
import { DomainNotBound } from './views/exception/DomainNotBound'

import './locales'

import 'antd/dist/reset.css'
import './styles/index.css'

// 尽早初始化 chunk 错误处理（在任何路由加载之前）
setupChunkErrorHandler()

// 尽早初始化错误上报器（window error / unhandledrejection / chunk / React 边界）
// 接口未定前先用占位路径；dev 模式下只打本地日志不上报
initErrorReporter({
  app: 'console',
  endpoint: '/api/client-errors',
  dev: import.meta.env.DEV,
  getUser: () => {
    const info = useUserStore.getState().info
    if (!info.user_id) return null
    const pick = (key: string): string => {
      const value = info[key]
      return typeof value === 'string' || typeof value === 'number' ? String(value) : ''
    }
    return {
      userId: String(info.user_id),
      username: pick('username'),
      nickname: pick('nickname'),
      eid: info.eid,
      role: pick('role')
    }
  }
})

// 生产环境关闭 debug 级日志，warn/error 保留；开发环境保持全量输出
setLogLevel(import.meta.env.DEV ? 'debug' : 'warn')

// 异步加载 SVG 图标，加载完成后标记 window 状态
if (typeof window !== 'undefined') {
  const loadSvgIcons = async () => {
    try {
      await import('virtual:svg-icons-register')
      ;(window as any).__svg_icons_loaded__ = true
      window.dispatchEvent(new Event('svg-icons-loaded'))
    } catch (error) {
      console.warn('SVG图标加载失败:', error)
    }
  }

  if (typeof requestIdleCallback !== 'undefined') {
    requestIdleCallback(loadSvgIcons, { timeout: 2000 })
  } else {
    setTimeout(loadSvgIcons, 2000)
  }
}

// Bootstrap the application
let domainNotBound = false
let appRoot: Root | undefined

function renderApp() {
  appRoot?.render(
    <React.StrictMode>{domainNotBound ? <DomainNotBound /> : <App />}</React.StrictMode>
  )
}

window.addEventListener(DOMAIN_NOT_BOUND_EVENT, () => {
  domainNotBound = true
  renderApp()
})

async function bootstrap() {
  setupGlobalConfig()
  const { api_host } = await import('@/utils/config')
  const controller = new AbortController()
  const timeout = window.setTimeout(() => controller.abort(), 3000)
  const response = await fetch(`${api_host}/api/version`, {
    signal: controller.signal
  }).catch(() => null)
  window.clearTimeout(timeout)
  const body = await response?.json().catch(() => null)
  domainNotBound ||= isDomainNotBoundResponse(body)
  if (!domainNotBound) {
    const { ensureDevSsoLogin } = await import('@/utils/dev-sso')
    await ensureDevSsoLogin()
  }
  appRoot = ReactDOM.createRoot(document.getElementById('root')!)
  renderApp()
}

bootstrap()
