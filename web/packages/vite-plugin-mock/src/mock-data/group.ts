import type { MockRoute } from '../router'

const ok = (data: any) => ({ code: 0, message: 'ok', data })
const now = Math.floor(Date.now() / 1000)

const mockGroups = [
  {
    id: 1,
    name: 'Default Group',
    type: 'agent',
    description: 'Default agent group',
    eid: 1,
    sort: 0,
    created_time: now - 86400 * 30,
    updated_time: now
  },
  {
    id: 2,
    name: 'Prompt Templates',
    type: 'prompt',
    description: 'Collection of prompt templates',
    eid: 1,
    sort: 1,
    created_time: now - 86400 * 14,
    updated_time: now
  }
]

// 前端「当前用户分组」拉取用数字 group_type（front-react GROUP_TYPE：
// 2=AI_LINK 3=AGENT 4=INTERNAL_USER 5=PROMPT 7=SKILLS），
// 与上面的字符串 type 不是同一套口径，这里单独维护一份。
// 响应字段对齐前端消费方：group_id + group_name + sort。
const currentGroupsByType: Record<
  string,
  Array<{ group_id: number; group_name: string; sort: number }>
> = {
  // AI_LINK：AI 工具箱分类
  '2': [
    { group_id: 11, group_name: '办公协作', sort: 1 },
    { group_id: 12, group_name: '研发工具', sort: 2 }
  ],
  // AGENT：智能体分组
  '3': [{ group_id: 21, group_name: '默认分组', sort: 1 }],
  // INTERNAL_USER：内部用户分组
  '4': [{ group_id: 31, group_name: '内部员工', sort: 1 }],
  // PROMPT：提示词分类
  '5': [
    { group_id: 41, group_name: '写作助手', sort: 1 },
    { group_id: 42, group_name: '代码助手', sort: 2 }
  ],
  // SKILLS：技能库分类
  '7': [
    { group_id: 71, group_name: '办公技能', sort: 1 },
    { group_id: 72, group_name: '开发技能', sort: 2 }
  ]
}

export const groupRoutes: MockRoute[] = [
  {
    method: 'GET',
    path: '/api/groups',
    handler: () => ok(mockGroups)
  },
  {
    method: 'POST',
    path: '/api/groups',
    handler: (_req, _params, body) =>
      ok({ id: Date.now(), eid: 1, sort: 0, created_time: now, updated_time: now, ...body })
  },
  {
    method: 'GET',
    path: '/api/groups/{id}',
    handler: (_req, params) => {
      const gid = parseInt(params.id)
      const group = mockGroups.find((g) => g.id === gid) || mockGroups[0]
      return ok(group)
    }
  },
  {
    method: 'PUT',
    path: '/api/groups/{id}',
    handler: () => ok(null)
  },
  {
    method: 'DELETE',
    path: '/api/groups/{id}',
    handler: () => ok(null)
  },
  {
    method: 'GET',
    path: '/api/groups/{id}/agents',
    handler: () => ok([])
  },
  {
    method: 'POST',
    path: '/api/groups/{id}/agents',
    handler: () => ok(null)
  },
  {
    method: 'DELETE',
    path: '/api/groups/{id}/agents',
    handler: () => ok(null)
  },
  {
    method: 'GET',
    path: '/api/groups/{id}/resources',
    handler: () => ok([])
  },
  {
    method: 'POST',
    path: '/api/groups/{id}/resources',
    handler: () => ok(null)
  },
  {
    method: 'DELETE',
    path: '/api/groups/{id}/resources',
    handler: () => ok(null)
  },
  {
    method: 'GET',
    path: '/api/groups/{id}/users',
    handler: () => ok([])
  },
  {
    method: 'POST',
    path: '/api/groups/{id}/users/batch',
    handler: () => ok(null)
  },
  {
    method: 'DELETE',
    path: '/api/groups/{id}/users',
    handler: () => ok(null)
  },
  {
    method: 'GET',
    path: '/api/groups/type/{group_type}',
    handler: (_req, params) => {
      const type = params.group_type
      return ok(mockGroups.filter((g) => g.type === type))
    }
  },
  {
    method: 'GET',
    path: '/api/groups/type/current/{group_type}',
    handler: (_req, params) => {
      const type = params.group_type
      // 数字 group_type 走当前用户分组表（前端消费 group_id/group_name）
      if (type in currentGroupsByType) return ok(currentGroupsByType[type])
      return ok(mockGroups.filter((g) => g.type === type))
    }
  },
  {
    method: 'GET',
    path: '/api/groups/prompt',
    handler: () => ok(mockGroups.filter((g) => g.type === 'prompt'))
  }
]
