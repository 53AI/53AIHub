import { isDevEnvPure } from '@/hooks/useEnv'

// 本地开发：后台打开时自动用前台的同一账号（手机号）登录，
// 避免 8002/8005 两个端口 localStorage 隔离导致后台账号不一致。
// 仅当显式配置 VITE_DEV_SSO_USERNAME 时启用，线上/测试域名不受影响。
export async function ensureDevSsoLogin(): Promise<void> {
  const username = import.meta.env.VITE_DEV_SSO_USERNAME as string | undefined
  if (!username || !isDevEnvPure()) return
  // 每次浏览器会话只同步一次，避免 reload 后死循环；
  // 本地后台可能已存了错误账号的 token，所以不能按 token 存在就跳过。
  if (sessionStorage.getItem('dev_sso_synced')) return

  try {
    const apiHost = import.meta.env.VITE_GLOB_API_HOST || window.location.origin
    const res = await fetch(`${apiHost}/api/auth/sso_login`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ username }),
    })
    const data = await res.json()
    const token = data?.data?.access_token
    if (!token) return

    localStorage.setItem('access_token', token)
    localStorage.setItem('site_token', token)
    localStorage.setItem('user_info', JSON.stringify({
      access_token: token,
      user_id: data?.data?.user_id,
    }))
    sessionStorage.setItem('dev_sso_synced', '1')
    window.location.reload()
  } catch {
    // 自动登录失败不影响页面正常加载，用户仍可手动登录
  }
}
