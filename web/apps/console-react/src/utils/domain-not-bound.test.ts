import { describe, expect, it } from 'vitest'
import { isDomainNotBoundResponse } from './domain-not-bound'

describe('isDomainNotBoundResponse', () => {
  it('识别对象形式的 code 18 响应', () => {
    expect(isDomainNotBoundResponse({ code: 18, message: '当前网址不存在企业' })).toBe(true)
  })

  it('识别 JSON 字符串形式的 code 18 响应', () => {
    expect(isDomainNotBoundResponse('{"code":18,"message":"当前网址不存在企业"}')).toBe(true)
  })

  it('忽略其他业务码和无效 JSON', () => {
    expect(isDomainNotBoundResponse({ code: 0 })).toBe(false)
    expect(isDomainNotBoundResponse('{invalid json')).toBe(false)
  })
})
