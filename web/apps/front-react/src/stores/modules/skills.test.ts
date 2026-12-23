/**
 * 技能库（skills）Store 单元测试
 *
 * 覆盖范围：探索列表缓存/刷新、我的技能列表、分类加载、添加/移除绑定状态、
 * Agent 技能绑定 Map 的增删清理、缓存清理。
 */

import { beforeEach, describe, expect, it, vi } from 'vitest'

const mocks = vi.hoisted(() => ({
  explore: vi.fn(),
  getMyList: vi.fn(),
  getAgentSkills: vi.fn(),
  current_list: vi.fn()
}))

vi.mock('@/api/modules/skill', () => ({
  skillApi: {
    explore: mocks.explore,
    getMyList: mocks.getMyList,
    getAgentSkills: mocks.getAgentSkills
  },
  default: {
    explore: mocks.explore,
    getMyList: mocks.getMyList,
    getAgentSkills: mocks.getAgentSkills
  }
}))

vi.mock('@/api/modules/group', () => ({
  default: { current_list: mocks.current_list }
}))

import { useSkillsStore } from './skills'

const makeSkill = (id: string, overrides: Record<string, unknown> = {}) => ({
  id,
  eid: 1,
  logo: '',
  group_ids: [] as number[],
  source_type: 'zip' as const,
  skill_name: `skill-${id}`,
  sort: 0,
  display_name: `技能 ${id}`,
  description: '描述',
  version: 'v1.0.0',
  usage_guide: '',
  origin_zip_name: '',
  origin_zip_size: 0,
  origin_zip_sha256: '',
  publish_status: 'published' as const,
  admin_status: 'enabled' as const,
  risk_level: 'low' as const,
  score_integrity: 0,
  score_practicality: 0,
  score_safety: 0,
  score_code_quality: 0,
  score_doc_quality: 0,
  scan_message: '',
  created_time: 0,
  updated_time: 0,
  binding_id: `binding-${id}`,
  added: false,
  binding_status: 'enabled' as const,
  ...overrides
})

describe('skills store', () => {
  beforeEach(() => {
    mocks.explore.mockReset()
    mocks.getMyList.mockReset()
    mocks.getAgentSkills.mockReset()
    mocks.current_list.mockReset()
    useSkillsStore.setState({
      categorys: [],
      skillList: [],
      currentSkillGroupId: 0,
      mySkillList: [],
      mySkillLoading: false,
      agentSkillsMap: new Map(),
      agentSkillsLoading: false
    })
  })

  describe('loadSkillList', () => {
    it('加载探索列表并回填默认 logo', async () => {
      mocks.explore.mockResolvedValue({ items: [makeSkill('a')], count: 1 })

      const list = await useSkillsStore.getState().loadSkillList({ group_id: 0 })

      expect(list).toHaveLength(1)
      expect(list[0].logo).toContain('/api/images/skill/logo.png')
      expect(useSkillsStore.getState().skillList).toHaveLength(1)
      expect(useSkillsStore.getState().currentSkillGroupId).toBe(0)
    })

    it('透传 group_id 与 keyword 到接口', async () => {
      mocks.explore.mockResolvedValue({ items: [], count: 0 })

      await useSkillsStore.getState().loadSkillList({ group_id: 7, keyword: '会议' })

      expect(mocks.explore).toHaveBeenCalledWith(
        expect.objectContaining({ group_id: 7, keyword: '会议' })
      )
    })

    it('按 group_id=0 时不向接口传 group_id（避免后端按 0 过滤）', async () => {
      mocks.explore.mockResolvedValue({ items: [], count: 0 })

      await useSkillsStore.getState().loadSkillList({ group_id: 0, isRefresh: true })

      expect(mocks.explore.mock.calls[0][0].group_id).toBeUndefined()
    })

    it('isRefresh 强制重新拉取并记录当前分组的技能列表', async () => {
      mocks.explore.mockResolvedValue({ items: [makeSkill('b')], count: 1 })

      await useSkillsStore.getState().loadSkillList({ group_id: 3, isRefresh: true })

      expect(useSkillsStore.getState().currentSkillGroupId).toBe(3)
    })
  })

  describe('loadCategorys', () => {
    it('置顶「全部」分组并拼接接口返回的分组', async () => {
      mocks.current_list.mockResolvedValue([{ group_id: 7, group_name: '办公' }])

      await useSkillsStore.getState().loadCategorys()

      const categorys = useSkillsStore.getState().categorys
      expect(categorys[0]).toEqual({ group_id: 0, group_name: expect.any(String) })
      expect(categorys).toHaveLength(2)
      expect(categorys[1].group_id).toBe(7)
    })
  })

  describe('loadMySkillList', () => {
    it('加载我的技能并关闭 loading', async () => {
      mocks.getMyList.mockResolvedValue({ items: [makeSkill('c')], count: 1 })

      await useSkillsStore.getState().loadMySkillList(true)

      expect(useSkillsStore.getState().mySkillList).toHaveLength(1)
      expect(useSkillsStore.getState().mySkillLoading).toBe(false)
    })

    it('silent 模式不切换 mySkillLoading', async () => {
      mocks.getMyList.mockResolvedValue({ items: [], count: 0 })

      await useSkillsStore.getState().loadMySkillList(true, true)

      expect(useSkillsStore.getState().mySkillLoading).toBe(false)
    })
  })

  describe('addSkill / removeSkill', () => {
    it('addSkill 把技能加入我的列表并标记探索项已添加', () => {
      const skill = makeSkill('a')
      useSkillsStore.setState({ skillList: [makeSkill('a')], mySkillList: [] })

      useSkillsStore.getState().addSkill(skill)

      expect(useSkillsStore.getState().mySkillList).toHaveLength(1)
      expect(useSkillsStore.getState().mySkillList[0]).toMatchObject({
        added: true,
        binding_status: 'enabled'
      })
      expect(useSkillsStore.getState().skillList[0].added).toBe(true)
    })

    it('addSkill 重复添加同一技能不产生重复项', () => {
      const skill = makeSkill('a')
      useSkillsStore.setState({ mySkillList: [makeSkill('a')] })

      useSkillsStore.getState().addSkill(skill)

      expect(useSkillsStore.getState().mySkillList).toHaveLength(1)
    })

    it('removeSkill 从我的列表移除并重置探索项的 added 标记', () => {
      useSkillsStore.setState({
        mySkillList: [makeSkill('a', { added: true })],
        skillList: [makeSkill('a', { added: true })]
      })

      useSkillsStore.getState().removeSkill('a')

      expect(useSkillsStore.getState().mySkillList).toHaveLength(0)
      expect(useSkillsStore.getState().skillList[0].added).toBe(false)
    })

    it('removeSkill 对不在列表中的 id 不报错', () => {
      useSkillsStore.setState({ mySkillList: [], skillList: [] })

      expect(() => useSkillsStore.getState().removeSkill('nope')).not.toThrow()
    })
  })

  describe('Agent 技能绑定', () => {
    const binding = (id: number) => ({
      id: `s${id}`,
      binding_id: id,
      skill_library_id: id,
      bind_type: 'user' as const,
      status: 'enabled' as const,
      skill_name: `skill-${id}`,
      display_name: `技能 ${id}`,
      description: '',
      version: 'v1',
      logo: '',
      publish_status: 'published' as const,
      admin_status: 'enabled' as const,
      risk_level: 'low' as const,
      created_time: 0,
      updated_time: 0
    })

    it('loadAgentSkills 以字符串 key 写入 Map', async () => {
      mocks.getAgentSkills.mockResolvedValue([binding(1)])

      await useSkillsStore.getState().loadAgentSkills(42)

      const map = useSkillsStore.getState().agentSkillsMap
      expect(map.get('42')).toHaveLength(1)
      expect(map.get('42')?.[0].logo).toContain('/api/images/skill/logo.png')
      expect(useSkillsStore.getState().agentSkillsLoading).toBe(false)
    })

    it('addAgentSkill 按 binding_id 去重', () => {
      useSkillsStore.getState().addAgentSkill('42', binding(1))

      useSkillsStore.getState().addAgentSkill('42', binding(1))

      expect(useSkillsStore.getState().agentSkillsMap.get('42')).toHaveLength(1)
    })

    it('removeAgentSkill 按 binding_id 移除', () => {
      useSkillsStore.setState({ agentSkillsMap: new Map([['42', [binding(1)]]]) })

      useSkillsStore.getState().removeAgentSkill('42', 1)

      expect(useSkillsStore.getState().agentSkillsMap.get('42')).toEqual([])
    })

    it('clearAgentSkills 传 agentId 只清指定 key，不传清全部', () => {
      useSkillsStore.setState({
        agentSkillsMap: new Map([
          ['1', [binding(1)]],
          ['2', [binding(2)]]
        ])
      })

      useSkillsStore.getState().clearAgentSkills('1')
      expect(useSkillsStore.getState().agentSkillsMap.has('1')).toBe(false)
      expect(useSkillsStore.getState().agentSkillsMap.has('2')).toBe(true)

      useSkillsStore.getState().clearAgentSkills()
      expect(useSkillsStore.getState().agentSkillsMap.size).toBe(0)
    })
  })

  describe('clearSkillListCache', () => {
    it('清空技能列表并重置当前分组', () => {
      useSkillsStore.setState({ skillList: [makeSkill('a')], currentSkillGroupId: 5 })

      useSkillsStore.getState().clearSkillListCache()

      expect(useSkillsStore.getState().skillList).toEqual([])
      expect(useSkillsStore.getState().currentSkillGroupId).toBe(0)
    })
  })
})
