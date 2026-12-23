import request from '../../index'
import { handleError } from '../../errorHandler'

export interface StorageTrendPoint {
  stat_date: string
  used_bytes: number
  file_count: number
}

export interface StorageFileItem {
  id: string
  path: string
  size: number
  creator_id: string
  created_time: number
  updated_time: number
}

export interface StorageLibraryDetail {
  library_id: string
  name: string
  space_id: string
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
  files: StorageFileItem[]
  total: number
}

export const storageApi = {
  library(libraryID: string, params?: { offset?: number; limit?: number }) {
    return request
      .get(`/api/storage/libraries/${libraryID}`, { params })
      .then((res: any) => res.data)
      .catch(handleError)
  },
  libraryTrend(libraryID: string, days = 30) {
    return request
      .get(`/api/storage/libraries/${libraryID}/trend`, { params: { days } })
      .then((res: any) => res.data)
      .catch(handleError)
  },
}

export default storageApi
