import { useEffect, useState } from 'react'
import filesApi from '@/api/modules/files'

/** 令牌剩余有效期低于该值时重新签发 */
const TOKEN_SAFETY_MS = 60_000

const tokenCache = new Map<string, { token: string; expiresAt: number }>()

function appendToken(url: string, token: string): string {
  return `${url}${url.includes('?') ? '&' : '?'}token=${encodeURIComponent(token)}`
}

/** 无需鉴权的公开地址 / 已带令牌的地址 / 本地 blob 直接返回 */
function needsPreviewToken(url: string): boolean {
  return !(
    url.startsWith('blob:') ||
    url.startsWith('data:') ||
    url.includes('/api/preview/') ||
    /[?&]token=/.test(url)
  )
}

/**
 * 把文件预览地址解析成可直接交给 iframe / <audio> / <video> / fetch 的地址。
 *
 * 后端 `/api/files/:id/preview` 要求鉴权，而这些消费方无法附加 Authorization，
 * 因此先向 `POST /api/files/:id/preview-token` 申请绑定该文件/租户/用户的短期令牌，
 * 再以 `?token=` 附加。令牌按文件缓存，过期前复用。
 */
export async function resolveFilePreviewUrl(
  fileId?: string | number | null,
  fileUrl?: string | null,
): Promise<string | undefined> {
  if (!fileUrl) return undefined
  if (!fileId || !needsPreviewToken(fileUrl)) return fileUrl

  const cacheKey = String(fileId)
  const cached = tokenCache.get(cacheKey)
  if (cached && cached.expiresAt - TOKEN_SAFETY_MS > Date.now()) {
    return appendToken(fileUrl, cached.token)
  }

  const { token, expires_at: expiresAt } = await filesApi.getPreviewToken(fileId)
  tokenCache.set(cacheKey, { token, expiresAt: expiresAt || Date.now() + 5 * 60_000 })
  return appendToken(fileUrl, token)
}

/** resolveFilePreviewUrl 的组件版本；解析完成前返回 null，调用方可先渲染占位 */
export function useFilePreviewUrl(
  fileId?: string | number | null,
  fileUrl?: string | null,
): string | undefined {
  const [url, setUrl] = useState<string | undefined>(() =>
    fileUrl && (!fileId || !needsPreviewToken(fileUrl)) ? fileUrl : undefined,
  )

  useEffect(() => {
    let cancelled = false
    if (!fileUrl) {
      setUrl(undefined)
      return
    }
    resolveFilePreviewUrl(fileId, fileUrl)
      .then((next) => {
        if (!cancelled) setUrl(next)
      })
      .catch(() => {
        // 令牌申请失败时回退原地址，让后端 401 真实暴露问题，而不是静默空白
        if (!cancelled) setUrl(fileUrl)
      })
    return () => {
      cancelled = true
    }
  }, [fileId, fileUrl])

  return url
}
