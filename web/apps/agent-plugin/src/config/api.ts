/**
 * 格式化URL，确保返回完整的URL
 */
const formatUrl = (url: string = ''): string => {
  const { origin } = window.location
  let formattedUrl = ''
  if (url.startsWith('http')) {
    formattedUrl = url
  } else {
    formattedUrl = origin + url
  }
  return formattedUrl.replace(/\/$/, '')
}

/**
 * 获取环境变量或window对象中的值
 */
const getConfigValue = (
  windowKey: string,
  envKey: string,
  defaultValue: string = ''
): string => {
  return (window as any)[windowKey] || import.meta.env[envKey] || defaultValue
}

/**
 * 按访问域名映射后端接口地址。
 * 主包/SDK 是同一份构建产物，需按部署域名在运行时选择后端：
 * - 测试服 *.kmtest.53ai.com → https://kmapitest.53ai.com
 * - 预生产 *.km.53ai.com → https://kmapirc.53ai.com
 */
const DOMAIN_API_HOST: { test: (hostname: string) => boolean; apiHost: string }[] = [
  { test: (h) => h.endsWith('.kmtest.53ai.com'), apiHost: 'https://kmapitest.53ai.com' },
  { test: (h) => h.endsWith('.km.53ai.com'), apiHost: 'https://kmapirc.53ai.com' },
]

const getApiHostByDomain = (): string => {
  const hostname = window.location.hostname
  return DOMAIN_API_HOST.find((item) => item.test(hostname))?.apiHost || ''
}

// 优先级：window.api_host（外部注入） > 域名映射 > 构建环境变量 > 当前 origin
const resolvedApiHost =
  window.api_host ||
  getApiHostByDomain() ||
  import.meta.env.VITE_GLOB_API_HOST ||
  window.location.origin

export const api_host = formatUrl(resolvedApiHost)

export const auth_key = getConfigValue('auth_key', 'VITE_GLOB_AUTH_KEY', '53ai')