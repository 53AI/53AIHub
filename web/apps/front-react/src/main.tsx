import { initErrorReporter, setLogLevel, setupChunkErrorHandler } from '@km/shared-utils'
import { ConfigProvider } from 'antd'
import zhCN from 'antd/locale/zh_CN'
import React from 'react'
import ReactDOM from 'react-dom/client'
import { App } from './App'
import { useUserStore } from './stores'
import { getEnvConfig } from './api/modules/env-config'
import { setupGlobalMethods } from './global/methods'
import { fetchPasswordStrength } from './hooks/usePasswordPolicy'
import { setupRouter } from './router'
import './locales'

// Styles
import 'antd/dist/reset.css'
import './styles/index.css'
import '@km/hub-ui-x-react/index.css'

// 尽早初始化 chunk 错误处理（在任何路由加载之前）
setupChunkErrorHandler()

// 尽早初始化错误上报器（window error / unhandledrejection / chunk / React 边界）
// 接口未定前先用占位路径；dev 模式下只打本地日志不上报
initErrorReporter({
  app: 'front',
  endpoint: '/api/client-errors',
  dev: import.meta.env.DEV,
  getUser: () => {
    const info = useUserStore.getState().info
    if (!info.user_id) return null
    return {
      userId: String(info.user_id),
      username: info.username,
      nickname: info.nickname,
      eid: info.eid,
      role: String(info.role)
    }
  }
})

// 生产环境关闭 debug 级日志，warn/error 保留；开发环境保持全量输出
setLogLevel(import.meta.env.DEV ? 'debug' : 'warn')

/**
 * 从当前 URL 提取 share_token 写入 sessionStorage。
 * 进入 /share/recording/live/* 路由时（如 Flutter WebView 嵌入场景），URL 上
 * 携带 ?token=… 作为分享鉴权。但很多 WebView 跳转 / nginx fallback / 隐私扩展
 * 会吃掉 query，所以 main 启动时立即提取并写入 sessionStorage，供 axios 拦截器
 * 全局兜底读取，保证 layout 的 loadShortcuts/loadConversations/loadAgentList 等
 * 请求也能用上鉴权，不会全部 401。
 */
function pickupShareToken() {
  if (typeof window === 'undefined') return
  try {
    const url = new URL(window.location.href)
    if (url.pathname.startsWith('/share/recording/live/')) {
      const token = url.searchParams.get('token')
      if (token) {
        sessionStorage.setItem('share_token', token)
      }
    }
  } catch {
    // 静默忽略 URL 解析错误
  }
}
pickupShareToken()

// 异步加载 SVG 图标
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

// Setup global methods
setupGlobalMethods()

/** 从后端拉取 env-config，写入 window 供 config 按需读取 */
async function fetchEnvConfig(): Promise<void> {
  try {
    const res = await getEnvConfig()
    if (res?.code === 0 && res?.data) {
      if (res.data.kk_base_url != null) {
        ;(window as any).kkfileview_url = res.data.kk_base_url
      }
    }
  } catch {
    // 静默失败，使用 .env 或默认值
  }
}

// Bootstrap the application
async function bootstrap() {
  // 先获取环境配置
  await fetchEnvConfig()

  // 预取密码强度策略（不 await，不拖慢首屏；失败静默走兑底档位）
  void fetchPasswordStrength()

  // Setup router and wait for it to be ready
  await setupRouter()

  ReactDOM.createRoot(document.getElementById('root')!).render(
    <React.StrictMode>
      <ConfigProvider
        locale={zhCN}
        button={{ autoInsertSpace: false }}
        modal={{
          centered: true,
          mask: { closable: false }
        }}
      >
        <App />
      </ConfigProvider>
    </React.StrictMode>
  )
}

bootstrap()
