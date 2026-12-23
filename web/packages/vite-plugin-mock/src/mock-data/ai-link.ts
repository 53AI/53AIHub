import type { MockRoute } from '../router'

const ok = (data: any) => ({ code: 0, message: 'ok', data })
const now = Math.floor(Date.now() / 1000)

const mockAiLinks = [
  {
    id: 1,
    name: 'AI Assistant Link',
    description: 'Quick access to AI assistant',
    url: 'https://example.com/ai',
    logo: '',
    sort: 0,
    group_id: 0,
    eid: 1,
    shared_account: '',
    user_group_ids: [],
    subscription_group_ids: [],
    created_time: now - 86400 * 7,
    updated_time: now
  },
  // 带分组的链接：前台工具箱页按 /api/groups/type/current/2 的分类分分组展示
  {
    id: 2,
    name: '会议纪要助手',
    description: '自动整理会议纪要',
    url: 'https://example.com/meeting',
    logo: '',
    sort: 1,
    group_id: 11,
    eid: 1,
    shared_account: '',
    user_group_ids: [],
    subscription_group_ids: [],
    created_time: now - 86400 * 3,
    updated_time: now
  },
  {
    id: 3,
    name: '代码评审工具',
    description: '自动化代码评审',
    url: 'https://example.com/review',
    logo: '',
    sort: 2,
    group_id: 12,
    eid: 1,
    shared_account: '',
    user_group_ids: [],
    subscription_group_ids: [],
    created_time: now - 86400,
    updated_time: now
  }
]

export const aiLinkRoutes: MockRoute[] = [
  {
    method: 'GET',
    path: '/api/ai_links',
    handler: () => ok(mockAiLinks)
  },
  {
    // 前台工具页消费的当前用户可见链接（与 /api/ai_links 同源）
    method: 'GET',
    path: '/api/ai_links/current',
    handler: () => ok(mockAiLinks)
  },
  {
    method: 'GET',
    path: '/api/ai_links/default',
    handler: () => ok(null)
  },
  {
    method: 'POST',
    path: '/api/ai_links',
    handler: () => ok({ id: Date.now() })
  },
  {
    method: 'GET',
    path: '/api/ai_links/{id}',
    handler: () => ok({ id: 1, name: 'AI Assistant Link' })
  },
  {
    method: 'PUT',
    path: '/api/ai_links/{id}',
    handler: () => ok(null)
  },
  {
    method: 'DELETE',
    path: '/api/ai_links/{id}',
    handler: () => ok(null)
  },
  {
    method: 'POST',
    path: '/api/ai_links/batch/sort',
    handler: () => ok(null)
  }
]
