/**
 * 登录回跳地址校验（safeRedirectPath）单元测试
 *
 * 只锁纯函数级的开放重定向防护规则。
 * AuthBlocker / PermissionGuard 的组件级拦截行为走 E2E：apps/front-react/e2e/auth.spec.ts
 * （「未登录访问受保护页：跳首页并弹出登录框，登录后回到原页面」）。
 * withPreservedRedirect 的查询串透传见 ../withPreservedRedirect.test.ts。
 */
import { describe, expect, it } from 'vitest'

import { safeRedirectPath } from '../index'

describe('safeRedirectPath 开放重定向校验', () => {
  it('接受同源相对路径（含 query 与 hash）', () => {
    expect(safeRedirectPath('/skills/1')).toBe('/skills/1')
    expect(safeRedirectPath('/prompt/1?from=x')).toBe('/prompt/1?from=x')
    expect(safeRedirectPath('/skills/1#top')).toBe('/skills/1#top')
  })

  it('拒绝绝对地址', () => {
    expect(safeRedirectPath('https://evil.com')).toBeNull()
    expect(safeRedirectPath('http://evil.com/a')).toBeNull()
  })

  it('拒绝协议相对地址（// 开头）', () => {
    expect(safeRedirectPath('//evil.com')).toBeNull()
    expect(safeRedirectPath('//evil.com/skills/1')).toBeNull()
  })

  it('拒绝带协议的伪路径与路径穿越', () => {
    expect(safeRedirectPath('javascript:alert(1)')).toBeNull()
    expect(safeRedirectPath('/a\\b')).toBeNull()
    // 只要出现 :// 就拒绝（包括作为 query 参数出现），避免二次跳转被利用
    expect(safeRedirectPath('/redirect?to=https://evil.com')).toBeNull()
    expect(safeRedirectPath('skills/1')).toBeNull()
  })

  it('空值返回 null', () => {
    expect(safeRedirectPath('')).toBeNull()
    expect(safeRedirectPath(null)).toBeNull()
    expect(safeRedirectPath(undefined)).toBeNull()
  })
})
