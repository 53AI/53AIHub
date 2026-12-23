import service from '../../config'
import { handleError } from '../../errorHandler'
import type {
  EmailAccountPayload,
  EmailAccountResponse,
  EmailContact,
  PendingEmailSend,
  PendingSendDecision
} from './types'

const BASE_PATH = '/api/email-accounts'

export const emailAccountApi = {
  async list(): Promise<EmailAccountResponse[]> {
    const { data = [] } = await service.get(`${BASE_PATH}`).catch(handleError)
    return data as EmailAccountResponse[]
  },

  async create(payload: EmailAccountPayload): Promise<EmailAccountResponse> {
    const { data = {} } = await service.post(`${BASE_PATH}`, payload).catch(handleError)
    return data as EmailAccountResponse
  },

  async update(id: string, payload: EmailAccountPayload): Promise<EmailAccountResponse> {
    const { data = {} } = await service.put(`${BASE_PATH}/${id}`, payload).catch(handleError)
    return data as EmailAccountResponse
  },

  async remove(id: string): Promise<boolean> {
    const { data = false } = await service.delete(`${BASE_PATH}/${id}`).catch(handleError)
    return data as boolean
  },

  async test(id: string): Promise<boolean> {
    const { data = false } = await service.post(`${BASE_PATH}/${id}/test`).catch(handleError)
    return data as boolean
  },

  async listPendingSends(): Promise<PendingEmailSend[]> {
    const { data = [] } = await service.get(`${BASE_PATH}/pending-sends`).catch(handleError)
    return data as PendingEmailSend[]
  },

  async resolvePendingSend(pendingId: string, decision: PendingSendDecision): Promise<boolean> {
    const { data = false } = await service
      .post(`${BASE_PATH}/pending-sends/${pendingId}/resolve`, null, { params: { decision } })
      .catch(handleError)
    return data as boolean
  },

  async listContacts(): Promise<EmailContact[]> {
    const { data = [] } = await service.get(`${BASE_PATH}/contacts`).catch(handleError)
    return data as EmailContact[]
  },

  async addContact(email: string): Promise<boolean> {
    const { data = false } = await service
      .post(`${BASE_PATH}/contacts`, { email })
      .catch(handleError)
    return data as boolean
  },

  async removeContact(id: number): Promise<boolean> {
    const { data = false } = await service.delete(`${BASE_PATH}/contacts/${id}`).catch(handleError)
    return data as boolean
  }
}

export type {
  EmailAccountPayload,
  EmailAccountResponse,
  EmailContact,
  PendingEmailSend,
  PendingSendDecision
} from './types'
