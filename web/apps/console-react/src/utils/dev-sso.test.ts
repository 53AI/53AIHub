import { beforeEach, afterEach, describe, expect, it, vi } from 'vitest'

vi.mock('@/hooks/useEnv', () => ({ isDevEnvPure: vi.fn(() => true) }))

import { ensureDevSsoLogin } from './dev-sso'
import { isDevEnvPure } from '@/hooks/useEnv'

const SSO_URL = 'http://127.0.0.1:31814/api/auth/sso_login'

function okResponse(token: string, userId: number) {
  return { json: async () => ({ data: { access_token: token, user_id: userId } }) }
}

describe('ensureDevSsoLogin', () => {
  beforeEach(() => {
    localStorage.clear()
    sessionStorage.clear()
    vi.stubEnv('VITE_DEV_SSO_USERNAME', '18312024172')
    vi.stubEnv('VITE_GLOB_API_HOST', 'http://127.0.0.1:31814')
    vi.mocked(isDevEnvPure).mockReturnValue(true)
    vi.stubGlobal('fetch', vi.fn(async () => okResponse('token-abc', 193)))
    vi.spyOn(window.location, 'reload').mockImplementation(() => {})
  })

  afterEach(() => {
    vi.unstubAllEnvs()
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
  })

  it('未配置 SSO 用户名时不自动登录', async () => {
    vi.stubEnv('VITE_DEV_SSO_USERNAME', '')
    await ensureDevSsoLogin()
    expect(fetch).not.toHaveBeenCalled()
  })

  it('非本地 dev 环境时不自动登录', async () => {
    vi.mocked(isDevEnvPure).mockReturnValue(false)
    await ensureDevSsoLogin()
    expect(fetch).not.toHaveBeenCalled()
  })

  it('本次会话已同步过时不重复登录', async () => {
    sessionStorage.setItem('dev_sso_synced', '1')
    await ensureDevSsoLogin()
    expect(fetch).not.toHaveBeenCalled()
  })

  it('本地 dev 无 token 时用 SSO 登录并与前台共用同账号 token', async () => {
    await ensureDevSsoLogin()

    expect(fetch).toHaveBeenCalledWith(SSO_URL, expect.objectContaining({
      method: 'POST',
      body: JSON.stringify({ username: '18312024172' }),
    }))
    expect(localStorage.getItem('access_token')).toBe('token-abc')
    expect(localStorage.getItem('site_token')).toBe('token-abc')
    expect(JSON.parse(localStorage.getItem('user_info') || '{}')).toEqual({
      access_token: 'token-abc',
      user_id: 193,
    })
    expect(sessionStorage.getItem('dev_sso_synced')).toBe('1')
    expect(window.location.reload).toHaveBeenCalled()
  })

  it('已有错误账号 token 时也会用 SSO 覆盖', async () => {
    localStorage.setItem('access_token', 'wrong-account-token')
    await ensureDevSsoLogin()
    expect(fetch).toHaveBeenCalled()
    expect(localStorage.getItem('access_token')).toBe('token-abc')
  })
})
