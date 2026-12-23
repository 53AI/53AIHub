/**
 * 提示词详情页 PromptDetailView 单元测试
 *
 * 覆盖范围：详情加载与 custom_config 解析、失败降级为空态、
 * 权限判定的三种情形（内部用户走后端 check / 外部用户走前端分组 / 无权时显示糊层提示）、
 * 有权限时可复制内容。
 */

import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { t } from '@/locales'

import { PromptDetailView } from './index'

const mocks = vi.hoisted(() => ({
  get: vi.fn(),
  check: vi.fn(),
  copyToClip: vi.fn(),
  messageSuccess: vi.fn(),
  checkPermissionAsync: vi.fn(),
  isSoftStyle: true,
  userInfo: { group_ids: [] as number[], is_internal: false },
  store: {
    categorys: [] as Array<{ group_id: number; group_name: string }>,
    promptList: [] as Array<Record<string, unknown>>,
    loadCategorys: vi.fn(),
    loadPromptList: vi.fn()
  }
}))

vi.mock('react-router-dom', async () => {
  const actual = await vi.importActual<typeof import('react-router-dom')>('react-router-dom')
  return {
    ...actual,
    useParams: () => ({ prompt_id: '1' }),
    useSearchParams: () => [new URLSearchParams()]
  }
})

vi.mock('@/api/modules/prompt', () => ({
  default: { get: mocks.get }
}))

vi.mock('@/api/modules/resource-scopes', () => ({
  default: { check: mocks.check }
}))

vi.mock('@/stores/modules/prompt', () => ({
  usePromptStore: () => mocks.store
}))

vi.mock('@/stores/modules/user', () => ({
  useUserStore: () => ({ info: mocks.userInfo })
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
  SvgIcon: ({ name }: { name: string }) => <svg data-testid={`icon-${name}`} />,
  SafeImage: ({ alt }: { alt?: string }) => <div data-testid="safe-image">{alt}</div>,
  SidePanel: ({ children }: { children?: React.ReactNode }) => <div>{children}</div>,
  IconAction: ({ onClick, label }: { onClick?: () => void; label?: string }) => (
    <button type="button" onClick={onClick}>
      {label}
    </button>
  )
}))

vi.mock('@km/hub-ui-x-react', () => ({
  MdRenderer: () => <div data-testid="md-renderer" />
}))

vi.mock('@/components/PromptInput', () => ({
  default: ({ value }: { value: string }) => <div data-testid="prompt-input">{value}</div>
}))

vi.mock('@/components/Layout/Header', () => ({
  default: () => <div data-testid="header" />
}))

vi.mock('@/components/Layout/Footer', () => ({
  default: () => <div data-testid="footer" />
}))

vi.mock('@/components/Breadcrumb', async () => {
  const actual = await vi.importActual<Record<string, unknown>>('@/components/Breadcrumb')
  return { ...actual, default: () => <div data-testid="breadcrumb" /> }
})

vi.mock('@/components/AuthTagGroup', () => ({
  default: () => <div data-testid="auth-tag-group" />
}))

const baseDetail = (overrides: Record<string, unknown> = {}) => ({
  prompt_id: '1',
  name: 'Code Reviewer',
  logo: '',
  description: '审查代码',
  content: '你是一位资深工程师',
  group_ids: [42],
  custom_config: '{"use_cases":[]}',
  ai_links_data: [],
  ...overrides
})

describe('PromptDetailView', () => {
  beforeEach(() => {
    mocks.get.mockReset().mockResolvedValue(baseDetail())
    mocks.check.mockReset().mockResolvedValue(true)
    mocks.copyToClip.mockReset().mockResolvedValue(true)
    mocks.messageSuccess.mockReset()
    mocks.checkPermissionAsync
      .mockReset()
      .mockImplementation(async ({ onClick }: { onClick?: () => void | Promise<void> }) => {
        await onClick?.()
        return true
      })
    mocks.isSoftStyle = true
    mocks.userInfo = { group_ids: [42], is_internal: false }
    mocks.store.categorys = [{ group_id: 42, group_name: '代码助手' }]
    mocks.store.promptList = []
    mocks.store.loadCategorys.mockReset()
    mocks.store.loadPromptList.mockReset()
  })

  it('进入时加载分类、列表与详情', async () => {
    render(<PromptDetailView />)

    await waitFor(() => {
      expect(mocks.get).toHaveBeenCalledWith('1')
      expect(mocks.store.loadCategorys).toHaveBeenCalled()
      expect(mocks.store.loadPromptList).toHaveBeenCalled()
    })
    expect(await screen.findByRole('heading', { name: 'Code Reviewer' })).toBeInTheDocument()
  })

  it('详情为空时显示未找到空态', async () => {
    mocks.get.mockRejectedValue(new Error('not found'))
    render(<PromptDetailView />)

    await waitFor(() => {
      expect(screen.getByText(t('prompt.not_found'))).toBeInTheDocument()
    })
  })

  it('外部用户按前端分组判定有权限：展示真实内容', async () => {
    render(<PromptDetailView />)

    await waitFor(() => {
      expect(screen.getByTestId('prompt-input')).toHaveTextContent('你是一位资深工程师')
    })
    expect(mocks.check).not.toHaveBeenCalled()
  })

  it('外部用户分组不匹配：内容被遮罩并提示无权限', async () => {
    mocks.userInfo = { group_ids: [99], is_internal: false }
    render(<PromptDetailView />)

    await waitFor(() => {
      expect(screen.getByText(t('prompt.auth_tip'))).toBeInTheDocument()
    })
  })

  it('内部用户走后端 check 且后端拒绝时无权限', async () => {
    mocks.userInfo = { group_ids: [42], is_internal: true }
    mocks.check.mockResolvedValue(false)
    render(<PromptDetailView />)

    await waitFor(() => expect(mocks.check).toHaveBeenCalled())
    await waitFor(() => {
      expect(screen.getByText(t('prompt.auth_tip'))).toBeInTheDocument()
    })
  })

  it('内部用户后端 check 通过时有权限', async () => {
    mocks.userInfo = { group_ids: [42], is_internal: true }
    render(<PromptDetailView />)

    await waitFor(() => {
      expect(screen.getByTestId('prompt-input')).toHaveTextContent('你是一位资深工程师')
    })
  })

  it('有权限时点击复制按钮复制内容并提示', async () => {
    const user = userEvent.setup()
    render(<PromptDetailView />)
    await waitFor(() => {
      expect(screen.getByTestId('prompt-input')).toBeInTheDocument()
    })

    const copyButtons = screen.getAllByText(t('action.copy'))
    await user.click(copyButtons[0])

    await waitFor(() => expect(mocks.copyToClip).toHaveBeenCalledWith('你是一位资深工程师'))
    expect(mocks.messageSuccess).toHaveBeenCalledWith(t('action.copy_success'))
  })

  it('无权限时不展示复制按钮', async () => {
    mocks.userInfo = { group_ids: [99], is_internal: false }
    render(<PromptDetailView />)

    await waitFor(() => {
      expect(screen.getByText(t('prompt.auth_tip'))).toBeInTheDocument()
    })
    expect(screen.queryByText(t('action.copy'))).not.toBeInTheDocument()
  })

  it('custom_config 非法 JSON 时不崩溃', async () => {
    mocks.get.mockResolvedValue(baseDetail({ custom_config: '{bad json' }))
    render(<PromptDetailView />)

    await waitFor(() => {
      expect(screen.getByRole('heading', { name: 'Code Reviewer' })).toBeInTheDocument()
    })
  })
})
