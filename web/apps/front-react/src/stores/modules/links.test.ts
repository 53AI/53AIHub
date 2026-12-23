/**
 * AI 工具箱（links）Store 单元测试
 *
 * 覆盖范围：快捷链接加载与默认分组、分类加载、接口异常降级。
 *
 * 注：store 内有 5 分钟模块级缓存且不对外暴露清理方法，
 * 因此每个用例先 `vi.resetModules()` 再动态导入，保证拿到干净的模块实例。
 */

import { beforeEach, describe, expect, it, vi } from 'vitest'

const mocks = vi.hoisted(() => ({
  currentList: vi.fn(),
  current_list: vi.fn()
}))

vi.mock('@/api/modules/links', () => ({
  default: { currentList: mocks.currentList }
}))

vi.mock('@/api/modules/group', () => ({
  default: { current_list: mocks.current_list }
}))

const loadStore = async () => {
  const mod = await import('./links')
  return mod.useLinksStore
}

describe('links store', () => {
  beforeEach(() => {
    mocks.currentList.mockReset()
    mocks.current_list.mockReset()
    vi.resetModules()
  })

  it('默认分类包含「全部」分组（group_id=0）', async () => {
    const useLinksStore = await loadStore()

    expect(useLinksStore.getState().categorys[0]).toMatchObject({ group_id: 0 })
  })

  it('loadLinks 拉取快捷链接并标记 visible', async () => {
    const useLinksStore = await loadStore()
    mocks.currentList.mockResolvedValue({
      data: [{ id: 1, name: 'AI 助手', url: 'https://example.com', group_id: 0 }]
    })

    await useLinksStore.getState().loadLinks()

    const links = useLinksStore.getState().links
    expect(links).toHaveLength(1)
    expect(links[0]).toMatchObject({ id: 1, visible: true })
  })

  it('loadLinks 接口异常时降级为空列表而不是抛错', async () => {
    const useLinksStore = await loadStore()
    mocks.currentList.mockRejectedValue(new Error('network'))

    await expect(useLinksStore.getState().loadLinks()).resolves.toBeUndefined()
    expect(useLinksStore.getState().links).toEqual([])
  })

  it('loadCategorys 接口异常时保留「全部」分组', async () => {
    const useLinksStore = await loadStore()
    mocks.current_list.mockRejectedValue(new Error('network'))

    await useLinksStore.getState().loadCategorys()

    const categorys = useLinksStore.getState().categorys
    expect(categorys).toHaveLength(1)
    expect(categorys[0]).toMatchObject({ group_id: 0 })
  })

  it('loadCategorys 成功时置顶「全部」并拼接接口分组', async () => {
    const useLinksStore = await loadStore()
    mocks.current_list.mockResolvedValue([{ group_id: 2, group_name: '研发' }])

    await useLinksStore.getState().loadCategorys()

    const categorys = useLinksStore.getState().categorys
    expect(categorys).toHaveLength(2)
    expect(categorys[0]).toMatchObject({ group_id: 0 })
    expect(categorys[1]).toMatchObject({ group_id: 2, group_name: '研发' })
  })
})
