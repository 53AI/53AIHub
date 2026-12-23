import { useMemo } from 'react'
import { useNavigate } from 'react-router-dom'
import {
  CreateAgentDialog,
  createFrontTypeOptions,
  createFrontPlatformsByType,
  getOpenClawCompatibleAgentMetadata,
} from '@km/shared-business/agent-create'
import type { CreateAgentDialogResult } from '@km/shared-business/agent-create'
import agentsApi from '@/api/modules/agents'
import channelApi from '@/api/modules/channel'
import { t } from '@/locales'
import { img_host } from '@/utils/config'
import { buildOpenClawPersonalAgentPayload } from './openclaw-create'
import { AgentAvatarSlot } from './AgentAvatarSlot'

interface AddMyListProps {
  visible: boolean
  onClose: () => void
  onSuccess?: () => void
}

export function AddMyList({ visible, onClose, onSuccess }: AddMyListProps) {
  const navigate = useNavigate()

  const types = useMemo(() => createFrontTypeOptions(), [])
  const platformsByType = useMemo(() => createFrontPlatformsByType(img_host), [])

  const avatarSlot = ({ value, onChange }: { value: string; onChange: (logo: string) => void }) => (
    <AgentAvatarSlot value={value} onChange={onChange} />
  )
  // 处理确认
  const handleConfirm = async (data: CreateAgentDialogResult) => {
    try {
      const metadata = getOpenClawCompatibleAgentMetadata(data.agentType)
      // 获取或创建 channel
      const channelList = await channelApi.listv2()
      const existingChannel = channelList.find((item: any) => item.type === metadata.channelType)
      let channelId = existingChannel?.channel_id

      if (!channelId) {
        const res = await channelApi.create({
          type: metadata.channelType,
          name: t('agent.personal_agent_channel'),
          models: 'openclaw-ws',
        })
        channelId = res?.data?.channel_id || res?.data?.id || res?.channel_id
      }

      // 创建智能体
      const result = await agentsApi.my.create(buildOpenClawPersonalAgentPayload(data, channelId))

      navigate({
        pathname: '/agent/create-v2',
        search: `?type=${metadata.agentType}&agent_id=${result.agent_id}`
      })

      onSuccess?.()
    } catch (error) {
      console.error('创建失败:', error)
    }
  }

  return (
    <CreateAgentDialog
      visible={visible}
      onClose={onClose}
      onConfirm={handleConfirm}
      types={types}
      platformsByType={platformsByType}
      avatarSlot={avatarSlot}
      defaultLogo={`${img_host}/agent/workbench.png`}
      t={t}
    />
  )
}

export default AddMyList
