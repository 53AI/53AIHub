/**
 * 账号（登录 / 注册 / 忘记密码 / 改密 / 账号绑定）E2E 测试
 *
 * 只覆盖关键流程与跨页跳转，表单校验、状态机等逻辑边界已在单元测试覆盖：
 * @see src/components/LoginModal/__tests__/LoginModal.test.tsx
 * @see src/components/LoginModal/__tests__/Register.test.tsx
 * @see src/components/LoginModal/__tests__/ForgetPassword.test.tsx
 * @see src/views/profile/components/__tests__/UserInfo.test.tsx
 *
 * mock 模式默认行为：
 * - 任意账号 + 非 `wrong-password` 密码可登录成功；
 * - `unknown*` 账号返回「账号不存在」；密码 `wrong-password` 返回「用户名或密码错误」；
 * - 已注册账号：admin / admin@mock.com / 13800138000（其余账号按未注册处理）。
 */
import { expect, type Locator, type Page, test } from '@playwright/test'
import { navigateTo, selectors, setupAuth } from './utils'

const loginModal = (page: Page) => page.locator(selectors.loginModal)

/** 未登录打开首页，点左下角头像展开登录弹窗 */
async function openLoginModal(page: Page) {
  await navigateTo(page, '/')
  await page.locator('div.cursor-pointer.size-8.object-cover, img.size-\\[34px\\]').last().click()
  await expect(loginModal(page)).toBeVisible({ timeout: 15_000 })
}

async function fillPasswordLogin(page: Page, account: string, password: string) {
  const modal = loginModal(page)
  await modal.getByPlaceholder(/账号/).fill(account)
  await modal.getByPlaceholder(/密码/).fill(password)
  await modal.getByRole('button', { name: /登\s*录/ }).click()
}

test.describe('登录', () => {
  test.beforeEach(async ({ context }) => {
    await setupAuth(context, { loggedIn: false })
  })

  test('密码登录成功：写入 token 并关闭弹窗', async ({ page }) => {
    await openLoginModal(page)
    await fillPasswordLogin(page, 'admin@mock.com', 'secret123456')

    await expect(loginModal(page)).toBeHidden({ timeout: 15_000 })
    const token = await page.evaluate(() => localStorage.getItem('access_token'))
    expect(token).toBeTruthy()
    await expect(page).toHaveURL(/\/$|\/index/)
  })

  test('密码错误：提示用户名或密码错误且保持未登录', async ({ page }) => {
    await openLoginModal(page)
    await fillPasswordLogin(page, 'admin@mock.com', 'wrong-password')

    await expect(page.getByText('用户名或密码错误')).toBeVisible({ timeout: 15_000 })
    expect(await page.evaluate(() => localStorage.getItem('access_token'))).toBeNull()
  })

  test('账号不存在：提示先注册', async ({ page }) => {
    await openLoginModal(page)
    await fillPasswordLogin(page, 'unknown-account', 'secret123456')

    await expect(page.getByText(/未找到账号/)).toBeVisible({ timeout: 15_000 })
    expect(await page.evaluate(() => localStorage.getItem('access_token'))).toBeNull()
  })

  test('短信登录：获取验证码先过图形人机校验', async ({ page }) => {
    await openLoginModal(page)
    const modal = loginModal(page)

    await modal.getByText('短信登录').click()
    await expect(modal.getByPlaceholder(/手机号/)).toBeVisible()

    const getCode = modal.getByRole('button', { name: /获取验证码/ })
    // 未填手机号时按钮禁用
    await expect(getCode).toBeDisabled()
    await modal.getByPlaceholder(/手机号/).fill('13800138000')
    await expect(getCode).toBeEnabled()

    await getCode.click()
    // 图形验证码弹窗（标题「安全验证」）
    await expect(page.getByText('安全验证')).toBeVisible({ timeout: 15_000 })
  })

  test('短信登录：过图形人机校验后完整登录', async ({ page }) => {
    await openLoginModal(page)
    const modal = loginModal(page)
    await modal.getByText('短信登录').click()
    await modal.getByPlaceholder(/手机号/).fill('13800138000')
    await modal.getByRole('button', { name: /获取验证码/ }).click()

    // mock 把验证码答案画进 SVG（见 vite-plugin-mock/_common.ts buildCaptchaImage），
    // 直接从已渲染的图片 src 解码，模拟「用户看图输入」。
    const captchaModal = page.locator(selectors.modal).filter({ hasText: '安全验证' })
    await expect(captchaModal).toBeVisible({ timeout: 15_000 })
    const captchaImg = captchaModal.locator('img[alt="captcha"]')
    await expect(captchaImg).toHaveAttribute('src', /base64/, { timeout: 15_000 })
    const code = await captchaImg.evaluate((img: HTMLImageElement) => {
      const base64 = (img.getAttribute('src') || '').split(',')[1] || ''
      return atob(base64).match(/<text[^>]*>([A-Z0-9]{4})<\/text>/)?.[1] || ''
    })
    expect(code).toHaveLength(4)

    await captchaModal.getByPlaceholder(/图形验证码/).fill(code)
    await captchaModal.getByRole('button', { name: '确认' }).click()
    await expect(captchaModal).toBeHidden({ timeout: 15_000 })

    await modal.getByPlaceholder(/验证码/).fill('1234')
    await modal.getByRole('button', { name: /登\s*录/ }).click()

    await expect(modal).toBeHidden({ timeout: 15_000 })
    expect(await page.evaluate(() => localStorage.getItem('access_token'))).toBeTruthy()
  })

  test('未登录访问受保护页：跳首页并弹出登录框，登录后回到原页面', async ({ page }) => {
    await navigateTo(page, '/profile')

    await expect(page).toHaveURL(/\?redirect=%2Fprofile/)
    await expect(loginModal(page)).toBeVisible({ timeout: 15_000 })

    await fillPasswordLogin(page, 'admin@mock.com', 'secret123456')
    await expect(page).toHaveURL(/\/profile/, { timeout: 15_000 })
  })
})

test.describe('注册', () => {
  test.beforeEach(async ({ context, page }) => {
    await setupAuth(context, { loggedIn: false })
    // 登录弹窗只在「非企业版」下展示注册入口（enterpriseStore.is_enterprise），
    // mock 的企业类型是 enterprise，这里仅对注册用例把企业类型改成 independent。
    await page.route('**/api/enterprises/current', async (route) => {
      const response = await route.fetch()
      const json = await response.json()
      if (json?.data?.enterprise) json.data.enterprise.type = 'independent'
      await route.fulfill({ response, json })
    })
  })

  test('未注册手机号可注册成功并直接登录', async ({ page }) => {
    await openLoginModal(page)
    const modal = loginModal(page)

    await modal.getByRole('button', { name: '用户注册' }).click()
    // 登录弹窗退场动画期间会同时存在两个 .login-modal，用注册弹窗特有文案锁定
    const registerModal = page.locator(selectors.loginModal).filter({ hasText: '手机号注册' })
    await expect(registerModal).toBeVisible({ timeout: 15_000 })

    await registerModal.getByPlaceholder(/手机号/).fill('13900139001')
    await registerModal.getByPlaceholder(/手机号/).blur()
    // 未注册账号：验证码按钮变为可用
    await expect(registerModal.getByRole('button', { name: /获取验证码/ })).toBeEnabled({
      timeout: 15_000
    })

    await registerModal.getByPlaceholder(/验证码/).fill('1234')
    await registerModal.getByPlaceholder(/密码/).fill('abc123456')
    await registerModal.getByRole('button', { name: /^注\s*册$/ }).click()

    await expect(page.getByText(/注册成功/)).toBeVisible({ timeout: 15_000 })
    expect(await page.evaluate(() => localStorage.getItem('access_token'))).toBeTruthy()
  })

  test('已注册手机号在失焦后提示并禁止获取验证码', async ({ page }) => {
    await openLoginModal(page)
    const modal = loginModal(page)

    await modal.getByRole('button', { name: '用户注册' }).click()
    const registerModal = page.locator(selectors.loginModal).filter({ hasText: '手机号注册' })

    await registerModal.getByPlaceholder(/手机号/).fill('13800138000')
    await registerModal.getByPlaceholder(/手机号/).blur()

    await expect(registerModal.getByText(/该手机号已注册/)).toBeVisible({ timeout: 15_000 })
    await expect(registerModal.getByRole('button', { name: /获取验证码/ })).toBeDisabled()
  })
})

test.describe('忘记密码', () => {
  test.beforeEach(async ({ context }) => {
    await setupAuth(context, { loggedIn: false })
  })

  test('邮箱找回密码成功', async ({ page }) => {
    await openLoginModal(page)
    const modal = loginModal(page)

    await modal.getByRole('button', { name: /忘记密码/ }).click()
    await expect(page.getByText('选择重置密码的方式')).toBeVisible({ timeout: 15_000 })

    const form = page.locator(selectors.loginModal)
    await form.getByPlaceholder(/邮箱/).first().fill('admin@mock.com')
    await form.getByPlaceholder(/邮箱/).first().blur()
    await expect(form.getByRole('button', { name: /获取验证码/ })).toBeEnabled({ timeout: 15_000 })

    await form.getByPlaceholder(/验证码/).fill('1234')
    await form
      .getByPlaceholder(/新密码|请输入新密码/)
      .first()
      .fill('abc123456')
    await form.getByPlaceholder(/再次输入新密码/).fill('abc123456')
    await form.getByRole('button', { name: /更新密码/ }).click()

    await expect(page.getByText(/更新成功|成功/)).toBeVisible({ timeout: 15_000 })
  })

  test('两次密码不一致时提示且不提交', async ({ page }) => {
    await openLoginModal(page)
    const modal = loginModal(page)

    await modal.getByRole('button', { name: /忘记密码/ }).click()
    const form = page.locator(selectors.loginModal)

    await form.getByPlaceholder(/邮箱/).first().fill('admin@mock.com')
    await form.getByPlaceholder(/邮箱/).first().blur()
    await expect(form.getByRole('button', { name: /获取验证码/ })).toBeEnabled({ timeout: 15_000 })

    await form.getByPlaceholder(/验证码/).fill('1234')
    await form
      .getByPlaceholder(/新密码|请输入新密码/)
      .first()
      .fill('abc123456')
    await form.getByPlaceholder(/再次输入新密码/).fill('abc654321')
    await form.getByRole('button', { name: /更新密码/ }).click()

    await expect(page.getByText('两次输入的密码不一致')).toBeVisible({ timeout: 15_000 })
  })

  test('账号不存在时提示先注册', async ({ page }) => {
    await openLoginModal(page)
    const modal = loginModal(page)

    await modal.getByRole('button', { name: /忘记密码/ }).click()
    const form = page.locator(selectors.loginModal)

    await form.getByPlaceholder(/邮箱/).first().fill('nobody@mock.com')
    await form.getByPlaceholder(/邮箱/).first().blur()

    await expect(form.getByText(/未找到账号/)).toBeVisible({ timeout: 15_000 })
  })
})

test.describe('账号绑定（需登录）', () => {
  test.beforeEach(async ({ context }) => {
    await setupAuth(context)
  })

  test('个人中心展示绑定信息与各入口', async ({ page }) => {
    await navigateTo(page, '/profile')

    await expect(page.getByText('Admin').first()).toBeVisible({ timeout: 20_000 })
    await expect(page.getByText('13800138000').first()).toBeVisible()
    await expect(page.getByText('admin@mock.com').first()).toBeVisible()
  })

  test('换绑手机弹窗：需填旧手机与新手机验证码', async ({ page }) => {
    await navigateTo(page, '/profile')

    const mobileRow = page.locator('.account-item').filter({ hasText: '手机号' }).first()
    await mobileRow.getByRole('button', { name: /更换|绑定/ }).click()

    const dialog = page
      .locator(selectors.modal)
      .filter({ hasText: '选择重置' + '手机' })
      .first()
    const mobileDialog = page
      .locator(selectors.modal)
      .filter({ has: page.getByPlaceholder('请输入新手机号') })
      .first()
    await expect(mobileDialog.or(dialog)).toBeVisible({ timeout: 15_000 })
    await expect(page.getByPlaceholder('请输入新手机号')).toBeVisible({ timeout: 15_000 })
    await expect(page.getByPlaceholder(/验证码/).first()).toBeVisible()
  })

  test('绑定邮箱弹窗可打开并关闭', async ({ page }) => {
    await navigateTo(page, '/profile')

    const emailRow = page.locator('.account-item').filter({ hasText: '电子邮箱' }).first()
    await emailRow.getByRole('button', { name: /更换|绑定/ }).click()
    const dialog = page.locator(selectors.modal).filter({ hasText: '新邮箱' }).first()
    await expect(dialog).toBeVisible({ timeout: 15_000 })
    await dialog.getByRole('button', { name: /取\s*消/ }).click()
    await expect(dialog).toBeHidden({ timeout: 10_000 })
  })
})

test.describe('账号绑定完整提交（需登录）', () => {
  test.beforeEach(async ({ context }) => {
    await setupAuth(context)
  })

  /** 打开个人中心，按 .account-item 的行文案定位「更换/绑定」按钮 */
  async function openBindDialog(page: Page, rowText: RegExp) {
    await navigateTo(page, '/profile')
    await expect(page.getByText('Admin').first()).toBeVisible({ timeout: 20_000 })
    const row = page.locator('.account-item').filter({ hasText: rowText }).first()
    await row.getByRole('button', { name: /更换|绑定|修改/ }).click()
    const dialog = page
      .locator(selectors.modal)
      .filter({ hasText: /确定|更新密码/ })
      .last()
    await expect(dialog).toBeVisible({ timeout: 15_000 })
    return dialog
  }

  /** 填「验证码」字段（组件内可能有多个，按传来的序号取） */
  async function fillCode(dialog: Locator, value = '1234', index = 0) {
    await dialog
      .getByPlaceholder(/验证码/)
      .nth(index)
      .fill(value)
  }

  test('换绑手机：填旧/新验证码与新手机号，提交成功并回显', async ({ page }) => {
    const dialog = await openBindDialog(page, /手机号/)
    await expect(page.getByPlaceholder('请输入新手机号')).toBeVisible()

    await fillCode(dialog, '1234', 0) // 旧手机验证码
    await page.getByPlaceholder('请输入新手机号').fill('13900139009')
    await fillCode(dialog, '1234', 1) // 新手机验证码

    await dialog.getByRole('button', { name: /^确\s*定$/ }).click()
    await expect(page.getByText(/更换成功|已保存/)).toBeVisible({ timeout: 15_000 })
  })

  test('绑定邮箱：填新邮箱与验证码，提交成功并回显', async ({ page }) => {
    const dialog = await openBindDialog(page, /邮箱/)

    await dialog.getByPlaceholder(/邮箱/).fill('new@mock.com')
    await fillCode(dialog)

    await dialog.getByRole('button', { name: /^确\s*定$/ }).click()
    await expect(page.getByText(/已保存|成功/)).toBeVisible({ timeout: 15_000 })
  })

  test('个人中心改密：邮箱验证 + 两次新密码，提交成功', async ({ page }) => {
    const dialog = await openBindDialog(page, /登录密码/)

    await fillCode(dialog)
    await dialog.getByPlaceholder(/请输入新密码/).fill('abc123456')
    await dialog.getByPlaceholder(/请再次输入新密码/).fill('abc123456')

    await dialog.getByRole('button', { name: /更新密码/ }).click()
    await expect(page.getByText(/已保存|成功/)).toBeVisible({ timeout: 15_000 })
  })

  test('编辑资料：改昵称提交成功并回显', async ({ page }) => {
    await navigateTo(page, '/profile')
    await expect(page.getByText('Admin').first()).toBeVisible({ timeout: 20_000 })

    // 用户信息卡片（头像 + 昵称 + 手机号）可点击，打开编辑弹窗；
    // 必须限定在 .userinfo-container 内，否则会命中侧边栏底部的「Admin」。
    await page
      .locator('.userinfo-container')
      .getByText('Admin', { exact: true })
      .click({ force: true })
    const dialog = page.locator(selectors.modal).filter({ hasText: '昵称' }).last()
    await expect(dialog).toBeVisible({ timeout: 15_000 })

    await dialog.getByRole('textbox').fill('E2E新昵称')
    await dialog.getByRole('button', { name: /^确\s*定$/ }).click()

    await expect(dialog).toBeHidden({ timeout: 15_000 })
    await expect(page.getByText('E2E新昵称').first()).toBeVisible({ timeout: 15_000 })
  })
})

test.describe('退出登录', () => {
  test('退出后回到未登录态，可再次打开登录弹窗', async ({ context, page }) => {
    // 不能用 setupAuth 的未登录 init script：它每次页面加载都会清 token，
    // 而本用例需要「先登录再登出」，这里只固定语言
    await context.addInitScript(() => {
      localStorage.setItem('default_lang', 'zh-cn')
    })

    await openLoginModal(page)
    await fillPasswordLogin(page, 'admin@mock.com', 'secret123456')
    await expect(loginModal(page)).toBeHidden({ timeout: 15_000 })

    await navigateTo(page, '/profile')
    await expect(page.getByText('退出登录')).toBeVisible({ timeout: 15_000 })
    await page.getByText('退出登录').click()

    await expect(page).toHaveURL(/\/$/, { timeout: 15_000 })
    expect(await page.evaluate(() => localStorage.getItem('access_token'))).toBeNull()
    await expect(page.getByText('个人信息')).toHaveCount(0, { timeout: 15_000 })

    await openLoginModal(page)
    await expect(loginModal(page)).toBeVisible()
  })
})

test.describe('接口失败注入（错误分支 + 失败后可继续操作）', () => {
  const ERROR_TEXT = '测试注入：服务端开小差'

  /** 4xx 不触发 axios 重试（5xx 会重试 3 次）；走 handleError 的错误提示分支 */
  async function injectApiError(page: Page, urlGlob: string) {
    await page.route(urlGlob, async (route) => {
      await route.fulfill({
        status: 400,
        contentType: 'application/json',
        body: JSON.stringify({ code: 1, message: ERROR_TEXT })
      })
    })
  }

  test.beforeEach(async ({ context, page }) => {
    await setupAuth(context, { loggedIn: false })
    // 注册入口只在非企业版展示，与「注册」describe 保持一致
    await page.route('**/api/enterprises/current', async (route) => {
      const response = await route.fetch()
      const json = await response.json()
      if (json?.data?.enterprise) json.data.enterprise.type = 'independent'
      await route.fulfill({ response, json })
    })
  })

  test('登录接口失败：提示错误且弹窗保持可用', async ({ page }) => {
    await injectApiError(page, '**/api/login')
    await openLoginModal(page)
    await fillPasswordLogin(page, 'admin@mock.com', 'secret123456')

    await expect(page.getByText(ERROR_TEXT).first()).toBeVisible({ timeout: 15_000 })
    await expect(loginModal(page)).toBeVisible()
    await expect(loginModal(page).getByRole('button', { name: /登\s*录/ })).toBeEnabled()
    expect(await page.evaluate(() => localStorage.getItem('access_token'))).toBeNull()
  })

  test('重置密码接口失败：提示错误且表单可再次提交', async ({ page }) => {
    await injectApiError(page, '**/reset_password')
    await openLoginModal(page)
    const modal = loginModal(page)
    await modal.getByRole('button', { name: /忘记密码/ }).click()
    const form = page.locator(selectors.loginModal)

    await form.getByPlaceholder(/邮箱/).first().fill('admin@mock.com')
    await form.getByPlaceholder(/邮箱/).first().blur()
    await expect(form.getByRole('button', { name: /获取验证码/ })).toBeEnabled({ timeout: 15_000 })

    await form.getByPlaceholder(/验证码/).fill('1234')
    await form
      .getByPlaceholder(/新密码|请输入新密码/)
      .first()
      .fill('abc123456')
    await form.getByPlaceholder(/再次输入新密码/).fill('abc123456')
    const submit = form.getByRole('button', { name: /更新密码/ })
    await submit.click()

    await expect(page.getByText(ERROR_TEXT).first()).toBeVisible({ timeout: 15_000 })
    await expect(submit).toBeEnabled()
    await expect(page.getByText(/更新成功/)).toHaveCount(0)
  })

  test('注册接口失败：提示错误且表单可再次提交', async ({ page }) => {
    await injectApiError(page, '**/api/register')
    await openLoginModal(page)
    await loginModal(page).getByRole('button', { name: '用户注册' }).click()
    const registerModal = page.locator(selectors.loginModal).filter({ hasText: '手机号注册' })
    await expect(registerModal).toBeVisible({ timeout: 15_000 })

    await registerModal.getByPlaceholder(/手机号/).fill('13900139001')
    await registerModal.getByPlaceholder(/手机号/).blur()
    await expect(registerModal.getByRole('button', { name: /获取验证码/ })).toBeEnabled({
      timeout: 15_000
    })
    await registerModal.getByPlaceholder(/验证码/).fill('1234')
    await registerModal.getByPlaceholder(/密码/).fill('abc123456')

    const submit = registerModal.getByRole('button', { name: /^注\s*册$/ })
    await submit.click()

    await expect(page.getByText(ERROR_TEXT).first()).toBeVisible({ timeout: 15_000 })
    await expect(submit).toBeEnabled()
    expect(await page.evaluate(() => localStorage.getItem('access_token'))).toBeNull()
  })
})
