import service from '../../config'
import { handleError } from '../../error-handler'

/** 导出任务类型：data=问答数据，feedback=反馈数据 */
export type ExportType = 'data' | 'feedback'

/** 导出任务状态 */
export type ExportStatus = 'pending' | 'processing' | 'success' | 'failed'

/** 导出任务视图（后端 exportTaskView） */
export type ExportTask = {
  /** HashID，由 ResponseEncoder 编码 */
  id: string
  type: ExportType
  status: ExportStatus
  file_name: string
  row_count: number
  error_msg: string
  /** 毫秒时间戳 */
  created_at: number
  updated_at: number
}

/** 导出筛选条件，字段名与后端 service.ExportFilters 一一对应 */
export type ExportFilters = {
  keyword?: string
  thinking_mode?: number
  response_status?: number
  /** csv，如 "3,4,7"；空表示不限 */
  knowledge_type?: string
  /** csv；空表示不限 */
  source?: string
  /** 毫秒 */
  start_date?: number
  end_date?: number
  /** feedback 专属 */
  feedback_type?: string
  reason?: string
}

export type CreateExportTaskParams = {
  type: ExportType
  /** 智能体 HashID */
  agent_id: string
  /** 提问人：data 传 HashID、feedback 传数值；空表示不限 */
  uid?: string
  filters: ExportFilters
}

export const exportApi = {
  /** 创建异步导出任务，返回任务视图 */
  createTask(params: CreateExportTaskParams): Promise<ExportTask> {
    return service
      .post('/api/export/tasks', params)
      .then((res: any) => res.data)
      .catch(handleError)
  },

  /** 查询单个任务状态 */
  getTask(id: string): Promise<ExportTask> {
    return service
      .get(`/api/export/tasks/${id}`)
      .then((res: any) => res.data)
      .catch(handleError)
  },

  /** 我的导出任务列表（倒序，用于刷新找回下载） */
  listTasks(params?: { agent_id?: string; type?: ExportType; limit?: number }): Promise<{ list: ExportTask[] }> {
    return service
      .get('/api/export/tasks', { params })
      .then((res: any) => res.data)
      .catch(handleError)
  },

  /** 下载导出文件，返回 Blob */
  downloadTask(id: string): Promise<Blob> {
    return service
      .get(`/api/export/tasks/${id}/download`, {
        requiresAuth: true,
        responseType: 'blob',
      } as any)
      .catch(handleError)
  },
}

export default exportApi
