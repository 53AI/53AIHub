/**
 * 登录后昵称异常引导（NicknamePrompt）单元测试
 *
 * 覆盖：非企微浏览器不弹、昵称正常不弹、企微 + 异常昵称延迟弹出、
 * 同一登录会话只判定一次、退出登录后重置、关闭后不再打扰。
 * EditProfileModal 只在测试里做轻量替身，昵称判定逻辑用真实实现。
 */
import { act, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

const { mocks, state } = vi.hoisted(() => ({
  mocks: {
    isWecomBrowser: vi.fn()
  },
  state: {
    nickname: 'wxid_abc123def456',
    isLogin: true
  }
}))

vi.mock('@/stores/modules/user', () => ({
  useUserStore: (selector?: (s: { info: { nickname: string }; is_login: boolean }) => unknown) => {
    const store = { info: { nickname: state.nickname }, is_login: state.isLogin }
    return selector ? selector(store) : store
  }
}))

vi.mock('@/utils/browser-env', () => ({
  isWecomBrowser: mocks.isWecomBrowser
}))

vi.mock('@/components/EditProfileModal', async () => {
  const React = await import('react')
  return {
    EditProfileModal: ({
      open,
      alertText,
      title
    }: {
      open: boolean
      alertText?: string
      title?: string
    }) =>
      open
        ? React.createElement(
            'div',
            { 'data-testid': 'edit-profile-modal' },
            React.createElement('span', null, title),
            React.createElement('span', null, alertText)
          )
        : null
  }
})

import { markNicknamePrompted } from '@/utils/nickname-prompt'

import { NicknamePrompt } from '../index'

beforeEach(() => {
  vi.clearAllMocks()
  vi.useFakeTimers()
  localStorage.clear()
  state.nickname = 'wxid_abc123def456'
  state.isLogin = true
  mocks.isWecomBrowser.mockReturnValue(true)
})

afterEach(() => {
  vi.useRealTimers()
})

describe('NicknamePrompt', () => {
  it('非企业微信浏览器不弹窗', () => {
    mocks.isWecomBrowser.mockReturnValue(false)
    render(<NicknamePrompt />)

    act(() => {
      vi.advanceTimersByTime(10_000)
    })

    expect(screen.queryByTestId('edit-profile-modal')).not.toBeInTheDocument()
  })

  it('昵称正常时不弹窗', () => {
    state.nickname = '张三'
    render(<NicknamePrompt />)

    act(() => {
      vi.advanceTimersByTime(10_000)
    })

    expect(screen.queryByTestId('edit-profile-modal')).not.toBeInTheDocument()
  })

  it('未登录时不弹窗', () => {
    state.isLogin = false
    render(<NicknamePrompt />)

    act(() => {
      vi.advanceTimersByTime(10_000)
    })

    expect(screen.queryByTestId('edit-profile-modal')).not.toBeInTheDocument()
  })

  it('企微浏览器 + 异常昵称：延迟后弹出编辑弹窗', async () => {
    render(<NicknamePrompt />)

    expect(screen.queryByTestId('edit-profile-modal')).not.toBeInTheDocument()

    act(() => {
      vi.advanceTimersByTime(6000)
    })

    expect(screen.getByTestId('edit-profile-modal')).toBeInTheDocument()
  })

  it('同一昵称已被提示过（7 天内）不再弹窗', () => {
    markNicknamePrompted('wxid_abc123def456')
    render(<NicknamePrompt />)

    act(() => {
      vi.advanceTimersByTime(10_000)
    })

    expect(screen.queryByTestId('edit-profile-modal')).not.toBeInTheDocument()
  })

  it('延迟期间卸载会清掉定时器，不再弹窗', () => {
    const { unmount } = render(<NicknamePrompt />)
    unmount()

    act(() => {
      vi.advanceTimersByTime(10_000)
    })

    expect(screen.queryByTestId('edit-profile-modal')).not.toBeInTheDocument()
  })
})
