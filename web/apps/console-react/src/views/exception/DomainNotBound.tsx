import { Result } from 'antd'

export function DomainNotBound() {
  const hostname = window.location.hostname.replace(/\.$/, '')
  const labels = hostname.split('.')
  const isIPv4 = /^(\d{1,3}\.){3}\d{1,3}$/.test(hostname)
  const loginHostname = labels.length > 2 && !isIPv4 ? labels.slice(1).join('.') : hostname
  const port = window.location.port ? `:${window.location.port}` : ''
  const loginUrl = `${window.location.protocol}//${loginHostname}${port}/console/saas-login/index.html`

  return (
    <main className="flex min-h-screen items-center justify-center bg-white px-6">
      <Result
        status="404"
        title="当前网址不存在企业"
        subTitle="请检查网址，或登录管理控制台后进入你自己的企业网站。"
        extra={
          <a className="text-blue-600 underline" href={loginUrl}>
            {loginUrl}
          </a>
        }
      />
    </main>
  )
}
