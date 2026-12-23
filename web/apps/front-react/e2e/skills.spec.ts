/**
 * 技能库（skills）E2E 测试
 *
 * 只覆盖关键流程：页面落地渲染、分类切换、关键词搜索、进详情。
 * 排序/过滤/空状态等逻辑已在单元测试覆盖：
 * @see src/views/skills/components/SkillList.test.tsx
 * @see src/views/skills/components/GroupList.test.tsx
 */
import { expect, test } from '@playwright/test'
import { listSelectors, navigateTo, searchList, selectors, setupAuth, tab } from './utils'

test.describe('技能库 · 探索', () => {
  test.beforeEach(async ({ context, page }) => {
    await setupAuth(context)
    await navigateTo(page, '/skills')
  })

  test('列表页能落地渲染（分类 + 技能卡片）', async ({ page }) => {
    // 分类 Tabs 来自 /api/groups/type/current/7
    await expect(page.locator(selectors.tabs)).toBeVisible({ timeout: 15_000 })
    await expect(tab(page, '全部')).toBeVisible()
    await expect(tab(page, '办公技能')).toBeVisible()

    // 至少渲染出一张技能卡片
    await expect(page.locator(listSelectors.skillCard).first()).toBeVisible({ timeout: 15_000 })
    await expect(page.getByText('会议助手')).toBeVisible()
  })

  test('切换分类后只展示该分类的技能', async ({ page }) => {
    await tab(page, '开发技能').click()

    await expect(page.getByText('代码评审')).toBeVisible({ timeout: 15_000 })
    await expect(page.getByText('会议助手')).toBeHidden()
  })

  test('关键词搜索过滤列表', async ({ page }) => {
    await searchList(page, '会议')

    await expect(page.getByText('会议助手')).toBeVisible({ timeout: 15_000 })
    await expect(page.getByText('代码评审')).toBeHidden()
  })

  test('搜索无结果显示空状态', async ({ page }) => {
    await searchList(page, 'zzz-不存在的技能')

    await expect(page.locator(selectors.empty)).toBeVisible({ timeout: 15_000 })
  })

  test('点击技能卡片进入详情页', async ({ page }) => {
    await page.getByText('会议助手').click()

    await expect(page).toHaveURL(/\/skills\/skill-1/)
  })
})

test.describe('技能库 · 未登录', () => {
  test('未登录时切换分类弹出登录弹窗', async ({ context, page }) => {
    await setupAuth(context, { loggedIn: false })
    await navigateTo(page, '/skills')

    await tab(page, '办公技能').click()

    await expect(page.locator(selectors.loginModal)).toBeVisible({ timeout: 10_000 })
  })
})

test.describe('技能库 · 添加技能闭环', () => {
  test.beforeEach(async ({ context, page }) => {
    await setupAuth(context)
    // 权限检查读 /api/users/me 的 group_ids（mock 默认空），补成与注入用户一致
    await page.route('**/api/users/me', async (route) => {
      const res = await route.fetch()
      const json = await res.json()
      json.data.group_ids = [71, 72]
      await route.fulfill({ json })
    })
    // 侧边栏快捷方式：造一条 WORK_AI(4) 助理，供添加弹窗默认选中
    await page.route('**/api/my/agent-shortcuts', async (route) => {
      await route.fulfill({
        json: {
          code: 0,
          message: 'ok',
          data: [
            {
              id: 1,
              agent_id: 'a1',
              agent_name: '测试助理',
              agent_logo: '',
              agent_usage: 4
            }
          ]
        }
      })
    })
    await navigateTo(page, '/skills')
  })

  test('添加技能到小助理成功', async ({ page }) => {
    const addRequests: unknown[] = []
    await page.route('**/api/agent/**/skills', async (route) => {
      addRequests.push(route.request().postDataJSON())
      await route.fulfill({ json: { code: 0, message: 'ok', data: null } })
    })

    const card = page.locator(listSelectors.skillCard).filter({ hasText: '会议助手' })
    await card.getByRole('button', { name: '添加' }).click()

    const modal = page.locator(selectors.modalVisible)
    await expect(modal).toBeVisible({ timeout: 10_000 })
    await expect(modal.getByText('添加技能')).toBeVisible()

    await modal.getByRole('button', { name: '确定' }).click()

    await expect(page.getByText('已添加')).toBeVisible({ timeout: 10_000 })
    expect(addRequests).toHaveLength(1)
    expect(Object.values(addRequests[0] as object)).toContain('skill-1')
  })
})

test.describe('技能库 · 权限拦截', () => {
  test.beforeEach(async ({ context, page }) => {
    await setupAuth(context)
    // 用户分组与技能分组[71]无交集 → checkVersionPermission 失败 → 升级弹窗
    await page.route('**/api/users/me', async (route) => {
      const res = await route.fetch()
      const json = await res.json()
      json.data.group_ids = [999]
      await route.fulfill({ json })
    })
    await navigateTo(page, '/skills')
  })

  test('分组无权限时点添加弹出版本升级弹窗且不发添加请求', async ({ page }) => {
    const addRequests: unknown[] = []
    await page.route('**/api/agent/**/skills', async (route) => {
      addRequests.push(route.request().postDataJSON())
      await route.fulfill({ json: { code: 0, message: 'ok', data: null } })
    })

    const card = page.locator(listSelectors.skillCard).filter({ hasText: '会议助手' })
    await card.getByRole('button', { name: '添加' }).click()

    await expect(page.getByText('选择版本')).toBeVisible({ timeout: 10_000 })
    expect(addRequests).toHaveLength(0)
  })
})
