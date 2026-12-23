import { useMemo, useCallback } from 'react'
import { useEnterpriseStore } from '@/stores'
// 纯函数版本，用于非 React 组件场景
// isOpLocal / isPrivatePrem 来自 config，是常量，包装成函数保持接口一致
import { isOpLocal as _isOpLocal, isPrivatePrem as _isPrivatePrem } from '@/utils/config'

export function isOpLocal(): boolean {
  return _isOpLocal
}

export function isPrivatePrem(): boolean {
  return _isPrivatePrem
}

function getHost(): string {
  return typeof window !== 'undefined' ? window.location.host : ''
}

export function isWorkEnvPure(): boolean {
  if (typeof window !== 'undefined' && (window as any).isWorkEnv) return true
  return ['hub.53ai.com', 'km.53ai.com'].includes(getHost())
}

export function isRcEnvPure(): boolean {
  if (typeof window !== 'undefined' && (window as any).isRcEnv) return true
  return ['kmmix.53ai.com'].includes(getHost())
}

export function isDevEnvPure(): boolean {
  if (typeof window !== 'undefined' && (window as any).isDevEnv) return true
  return !isWorkEnvPure() && !isRcEnvPure()
}

/**
 * 前台站点地址（纯函数版，可在 React 组件外调用）。
 * hook 版 getFrontBaseUrl 与 utils/wecom 的失败提示共用这一份逻辑。
 */
export function resolveFrontBaseUrl(): string | undefined {
  if (_isOpLocal || _isPrivatePrem) return window.location.origin
  const domain = useEnterpriseStore.getState().info.domain
  if (isDevEnvPure()) return domain?.replace('.km.53ai.com', '.kmtest.53ai.com')
  return domain
}

/** 前台首页地址（纯函数版），本地/私有化部署带 hash 路由前缀。 */
export function resolveFrontHomeUrl(): string {
  const baseUrl = (resolveFrontBaseUrl() || window.location.origin).replace(/\/$/, '')
  return _isOpLocal || _isPrivatePrem ? `${baseUrl}/#/index` : baseUrl
}

export function useEnv() {
  const { host, origin } = typeof window !== 'undefined' ? window.location : { host: '', origin: '' }
  const enterpriseStore = useEnterpriseStore()

  const isWorkEnv = useMemo(
    () => (typeof window !== 'undefined' && (window as any).isWorkEnv) || ['hub.53ai.com', 'km.53ai.com'].includes(host),
    [host],
  )

  const isRcEnv = useMemo(
    () => (typeof window !== 'undefined' && (window as any).isRcEnv) || ['kmmix.53ai.com'].includes(host),
    [host],
  )

  const isDevEnv = useMemo(
    () => (typeof window !== 'undefined' && (window as any).isDevEnv) || (!isWorkEnv && !isRcEnv),
    [isWorkEnv, isRcEnv],
  )

  const isOpLocalEnv = useMemo(() => _isOpLocal, [])

  const isPrivatePremEnv = useMemo(() => _isPrivatePrem, [])

  // 与纯函数版共用同一份规则，避免 hook 与非 hook 场景两套算法漂移。
  const getFrontBaseUrl = useCallback(() => {
    const domain = enterpriseStore.info.domain
    if (isOpLocalEnv || isPrivatePremEnv) {
      return origin
    }
    if (isDevEnv) return domain?.replace('.km.53ai.com', '.kmtest.53ai.com')
    return domain
  }, [isOpLocalEnv, isPrivatePremEnv, isDevEnv, origin, enterpriseStore.info.domain])

  const getFrontHomeUrl = useCallback(
    () => resolveFrontHomeUrl(),
    [],
  )

  const buildFrontLibraryFileUrl = useCallback((libraryId: string, fileId: string) => {
    const baseUrl = getFrontBaseUrl()
    const path = `/library/${libraryId}/file/${fileId}`
    return isOpLocalEnv || isPrivatePremEnv ? `${baseUrl}/#${path}` : `${baseUrl}${path}`
  }, [getFrontBaseUrl, isOpLocalEnv, isPrivatePremEnv])

  const buildFrontLibraryUrl = useCallback((libraryId: string) => {
    const baseUrl = getFrontBaseUrl()
    const path = `/library/${libraryId}`
    return isOpLocalEnv || isPrivatePremEnv ? `${baseUrl}/#${path}` : `${baseUrl}${path}`
  }, [getFrontBaseUrl, isOpLocalEnv, isPrivatePremEnv])

  const buildFrontWikiUrl = useCallback((space_id: string, slug: string) => {
    const baseUrl = getFrontBaseUrl()
    const path = `/knowledge/wiki?space_id=${space_id}&selected=${slug}`
    return isOpLocalEnv || isPrivatePremEnv ? `${baseUrl}/#${path}` : `${baseUrl}${path}`
  }, [getFrontBaseUrl, isOpLocalEnv, isPrivatePremEnv])

  return {
    isWorkEnv,
    isRcEnv,
    isDevEnv,
    isOpLocalEnv,
    isPrivatePremEnv,
    getFrontBaseUrl,
    getFrontHomeUrl,
    buildFrontLibraryFileUrl,
    buildFrontLibraryUrl,
    buildFrontWikiUrl
  }
}

export default useEnv
