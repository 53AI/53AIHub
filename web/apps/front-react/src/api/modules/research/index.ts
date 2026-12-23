import service from '../../config'
import { handleError } from '../../errorHandler'
import type {
  InboundWebhook,
  OutboundTool,
  OutboundToolPayload,
  OutboundToolTestResult,
  ResearchPendingAction,
  ResearchReportDetail,
  ResearchRun,
  ResearchRunListResponse,
  ResearchTask,
  ResearchTaskListParams,
  ResearchTaskListResponse,
  ResearchTaskPayload
} from './types'

const BASE_PATH = '/api/research'

export const researchApi = {
  async listTasks(params: ResearchTaskListParams = {}): Promise<ResearchTaskListResponse> {
    const { data = { count: 0, items: [] } } = await service
      .get(`${BASE_PATH}/tasks`, { params })
      .catch(handleError)
    return data as ResearchTaskListResponse
  },

  async getTask(taskId: string): Promise<ResearchTask> {
    const { data = {} } = await service
      .get(`${BASE_PATH}/tasks/${encodeURIComponent(taskId)}`)
      .catch(handleError)
    return data as ResearchTask
  },

  async createTask(payload: ResearchTaskPayload): Promise<ResearchTask> {
    const { data = {} } = await service.post(`${BASE_PATH}/tasks`, payload).catch(handleError)
    return data as ResearchTask
  },

  async updateTask(taskId: string, payload: Partial<ResearchTaskPayload>): Promise<ResearchTask> {
    const { data = {} } = await service
      .patch(`${BASE_PATH}/tasks/${encodeURIComponent(taskId)}`, payload)
      .catch(handleError)
    return data as ResearchTask
  },

  async pauseTask(taskId: string): Promise<void> {
    await service.post(`${BASE_PATH}/tasks/${encodeURIComponent(taskId)}/pause`).catch(handleError)
  },

  async resumeTask(taskId: string): Promise<void> {
    await service.post(`${BASE_PATH}/tasks/${encodeURIComponent(taskId)}/resume`).catch(handleError)
  },

  async completeTask(taskId: string): Promise<void> {
    await service
      .post(`${BASE_PATH}/tasks/${encodeURIComponent(taskId)}/complete`)
      .catch(handleError)
  },

  async deleteTask(taskId: string): Promise<void> {
    await service.post(`${BASE_PATH}/tasks/${encodeURIComponent(taskId)}/delete`).catch(handleError)
  },

  async runTask(taskId: string): Promise<ResearchRun> {
    const { data = {} } = await service
      .post(`${BASE_PATH}/tasks/${encodeURIComponent(taskId)}/run`)
      .catch(handleError)
    return data as ResearchRun
  },

  async listRuns(
    taskId: string,
    params: { offset?: number; limit?: number } = {}
  ): Promise<ResearchRunListResponse> {
    const { data = { count: 0, items: [] } } = await service
      .get(`${BASE_PATH}/tasks/${encodeURIComponent(taskId)}/runs`, { params })
      .catch(handleError)
    return data as ResearchRunListResponse
  },

  async getReport(reportId: string): Promise<ResearchReportDetail> {
    const { data = {} } = await service
      .get(`${BASE_PATH}/reports/${encodeURIComponent(reportId)}`)
      .catch(handleError)
    return data as ResearchReportDetail
  },

  async listPendingActions(): Promise<ResearchPendingAction[]> {
    const { data = [] } = await service.get(`${BASE_PATH}/pending-actions`).catch(handleError)
    return data as ResearchPendingAction[]
  },

  async confirmPendingAction(actionId: string): Promise<void> {
    await service
      .post(`${BASE_PATH}/pending-actions/${encodeURIComponent(actionId)}/confirm`)
      .catch(handleError)
  },

  async ignorePendingAction(actionId: string): Promise<void> {
    await service
      .post(`${BASE_PATH}/pending-actions/${encodeURIComponent(actionId)}/ignore`)
      .catch(handleError)
  },

  async listInboundWebhooks(): Promise<InboundWebhook[]> {
    const { data = [] } = await service.get(`${BASE_PATH}/inbound-webhooks`).catch(handleError)
    return data as InboundWebhook[]
  },

  async createInboundWebhook(name: string): Promise<InboundWebhook> {
    const { data = {} } = await service
      .post(`${BASE_PATH}/inbound-webhooks`, { name })
      .catch(handleError)
    return data as InboundWebhook
  },

  async bindInboundWebhook(hookId: string, taskId: string): Promise<void> {
    await service
      .post(`${BASE_PATH}/inbound-webhooks/${encodeURIComponent(hookId)}/bind`, {
        hook_id: hookId,
        task_id: taskId
      })
      .catch(handleError)
  },

  async resetInboundWebhookToken(hookId: string): Promise<{ token: string }> {
    const { data = { token: '' } } = await service
      .post(`${BASE_PATH}/inbound-webhooks/${encodeURIComponent(hookId)}/reset-token`)
      .catch(handleError)
    return data as { token: string }
  },

  async deleteInboundWebhook(hookId: string): Promise<void> {
    await service
      .delete(`${BASE_PATH}/inbound-webhooks/${encodeURIComponent(hookId)}`)
      .catch(handleError)
  },

  async listOutboundTools(): Promise<OutboundTool[]> {
    const { data = [] } = await service.get(`${BASE_PATH}/outbound-tools`).catch(handleError)
    return data as OutboundTool[]
  },

  async createOutboundTool(payload: OutboundToolPayload): Promise<OutboundTool> {
    const { data = {} } = await service
      .post(`${BASE_PATH}/outbound-tools`, payload)
      .catch(handleError)
    return data as OutboundTool
  },

  async deleteOutboundTool(toolId: string): Promise<void> {
    await service
      .delete(`${BASE_PATH}/outbound-tools/${encodeURIComponent(toolId)}`)
      .catch(handleError)
  },

  async testOutboundTool(toolId: string): Promise<OutboundToolTestResult> {
    const { data = { ok: false } } = await service
      .post(`${BASE_PATH}/outbound-tools/${encodeURIComponent(toolId)}/test`)
      .catch(handleError)
    return data as OutboundToolTestResult
  }
}

export type {
  InboundWebhook,
  OutboundTool,
  OutboundToolMethod,
  OutboundToolPayload,
  OutboundToolTestResult,
  ResearchEvent,
  ResearchEvidence,
  ResearchPendingAction,
  ResearchReport,
  ResearchReportDetail,
  ResearchRun,
  ResearchRunListResponse,
  ResearchRunStatus,
  ResearchScheduleConfig,
  ResearchScheduleType,
  ResearchTask,
  ResearchTaskListParams,
  ResearchTaskListResponse,
  ResearchTaskPayload,
  ResearchTaskStatus
} from './types'
