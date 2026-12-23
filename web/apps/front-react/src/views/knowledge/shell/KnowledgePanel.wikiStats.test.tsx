import { render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { KnowledgePanel } from './KnowledgePanel'

const api = vi.hoisted(() => ({ categories: vi.fn(), stats: vi.fn() }))
const spaceList = [
  { id: 'space', name: 'Space', library_count: 0, enable_wiki_dynamic_knowledge: true }
]

vi.mock('react-router-dom', () => ({
  useParams: () => ({}),
  useSearchParams: () => [new URLSearchParams('space_id=space'), vi.fn()],
  Link: ({ to, children }: { to: string; children: React.ReactNode }) => <a href={to}>{children}</a>
}))
vi.mock('@km/shared-components-react', () => ({
  SafeImage: ({ alt }: { alt: string }) => <img alt={alt} />,
  Search: () => <input aria-label="search" />,
  SvgIcon: () => <svg />,
  Tabs: () => <div />
}))
vi.mock('@/stores/modules/user', () => ({
  useUserStore: () => ({
    info: { eid: 'eid', access_token: 'token', is_internal: false },
    is_login: true
  }),
  useIsAdmin: () => false
}))
vi.mock('@/stores/modules/space', () => ({
  useSpaceStore: (selector: (state: unknown) => unknown) =>
    selector({
      spaceList,
      currentSpace: spaceList[0],
      loadSpaceList: async () => spaceList,
      setSpaceId: vi.fn()
    })
}))
vi.mock('@/stores/modules/enterprise', () => ({ useIsSoftStyle: () => true }))
vi.mock('@/api/modules/permissions', () => ({
  default: { my: vi.fn(async () => ({ max_permission: 300 })) }
}))
vi.mock('@/api/modules/wiki', () => ({ default: api }))
vi.mock('@/components/KMPermission/constant', () => ({
  PERMISSION_TYPE: { none: 0, viewer: 100 },
  RESOURCE_TYPE: { space: 'space', wiki: 'wiki' }
}))
vi.mock('@/utils/km-permission', () => ({ checkHasKMPermission: () => true }))
vi.mock('@/components/EntityDisplay', () => ({ EntityDisplay: () => null }))
vi.mock('@/components/Layout/Header', () => ({ default: () => null }))
vi.mock('@/components/Layout/ResponsiveSidebar', () => ({ ResponsiveSidebar: () => null }))
vi.mock('@/components/MoreDropdown', () => ({ MoreDropdown: () => null }))
vi.mock('@/views/knowledge/library/InfoSaveDialog', async () => {
  const React = await import('react')
  return { InfoSaveDialog: React.forwardRef(() => null) }
})
vi.mock('@/views/knowledge/library/List', () => ({ default: () => <div>library-list</div> }))
vi.mock('@/locales', () => ({ t: (key: string) => key }))

describe('KnowledgePanel Wiki statistics', () => {
  beforeEach(() => {
    api.categories.mockResolvedValue({
      items: [
        { id: 1, name: 'Summary', description: '', page_count: 4 },
        { id: 2, name: 'Entity', description: '', page_count: 2 },
        { id: 3, name: 'Concept', description: '', page_count: 1 }
      ],
      total: 3,
      can_view_stats: false
    })
    api.stats.mockResolvedValue({ month_new_docs: 3, wiki_compiled_docs: 9 })
  })

  it('无统计权限时先读取分类权限，保留三个分类卡片并省略所有统计数字', async () => {
    render(<KnowledgePanel />)

    await waitFor(() => expect(api.categories).toHaveBeenCalledWith('space'), { timeout: 10000 })
    expect(api.stats).not.toHaveBeenCalled()
    // 三个分类是同一次 .map 渲染的；等「全部出现」再断言，避免渲染帧差
    await waitFor(
      () => {
        expect(screen.getByText('Summary')).toBeVisible()
        expect(screen.getByText('Entity')).toBeVisible()
        expect(screen.getByText('Concept')).toBeVisible()
      },
      { timeout: 10000 }
    )
    expect(screen.queryByText('4')).not.toBeInTheDocument()
    expect(screen.queryByText('dynamic_knowledge.month_new_docs')).not.toBeInTheDocument()
  }, 30_000)

  it('统计请求失败时仍保留已授权的 Wiki 分类', async () => {
    api.categories.mockResolvedValue({
      items: [{ id: 1, name: 'Summary', description: '', page_count: 4 }],
      total: 1,
      can_view_stats: true
    })
    api.stats.mockRejectedValue(new Error('stats unavailable'))
    render(<KnowledgePanel />)

    await waitFor(() => expect(api.stats).toHaveBeenCalledWith('space'), { timeout: 10000 })
    await waitFor(() => expect(screen.getByText('Summary')).toBeInTheDocument(), { timeout: 10000 })
    expect(screen.getByText('4')).toBeInTheDocument()
  })
})
