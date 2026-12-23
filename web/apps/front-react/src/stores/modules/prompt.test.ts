/**
 * 提示词（prompt）Store 单元测试
 *
 * 覆盖范围：列表加载与 custom_config 解析、默认 logo、分类加载（含失败降级）、
 * 点赞状态更新与计数增减。
 */

import { beforeEach, describe, expect, it, vi } from 'vitest'

const mocks = vi.hoisted(() => ({
  list: vi.fn(),
  current_list: vi.fn()
}))

vi.mock('@/api/modules/prompt', () => ({
  default: { list: mocks.list }
}))

vi.mock('@/api/modules/group', () => ({
  default: { current_list: mocks.current_list }
}))

import { usePromptStore } from './prompt'

const makePrompt = (id: string, overrides: Record<string, unknown> = {}) => ({
  prompt_id: id,
  name: `提示词 ${id}`,
  logo: '',
  content: '内容',
  description: '描述',
  custom_config: '',
  likes: 0,
  views: 0,
  is_liked: false,
  ...overrides
})

describe('prompt store', () => {
  beforeEach(() => {
    mocks.list.mockReset()
    mocks.current_list.mockReset()
    usePromptStore.setState({ categorys: [], promptList: [] })
  })

  describe('loadPromptList', () => {
    it('加载提示词列表并回填默认 logo', async () => {
      mocks.list.mockResolvedValue({ prompts: [makePrompt('p1')], count: 1 })

      const list = await usePromptStore.getState().loadPromptList()

      expect(list).toHaveLength(1)
      expect(list[0].logo).toContain('/api/images/prompt/logo.png')
      expect(usePromptStore.getState().promptList).toHaveLength(1)
    })

    it('把 custom_config JSON 字符串解析到 custom_config_obj', async () => {
      mocks.list.mockResolvedValue({
        prompts: [makePrompt('p1', { custom_config: '{"temperature":0.7}' })],
        count: 1
      })

      await usePromptStore.getState().loadPromptList()

      expect(usePromptStore.getState().promptList[0].custom_config_obj).toEqual({
        temperature: 0.7
      })
    })

    it('custom_config 非法 JSON 时降级为空对象而不抛错', async () => {
      mocks.list.mockResolvedValue({
        prompts: [makePrompt('p1', { custom_config: '{bad json' })],
        count: 1
      })

      await expect(usePromptStore.getState().loadPromptList()).resolves.toHaveLength(1)
      expect(usePromptStore.getState().promptList[0].custom_config_obj).toEqual({})
    })

    it('接口异常时返回空数组，不写入脏状态', async () => {
      mocks.list.mockRejectedValue(new Error('network'))

      await expect(usePromptStore.getState().loadPromptList()).resolves.toEqual([])
      expect(usePromptStore.getState().promptList).toEqual([])
    })
  })

  describe('loadCategorys', () => {
    it('置顶「全部」分组并拼接接口返回的分组', async () => {
      mocks.current_list.mockResolvedValue([{ group_id: 5, group_name: '写作' }])

      await usePromptStore.getState().loadCategorys()

      const categorys = usePromptStore.getState().categorys
      expect(categorys).toHaveLength(2)
      expect(categorys[0].group_id).toBe(0)
      expect(categorys[1].group_id).toBe(5)
    })

    it('接口异常时仍保留「全部」分组', async () => {
      mocks.current_list.mockRejectedValue(new Error('network'))

      await usePromptStore.getState().loadCategorys()

      const categorys = usePromptStore.getState().categorys
      expect(categorys).toHaveLength(1)
      expect(categorys[0].group_id).toBe(0)
    })
  })

  describe('updatePromptLike', () => {
    it('点赞时 likes +1 并标记 is_liked', () => {
      usePromptStore.setState({ promptList: [makePrompt('p1', { likes: 3 })] })

      usePromptStore.getState().updatePromptLike('p1', true)

      expect(usePromptStore.getState().promptList[0]).toMatchObject({ is_liked: true, likes: 4 })
    })

    it('取消点赞时 likes -1 并清除 is_liked', () => {
      usePromptStore.setState({ promptList: [makePrompt('p1', { likes: 3, is_liked: true })] })

      usePromptStore.getState().updatePromptLike('p1', false)

      expect(usePromptStore.getState().promptList[0]).toMatchObject({ is_liked: false, likes: 2 })
    })

    it('只更新目标提示词，其它项保持不变', () => {
      usePromptStore.setState({
        promptList: [makePrompt('p1', { likes: 3 }), makePrompt('p2', { likes: 9 })]
      })

      usePromptStore.getState().updatePromptLike('p1', true)

      expect(usePromptStore.getState().promptList[1]).toMatchObject({ likes: 9, is_liked: false })
    })

    it('未匹配到 promptId 时列表不变', () => {
      usePromptStore.setState({ promptList: [makePrompt('p1', { likes: 3 })] })

      usePromptStore.getState().updatePromptLike('nope', true)

      expect(usePromptStore.getState().promptList[0]).toMatchObject({ likes: 3, is_liked: false })
    })
  })
})
