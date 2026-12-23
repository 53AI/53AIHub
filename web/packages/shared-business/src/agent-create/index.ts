// Adapters

export type {
  AdapterContextValue,
  AdapterProviderProps,
  AgentFormData,
  AgentPlatformOption,
  AgentType,
  // CreateAgentDialog types
  AgentTypeOption,
  AvatarSlotProps,
  ChannelOption,
  CompletionParams,
  ConfigKey,
  CreateAgentDialogProps,
  CreateAgentDialogResult,
  CustomConfig,
  FieldItem,
  FileParseConfig,
  GroupOption,
  GroupSelectProps,
  IAgentCreateAdapter,
  ImageParseConfig,
  KnowledgeScopeSetting,
  KnowledgeScopeTreeNode,
  ModelOption,
  ModelSelectProps,
  PageLayoutProps,
  RelateAgent,
  // Scope types
  ScopeItem,
  Settings,
  SuggestedQuestion
} from './adapters'
export {
  AdapterContext,
  AdapterProvider,
  useAgentCreateAdapter,
  useSupportedPlatforms
} from './adapters'
export type {
  AgentBasicInfoProps,
  AgentBasicInfoValue,
  AgentDrawerRef,
  ChannelConfig,
  ChatRef,
  CompletionRef,
  CreatePageLayoutProps,
  PreviewKnowledgeSourceSelectorProps,
  PreviewModelSelectorProps,
  UsageChannelProps
} from './components'
// Components
export {
  AgentBasicInfo,
  AgentDrawer,
  AgentGuide,
  AgentInfo,
  AgentTypeSelector,
  BaseConfig,
  ChannelConfigContext,
  Chat,
  Completion,
  CreatePageLayout,
  ExpandConfig,
  FieldInput,
  FieldInputSetting,
  LimitConfig,
  PreviewKnowledgeSourceSelector,
  PreviewModelSelector,
  RelateAgents,
  RelateAgentsDialog,
  RelateAgentsSetting,
  RelateKnowledgeScope,
  UsageChannel,
  useChannelConfig
} from './components'
// CreateAgentDialog (add agent)
export { CreateAgentDialog } from './components/add'
export type {
  AgentPlatformType,
  OpenClawCompatibleAgentMetadata,
  OpenClawCompatibleAgentRecord,
  OpenClawCompatibleAgentType
} from './constants'
// Constants
export {
  AGENT_MODES,
  AGENT_TYPES,
  BACKEND_AGENT_TYPE,
  CODEX_WS_CHANNEL_TYPE,
  getOpenClawCompatibleAgentIconPath,
  getOpenClawCompatibleAgentMetadata,
  getOpenClawCompatibleChannelType,
  isOpenClawCompatibleAgentType,
  isOpenClawCompatibleChannelType,
  MANUS_WS_CHANNEL_TYPE,
  normalizeOpenClawCompatibleCustomConfig,
  OPENCLAW_COMPATIBLE_AGENT_METADATA,
  OPENCLAW_COMPATIBLE_AGENT_TYPES,
  OPENCLAW_COMPATIBLE_CHANNEL_TYPES,
  OPENCLAW_WS_CHANNEL_TYPE,
  OPENCLAW_WS_MODEL,
  QCLAW_WS_CHANNEL_TYPE,
  resolveOpenClawCompatibleAgentLogo,
  resolveOpenClawCompatibleAgentTypeFromChannelType,
  resolveOpenClawCompatibleAgentTypeFromRecord
} from './constants'
export type {
  AgentPreviewModelOption,
  AgentPreviewSenderConfig,
  KnowledgeSourceConfig,
  PreviewKnowledgeSourceState,
  UsePlatformChannelOptions,
  UsePlatformChannelReturn
} from './hooks'
// Hooks
export {
  buildKnowledgeSourcePayload,
  useAgentForm,
  useAgentPreviewSender,
  usePlatformChannel
} from './hooks'
// Language pack
export { agentCreateMessages } from './locales'
export type { AgentFormRef as PlatformAgentFormRef } from './platform'

// AgentForm (platform router)
export { AgentForm } from './platform'
export type { OpenclawRef } from './platform/Openclaw'

// Openclaw component (now part of AgentForm system)
export { buildOpenClawInstallCommand, Openclaw } from './platform/Openclaw'
// Platform config
export {
  AGENT_TYPE_OPTIONS,
  createConsoleTypeOptions,
  createFrontPlatformsByType,
  createFrontTypeOptions,
  createPlatformsByType
} from './platformConfig'
// Store
export { useAgentFormStore } from './store'
// Types (includes default value factories)
export type {
  AgentFormActions,
  AgentFormRef,
  AgentFormState,
  AgentFormStore,
  ChannelConfigData,
  ChannelFormState,
  UseAgentFormReturn
} from './types'
export {
  getDefaultCustomConfig,
  getDefaultFieldItem,
  getDefaultSettings,
  getInitialFormData,
  getInitialState
} from './types'
