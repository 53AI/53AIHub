/**
 * AI 工具箱（toolkit）E2E 测试
 *
 * 只覆盖关键流程：页面落地渲染、分类切换、关键词搜索、直接访问新开链接。
 * 访问面板/权限逻辑已在单元测试覆盖：
 * @see src/views/toolkit/components/List.test.tsx
 * @see src/views/toolkit/components/GroupList.test.tsx
 */
import { expect, test } from '@playwright/test'
import { listSelectors, navigateTo, searchList, selectors, setupAuth, tab } from './utils'

test.describe('AI 工具箱 · 探索', () => {
  test.beforeEach(async ({ context, page }) => {
    await setupAuth(context)
    await navigateTo(page, '/toolkit')
  })

  test('列表页能落地渲染（分类 + 分组标题 + 工具卡片）', async ({ page }) => {
    await expect(page.locator(selectors.tabs)).toBeVisible({ timeout: 15_000 })
    await expect(tab(page, '全部')).toBeVisible()
    await expect(tab(page, '办公协作')).toBeVisible()

    await expect(page.getByRole('heading', { name: '办公协作' })).toBeVisible({ timeout: 15_000 })
    await expect(page.getByText('会议纪要助手')).toBeVisible()
  })

  test('切换分类后只展示该分类的工具', async ({ page }) => {
    await tab(page, '研发工具').click()

    await expect(page.getByText('代码评审工具')).toBeVisible({ timeout: 15_000 })
    await expect(page.getByText('会议纪要助手')).toBeHidden()
  })

  test('关键词搜索过滤列表', async ({ page }) => {
    await searchList(page, '代码')

    await expect(page.getByText('代码评审工具')).toBeVisible({ timeout: 15_000 })
    await expect(page.getByText('会议纪要助手')).toBeHidden()
  })

  test('搜索无结果显示空状态', async ({ page }) => {
    await searchList(page, 'zzz-不存在的工具')

    await expect(page.locator(selectors.empty)).toBeVisible({ timeout: 15_000 })
  })

  test('悬停卡片显示直接访问浮层，点击后新开链接', async ({ page }) => {
    // 拦下 window.open：不依赖外网可达，直接断言呼出的 URL
    await page.addInitScript(() => {
      // @ts-expect-error 测试钩子
      window.__openedUrls = []
      window.open = ((url: string) => {
        // @ts-expect-error 测试钩子
        window.__openedUrls.push(url)
        return null
      }) as typeof window.open
    })
    await page.reload()

    const card = page.locator(listSelectors.toolkitCard).filter({ hasText: '会议纪要助手' })
    await card.hover()

    const directAccess = card.getByRole('button', { name: /直接访问/ })
    await expect(directAccess).toBeVisible({ timeout: 10_000 })
    await directAccess.click()

    const opened = await page.evaluate(
      () => (window as unknown as { __openedUrls: string[] }).__openedUrls
    )
    expect(opened).toContain('https://example.com/meeting')
  })
})

test.describe('AI 工具箱 · 共享账号闭环', () => {
  test.beforeEach(async ({ context, page }) => {
    await setupAuth(context)
    // linksStore 有 5 分钟内存缓存，route 须在页面加载前设置
    await page.route('**/api/ai_links/current', async (route) => {
      const res = await route.fetch()
      const json = await res.json()
      json.data = json.data.map((item: { id: number }) =>
        item.id === 2 ? { ...item, has_share_account: true } : item
      )
      await route.fulfill({ json })
    })
    await page.route('**/api/ai_links/2', async (route) => {
      await route.fulfill({
        json: {
          code: 0,
          message: 'ok',
          data: {
            id: 2,
            name: '会议纪要助手',
            url: 'https://example.com/meeting',
            shared_account: JSON.stringify([{ account: 'demo', password: '123456' }])
          }
        }
      })
    })
    await navigateTo(page, '/toolkit')
  })

  test('通过共享账号菜单打开账号弹窗', async ({ page }) => {
    const card = page.locator(listSelectors.toolkitCard).filter({ hasText: '会议纪要助手' })
    await card.hover()

    const moreBtn = card.locator('.ant-dropdown-trigger').first()
    await expect(moreBtn).toBeVisible({ timeout: 10_000 })
    await moreBtn.click()

    await page.getByRole('menuitem', { name: '共享账号' }).click()

    const modal = page.locator(selectors.modalVisible)
    await expect(modal).toBeVisible({ timeout: 10_000 })
    await expect(modal.getByText('共享账号')).toBeVisible()
    await expect(modal.getByText('demo')).toBeVisible()
    await expect(modal.getByText('123456')).toBeVisible()
  })
})
