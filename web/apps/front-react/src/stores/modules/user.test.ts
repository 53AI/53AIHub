/**
 * 用户账号 Store（useUserStore）单元测试
 *
 * 覆盖：密码/短信/微信/SSO 登录、注册、重置密码、换绑手机、绑定解绑微信、
 * 用户信息拉取与账号禁用分支、登出清理。
 */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

const { mocks } = vi.hoisted(() => ({
  mocks: {
    login: vi.fn(),
    sms_login: vi.fn(),
    wechat_login: vi.fn(),
    bind_wechat: vi.fn(),
    unbind_wechat: vi.fn(),
    register: vi.fn(),
    reset_password: vi.fn(),
    change_mobile: vi.fn(),
    me: vi.fn(),
    update: vi.fn(),
    logout: vi.fn(),
    ssoLogin: vi.fn(),
    subscriptionList: vi.fn(),
    emit: vi.fn(),
    clearCache: vi.fn(),
    messageSuccess: vi.fn(),
    modalInfo: vi.fn(),
    resetPasswordPolicyCache: vi.fn(),
    buildUrl: vi.fn((path: string) => `#${path}`)
  }
}))

vi.mock('antd', async (importOriginal) => {
  const actual = await importOriginal<typeof import('antd')>()
  return {
    ...actual,
    message: { ...actual.message, success: mocks.messageSuccess },
    Modal: { ...actual.Modal, info: mocks.modalInfo }
  }
})

vi.mock('@/api/modules/user/index', () => ({
  default: {
    login: mocks.login,
    sms_login: mocks.sms_login,
    wechat_login: mocks.wechat_login,
    bind_wechat: mocks.bind_wechat,
    unbind_wechat: mocks.unbind_wechat,
    register: mocks.register,
    reset_password: mocks.reset_password,
    change_mobile: mocks.change_mobile,
    me: mocks.me,
    update: mocks.update,
    logout: mocks.logout,
    ssoLogin: mocks.ssoLogin
  }
}))

vi.mock('@/api/modules/subscription', () => ({
  subscriptionApi: { list: mocks.subscriptionList }
}))

vi.mock('@/utils/config', () => ({
  isOpLocalEnv: false,
  isPrivatePrem: false
}))

vi.mock('@/utils/router', () => ({
  buildUrl: mocks.buildUrl
}))

vi.mock('@/hooks/usePasswordPolicy', () => ({
  resetPasswordPolicyCache: mocks.resetPasswordPolicyCache
}))

vi.mock('@km/shared-utils', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@km/shared-utils')>()
  return {
    ...actual,
    eventBus: { emit: mocks.emit, clearCache: mocks.clearCache },
    getSimpleDateFormatString: () => '2026-01-01 00:00'
  }
})

import { EVENT_NAMES } from '@/constants/events'

import { useUserStore } from './user'

const TOKEN_KEY = 'access_token'

const rawUser = (overrides: Record<string, unknown> = {}) => ({
  user_id: 1,
  username: 'demo',
  nickname: 'Demo',
  avatar: '',
  email: 'demo@53ai.com',
  mobile: '13800138000',
  openid: '',
  role: 1,
  type: 1,
  eid: 1,
  group_id: 0,
  group_ids: [],
  access_token: 'token-1',
  expired_time: 0,
  ...overrides
})

const initialState = useUserStore.getState()

beforeEach(() => {
  vi.clearAllMocks()
  localStorage.clear()
  useUserStore.setState({
    info: { ...initialState.info },
    is_login: false,
    subscriptions: []
  })
  mocks.login.mockResolvedValue({ data: { access_token: 'token-1', user_id: 1 } })
  mocks.sms_login.mockResolvedValue({ data: { access_token: 'token-2' } })
  mocks.me.mockResolvedValue(rawUser())
  mocks.subscriptionList.mockResolvedValue({ count: 0, list: [] })
  mocks.register.mockResolvedValue({ data: { access_token: 'token-reg' } })
  mocks.reset_password.mockResolvedValue(null)
})

afterEach(() => {
  vi.useRealTimers()
})

describe('useUserStore 登录', () => {
  it('密码登录成功：写入 token、拉取用户信息、广播登录事件', async () => {
    const result = await useUserStore.getState().login({ username: 'demo', password: 'secret' })

    expect(mocks.login).toHaveBeenCalledWith({ username: 'demo', password: 'secret' })
    expect(localStorage.getItem(TOKEN_KEY)).toBe('token-1')
    expect(mocks.me).toHaveBeenCalled()
    expect(useUserStore.getState().is_login).toBe(true)
    expect(useUserStore.getState().info.nickname).toBe('Demo')
    expect(mocks.emit).toHaveBeenCalledWith(EVENT_NAMES.LOGIN_SUCCESS)
    expect(mocks.messageSuccess).toHaveBeenCalled()
    expect(result).toEqual({ access_token: 'token-1', user_id: 1 })
  })

  it('密码登录失败：错误抛出且不写入 token', async () => {
    mocks.login.mockRejectedValue(new Error('bad password'))

    await expect(
      useUserStore.getState().login({ username: 'demo', password: 'bad' })
    ).rejects.toThrow('bad password')
    expect(localStorage.getItem(TOKEN_KEY)).toBeNull()
    expect(mocks.emit).not.toHaveBeenCalled()
  })

  it('短信登录成功：写入 token 并广播登录事件', async () => {
    await useUserStore.getState().sms_login({ mobile: '13800138000', verify_code: '1234' })

    expect(mocks.sms_login).toHaveBeenCalledWith({ mobile: '13800138000', verify_code: '1234' })
    expect(localStorage.getItem(TOKEN_KEY)).toBe('token-2')
    expect(mocks.emit).toHaveBeenCalledWith(EVENT_NAMES.LOGIN_SUCCESS)
  })

  it('微信登录：未拿到 access_token 时直接失败', async () => {
    mocks.wechat_login.mockResolvedValue({ data: { user: { access_token: '' } } })

    await expect(useUserStore.getState().wechat_login({ unionid: 'union-1' })).rejects.toThrow(
      'access_token is empty'
    )
    expect(mocks.emit).not.toHaveBeenCalled()
  })

  it('微信登录成功：写入 token 并广播登录事件', async () => {
    mocks.wechat_login.mockResolvedValue({ data: { user: { access_token: 'wx-token' } } })

    await useUserStore.getState().wechat_login({ unionid: 'union-1' })

    expect(localStorage.getItem(TOKEN_KEY)).toBe('wx-token')
    expect(mocks.emit).toHaveBeenCalledWith(EVENT_NAMES.LOGIN_SUCCESS)
  })

  it('SSO 登录：code 为 0 时写 token 并广播', async () => {
    mocks.ssoLogin.mockResolvedValue({ code: 0, data: { access_token: 'sso-token' } })

    await useUserStore.getState().sso_login({ sign: 's', timestamp: 't', username: 'demo' })

    expect(mocks.ssoLogin).toHaveBeenCalledWith({ sign: 's', timestamp: 't', username: 'demo' })
    expect(localStorage.getItem(TOKEN_KEY)).toBe('sso-token')
    expect(mocks.emit).toHaveBeenCalledWith(EVENT_NAMES.LOGIN_SUCCESS)
  })

  it('SSO 登录：code 非 0 时不写 token', async () => {
    mocks.ssoLogin.mockResolvedValue({ code: 5, data: { access_token: 'sso-token' } })

    await useUserStore.getState().sso_login({ sign: 's', timestamp: 't', username: 'demo' })

    expect(localStorage.getItem(TOKEN_KEY)).toBeNull()
    expect(mocks.emit).not.toHaveBeenCalled()
  })
})

describe('useUserStore 注册 / 重置密码', () => {
  it('注册：昵称缺省用账号名，并写入返回的 token', async () => {
    await useUserStore.getState().register({ username: '13800138000', password: 'secret' })

    expect(mocks.register).toHaveBeenCalledWith({
      username: '13800138000',
      password: 'secret',
      nickname: '13800138000'
    })
    expect(localStorage.getItem(TOKEN_KEY)).toBe('token-reg')
  })

  it('重置密码：未登录时不刷新用户信息', async () => {
    await useUserStore.getState().reset_password({
      email: 'demo@53ai.com',
      verify_code: '1234',
      new_password: 'new-pass',
      confirm_password: 'new-pass'
    })

    expect(mocks.reset_password).toHaveBeenCalled()
    expect(mocks.me).not.toHaveBeenCalled()
  })

  it('重置密码：已登录时刷新用户信息', async () => {
    localStorage.setItem(TOKEN_KEY, 'token-1')

    await useUserStore.getState().reset_password({
      mobile: '13800138000',
      verify_code: '1234',
      new_password: 'new-pass',
      confirm_password: 'new-pass'
    })

    expect(mocks.me).toHaveBeenCalled()
  })
})

describe('useUserStore 账号绑定', () => {
  it('绑定微信并创建账号：写入 token 并广播登录事件', async () => {
    mocks.bind_wechat.mockResolvedValue({ data: { access_token: 'bind-token' } })

    await useUserStore.getState().bind_wechat({
      mobile: '13800138000',
      verify_code: '1234',
      openid: 'open-1',
      unionid: 'union-1',
      nickname: 'wx'
    })

    expect(localStorage.getItem(TOKEN_KEY)).toBe('bind-token')
    expect(mocks.emit).toHaveBeenCalledWith(EVENT_NAMES.LOGIN_SUCCESS)
  })

  it('绑定微信但账号已存在：不写 token、不广播登录事件', async () => {
    mocks.bind_wechat.mockResolvedValue({ data: {} })

    await useUserStore.getState().bind_wechat({ mobile: '', verify_code: '', openid: 'open-1' })

    expect(localStorage.getItem(TOKEN_KEY)).toBeNull()
    expect(mocks.emit).not.toHaveBeenCalled()
  })

  it('解绑微信后刷新用户信息', async () => {
    await useUserStore.getState().unbind_wechat()

    expect(mocks.unbind_wechat).toHaveBeenCalled()
    expect(mocks.me).toHaveBeenCalled()
  })

  it('换绑手机后刷新用户信息', async () => {
    await useUserStore.getState().change_mobile({ mobile: '13900139000', verify_code: '1234' }, '1')

    expect(mocks.change_mobile).toHaveBeenCalledWith(
      { mobile: '13900139000', verify_code: '1234' },
      '1'
    )
    expect(mocks.me).toHaveBeenCalled()
  })

  it('更新资料：未传字段用当前值补齐，避免整体覆盖丢字段', async () => {
    useUserStore.setState({
      info: { ...initialState.info, nickname: '旧昵称', avatar: 'https://a.com/x.png' }
    })
    mocks.update.mockResolvedValue(null)

    await useUserStore.getState().update({ nickname: '新昵称' })

    expect(mocks.update).toHaveBeenCalledWith({
      nickname: '新昵称',
      avatar: 'https://a.com/x.png'
    })
    expect(useUserStore.getState().info.nickname).toBe('新昵称')
  })
})

describe('useUserStore 用户信息拉取', () => {
  it('内部用户（type=2）不展示订阅有效期', async () => {
    mocks.me.mockResolvedValue(rawUser({ type: 2, expired_time: Date.now() + 86400000 }))

    await useUserStore.getState().getUserInfo()

    const { info } = useUserStore.getState()
    expect(info.is_internal).toBe(true)
    expect(info.group_expire_time).toBe('')
    expect(info.group_expire_day).toBe(99)
  })

  it('订阅命中时用订阅名与过期时间覆盖默认分组', async () => {
    mocks.me.mockResolvedValue(rawUser({ type: 1, group_id: 7, expired_time: 0 }))
    mocks.subscriptionList.mockResolvedValue({
      count: 1,
      list: [{ group_id: 7, group_name: '专业版', logo_url: 'vip-2', is_default: false }]
    })

    await useUserStore.getState().getUserInfo()

    const { info } = useUserStore.getState()
    expect(info.group_name).toBe('专业版')
    expect(info.group_icon).toBe('vip-2')
  })

  it('token 失效：自动登出且不抛错给调用方之外', async () => {
    mocks.me.mockRejectedValue({ response: { data: { message: 'token expired' } } })
    vi.useFakeTimers()

    await expect(useUserStore.getState().getUserInfo()).rejects.toBeDefined()
    expect(useUserStore.getState().is_login).toBe(false)
  })

  it('账号被禁用：弹出提示并清理登录态', async () => {
    mocks.me.mockRejectedValue({ response: { data: { code: 9, message: '账户已被禁用' } } })

    await expect(useUserStore.getState().getUserInfo()).rejects.toBeDefined()

    expect(mocks.modalInfo).toHaveBeenCalledTimes(1)
    const options = mocks.modalInfo.mock.calls[0][0] as { onOk: () => void }
    options.onOk()
    expect(mocks.clearCache).toHaveBeenCalledWith(EVENT_NAMES.LOGIN_SUCCESS)
  })
})

describe('useUserStore 分组与登录态', () => {
  it('setGroupName 写入分组名，空值回退默认分组', () => {
    useUserStore.getState().setGroupName('企业版')
    expect(useUserStore.getState().info.group_name).toBe('企业版')

    useUserStore.getState().setGroupName('')
    expect(useUserStore.getState().info.group_name).toBe('免费版')
  })

  it('setGroupIcon 写入分组图标，空值回退默认图标', () => {
    useUserStore.getState().setGroupIcon('vip-3')
    expect(useUserStore.getState().info.group_icon).toBe('vip-3')

    useUserStore.getState().setGroupIcon('')
    expect(useUserStore.getState().info.group_icon).toBe('vip-1')
  })

  it('updateInfo 合并用户字段并置为已登录', () => {
    useUserStore.getState().updateInfo({ nickname: '新用户', user_id: 9 })

    const state = useUserStore.getState()
    expect(state.info.nickname).toBe('新用户')
    expect(state.info.user_id).toBe(9)
    expect(state.is_login).toBe(true)
  })

  it('setAccessToken 同步写入 localStorage 与 store', () => {
    useUserStore.getState().setAccessToken('token-xyz')

    expect(localStorage.getItem(TOKEN_KEY)).toBe('token-xyz')
    expect(useUserStore.getState().info.access_token).toBe('token-xyz')
  })
})

describe('useUserStore 登出', () => {
  it('清空登录态、token 与密码策略缓存', async () => {
    vi.useFakeTimers()
    localStorage.setItem(TOKEN_KEY, 'token-1')
    useUserStore.setState({ is_login: true, info: { ...initialState.info, nickname: 'Demo' } })

    await useUserStore.getState().logout()

    expect(mocks.logout).toHaveBeenCalled()
    expect(localStorage.getItem(TOKEN_KEY)).toBeNull()
    expect(useUserStore.getState().is_login).toBe(false)
    expect(mocks.resetPasswordPolicyCache).toHaveBeenCalled()
    expect(mocks.clearCache).toHaveBeenCalledWith(EVENT_NAMES.LOGIN_SUCCESS)
  })
})
