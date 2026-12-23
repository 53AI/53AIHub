/**
 * AccountDialog 组件单元测试
 *
 * 覆盖范围：open 后拉取共享账号并渲染账号/密码/备注、
 * 复制账号与密码、加载失败不崩、点击「点击访问」新开链接。
 */

import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createRef } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { t } from '@/locales'

import AccountDialog, { type AccountDialogRef } from './AccountDialog'

const mocks = vi.hoisted(() => ({
  detail: vi.fn(),
  copyToClip: vi.fn(),
  messageSuccess: vi.fn()
}))

vi.mock('@/api/modules/links', () => ({
  default: { detail: mocks.detail }
}))

vi.mock('@km/shared-utils', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@km/shared-utils')>()
  return { ...actual, copyToClip: mocks.copyToClip }
})

vi.mock('antd', async () => {
  const actual = await vi.importActual<typeof import('antd')>('antd')
  return {
    ...actual,
    message: { ...actual.message, success: mocks.messageSuccess }
  }
})

vi.mock('@km/shared-components-react', () => ({
  SvgIcon: ({ name }: { name: string }) => <svg data-testid={`icon-${name}`} />
}))

const accounts = [
  { account: 'demo@example.com', password: 'secret123', remark: '共享测试账号' },
  { account: 'other@example.com', password: 'pw456' }
]

const renderDialog = () => {
  const ref = createRef<AccountDialogRef>()
  render(<AccountDialog ref={ref} />)
  return ref
}

describe('AccountDialog', () => {
  beforeEach(() => {
    mocks.detail.mockReset().mockResolvedValue({
      data: { shared_account: JSON.stringify(accounts) }
    })
    mocks.copyToClip.mockReset().mockResolvedValue(true)
    mocks.messageSuccess.mockReset()
  })

  it('open 后拉取共享账号并渲染账号/密码/备注', async () => {
    const ref = renderDialog()

    await ref.current?.open({ id: 1, url: 'https://example.com' })

    await waitFor(() => expect(mocks.detail).toHaveBeenCalledWith(1))
    expect(await screen.findByText('demo@example.com')).toBeInTheDocument()
    expect(screen.getByText('secret123')).toBeInTheDocument()
    expect(screen.getByText('共享测试账号')).toBeInTheDocument()
    expect(screen.getByText('other@example.com')).toBeInTheDocument()
  })

  it('备注为空时不渲染备注行', async () => {
    mocks.detail.mockResolvedValue({
      data: { shared_account: JSON.stringify([accounts[1]]) }
    })
    const ref = renderDialog()

    await ref.current?.open({ id: 1, url: 'https://example.com' })

    await screen.findByText('other@example.com')
    expect(screen.queryByText(t('form.remark'))).not.toBeInTheDocument()
  })

  it('shared_account 非法 JSON 时不崩溃', async () => {
    mocks.detail.mockResolvedValue({ data: { shared_account: '{bad json' } })
    const ref = renderDialog()

    await expect(ref.current?.open({ id: 1, url: 'https://example.com' })).resolves.toBeUndefined()
  })

  it('点击复制按钮把对应账号写入剪贴板并提示成功', async () => {
    const user = userEvent.setup()
    const ref = renderDialog()
    await ref.current?.open({ id: 1, url: 'https://example.com' })
    await screen.findByText('demo@example.com')

    const copyButtons = screen.getAllByRole('button', { name: '' })
    await user.click(copyButtons[0])

    await waitFor(() => expect(mocks.copyToClip).toHaveBeenCalledWith('demo@example.com'))
    expect(mocks.messageSuccess).toHaveBeenCalledWith(t('action.copy_success'))
  })

  it('点击「点击访问」新开链接', async () => {
    const user = userEvent.setup()
    const openSpy = vi.spyOn(window, 'open').mockImplementation(() => null)
    const ref = renderDialog()
    await ref.current?.open({ id: 1, url: 'https://example.com/share' })
    await screen.findByText('demo@example.com')

    await user.click(screen.getByRole('button', { name: t('toolbox.click_access') }))

    expect(openSpy).toHaveBeenCalledWith('https://example.com/share', '_blank')
    openSpy.mockRestore()
  })

  it('拉取共享账号失败时不崩溃并关闭 loading', async () => {
    mocks.detail.mockRejectedValue(new Error('network'))
    const ref = renderDialog()

    await ref.current?.open({ id: 1, url: 'https://example.com' })

    await waitFor(() => {
      expect(screen.getByRole('button', { name: t('toolbox.click_access') })).toBeInTheDocument()
    })
  })
})
