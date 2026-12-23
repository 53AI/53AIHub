/**
 * 编辑个人信息弹窗（EditProfileModal）单元测试
 *
 * 覆盖：打开时按用户信息回填、昵称为空时禁用保存、保存调用 update 并回调、
 * 头像裁剪确认后带入提交、alertText/title 透传（昵称异常引导复用）。
 */
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { t } from '@/locales'

import { EditProfileModal } from '../index'

const MODAL_OK_SELECTOR = '.ant-modal-footer .ant-btn-primary'

const { mocks } = vi.hoisted(() => ({
  mocks: {
    update: vi.fn(),
    messageSuccess: vi.fn(),
    cropperConfirm: { current: null as null | ((data: { url: string }) => void) },
    uploadFile: vi.fn()
  }
}))

vi.mock('antd', async (importOriginal) => {
  const actual = await importOriginal<typeof import('antd')>()
  return {
    ...actual,
    message: { ...actual.message, success: mocks.messageSuccess }
  }
})

vi.mock('@/stores/modules/user', () => ({
  useUserStore: () => ({
    info: { nickname: '旧昵称', avatar: 'https://cdn.example.com/old.png' },
    update: mocks.update
  })
}))

vi.mock('@/components/CropperDialog', async () => {
  const React = await import('react')
  const CropperDialog = React.forwardRef(function CropperDialogMock(
    props: { onConfirm: (data: { url: string }) => void },
    ref: React.Ref<{ uploadFile: () => void }>
  ) {
    mocks.cropperConfirm.current = props.onConfirm
    React.useImperativeHandle(ref, () => ({ uploadFile: mocks.uploadFile }))
    return React.createElement('div', { 'data-testid': 'cropper-dialog' })
  })
  return { CropperDialog }
})

beforeEach(() => {
  vi.clearAllMocks()
  mocks.update.mockResolvedValue(undefined)
})

const nicknameInput = () => screen.getByRole('textbox')

/** antd Modal 的确定按钮文案由 antd 自身 locale 控制，这里用结构选择器稳定定位 */
const okButton = (): HTMLButtonElement => {
  const button = document.querySelector(MODAL_OK_SELECTOR)
  if (!button) throw new Error('未找到弹窗确定按钮')
  return button as HTMLButtonElement
}

describe('EditProfileModal', () => {
  it('打开时用当前用户信息回填昵称', () => {
    render(<EditProfileModal open onClose={vi.fn()} />)

    expect(nicknameInput()).toHaveValue('旧昵称')
  })

  it('昵称清空后保存按钮禁用', async () => {
    render(<EditProfileModal open onClose={vi.fn()} />)
    const user = userEvent.setup()

    await user.clear(nicknameInput())

    expect(okButton()).toBeDisabled()
  })

  it('保存：调用 update 并关闭弹窗、触发 onSuccess', async () => {
    const onClose = vi.fn()
    const onSuccess = vi.fn()
    render(<EditProfileModal open onClose={onClose} onSuccess={onSuccess} />)
    const user = userEvent.setup()

    await user.clear(nicknameInput())
    await user.type(nicknameInput(), '新昵称')
    await user.click(okButton())

    await waitFor(() =>
      expect(mocks.update).toHaveBeenCalledWith({
        nickname: '新昵称',
        avatar: 'https://cdn.example.com/old.png'
      })
    )
    expect(mocks.messageSuccess).toHaveBeenCalledWith(t('status.updated'))
    expect(onClose).toHaveBeenCalled()
    expect(onSuccess).toHaveBeenCalled()
  })

  it('头像裁剪确认后带新头像提交', async () => {
    render(<EditProfileModal open onClose={vi.fn()} />)
    const user = userEvent.setup()

    await user.click(screen.getByText(t('form.change')))
    expect(mocks.uploadFile).toHaveBeenCalled()

    mocks.cropperConfirm.current?.({ url: 'https://cdn.example.com/new.png' })
    await user.click(okButton())

    await waitFor(() =>
      expect(mocks.update).toHaveBeenCalledWith({
        nickname: '旧昵称',
        avatar: 'https://cdn.example.com/new.png'
      })
    )
  })

  it('保存失败时不关闭弹窗、不触发 onSuccess', async () => {
    mocks.update.mockRejectedValueOnce(new Error('fail'))
    const onClose = vi.fn()
    const onSuccess = vi.fn()
    render(<EditProfileModal open onClose={onClose} onSuccess={onSuccess} />)
    const user = userEvent.setup()

    await user.click(okButton())

    await waitFor(() => expect(mocks.update).toHaveBeenCalled())
    expect(onClose).not.toHaveBeenCalled()
    expect(onSuccess).not.toHaveBeenCalled()
  })

  it('支持自定义标题与顶部提示文案', () => {
    render(
      <EditProfileModal
        open
        onClose={vi.fn()}
        title="昵称修复"
        alertText="检测到昵称异常，请修改"
      />
    )

    expect(screen.getByText('昵称修复')).toBeInTheDocument()
    expect(screen.getByText('检测到昵称异常，请修改')).toBeInTheDocument()
  })
})
