import request from '../../index'
import { handleError } from '../../errorHandler'

export type LibraryItem = {
  id: string
  name: string
  icon: string
  description: string
  visibility?: number
  created_time: number
  updated_time: number
  is_favorite: boolean
  /** 置顶状态：仅空间管理员可操作，全员生效；置顶库在列表中整体排在最前 */
  is_pinned?: boolean
  /** 置顶时间（ISO 字符串），置顶内按此倒序 */
  pinned_at?: string | null
  space_id: string
  permission: number
  recent: {
    id: number
    name: string
    icon: string
    description: string
  }[]
}

export type LibraryListResponse = LibraryItem[]

export type LibraryCapabilities = {
  /** 是否具备“可编辑知识+语料”范围：库下任一未删除资源权限达到 PERMISSION_EDIT_ALL 及以上 */
  has_edit_corpus_scope: boolean
}

export type LibraryListRequest = {
  space_id: string
  status?: number
  limit?: number
  keyword?: string
  get_recently?: number
  with_file_count?: number
}

export type LibraryCreateRequest = {
  space_id: string
  name: string
  icon: string
  description: string
  permissions: {
    subject_type: number
    subject_id: number
    permission: number
  }[]
}

export type LibraryUpdateRequest = {
  space_id: string
  name: string
  icon: string
  description: string
}

export type HistoryListRequest = {
  page?: number
  page_size?: number
  search_type?: string
  start_date?: string
  end_date?: string
}

export type SearchConfig = {
  query: string
  search_config?: {
    fulltext?: boolean
    hybrid?: boolean
    rerank_channel_id?: number
    rerank_model?: string
    rerank_model_name?: string
    reranking_enable?: boolean
    score_threshold?: number
    score_threshold_enabled?: boolean
    top_k?: number
    vector?: boolean
    weights?: {
      keyword_setting: {
        keyword_weight: number
      }
      vector_setting: {
        vector_weight: number
      }
    }
  }
}

export interface FileStats {
  conversion_normal_count: number
  parsing_normal_count: number
  total_character_count: number
  total_files: number
}

export interface DocumentStats {
  status_stats: {
    disabled: number
    enabled: number
  }
  total_chunks: number
  total_recalls: number
  total_tokens: number
}

export interface ChunkStats {
  default_count: number
  enhanced_count: number
  question_count: number
  summary_count: number
  total_chunks: number
}

export const librariesApi = {
  list(params: LibraryListRequest): Promise<LibraryListResponse> {
    return request.get('/api/libraries', { params }).then((res) => res.data)
      .catch(err => handleError(err, {functionName:  window.$t('library.name')}))
  },

  search(params: { name: string }): Promise<LibraryListResponse> {
    return request.get('/api/libraries/search', { params }).then((res) => res.data).catch(handleError)
  },

  create(data: LibraryCreateRequest) {
    return request.post('/api/libraries', data).catch(err => handleError(err, {functionName:  window.$t('library.name')}))
  },

  update(library_id: string, data: LibraryUpdateRequest) {
    return request.put(`/api/libraries/${library_id}`, data).catch(handleError)
  },

  /** 置顶/取消置顶知识库（仅空间管理员），返回最新知识库 */
  pin(library_id: string, pinned: boolean): Promise<LibraryItem> {
    return request.put(`/api/libraries/${library_id}/pin`, { pinned }).then((res) => res.data).catch(handleError)
  },

  document_stats(library_id: string): Promise<DocumentStats> {
    return request.get(`/api/document-chunks/libraries/${library_id}/stats`).then((res) => res.data).catch(handleError)
  },

  chunk_stats(library_id: string): Promise<ChunkStats> {
    return request.get(`/api/retrieval-chunks/libraries/${library_id}/stats`).then((res) => res.data).catch(handleError)
  },

  file_stats(library_id: string): Promise<FileStats> {
    return request.get(`/api/files/libraries/${library_id}/stats`).then((res) => res.data).catch(handleError)
  },

  delete(library_id: string) {
    return request.delete(`/api/libraries/${library_id}`).catch(handleError)
  },

  get(library_id: string): Promise<LibraryItem> {
    return request.get(`/api/libraries/${library_id}`).then((res) => res.data).catch(handleError)
  },

  capabilities(library_id: string): Promise<LibraryCapabilities> {
    return request.get(`/api/libraries/${library_id}/capabilities`).then((res) => res.data).catch(handleError)
  },

  recently(): Promise<LibraryItem[]> {
    return request.get(`/api/libraries/recently`).then((res) => res.data).catch(handleError)
  },

  searchHistory(library_id: string, params: HistoryListRequest) {
    return request.get(`/api/libraries/${library_id}/queries`, { params }).then((res) => res.data).catch(handleError)
  },

  searchResult(library_id: string, data: SearchConfig) {
    return request.post(`/api/libraries/${library_id}/search`, data).then((res) => res.data).catch(handleError)
  }
}

export default librariesApi
