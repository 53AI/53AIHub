import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import LeftSidebar from './LeftSidebar'
import { resetQueueCountCache } from './useQueueCount'

const countMock = vi.hoisted(() => vi.fn())
const pagesMock = vi.hoisted(() => vi.fn())
const statsPermission = vi.hoisted(() => ({ canViewStats: true }))
const nav = vi.hoisted(() => {
  const listeners = new Set<() => void>()
  const state = {
    params: new URLSearchParams('space_id=X&sub=list'),
    setSource(s: string) {
      state.params = new URLSearchParams(s)
      state.notify()
    },
    notify() {
      listeners.forEach((l) => {
        l()
      })
    },
    _listeners: listeners
  }
  return state
})

vi.mock('react-router-dom', async () => {
  const React = await import('react')
  return {
    useSearchParams: () => {
      const [, force] = React.useState(0)
      React.useLayoutEffect(() => {
        const listener = (): void => force((value) => value + 1)
        nav._listeners.add(listener)
        return () => {
          nav._listeners.delete(listener)
        }
      }, [])
      const set = (updater: any) => {
        const next = updater(new URLSearchParams(nav.params.toString()))
        nav.params = next
        nav.notify()
        return next
      }
      return [nav.params, set]
    },
    useNavigate: () => vi.fn()
  }
})

vi.mock('@/stores/modules/space', () => ({
  useSpaceStore: (sel?: any) => sel?.({ spaceId: 'X', currentSpace: { name: '空间' } })
}))

vi.mock('@/stores/modules/wiki', () => ({
  useWikiStore: (sel?: any) => sel?.({ loadPages: vi.fn(), hiddenPageIds: new Set() })
}))

vi.mock('@/api/modules/wiki', () => ({
  default: {
    categories: vi.fn(async () => ({
      items: [
        { id: 5, name: '分类A', page_count: 3 },
        { id: 7, name: '分类B', page_count: 1 }
      ],
      total: 2,
      can_view_stats: statsPermission.canViewStats
    })),
    pages: pagesMock,
    queueStatus: vi.fn(async () => ({
      generation: { queued: 0, running: 0, total: 0 },
      vectorization: { queued: 0, running: 0, total: 0 }
    })),
    queueDocumentCount: countMock
  }
}))

vi.mock('@/api/modules/permissions', () => ({
  default: { myBatch: vi.fn(async () => ({})) }
}))

vi.mock('@km/shared-components-react', () => ({
  SvgIcon: () => <svg data-testid="svg" />,
  Search: () => <div data-testid="search" />
}))

vi.mock('@km/shared-utils', () => ({ getFormatTimeStamp: () => '2026-01-01' }))

vi.mock('@/components/Breadcrumb', () => ({
  __esModule: true,
  default: () => <nav data-testid="breadcrumb" />
}))

vi.mock('@/locales', () => ({ t: (k: string) => 'L:' + k }))

vi.mock('@/components/KMPermission/constant', () => ({
  PERMISSION_TYPE: { none: 0 },
  RESOURCE_TYPE: { wiki_page: 'wiki_page' }
}))

let originalObserver: any
beforeEach(() => {
  resetQueueCountCache()
  statsPermission.canViewStats = true
  originalObserver = (globalThis as any).IntersectionObserver
  ;(globalThis as any).IntersectionObserver = class {
    observe() {}
    disconnect() {}
    unobserve() {}
  }
  countMock.mockResolvedValue({
    total: 13,
    status_counts: { failed: 3, pending: 0, processing: 0, success: 10, waiting: 0 }
  })
  pagesMock.mockReset()
  pagesMock.mockResolvedValue({ total: 0, items: [] })
})
afterEach(() => {
  ;(globalThis as any).IntersectionObserver = originalObserver
})

const lastPageParams = () => {
  const calls = pagesMock.mock.calls
  return calls.length ? calls[calls.length - 1][1] : null
}

async function renderSidebar(source: string, activeTab: 'list' | 'queue' = 'list') {
  nav.setSource(source)
  render(
    <LeftSidebar
      activeTab={activeTab}
      setActiveTab={() => {}}
      selectedItemId=""
      setSelectedItemId={() => {}}
    />
  )
  await waitFor(() => expect(pagesMock).toHaveBeenCalled())
}

describe('LeftSidebar category_id', () => {
  it('无统计权限时保留分类标签但隐藏数量，并跳过队列统计请求', async () => {
    statsPermission.canViewStats = false
    await renderSidebar('space_id=X&sub=queue', 'queue')

    await waitFor(() => expect(screen.getByText('分类A')).toBeVisible(), { timeout: 10000 })
    expect(screen.getByText('分类B')).toBeVisible()
    expect(screen.queryByText('3')).not.toBeInTheDocument()
    expect(screen.queryByText('1')).not.toBeInTheDocument()
    expect(countMock).not.toHaveBeenCalled()
  }, 30_000)

  it('队列徽标使用失败文档数，不混加后台任务数', async () => {
    await renderSidebar('space_id=X&sub=queue', 'queue')
    await waitFor(() =>
      expect(countMock).toHaveBeenCalledWith({ space_id: 'X', keyword: undefined })
    )
    const queueLabels = screen.getAllByText('L:wiki.queue.title')
    expect(queueLabels.some((el) => (el.parentElement?.textContent || '').includes('3'))).toBe(true)
  })
  it('队列视图仍显示所有分类和 Wiki 页面列表', async () => {
    pagesMock.mockResolvedValue({
      total: 1,
      items: [
        {
          id: 'page-1',
          slug: 'page-one',
          title: '队列中的 Wiki 页面',
          summary: '页面摘要',
          updated_time: 1
        }
      ]
    })
    await renderSidebar('space_id=X&sub=queue', 'queue')

    await waitFor(() => expect(screen.getByText('分类A')).toBeVisible(), { timeout: 10000 })
    await waitFor(() => expect(screen.getByText('分类B')).toBeVisible(), { timeout: 10000 })
    await waitFor(() => expect(screen.getByText('队列中的 Wiki 页面')).toBeVisible(), {
      timeout: 10000
    })
    expect(screen.queryByText('L:wiki.empty_knowledge')).not.toBeInTheDocument()
  })

  it('挂载时 URL 带 category_id=5:高亮分类并传给 pages', async () => {
    await renderSidebar('space_id=X&sub=list&category_id=5')
    expect(pagesMock.mock.calls[0][1].category_id).toBe('5')
    const active = screen.getByText('分类A').closest('div')
    expect(active?.className).toContain('bg-blue-50')
  })

  it('无 category_id 时默认选中第一个分类：高亮 + 写回 URL + 带首个分类重查', async () => {
    await renderSidebar('space_id=X&sub=list')
    await waitFor(() => expect(lastPageParams()?.category_id).toBe('5'))
    expect(nav.params.get('category_id')).toBe('5')
    const active = screen.getByText('分类A').closest('div')
    expect(active?.className).toContain('bg-blue-50')
  })

  it('URL 分类不属于当前空间（切换空间残留）时纠正为第一个分类', async () => {
    await renderSidebar('space_id=X&sub=list&category_id=99')
    await waitFor(() => expect(lastPageParams()?.category_id).toBe('5'))
    expect(nav.params.get('category_id')).toBe('5')
    const active = screen.getByText('分类A').closest('div')
    expect(active?.className).toContain('bg-blue-50')
  })

  it('URL 已有有效分类时不改写（不覆盖用户选择）', async () => {
    await renderSidebar('space_id=X&sub=list&category_id=7')
    expect(nav.params.get('category_id')).toBe('7')
    expect(lastPageParams()?.category_id).toBe('7')
  })

  it('外部导航(不点击):URL 从分类5切到 category_id=7,应同步高亮并带 7 重查', async () => {
    pagesMock.mockResolvedValue({ total: 0, items: [] })
    await renderSidebar('space_id=X&sub=list&category_id=5')

    // 模拟浏览器后退/外部导航:直接把 URL 改成 category_id=7(组件内未点击)
    await act(async () => {
      nav.setSource('space_id=X&sub=list&category_id=7')
    })

    await waitFor(() => {
      expect(lastPageParams()?.category_id).toBe('7')
    })
    const actB = screen.getByText('分类B').closest('div')
    expect(actB?.className).toContain('bg-blue-50')
  })

  it('组件内点击分类标签:设置分类并写入 URL', async () => {
    await renderSidebar('space_id=X&sub=list')
    await act(async () => {
      fireEvent.click(screen.getByText('分类B'))
    })
    await waitFor(() => {
      expect(lastPageParams()?.category_id).toBe('7')
    })
  })
})
