import type { MockRoute } from '../router'

const ok = (data: any) => ({ code: 0, message: 'ok', data })

const GB = 1024 * 1024 * 1024
const today = new Date()
const trend = Array.from({ length: 14 }).map((_, index) => {
  const date = new Date(today)
  date.setDate(today.getDate() - (13 - index))
  return {
    stat_date: date.toISOString().slice(0, 10),
    used_bytes: Math.round((32 + index * 1.8) * GB),
    file_count: 120 + index * 6,
  }
})

const libraries = [
  {
    library_id: 'lib_001',
    name: '产品文档库',
    space_id: 'space_001',
    library_kind: 'regular',
    is_personal: false,
    used_bytes: 18 * GB,
    file_count: 82,
    quota_bytes: 20 * GB,
    unlimited: false,
    rule_id: 'rule_001',
    rule_name: '产品文档库限额',
    rule_scope: 'libraries',
    usage_percent: 90,
  },
  {
    library_id: 'lib_002',
    name: '研发知识库',
    space_id: 'space_001',
    library_kind: 'regular',
    is_personal: false,
    used_bytes: 8 * GB,
    file_count: 41,
    quota_bytes: 0,
    unlimited: true,
    rule_id: '',
    rule_name: '',
    rule_scope: '',
    usage_percent: 0,
  },
  {
    library_id: 'lib_003',
    name: '我的知识库',
    space_id: 'space_001',
    library_kind: 'personal_user',
    is_personal: true,
    used_bytes: 2 * GB,
    file_count: 12,
    quota_bytes: 5 * GB,
    unlimited: false,
    rule_id: 'rule_002',
    rule_name: '个人库统一额度',
    rule_scope: 'personal',
    usage_percent: 40,
  },
]

const rules = [
  {
    id: 'rule_001',
    name: '产品文档库限额',
    scope: 'libraries',
    mode: 'limit',
    quota_bytes: 20 * GB,
    quota_gb: 20,
    status: 1,
    priority: 10,
    library_ids: ['lib_001'],
    updater_name: '管理员',
    updated_time: Date.now(),
  },
  {
    id: 'rule_002',
    name: '个人库统一额度',
    scope: 'personal',
    mode: 'limit',
    quota_bytes: 5 * GB,
    quota_gb: 5,
    status: 1,
    priority: 5,
    library_ids: [],
    updater_name: '管理员',
    updated_time: Date.now(),
  },
  {
    id: 'rule_003',
    name: '全部知识库保底额度',
    scope: 'all',
    mode: 'limit',
    quota_bytes: 50 * GB,
    quota_gb: 50,
    status: 1,
    priority: 0,
    library_ids: [],
    updater_name: '管理员',
    updated_time: Date.now(),
  },
]

export const storageRoutes: MockRoute[] = [
  {
    method: 'GET',
    path: '/api/storage/overview',
    handler: () =>
      ok({
        mode: 'saas',
        enforcement_enabled: true,
        quota: { bytes: 100 * GB, unlimited: false, source: 'product', enforce: true, license_bytes: 0 },
        usage: { used_bytes: 28 * GB, file_count: 135, library_count: libraries.length },
        trend,
      }),
  },
  {
    method: 'GET',
    path: '/api/storage/libraries',
    handler: () => ok(libraries),
  },
  {
    method: 'GET',
    path: '/api/storage/libraries/{library_id}',
    handler: (_req: any, params: any) => {
      const library = libraries.find(item => item.library_id === params.library_id) || libraries[0]
      return ok({
        ...library,
        total: 2,
        files: [
          {
            id: 'file_001',
            path: '/产品规格说明书.pdf',
            size: 12 * 1024 * 1024,
            creator_id: 'user_001',
            created_time: Date.now() - 86400000,
            updated_time: Date.now() - 3600000,
          },
          {
            id: 'file_002',
            path: '/接口文档.md',
            size: 2 * 1024 * 1024,
            creator_id: 'user_001',
            created_time: Date.now() - 172800000,
            updated_time: Date.now() - 7200000,
          },
        ],
      })
    },
  },
  {
    method: 'GET',
    path: '/api/storage/libraries/{library_id}/trend',
    handler: () => ok(trend),
  },
  {
    method: 'GET',
    path: '/api/storage/trend',
    handler: () => ok(trend),
  },
  {
    method: 'GET',
    path: '/api/storage/rules',
    handler: () => ok(rules),
  },
  {
    method: 'POST',
    path: '/api/storage/rules',
    handler: (_req: any, _params: any, body: any) => ok({ id: 'rule_new', ...body }),
  },
  {
    method: 'PUT',
    path: '/api/storage/rules/{id}',
    handler: (_req: any, params: any, body: any) => ok({ id: params.id, ...body }),
  },
  {
    method: 'DELETE',
    path: '/api/storage/rules/{id}',
    handler: () => ok(true),
  },
  {
    method: 'POST',
    path: '/api/storage/snapshot',
    handler: () => ok(true),
  },
]
