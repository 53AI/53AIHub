import { img_host } from '@/utils/config'
import PresetIconPicker from '@/components/PresetIconPicker'

type AgentAvatarSlotProps = {
  value: string
  onChange: (logo: string) => void
}

export function AgentAvatarSlot({ value, onChange }: AgentAvatarSlotProps) {
  return (
    <PresetIconPicker
      value={value}
      defaultIconUrl={`${img_host}/agent/workbench.png`}
      className="!size-[72px] rounded-lg"
      onChange={onChange}
    />
  )
}

export default AgentAvatarSlot
