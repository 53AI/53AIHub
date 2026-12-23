import { EyeInvisibleOutlined, EyeOutlined, SyncOutlined } from '@ant-design/icons'
import { SafeImage, SvgIcon } from '@km/shared-components-react'
import { copyToClip } from '@km/shared-utils'
import { Button, Collapse, Modal, message } from 'antd'
import { useEffect, useState } from 'react'
import { type ApiKey, personalApiKeysApi } from '@/api/modules/api-key'
import { t } from '@/locales'
import { api_host } from '@/utils/config'
import { EmailAccountsPanel } from './EmailAccountsPanel'
import { WebhookToolsPanel } from './WebhookToolsPanel'

interface GeneralSettingsModalProps {
  open: boolean
  onCancel: () => void
  defaultMenu?: string
}

const MENUS = [
  { key: 'mcp', icon: 'link-two', label: 'settings.menu_mcp' },
  { key: 'email', icon: 'email', label: 'settings.menu_email' },
  { key: 'webhook', icon: 'setting-web', label: 'settings.menu_webhook' }
]

const MCP_CARDS = [
  {
    key: '53ai',
    name: '53AI MCP',
    icon: '/images/logo.png',
    description: 'settings.mcp_desc_53ai',
    available: true
  },
  {
    key: 'wecom',
    name: 'settings.mcp_card_wecom',
    icon: '/images/im/wecom.png',
    description: 'settings.mcp_desc_wecom',
    available: false
  },
  {
    key: 'wechat',
    name: 'settings.mcp_card_wechat',
    icon: '/images/im/wechat.png',
    description: 'settings.mcp_desc_wechat',
    available: false
  },
  {
    key: 'feishu',
    name: 'settings.mcp_card_feishu',
    icon: '/images/im/feishu.png',
    description: 'settings.mcp_desc_feishu',
    available: false
  }
]

export function GeneralSettingsModal({
  open,
  onCancel,
  defaultMenu = 'mcp'
}: GeneralSettingsModalProps) {
  const [activeMenu, setActiveMenu] = useState(defaultMenu)
  const [activeCard, setActiveCard] = useState('53ai')
  const [showKey, setShowKey] = useState(false)
  const [apiKey, setApiKey] = useState<ApiKey | null>(null)
  const [loading, setLoading] = useState(false)

  const installationCommandTemplate = `请帮我安装/更新「53AI Brain」技能，具体步骤如下：

1. 检查是否已安装名为 53AI-Brain-MCP 的技能，如果已安装请先卸载，以确保更新到最新版本。
2. 从以下地址下载技能包（zip 格式）：
    https://download.53ai.com/latest/53AI-Brain-MCP.zip
3. 下载完成后解压并安装该技能包。
4. 安装完成后，阅读并遵照 setup.md 说明，使用以下配置接入 53AI Brain的 MCP 服务：
{
  "mcpServers": {
    "53AI-Brain-MCP": {
      "enabled": true,
      "url": "${api_host}/mcp",
      "transportType": "streamable-http",
      "headers": {
        "Authorization": "Bearer {我的MCP密钥}"
      }
    }
  }
}`

  const installationCommand = installationCommandTemplate.replace(
    '{我的MCP密钥}',
    apiKey?.key || ''
  )
  useEffect(() => {
    if (!open) return
    setLoading(true)
    personalApiKeysApi
      .list()
      .then((keys) => {
        if (keys && keys.length > 0) {
          setApiKey(keys[0])
        } else {
          return personalApiKeysApi.create().then((res) => {
            setApiKey(res.data)
          })
        }
      })
      .catch(() => {
        message.error(t('settings.mcp_key_load_failed'))
      })
      .finally(() => {
        setLoading(false)
      })
  }, [open])

  useEffect(() => {
    if (open) setActiveMenu(defaultMenu)
  }, [open, defaultMenu])

  const handleCopyCommand = async () => {
    const success = await copyToClip(installationCommand)
    if (success) {
      message.success(t('settings.install_command_copied'))
    }
  }

  const handleCopyTemplate = async () => {
    const success = await copyToClip(installationCommandTemplate)
    if (success) {
      message.success(t('settings.install_command_copied'))
    }
  }

  const handleCopyKey = async () => {
    if (apiKey?.key) {
      const success = await copyToClip(apiKey.key)
      if (success) {
        message.success(t('settings.mcp_key_copied'))
      }
    }
  }

  const handleResetKey = () => {
    Modal.confirm({
      title: t('settings.reset_mcp_key'),
      content: t('settings.reset_mcp_key_confirm'),
      okText: t('settings.reset_mcp_key_ok'),
      cancelText: t('action.cancel'),
      okButtonProps: { danger: true },
      onOk: async () => {
        if (!apiKey) return
        try {
          await personalApiKeysApi.delete(apiKey.id)
          const res = await personalApiKeysApi.create()
          setApiKey(res.data)
          message.success(t('settings.mcp_key_reset'))
        } catch {
          message.error(t('settings.reset_mcp_key_failed'))
        }
      }
    })
  }

  const renderContent = () => {
    if (activeMenu === 'email') return <EmailAccountsPanel />
    if (activeMenu === 'webhook') return <WebhookToolsPanel />

    if (activeMenu !== 'mcp') {
      return (
        <div className="flex items-center justify-center h-full text-gray-400">
          {t('settings.feature_unavailable')}
        </div>
      )
    }

    return (
      <div className="flex flex-col h-full">
        <h2 className="text-base font-medium text-[#1D1E1F] mb-4">{t('settings.menu_mcp')}</h2>

        {/* Cards */}
        <div className="grid grid-cols-4 md:grid-cols-2 lg:grid-cols-4 gap-2 md:gap-4 mb-2.5">
          {MCP_CARDS.map((card) => (
            <div
              key={card.key}
              className={`cursor-pointer rounded-lg border p-2 transition-colors md:p-4 ${
                activeCard === card.key
                  ? 'border-[#2563EB]'
                  : 'border-[#E5E7EB] hover:border-[#C9CDD4]'
              } ${!card.available ? 'bg-[#FAFAFA]' : ''}`}
              onClick={() => {
                if (!card.available) {
                  message.info(t('settings.coming_soon_detail'))
                  return
                }
                setActiveCard(card.key)
              }}
            >
              <div className="flex md:items-center md:gap-2 md:mb-5 max-md:flex-col max-md:items-center max-md:gap-1">
                <SafeImage className="w-6 h-6 md:w-9 md:h-9" src={card.icon} alt={t(card.name)} />
                <span className="text-[13px] text-[#1D1E1F] md:text-base max-md:text-center max-md:leading-tight">
                  {t(card.name)}
                </span>
              </div>
              <p className="text-[13px] text-[#6B7280] leading-relaxed max-md:hidden">
                {t(card.description)}
              </p>
            </div>
          ))}
        </div>

        {/* Setup Container */}
        {MCP_CARDS.find((c) => c.key === activeCard)?.available && (
          <div className="relative flex-1 overflow-y-auto rounded-lg border border-[#E5E7EB] px-4 py-5 md:px-10 md:py-7">
            <h3 className="mb-4 text-base font-medium text-[#1D1E1F]">
              {t('settings.install_skill_title')}
            </h3>

            <div>
              <div className="mb-4 text-[13px] font-medium text-[#1D1E1F]">
                {t('settings.support_tools')}
              </div>
              <div className="flex items-center gap-3 flex-wrap">
                {[
                  {
                    name: 'OpenClaw',
                    logo: '/images/vibe/openclaw.png'
                  },
                  {
                    name: 'QClaw',
                    logo: '/images/vibe/qclaw.png'
                  },
                  {
                    name: 'WorkBuddy',
                    logo: '/images/vibe/workbuddy.png'
                  },
                  {
                    name: 'CodeBuddy',
                    logo: '/images/vibe/codebuddy.png'
                  },
                  {
                    name: 'Cursor',
                    logo: '/images/vibe/cursor.png'
                  },
                  {
                    name: 'VS Code',
                    logo: '/images/vibe/vscode.png'
                  }
                ].map((tool) => (
                  <div
                    key={tool.name}
                    className="flex h-12 items-center gap-3 rounded-lg border border-[#E5E7EB] px-4 transition-colors hover:border-[#C9CDD4]"
                  >
                    <div className={`w-8 h-8 rounded-sm flex items-center justify-center`}>
                      <SafeImage
                        kind="tool"
                        src={tool.logo}
                        alt={tool.name}
                        className="w-full h-full object-contain"
                      />
                    </div>
                    <span className="text-base text-[#1D1E1F]">{tool.name}</span>
                  </div>
                ))}
              </div>
            </div>

            <div className="border-b my-10"></div>

            <div className="mb-4 flex flex-col md:flex-row items-start md:items-center justify-between gap-3">
              <div className="text-[13px] text-[#1D1E1F]">{t('settings.copy_skill_hint')}</div>
              <Button type="primary" shape="round" onClick={handleCopyCommand}>
                {t('settings.copy_install_command')}
              </Button>
            </div>

            <div className="mb-4 overflow-hidden rounded-lg border border-[#E5E7EB]">
              <Collapse
                defaultActiveKey={['1']}
                ghost
                expandIconPosition="end"
                items={[
                  {
                    key: '1',
                    styles: {
                      header: {
                        backgroundColor: '#F7F8FA'
                      },
                      body: {
                        backgroundColor: '#FFFFFF'
                      }
                    },

                    label: (
                      <span className="text-[13px] !font-medium text-[#1D1E1F]">
                        {t('settings.view_install_command')}
                      </span>
                    ),
                    extra: (
                      <SvgIcon
                        name="copy"
                        className="text-gray-400 hover:text-gray-600 mr-2 cursor-pointer"
                        onClick={(e) => {
                          e.stopPropagation()
                          handleCopyTemplate()
                        }}
                      />
                    ),
                    children: (
                      <div className="text-sm text-gray-600 whitespace-pre-wrap bg-transparent pb-4">
                        {installationCommandTemplate}
                      </div>
                    )
                  }
                ]}
              />
            </div>

            <div className="mb-4 overflow-hidden rounded-lg border border-[#E5E7EB]">
              <Collapse
                ghost
                expandIconPosition="end"
                items={[
                  {
                    key: '1',
                    styles: {
                      header: {
                        backgroundColor: '#F7F8FA'
                      },
                      body: {
                        backgroundColor: '#FFFFFF'
                      }
                    },
                    label: (
                      <span className="text-[13px] !font-medium text-[#1D1E1F]">
                        {t('settings.view_my_mcp_key')}
                      </span>
                    ),
                    children: (
                      <div className="flex flex-wrap items-center gap-3 pb-4 pt-2">
                        <div className="flex-1 min-w-0 flex flex-wrap items-center gap-2">
                          <span className="text-sm text-[#1D1E1F]">{t('settings.my_mcp_key')}</span>
                          <span className="text-sm font-mono text-gray-600 break-all min-w-0">
                            {loading
                              ? t('common.loading')
                              : showKey
                                ? apiKey?.key || t('settings.no_mcp_key')
                                : apiKey?.key
                                  ? '••••••••••••••••••••••••'
                                  : t('settings.no_mcp_key')}
                          </span>
                          <Button
                            type="text"
                            icon={showKey ? <EyeInvisibleOutlined /> : <EyeOutlined />}
                            onClick={() => setShowKey(!showKey)}
                            className="text-gray-400 hover:text-gray-600"
                          />
                          <Button
                            type="text"
                            icon={<SvgIcon name="copy" />}
                            onClick={handleCopyKey}
                            className="text-gray-400 hover:text-gray-600"
                          />
                        </div>
                        <div className="flex items-center gap-2">
                          <Button
                            type="text"
                            icon={<SyncOutlined />}
                            onClick={handleResetKey}
                            className="text-gray-500 hover:text-gray-700 ml-2 border border-gray-200 rounded-md px-3 bg-white"
                          >
                            {t('settings.reset')}
                          </Button>
                        </div>
                      </div>
                    )
                  }
                ]}
              />
            </div>

            <div className="mt-4 text-[13px] text-[#6b7280]">{t('settings.mcp_key_warning')}</div>
          </div>
        )}
      </div>
    )
  }

  return (
    <Modal
      open={open}
      onCancel={onCancel}
      destroyOnHidden
      footer={null}
      width={1440}
      className="general-settings-modal"
      styles={{
        body: { padding: 0, height: '80vh' },
        container: {
          borderRadius: '12px',
          overflow: 'hidden',
          padding: 0
        }
      }}
      centered
    >
      <div className="flex flex-col md:flex-row h-full w-full min-h-0">
        {/* Sidebar */}
        <div className="w-full md:w-[224px] bg-[#F8FAFC] flex-shrink-0">
          <div className="text-base font-medium text-[#1D1E1F] my-4 px-5 max-md:my-3">
            {t('settings.title')}
          </div>
          <div className="flex flex-row md:flex-col gap-1 px-2 md:px-4 max-md:pb-3">
            {MENUS.map((menu) => (
              <div
                key={menu.key}
                onClick={() => setActiveMenu(menu.key)}
                className={`flex h-8 cursor-pointer items-center gap-2 rounded-lg px-3 text-[#373A3D] transition-colors ${
                  activeMenu === menu.key ? 'bg-[#EFEFF0]' : 'hover:bg-[#F1F3F5]'
                }`}
              >
                <div className="size-4 flex-center">
                  <SvgIcon name={menu.icon} size={16} />
                </div>
                <span className="text-sm">{t(menu.label)}</span>
              </div>
            ))}
          </div>
        </div>

        {/* Content */}
        <div className="flex-1 bg-white py-4 px-4 md:py-[26px] md:px-[30px] overflow-y-auto">
          {renderContent()}
        </div>
      </div>
    </Modal>
  )
}
