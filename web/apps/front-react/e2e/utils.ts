/**
 * 前台 E2E 测试共享工具
 *
 * 认证方式：走 localStorage 注入登录态（前台路由守卫读 localStorage.access_token）。
 * mock 模式下任意非空 token 即可通过登录态检查；未登录用例由测试显式清掉。
 */
import type { BrowserContext, Page } from '@playwright/test'

export const AUTH_STATE = {
  access_token: process.env.E2E_ACCESS_TOKEN || 'mock-e2e-access-token',
  site_token: process.env.E2E_SITE_TOKEN || 'mock-e2e-site-token',
  user_info:
    process.env.E2E_USER_INFO ||
    JSON.stringify({
      access_token: 'mock-e2e-access-token',
      user_id: 1,
      eid: '58aQZn',
      is_new_user: false,
      nickname: 'E2E 用户',
      username: 'e2e',
      role: 10,
      status: 1,
      type: 2,
      mobile: '13800000000',
      group_ids: [71, 72]
    })
}

/** 注入登录态。传 null 则清掉（用于验证未登录行为）。 */
export async function setupAuth(context: BrowserContext, options: { loggedIn?: boolean } = {}) {
  const { loggedIn = true } = options
  await context.addInitScript(
    ({ auth, isLoggedIn }) => {
      if (isLoggedIn) {
        localStorage.setItem('access_token', auth.access_token)
        localStorage.setItem('site_token', auth.site_token)
        localStorage.setItem('user_info', auth.user_info)
      } else {
        localStorage.removeItem('access_token')
        localStorage.removeItem('site_token')
        localStorage.removeItem('user_info')
      }
      // 固定中文，避免断言文案随机器语言变化
      localStorage.setItem('default_lang', 'zh-cn')
    },
    { auth: AUTH_STATE, isLoggedIn: loggedIn }
  )
}

/** 导航并等页面可交互（首次冷启动按需编译可能中断，重试 3 次） */
export async function navigateTo(page: Page, path: string) {
  let lastError: unknown
  for (let attempt = 0; attempt < 3; attempt++) {
    try {
      await page.goto(path)
      await page.waitForLoadState('domcontentloaded')
      lastError = undefined
      break
    } catch (error) {
      lastError = error
    }
  }
  if (lastError) throw lastError
  // 等首屏接口（mock 有 ~300ms 模拟延迟）落地
  await page.waitForTimeout(1000)
}

/** 常用选择器 */
export const selectors = {
  modal: '.ant-modal',
  /** 登录弹窗（带 .login-modal；页面上可能有其它 ant-modal，如卡片里的「添加技能」） */
  loginModal: '.ant-modal.login-modal',
  modalVisible: '.ant-modal:visible',
  /** 分类 Tabs 容器（三个页面的 Tabs 分别带 index-tabs / prompt-tabs / toolkit-tabs） */
  tabs: '[class*="-tabs"]',
  pagination: '.ant-pagination',
  paginationActive: '.ant-pagination-item-active',
  empty: '.ant-empty-description',
  spinner: '.ant-spin',
  select: '.ant-select',
  selectItem: '.ant-select-dropdown .ant-select-item'
}

/**
 * 分类 Tab 定位
 *
 * 共享 Tabs 组件渲染的是普通 div（无 role=tab），只能按文本定位；
 * 限定在 Tabs 容器内，避免和卡片里的分组标签同名撞上。
 */
export const tab = (page: Page, name: string) =>
  page.locator(selectors.tabs).getByText(name, { exact: true }).first()

/**
 * 列表页搜索
 *
 * 共享 Search 组件默认是「折叠态」（仅显示一个搜索图标+文字，点击后才渲染 input），
 * 所以先点开再输入。桌面端/移动端各有一个搜索入口，只取可见的那个。
 */
export async function searchList(page: Page, keyword: string) {
  // 折叠态入口：带搜索图标与「搜索」文字的可点击块
  const collapsed = page
    .locator('div')
    .filter({ hasText: /^搜索$/ })
    .first()
  if (await collapsed.isVisible().catch(() => false)) {
    await collapsed.click()
  }
  // 展开后的输入框（桌面端 placeholder 带模块名，顿号拼接）
  const input = page.locator('input[placeholder*="搜索"]').first()
  await input.waitFor({ state: 'visible', timeout: 10_000 })
  await input.fill(keyword)
}

/** 卡片容器（三个模块的列表卡片分别挂了 group/hover 类，用稳定的 class 前缀定位） */
export const listSelectors = {
  /** 技能库卡片 */
  skillCard: '.grid > div.group',
  /** 工具箱卡片 */
  toolkitCard: '.grid > div.min-h-20',
  /** 提示词卡片 */
  promptCard: '.grid > div.group'
}
