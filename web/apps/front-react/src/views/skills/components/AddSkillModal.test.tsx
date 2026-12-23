/**
 * AddSkillModal 组件单元测试
 *
 * 覆盖范围：下拉选择小助理（仅展示 WORK_AI 类型）、默认选中第一个、
 * 确认添加成功/失败提示、无小助理时确认按钮禁用、
 * directAddAgentId 模式自动添加且不渲染弹窗。
 */

import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { AGENT_USAGES } from '@/constants/agent'
import { t } from '@/locales'

import AddSkillModal from './AddSkillModal'

const mocks = vi.hoisted(() => ({
  addAgentSkill: vi.fn(),
  list: vi.fn(),
  checkPermissionAsync: vi.fn(),
  messageSuccess: vi.fn(),
  messageError: vi.fn()
}))

vi.mock('@/api/modules/skill', () => ({
  skillApi: { addAgentSkill: mocks.addAgentSkill }
}))

vi.mock('@/api/modules/agent-shortcuts', () => ({
  default: { list: mocks.list }
}))

vi.mock('@/utils/permission', () => ({
  checkPermissionAsync: mocks.checkPermissionAsync
}))

vi.mock('@/hooks/useResponsive', () => ({
  useResponsive: () => ({ isMobile: false })
}))

vi.mock('antd', async () => {
  const actual = await vi.importActual<typeof import('antd')>('antd')
  return {
    ...actual,
    message: {
      ...actual.message,
      success: mocks.messageSuccess,
      error: mocks.messageError
    }
  }
})

vi.mock('@km/shared-components-react', () => ({
  SvgIcon: ({ name }: { name: string }) => <svg data-testid={`icon-${name}`} />,
  SafeImage: ({ alt }: { alt?: string }) => <div data-testid="safe-image">{alt}</div>
}))

const makeAgent = (id: number, overrides: Record<string, unknown> = {}) => ({
  agent_id: id,
  agent_name: `小助理 ${id}`,
  agent_logo: '',
  agent_usage: AGENT_USAGES.WORK_AI,
  ...overrides
})

const renderModal = (props: Partial<React.ComponentProps<typeof AddSkillModal>> = {}) =>
  render(<AddSkillModal open skillId="skill-1" onClose={vi.fn()} {...props} />)

describe('AddSkillModal', () => {
  beforeEach(() => {
    mocks.addAgentSkill.mockReset().mockResolvedValue(undefined)
    mocks.list.mockReset().mockResolvedValue([])
    mocks.checkPermissionAsync
      .mockReset()
      .mockImplementation(async ({ onClick }: { onClick?: () => void | Promise<void> }) => {
        await onClick?.()
        return true
      })
    mocks.messageSuccess.mockReset()
    mocks.messageError.mockReset()
  })

  it('open=false 时不展示弹窗（Modal 带 forceRender，仅隐藏）', () => {
    render(<AddSkillModal open={false} skillId="skill-1" onClose={vi.fn()} />)

    expect(screen.queryByText(t('skill.add_skill'))).not.toBeVisible()
  })

  it('下拉只保留 WORK_AI 类型的小助理', async () => {
    mocks.list.mockResolvedValue([
      makeAgent(1, { agent_usage: AGENT_USAGES.WORK_AI }),
      makeAgent(2, { agent_usage: AGENT_USAGES.HUB })
    ])
    renderModal()

    await waitFor(() => expect(mocks.list).toHaveBeenCalled())
    // 默认选中第一个 WORK_AI，确认按钮可用
    await waitFor(() => {
      expect(screen.getByRole('button', { name: t('action.ok') })).toBeEnabled()
    })
  })

  it('没有可用小助理时确认按钮禁用', async () => {
    mocks.list.mockResolvedValue([])
    renderModal()

    await waitFor(() => expect(mocks.list).toHaveBeenCalled())
    expect(screen.getByRole('button', { name: t('action.ok') })).toBeDisabled()
  })

  it('确认添加调用 addAgentSkill 并提示成功、关闭弹窗', async () => {
    const user = userEvent.setup()
    const onClose = vi.fn()
    const onSuccess = vi.fn()
    mocks.list.mockResolvedValue([makeAgent(1)])
    renderModal({ onClose, onSuccess })

    await waitFor(() => expect(mocks.list).toHaveBeenCalled())
    await user.click(screen.getByRole('button', { name: t('action.ok') }))

    await waitFor(() => {
      expect(mocks.addAgentSkill).toHaveBeenCalledWith(1, 'skill-1')
    })
    expect(mocks.messageSuccess).toHaveBeenCalledWith(t('action.add_success'))
    expect(onSuccess).toHaveBeenCalled()
    expect(onClose).toHaveBeenCalled()
  })

  it('添加时走权限检查并带资源信息', async () => {
    const user = userEvent.setup()
    mocks.list.mockResolvedValue([makeAgent(1)])
    renderModal({ groupIds: [7] })

    await waitFor(() => expect(mocks.list).toHaveBeenCalled())
    await user.click(screen.getByRole('button', { name: t('action.ok') }))

    expect(mocks.checkPermissionAsync).toHaveBeenCalledWith(
      expect.objectContaining({
        groupIds: [7],
        resourceId: 'skill-1',
        resourceType: 'skill_library'
      })
    )
  })

  it('重复添加（builtin 冲突）时提示对应小助理名称', async () => {
    const user = userEvent.setup()
    mocks.list.mockResolvedValue([makeAgent(1)])
    mocks.addAgentSkill.mockRejectedValue({
      response: { data: { message: 'skill already exists as builtin in this agent' } }
    })
    renderModal()

    await waitFor(() => expect(mocks.list).toHaveBeenCalled())
    await user.click(screen.getByRole('button', { name: t('action.ok') }))

    await waitFor(() => {
      expect(mocks.messageError).toHaveBeenCalledWith(
        t('skill.skill_already_added', { name: '小助理 1' })
      )
    })
  })

  it('其它错误时提示通用失败文案', async () => {
    const user = userEvent.setup()
    mocks.list.mockResolvedValue([makeAgent(1)])
    mocks.addAgentSkill.mockRejectedValue(new Error('boom'))
    renderModal()

    await waitFor(() => expect(mocks.list).toHaveBeenCalled())
    await user.click(screen.getByRole('button', { name: t('action.ok') }))

    await waitFor(() => {
      expect(mocks.messageError).toHaveBeenCalledWith(
        `${t('action.operation_failed')}，${t('common.try_again')}`
      )
    })
  })

  it('directAddAgentId 模式不渲染弹窗，并自动执行添加', async () => {
    mocks.list.mockResolvedValue([makeAgent(1)])
    const onSuccess = vi.fn()
    renderModal({ directAddAgentId: 9, onSuccess })

    await waitFor(() => {
      expect(mocks.addAgentSkill).toHaveBeenCalledWith(9, 'skill-1')
    })
    expect(onSuccess).toHaveBeenCalled()
    // 不渲染弹窗：既没有标题也没有选择器
    expect(screen.queryByText(t('skill.add_skill'))).not.toBeInTheDocument()
    // 直接添加模式不需要加载小助理列表
    expect(mocks.list).not.toHaveBeenCalled()
  })

  it('directAddAgentId 模式只执行一次添加', async () => {
    renderModal({ directAddAgentId: 9 })

    await waitFor(() => expect(mocks.addAgentSkill).toHaveBeenCalled())
    expect(mocks.addAgentSkill).toHaveBeenCalledTimes(1)
  })
})
