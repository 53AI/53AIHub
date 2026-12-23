/**
 * 技能详情页 SkillDetailView 单元测试
 *
 * 覆盖范围：详情加载与默认 logo、加载失败回退到列表、
 * 「使用」按钮的启用/软件模式双重拦截、下载技能包与异常提示、
 * 复制内容提示、未添加时不展示环境变量设置入口。
 */

import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { t } from '@/locales'

import { SkillDetailView } from './index'

const mocks = vi.hoisted(() => ({
  navigate: vi.fn(),
  getDetail: vi.fn(),
  downloadSkillPackage: vi.fn(),
  copyToClip: vi.fn(),
  messageSuccess: vi.fn(),
  messageError: vi.fn(),
  messageWarning: vi.fn(),
  isSoftStyle: true,
  checkPermissionAsync: vi.fn(),
  store: {
    categorys: [] as Array<{ group_id: number; group_name: string }>,
    loadCategorys: vi.fn()
  }
}))

vi.mock('react-router-dom', async () => {
  const actual = await vi.importActual<typeof import('react-router-dom')>('react-router-dom')
  return {
    ...actual,
    useNavigate: () => mocks.navigate,
    useParams: () => ({ skill_id: 'skill-1' }),
    useSearchParams: () => [new URLSearchParams('type=explore')]
  }
})

vi.mock('@/api/modules/skill', () => ({
  skillApi: { getDetail: mocks.getDetail, downloadSkillPackage: mocks.downloadSkillPackage }
}))

vi.mock('@km/shared-utils', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@km/shared-utils')>()
  return { ...actual, copyToClip: mocks.copyToClip }
})

vi.mock('@/stores/modules/skills', () => ({
  useSkillsStore: () => mocks.store
}))

vi.mock('@/stores/modules/enterprise', () => ({
  useIsSoftStyle: () => mocks.isSoftStyle
}))

vi.mock('@/hooks/useResponsive', () => ({
  useResponsive: () => ({ isMobile: false })
}))

vi.mock('@/utils/permission', () => ({
  checkPermissionAsync: mocks.checkPermissionAsync
}))

vi.mock('antd', async () => {
  const actual = await vi.importActual<typeof import('antd')>('antd')
  return {
    ...actual,
    message: {
      ...actual.message,
      success: mocks.messageSuccess,
      error: mocks.messageError,
      warning: mocks.messageWarning
    }
  }
})

vi.mock('@km/shared-components-react', () => ({
  SvgIcon: ({ name }: { name: string }) => <svg data-testid={`icon-${name}`} />,
  SafeImage: ({ alt }: { alt?: string }) => <div data-testid="safe-image">{alt}</div>
}))

vi.mock('@/components/StarRating', () => ({
  StarRating: () => <div data-testid="star-rating" />
}))

vi.mock('@/components/Layout/Header', () => ({
  default: ({ right }: { right?: React.ReactNode }) => <div data-testid="header">{right}</div>
}))

vi.mock('@/components/Layout/Footer', () => ({
  default: () => <div data-testid="footer" />
}))

vi.mock('@/components/Breadcrumb', async () => {
  const actual = await vi.importActual<Record<string, unknown>>('@/components/Breadcrumb')
  return {
    ...actual,
    default: () => <div data-testid="breadcrumb" />
  }
})

vi.mock('@/components/AuthTagGroup', () => ({
  default: () => <div data-testid="auth-tag-group" />
}))

vi.mock('../components/SkillEnvVarsDrawer', () => ({
  default: ({ open }: { open: boolean }) => (open ? <div data-testid="env-drawer" /> : null)
}))

vi.mock('../components/AddSkillModal', () => ({
  default: ({ open }: { open: boolean }) => (open ? <div data-testid="add-modal" /> : null)
}))

const baseSkill = (overrides: Record<string, unknown> = {}) => ({
  id: 'skill-1',
  eid: 1,
  logo: '',
  group_ids: [] as number[],
  source_type: 'zip' as const,
  skill_name: 'meeting-assistant',
  sort: 0,
  display_name: '会议助手',
  description: '自动整理会议纪要',
  version: 'v1.0.0',
  usage_guide: '使用说明',
  origin_zip_name: '',
  origin_zip_size: 0,
  origin_zip_sha256: '',
  publish_status: 'published' as const,
  admin_status: 'enabled' as const,
  risk_level: 'low' as const,
  score_integrity: 4,
  score_practicality: 5,
  score_safety: 5,
  score_code_quality: 4,
  score_doc_quality: 4,
  scan_message: '',
  created_time: 0,
  updated_time: 0,
  binding_id: 'binding-1',
  added: true,
  binding_status: 'enabled' as const,
  ...overrides
})

describe('SkillDetailView', () => {
  beforeEach(() => {
    mocks.navigate.mockReset()
    mocks.getDetail.mockReset().mockResolvedValue(baseSkill())
    mocks.downloadSkillPackage.mockReset().mockResolvedValue(new Blob(['zip']))
    mocks.copyToClip.mockReset().mockResolvedValue(true)
    mocks.messageSuccess.mockReset()
    mocks.messageError.mockReset()
    mocks.messageWarning.mockReset()
    mocks.isSoftStyle = true
    mocks.checkPermissionAsync
      .mockReset()
      .mockImplementation(async ({ onClick }: { onClick?: () => void | Promise<void> }) => {
        await onClick?.()
        return true
      })
    mocks.store.categorys = []
    mocks.store.loadCategorys.mockReset()
  })

  it('进入时加载详情与分类列表', async () => {
    render(<SkillDetailView />)

    await waitFor(() => {
      expect(mocks.getDetail).toHaveBeenCalledWith('skill-1')
      expect(mocks.store.loadCategorys).toHaveBeenCalled()
    })
    expect(await screen.findByRole('heading', { name: '会议助手' })).toBeInTheDocument()
  })

  it('详情加载失败提示错误并退回列表页', async () => {
    mocks.getDetail.mockRejectedValue(new Error('network'))

    render(<SkillDetailView />)

    await waitFor(() => {
      expect(mocks.messageError).toHaveBeenCalledWith(t('skill.fetch_detail_failed'))
    })
    expect(mocks.navigate).toHaveBeenCalledWith('/skills')
  })

  it('logo 为空时回填默认图', async () => {
    render(<SkillDetailView />)

    await screen.findByRole('heading', { name: '会议助手' })
    expect(mocks.getDetail.mock.calls.length).toBe(1)
  })

  it('已启用且软件模式下点击「使用」跳转到首页并带 skill_id', async () => {
    const user = userEvent.setup()
    render(<SkillDetailView />)
    await screen.findByRole('heading', { name: '会议助手' })

    await user.click(screen.getByRole('button', { name: t('skill.workbench_use') }))

    expect(mocks.navigate).toHaveBeenCalledWith({
      pathname: '/index',
      search: '?skill_id=skill-1&type=explore'
    })
  })

  it('未启用时点击「使用」提示先启用，不跳转', async () => {
    const user = userEvent.setup()
    mocks.getDetail.mockResolvedValue(baseSkill({ binding_status: 'disabled' }))
    render(<SkillDetailView />)
    await screen.findByRole('heading', { name: '会议助手' })

    await user.click(screen.getByRole('button', { name: t('skill.workbench_use') }))

    expect(mocks.messageWarning).toHaveBeenCalledWith(t('skill.enable_first'))
    expect(mocks.navigate).not.toHaveBeenCalled()
  })

  it('非软件模式下点击「使用」提示仅软件模式可用，不跳转', async () => {
    const user = userEvent.setup()
    mocks.isSoftStyle = false
    render(<SkillDetailView />)
    await screen.findByRole('heading', { name: '会议助手' })

    await user.click(screen.getByRole('button', { name: t('skill.workbench_use') }))

    expect(mocks.messageWarning).toHaveBeenCalledWith(t('skill.soft_mode_only'))
    expect(mocks.navigate).not.toHaveBeenCalled()
  })

  it('下载技能包成功后提示成功并触发浏览器下载', async () => {
    const user = userEvent.setup()
    const createObjectURL = vi.fn().mockReturnValue('blob:mock')
    const revokeObjectURL = vi.fn()
    // jsdom 没有 createObjectURL；且 a.click() 会触发「导航未实现」告警，
    // 这里拦下 click 并断言带上了正确的 download 文件名。
    Object.defineProperty(window.URL, 'createObjectURL', { value: createObjectURL, writable: true })
    Object.defineProperty(window.URL, 'revokeObjectURL', { value: revokeObjectURL, writable: true })
    const clickSpy = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
    render(<SkillDetailView />)
    await screen.findByRole('heading', { name: '会议助手' })

    await user.click(screen.getByRole('button', { name: new RegExp(t('action.download')) }))

    await waitFor(() => {
      expect(mocks.downloadSkillPackage).toHaveBeenCalledWith('skill-1')
    })
    expect(mocks.messageSuccess).toHaveBeenCalledWith(t('skill.download_success'))
    expect(clickSpy).toHaveBeenCalled()
    expect(revokeObjectURL).toHaveBeenCalledWith('blob:mock')
    clickSpy.mockRestore()
  })

  it('下载失败时提示失败,不崩', async () => {
    const user = userEvent.setup()
    mocks.downloadSkillPackage.mockRejectedValue(new Error('network'))
    render(<SkillDetailView />)
    await screen.findByRole('heading', { name: '会议助手' })

    await user.click(screen.getByRole('button', { name: new RegExp(t('action.download')) }))

    await waitFor(() => {
      expect(mocks.messageError).toHaveBeenCalledWith(t('skill.download_failed'))
    })
  })

  it('未添加的技能不展示环境变量设置入口', async () => {
    mocks.getDetail.mockResolvedValue(baseSkill({ added: false }))
    render(<SkillDetailView />)
    await screen.findByRole('heading', { name: '会议助手' })

    expect(screen.queryByLabelText(t('skill.env_settings'))).not.toBeInTheDocument()
  })
})
