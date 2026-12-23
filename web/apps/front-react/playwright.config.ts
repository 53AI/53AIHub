/**
 * Playwright E2E 测试配置（前台）
 *
 * 默认走 mock 模式（VITE_MOCK=true），不需要真实后端：
 * - webServer 自动起 `pnpm dev:mock --port 8164`
 * - 设 E2E_BASE_URL 则指向外部已提供的服务（如真实后端），不再自起
 */
import { existsSync } from 'node:fs'
import { defineConfig, devices } from '@playwright/test'

const PORT = Number(process.env.E2E_PORT) || 8164
const BASE_URL = process.env.E2E_BASE_URL || `http://localhost:${PORT}/`

/** 本机已安装的系统 Chrome（Windows / macOS / Linux 常见路径） */
const detectSystemChrome = (): string | undefined => {
  const candidates = [
    process.env.CHROME_PATH,
    'C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe',
    'C:\\Program Files (x86)\\Google\\Chrome\\Application\\chrome.exe',
    '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
    '/usr/bin/google-chrome'
  ].filter((p): p is string => !!p)
  return candidates.find((p) => existsSync(p))
}

// 浏览器选择优先级：
// 1. E2E_CHANNEL 显式指定（如 chrome / msedge）—— 走 Playwright channel
// 2. 有系统 Chrome —— 走 channel: 'chrome'，不依赖 Playwright 自带的 172MB 下载
// 3. 都没有 —— 用 Playwright 默认 chromium（需先跑 playwright install chromium）
//
// 默认不写死 chromium：本机/离线环境常常只有系统 Chrome，
// 否则 `pnpm test:e2e` 会直接报 Executable doesn't exist。
const CHANNEL = process.env.E2E_CHANNEL || (detectSystemChrome() ? 'chrome' : undefined)

export default defineConfig({
  testDir: './e2e',
  fullyParallel: true,
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 2 : 0,
  workers: 1,
  reporter: 'line',
  use: {
    // 无头环境没有桌面，非 CI 也默认 headless；
    // 需要一个可见浏览器时设 E2E_HEADED=1。
    headless: process.env.E2E_HEADED ? false : true,
    baseURL: BASE_URL,
    trace: 'on-first-retry',
    screenshot: 'only-on-failure',
    ignoreHTTPSErrors: true,
    actionTimeout: 10_000,
    navigationTimeout: 30_000,
    locale: 'zh-CN',
    viewport: { width: 1920, height: 1080 }
  },
  projects: [
    {
      name: 'chromium',
      use: {
        ...devices['Desktop Chrome'],
        // channel 缺省时用 Playwright 自带 chromium（已装）；
        // 有系统 Chrome 时自动走 channel，原因见 CHANNEL 注释。
        ...(CHANNEL ? { channel: CHANNEL } : {})
      }
    }
  ],
  webServer: process.env.E2E_BASE_URL
    ? undefined
    : {
        // .env.mock 把 API 地址写死为 http://localhost:5173，而 E2E 跑在另一个端口，
        // 不同源会导致请求打不到 mock；webServer 会把本端口写成进程环境变量，
        // 让 API 指向同源 mock 中间件（用 cross-env 兼容 Windows）。
        command: `cross-env VITE_GLOB_API_HOST=http://localhost:${PORT} pnpm dev:mock --port ${PORT} --strictPort`,
        url: BASE_URL,
        timeout: 180 * 1000,
        reuseExistingServer: !process.env.CI
      }
})
