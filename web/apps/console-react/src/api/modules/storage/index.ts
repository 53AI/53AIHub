import service from '../../config'
import { handleError } from '../../error-handler'

export interface StorageQuota {
  bytes: number
  unlimited: boolean
  source: string
  enforce: boolean
  license_bytes?: number
}

export interface StorageUsage {
  used_bytes: number
  file_count: number
  library_count: number
}

export interface TempChatUsage {
  used_bytes: number
  file_count: number
  oldest_created_time: number
  expire_days: number
  auto_cleanup_count: number
}

export interface TempChatFileItem {
  id: string
  file_name: string
  size: number
  created_time: number
  remaining_days: number
  auto_cleanup: boolean
}

export interface StorageTrendPoint {
  stat_date: string
  used_bytes: number
  file_count: number
}

export interface StorageOverview {
  mode: 'saas' | 'local'
  enforcement_enabled: boolean
  quota: StorageQuota
  usage: StorageUsage
  temp_chat: TempChatUsage
  trend: StorageTrendPoint[]
}

export interface StorageLibraryUsage {
  library_id: string
  name: string
  space_id: string
  space_name: string
  library_kind: string
  is_personal: boolean
  used_bytes: number
  file_count: number
  quota_bytes: number
  unlimited: boolean
  rule_id: string
  rule_name: string
  rule_scope: string
  usage_percent: number
}

export interface StorageFileItem {
  id: string
  path: string
  size: number
  creator_id: string
  created_time: number
  updated_time: number
}

export interface StorageLibraryDetail extends StorageLibraryUsage {
  files: StorageFileItem[]
  total: number
}

export interface StorageRule {
  id: string
  name: string
  scope: 'all' | 'personal' | 'libraries'
  mode: 'limit' | 'unlimited'
  quota_bytes: number
  quota_gb: number
  status: number
  priority: number
  library_ids: string[]
  updater_name: string
  updated_time: number
}

export interface StorageRulePayload {
  name?: string
  scope: 'all' | 'personal' | 'libraries'
  mode: 'limit' | 'unlimited'
  quota_gb?: number
  status?: number
  priority?: number
  library_ids?: string[]
}

const unwrap = (res: any) => res?.data

export const storageApi = {
  overview() {
    return service.get<StorageOverview>('/api/storage/overview').then(unwrap).catch(handleError)
  },
  libraries() {
    return service.get<StorageLibraryUsage[]>('/api/storage/libraries').then(unwrap).catch(handleError)
  },
  library(libraryID: string, params?: { offset?: number; limit?: number }) {
    return service
      .get<StorageLibraryDetail>(`/api/storage/libraries/${libraryID}`, { params })
      .then(unwrap)
      .catch(handleError)
  },
  libraryTrend(libraryID: string, days = 30) {
    return service
      .get<StorageTrendPoint[]>(`/api/storage/libraries/${libraryID}/trend`, { params: { days } })
      .then(unwrap)
      .catch(handleError)
  },
  trend(days = 30) {
    return service
      .get<StorageTrendPoint[]>('/api/storage/trend', { params: { days } })
      .then(unwrap)
      .catch(handleError)
  },
  rules() {
    return service.get<StorageRule[]>('/api/storage/rules').then(unwrap).catch(handleError)
  },
  createRule(data: StorageRulePayload) {
    return service.post('/api/storage/rules', data).then(unwrap).catch(handleError)
  },
  updateRule(id: string, data: StorageRulePayload) {
    return service.put(`/api/storage/rules/${id}`, data).then(unwrap).catch(handleError)
  },
  deleteRule(id: string) {
    return service.delete(`/api/storage/rules/${id}`).then(unwrap).catch(handleError)
  },
  snapshot() {
    return service.post('/api/storage/snapshot').then(unwrap).catch(handleError)
  },
  tempFiles(params?: { offset?: number; limit?: number }) {
    return service
      .get<{ items: TempChatFileItem[]; total: number }>('/api/storage/temp-files', { params })
      .then(unwrap)
      .catch(handleError)
  },
  features() {
    return service.get<Array<{ feature_key: string; value: unknown }>>('/api/enterprises/features').then(unwrap).catch(handleError)
  },
}

export default storageApi
