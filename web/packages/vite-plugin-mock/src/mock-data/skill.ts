import type { MockRoute } from '../router'

const ok = <T>(data: T) => ({ code: 0, message: 'ok', data })
const now = Math.floor(Date.now() / 1000)

/**
 * 技能库 mock 数据
 *
 * 字段对齐 front-react `skillApi.explore` 的消费形状（PagedResponse）：
 * `{ items, count }`，须包在 `data` 里（接口层取 `res.data`）。
 * 分类 group_ids 对齐 `/api/groups/type/current/7`：
 * 71=办公技能，72=开发技能。
 */
const baseSkill = {
  eid: 1,
  logo: '',
  source_type: 'zip',
  version: 'v1.0.0',
  usage_guide: '',
  origin_zip_name: '',
  origin_zip_size: 0,
  origin_zip_sha256: '',
  publish_status: 'published',
  admin_status: 'enabled',
  risk_level: 'low',
  scan_message: ''
}

const mockSkills = [
  {
    ...baseSkill,
    id: 'skill-1',
    skill_name: 'meeting-assistant',
    display_name: '会议助手',
    description: '自动整理会议纪要并生成待办',
    sort: 2,
    group_ids: [71],
    score_integrity: 4,
    score_practicality: 5,
    score_safety: 5,
    score_code_quality: 4,
    score_doc_quality: 4,
    created_time: now - 86400 * 10,
    updated_time: now - 3600
  },
  {
    ...baseSkill,
    id: 'skill-2',
    skill_name: 'code-reviewer',
    display_name: '代码评审',
    description: '按团队规范审查代码改动',
    sort: 1,
    group_ids: [72],
    score_integrity: 5,
    score_practicality: 4,
    score_safety: 5,
    score_code_quality: 5,
    score_doc_quality: 3,
    created_time: now - 86400 * 5,
    updated_time: now - 7200
  }
]

/** 探索列表：支持 group_id / keyword / offset / limit 过滤 */
const filterExplore = (params: {
  group_id?: string
  keyword?: string
  offset?: string
  limit?: string
}) => {
  let items = [...mockSkills]
  const groupId = params.group_id ? Number(params.group_id) : undefined
  if (groupId) {
    items = items.filter((item) => item.group_ids.includes(groupId))
  }
  if (params.keyword) {
    const kw = params.keyword.toLowerCase()
    items = items.filter(
      (item) =>
        item.display_name.toLowerCase().includes(kw) ||
        item.skill_name.toLowerCase().includes(kw) ||
        item.description.toLowerCase().includes(kw)
    )
  }
  const count = items.length
  const offset = Number(params.offset) || 0
  const limit = Number(params.limit) || 500
  return { items: items.slice(offset, offset + limit), count }
}

export const skillRoutes: MockRoute[] = [
  {
    method: 'GET',
    path: '/api/skill-library/explore',
    handler: (req) => {
      const url = new URL(req.url || '/', 'http://localhost')
      const params = url.searchParams
      return ok(
        filterExplore({
          group_id: params.get('group_id') ?? undefined,
          keyword: params.get('keyword') ?? undefined,
          offset: params.get('offset') ?? undefined,
          limit: params.get('limit') ?? undefined
        })
      )
    }
  },
  {
    // 我的技能（已添加）：同样带 binding 字段供停用/删除操作
    method: 'GET',
    path: '/api/skill-library/my',
    handler: () =>
      ok({
        items: [
          {
            ...mockSkills[0],
            binding_id: 'binding-1',
            added: true,
            binding_status: 'enabled'
          }
        ],
        count: 1
      })
  },
  {
    method: 'GET',
    path: '/api/skill-library/{id}',
    handler: (_req, params) => {
      const skill = mockSkills.find((item) => item.id === params.id) || mockSkills[0]
      return ok({ ...skill, env_vars: [] })
    }
  },
  {
    method: 'POST',
    path: '/api/skill-library/{id}/add',
    handler: () => ok(null)
  },
  {
    method: 'PATCH',
    path: '/api/skill-library/my/{binding_id}/status',
    handler: () => ok(null)
  },
  {
    method: 'DELETE',
    path: '/api/skill-library/my/{binding_id}',
    handler: () => ok(null)
  },
  {
    method: 'GET',
    path: '/api/skill-library/{id}/env-vars',
    handler: () => ok({ items: [] })
  }
]
