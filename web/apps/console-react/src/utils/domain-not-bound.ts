import { RESPONSE_CODE } from '@/api/code'

export const DOMAIN_NOT_BOUND_EVENT = 'console:domain-not-bound'

export function isDomainNotBoundResponse(value: unknown): boolean {
  let data = value
  if (typeof data === 'string') {
    try {
      data = JSON.parse(data)
    } catch {
      return false
    }
  }

  return (
    typeof data === 'object' &&
    data !== null &&
    'code' in data &&
    data.code === RESPONSE_CODE.DOMAIN_NOT_BOUND
  )
}

export function notifyDomainNotBound(): void {
  if (typeof window !== 'undefined') window.dispatchEvent(new Event(DOMAIN_NOT_BOUND_EVENT))
}
