/**
 * 提示词（prompt）E2E 测试
 *
 * 只覆盖关键流程：页面落地渲染、分类切换、关键词搜索、进详情。
 * 过滤/排序/复制权限逻辑已在单元测试覆盖：
 * @see src/views/prompt/components/List.test.tsx
 * @see src/views/prompt/components/GroupList.test.tsx
 */
import { expect, test } from '@playwright/test'
import { navigateTo, searchList, selectors, setupAuth, tab } from './utils'

test.describe('提示词 · 探索', () => {
  test.beforeEach(async ({ context, page }) => {
    await setupAuth(context)
    await navigateTo(page, '/prompt')
  })

  test('列表页能落地渲染（分类 + 提示词卡片）', async ({ page }) => {
    await expect(page.locator(selectors.tabs)).toBeVisible({ timeout: 15_000 })
    await expect(tab(page, '全部')).toBeVisible()
    await expect(tab(page, '写作助手')).toBeVisible()

    await expect(page.getByText('Code Reviewer')).toBeVisible({ timeout: 15_000 })
    await expect(page.getByText('Technical Writer')).toBeVisible()
  })

  test('切换分类后只展示该分类的提示词', async ({ page }) => {
    await tab(page, '写作助手').click()

    await expect(page.getByText('Technical Writer')).toBeVisible({ timeout: 15_000 })
    await expect(page.getByText('Code Reviewer')).toBeHidden()
  })

  test('关键词搜索过滤列表', async ({ page }) => {
    await searchList(page, 'Code')

    await expect(page.getByText('Code Reviewer')).toBeVisible({ timeout: 15_000 })
    await expect(page.getByText('Technical Writer')).toBeHidden()
  })

  test('搜索无结果显示空状态', async ({ page }) => {
    await searchList(page, 'zzz-不存在的提示词')

    await expect(page.locator(selectors.empty)).toBeVisible({ timeout: 15_000 })
  })

  test('点击卡片进入提示词详情页', async ({ page }) => {
    await page.getByText('Code Reviewer').click()

    await expect(page).toHaveURL(/\/prompt\/1/)
  })
})

test.describe('提示词 · 复制闭环', () => {
  test.beforeEach(async ({ context, page }) => {
    await setupAuth(context)
    // hasAccess 取 /api/users/me 的 group_ids 与详情交集，mock 默认空，补成 [71,72]
    await page.route('**/api/users/me', async (route) => {
      const res = await route.fetch()
      const json = await res.json()
      json.data.group_ids = [71, 72]
      await route.fulfill({ json })
    })
    // 详情默认 group_ids=[42] 与用户组[71,72]无交集，改造成有交集以显示复制按钮
    await page.route('**/api/prompts/1', async (route) => {
      const res = await route.fetch()
      const json = await res.json()
      json.data.group_ids = [71]
      await route.fulfill({ json })
    })
    await navigateTo(page, '/prompt/1')
  })

  test('复制提示词内容成功', async ({ page }) => {
    // 桌面端复制按钮在 hover 浮层里，先 hover 所属 group 容器
    const group = page
      .locator('div.group')
      .filter({ has: page.locator('button', { hasText: '复制' }) })
      .first()
    await group.hover()

    const copyBtn = group.getByRole('button', { name: '复制' })
    await expect(copyBtn).toBeVisible({ timeout: 10_000 })
    await copyBtn.click()

    await expect(page.getByText('已复制')).toBeVisible({ timeout: 10_000 })
  })
})
