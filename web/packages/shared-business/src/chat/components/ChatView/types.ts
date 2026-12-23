import type { ReactNode } from 'react'
import type { IAgentInfo } from '../../adapters/types'
import type { Lang } from '../../i18n'
import type { ChunkItem, Message, OutputFile, SpecifiedFile } from '../../types'
import type { AgentRecommendFeature, AuthTagsSlotProps } from '../../types/features'
import type { OpenClawFeature } from '../ChatMessages/types'
export type { OpenClawFeature }

import type { MentionFeature, SenderSlots, SkillFeature } from '@km/hub-ui-x-react'

// === Slot Props ===

export interface HeaderSlotProps {
  agentInfo: IAgentInfo
  lang: Lang
  setLang: (lang: Lang) => void
  showGuide?: boolean
  onGuideChange?: (show: boolean) => void
}

export interface AgentSelectorSlotProps {
  agentInfo: IAgentInfo
  onSelect: (agent: IAgentInfo) => void
}

// === Feature Groups ===

export interface HistoryFeature {
  /** 是否启用历史侧边栏，默认 true */
  enabled?: boolean
}

export interface NewConversationFeature {
  /** 是否启用新会话按钮，默认 true */
  enabled?: boolean
}

export interface LanguageSwitcherFeature {
  /** 是否启用语言切换，默认 true */
  enabled?: boolean
}

export interface GuideFeature {
  /** 是否启用使用指引，默认 true */
  enabled?: boolean
}

export interface WelcomeFeature {
  /** 是否显示欢迎页，默认 true */
  show?: boolean
  /** 工作台入口欢迎布局 - 居中显示标题描述和 suggestions */
  indexLayout?: boolean
}

export interface FileUploadFeature {
  /** 是否启用文件上传 */
  enabled?: boolean
  /** 自定义上传函数 */
  request?: (file: File) => Promise<any>
  /** 接受的文件类型 */
  acceptTypes?: string
  /** 最大文件大小（字节） */
  maxFileSize?: number
  /** 单次最大上传文件数 */
  maxFiles?: number
  /** 是否启用拖拽上传 */
  enableDrag?: boolean
  /** 是否启用粘贴上传 */
  enablePaste?: boolean
  /** 是否允许多文件选择 */
  allowMultiple?: boolean
  /** 是否允许仅文件发送（无文本） */
  allowSendWithFiles?: boolean
}

export interface MessageFeature {
  /** 是否显示消息操作菜单，默认 true */
  showMenu?: boolean
  /** 消息发送完成回调 */
  onSent?: () => void
  /** 输出文件预览回调 */
  onPreviewOutputFile?: (file: OutputFile, message: Message) => void
  /** 输出文件收藏/取消收藏回调 */
  onOutputFileFavorite?: (file: OutputFile, message: Message) => void
  /** 输出文件收藏状态检查回调（进入视野时触发） */
  onOutputFileCheckFavorite?: (fileIds: string[], msg?: Message) => void
  /** 添加回答到知识库回调 */
  onSaveToKnowledge?: (message: Message) => void
  /** 源文件点击回调（知识库引用片段） */
  onSourceClick?: (source: ChunkItem, message: Message) => void
  /** 打开知识库侧边栏回调 */
  onOpenKnowledgePanel?: (message: Message) => void
}

export interface ShareFeature {
  /** 是否启用分享功能 */
  enabled?: boolean
  /** 创建分享链接回调 */
  onCreate?: (
    messageIds: (string | number)[],
    conversationId: string | number,
    selectAll: boolean
  ) => Promise<string>
}

export interface PermissionFeature {
  /** 权限检查回调 */
  checkAccess?: (resourceId?: string | number) => boolean | Promise<boolean>
}

/**
 * 反馈功能总开关。
 *
 * 上游 override：ChatContainer 显式传入 `enabled` 时优先（用于 OpenClaw / QClaw 等
 * 智能体类型禁用 feedback 按钮的场景）；未传时回退到 ChatView 内部的 agent_type
 * 检测（见 `feedbackFromAgentType`）。
 */
export interface FeedbackFeature {
  /** 是否启用反馈；未传时由 ChatView 根据 agent_type 推断 */
  enabled?: boolean
}

export interface CompletionFeature {
  /** 完成回调 */
  onComplete?: () => void
}

// === Send Context (透传给 useChatSend.sendMessage) ===

/**
 * ChatContainer 按 agent_usage 注入的发送上下文。
 *
 * 用于让 ChatView 的 handleSend 在调用 useChatSend.sendMessage 时携带与
 * 原 knowledge/chat.tsx (agent_usage=1) / work-ai (agent_usage=4)
 * 一致的业务参数(type / networkSearch / knowledgeGraph / library /
 * modelId / agentInfo / minimalParams)。
 */
export interface SendContext {
  /** 业务类型标识,如 "work-ai" / "km-ai-search" / "agent" */
  type?: string
  /**
   * 知识源配置（直通模式）
   * 与 agent-create/useAgentPreviewSender 的 KnowledgeSourceConfig 对齐
   */
  knowledgeSource?: {
    state: {
      allKnowledge: boolean
      networkSearch: boolean
      knowledgeGraph: boolean
      wiki: boolean
    }
    graphEnabled: boolean
    webSearchEnabled: boolean
    wikiEnabled: boolean
    /** 选中的动态知识空间 */
    wikiSpaces?: Array<{ id: string; name: string; icon?: string }>
    /** 选中的动态知识页面 */
    wikiPages?: Array<{ id: string; title: string; slug?: string; summary?: string }>
  }
  /** 当前生效的 library(决定 knowledge_base_ids) */
  library?: { name: string; value: string[]; isSpace: boolean }
  /** 当前选中的模型 id(用于 modelId 拼接 model 字段) */
  modelId?: number | string
  /** 当前选中的回答模式：1 快速回答，2 深度思考 */
  thinkingMode?: 1 | 2
  /** 完整 agentInfo(用于 search_config / web_search_config / rerank_config) */
  agentInfo?: IAgentInfo
  /**
   * 是否走精简模式(useChatSend.minimalParams)。
   * - knowledge / work-ai 场景应设为 false(走完整模式,启用知识库/联网/文件参数)
   * - openclaw / 普通 agent 场景可保持 true(走精简模式)
   */
  minimalParams?: boolean
  /**
   * @ 提及链接列表(由 ChatContainer 注入,与 Sender 的 atList 合并后传给 useChatSend)。
   * - 包含用户选中的 file / library / space
   * - 用于构建 messages 中的 specified_files
   * - 如果未传,ChatView 会优先使用 Sender 透传的 atList
   */
  links?: any[]
  /** 选中的动态知识（空间和页面混合数组，通过 wikiType 字段区分：'space' | 'page'） */
  wikis?: Array<{
    id: string
    name: string
    wikiType?: 'space' | 'page'
    icon?: string
    title?: string
    slug?: string
    summary?: string
    space_id?: string
  }>
  /**
   * 消息增强选项(注入 messages 数组)
   * - prompt: 插入为 system message
   * - text: 插入为 specified_content(对齐原版 useChatSend 的 sendOptions 字段)
   */
  options?: {
    prompt?: string
    text?: string
  }
}

// === UI Slots ===

export interface ChatViewSlots {
  /** 自定义 Header */
  header?: (props: HeaderSlotProps) => ReactNode
  /** 输入框前的智能体选择器 */
  agentSelector?: (props: AgentSelectorSlotProps) => ReactNode
  /** 欢迎页 AuthTags 渲染 */
  authTags?: (props: AuthTagsSlotProps) => ReactNode
  /** 版权信息 */
  copyright?: () => ReactNode
  /**
   * Sender 下方独立扩展区域 - 渲染在 ChatInput 之外,与 Sender 内部 toolbar 解耦。
   * 用于在工作台入口(work-ai 模式)显示技能 chips / 我的技能弹窗 等与 Sender 内部 toolbar 平级的内容。
   * 仅在 welcomeIndexLayout 且 messageList 为空时渲染。
   */
  senderBelowExtras?: ReactNode
  /**
   * Sender 内部左侧扩展区域 - 用于知识库入口(knowledge 模式)显示模型选择器 + 知识源选择器
   * (KnowledgeSenderExtras)。透传给 ChatInput 内部的 `renderLeftExtras`，最终注入 Sender 的
   * `extrasLeft` slot。与 `senderBelowExtras` 解耦：knowledge 走左侧,work-ai 走下方。
   */
  senderLeftExtras?: ReactNode
  // === Sender 透传（与 agent_usage 分支配合使用） ===
  /** @ 提及 feature,透传给底层 Sender */
  senderMention?: MentionFeature
  /** / 技能 feature,透传给底层 Sender(目前仅 work-ai 使用) */
  senderSkill?: SkillFeature
  /** Sender 内部 slot(mentionDropdown / skillDropdown / linkList / actionBar 等) */
  senderSlots?: SenderSlots
  /** 覆盖 Sender 占位符 */
  senderPlaceholder?: string
  /** 操作按钮位置(actions | extras) */
  senderActionPosition?: 'actions' | 'extras'
}

// === ChatInput SendData (扩展以透传 @ / 技能) ===

/**
 * Sender.onSend 透传数据。
 * 与 @km/hub-ui-x-react SenderSendData 对齐(只保留 ChatView 关心的字段)。
 */
export interface SendData {
  textContent?: string
  pureTextContent?: string
  files?: any[]
  /** @ 提及列表(由 Sender 内部 mention.list 在发送时 snapshot) */
  atList?: any[]
  /** / 技能列表(由 Sender 内部 skill.list 在发送时 snapshot — 仅 display_name) */
  skillList?: string[]
  /**
   * / 技能完整信息(由 Sender 内部 skill.list 在发送时 snapshot)。
   * 优先使用此项区分 skill_name(后端路由)与 display_name(展示)。
   */
  selectedSkills?: Array<{ display_name: string; skill_name?: string }>
  /**
   * 编辑重发专用：原消息携带的资源上下文。
   * 仅由 handleEditResend 构造，handleSend 检测到后会优先使用它而不是当前主输入框的 sendContext，
   * 避免编辑旧消息时把主输入框当前选中的知识库 / @ 提及 / 联网配置错误地带入。
   */
  resendResourceContext?: ResendResourceContext
}

/**
 * 编辑重发时从原消息恢复的资源上下文。
 * 显式声明而非 Pick<SendContext>：SendContext.links 是 any[]（历史遗留），
 * Pick 会把这个 any 间接带进来。这里把 links 收紧为 SpecifiedFile[]，
 * 其余字段仍复用 SendContext 的结构以保证与 sendMessage 契约一致。
 * 不含 modelId / type / agentInfo 等业务配置（那些取当前会话状态）。
 */
export interface ResendResourceContext {
  links?: SpecifiedFile[]
  wikis?: SendContext['wikis']
  knowledgeSource?: SendContext['knowledgeSource']
  library?: SendContext['library']
  options?: SendContext['options']
}

// === ChatInput 内部类型(供 ChatInput.tsx 内部使用) ===

export interface ChatInputSlots {
  /** 左侧按钮区域 - 用于 AgentTooltip 等组件 */
  leftButtons?: () => React.ReactNode
  /** 输入框下方扩展区域 - 用于模型选择器、知识源选择器等 */
  renderLeftExtras?: React.ReactNode
  /** 透传给 Sender 的 slots(linkList / mentionDropdown / skillDropdown / actionBar 等) */
  senderSlots?: SenderSlots
  /** 覆盖 Sender 占位符 */
  senderPlaceholder?: string
}

export interface ChatInputProps {
  // === 核心 ===
  /** 输入框值 */
  inputValue: string
  /** 值变化回调 */
  onChange: (value: string) => void
  /** 发送回调 */
  onSend: (data: SendData | string, files?: any[]) => void
  /** 停止回调 */
  onStop: () => void
  /** 是否正在流式输出 */
  isStreaming: boolean

  // === UI 插槽 ===
  slots?: ChatInputSlots

  // === 功能分组 ===
  /** 历史侧边栏 */
  history?: HistoryFeature & {
    /** 打开历史回调 */
    onOpen?: () => void
  }
  /** 新会话按钮 */
  newConversation?: NewConversationFeature & {
    /** 创建新会话回调 */
    onCreate?: () => void
  }
  /** 文件上传 */
  fileUpload?: FileUploadFeature
  /** 输入状态 */
  inputState?: InputStateFeature
  /** @ 提及 feature(透传到 Sender) */
  mention?: MentionFeature
  /** / 技能 feature(透传到 Sender) */
  skill?: SkillFeature
  /** 操作按钮位置(actions | extras) */
  actionPosition?: 'actions' | 'extras'

  // === 其他 ===
  /** 占位符文本 */
  placeholder?: string
  /** 调用方覆盖的 Sender 占位符(优先级高于 placeholder) */
  senderPlaceholder?: string
  /** 容器类名 */
  boxClassName?: string
}

export interface InputStateFeature {
  /** 是否禁用输入 */
  disabled?: boolean
  /** 是否禁用停止按钮 */
  stopDisabled?: boolean
  /** 禁用原因 */
  disabledReason?: string
}

// === Main Props ===

export interface ChatViewProps {
  // === 核心 ===
  /** 智能体 ID（必填） */
  agentId: string | number
  /** 初始会话 ID */
  initialConversationId?: string | number
  /** 直接传入智能体信息，跳过 API 加载 */
  agentInfo?: IAgentInfo
  /** 用户头像 URL（用于用户消息气泡；与 agent 头像分离） */
  userAvatar?: string
  /** 是否同步 agent_id/conversation_id 到 URL，默认 true */
  syncToUrl?: boolean

  // === UI 插槽 ===
  slots?: ChatViewSlots
  /** 自定义头部渲染 */
  renderHeader?: (props: {
    agentInfo: IAgentInfo
    lang: Lang
    setLang: (lang: Lang) => void
    showGuide?: boolean
    onGuideChange?: (show: boolean) => void
  }) => ReactNode

  // === 功能分组 ===
  /** 历史侧边栏 */
  history?: HistoryFeature
  /** 新会话按钮 */
  newConversation?: NewConversationFeature
  /** 语言切换 */
  languageSwitcher?: LanguageSwitcherFeature
  /** 使用指引 */
  guide?: GuideFeature
  /** 欢迎页 */
  welcome?: WelcomeFeature
  /** 文件上传 */
  fileUpload?: FileUploadFeature
  /** 智能体推荐与跳转 */
  agentRecommend?: AgentRecommendFeature
  /** 消息操作 */
  message?: MessageFeature
  /** 分享功能 */
  share?: ShareFeature
  /** 权限检查 */
  permission?: PermissionFeature
  /** 反馈功能总开关（用于上游 override agent_type 检测） */
  feedback?: FeedbackFeature
  /** OpenClaw 模式 */
  openclaw?: OpenClawFeature

  /**
   * 发送上下文(由 ChatContainer 按 agent_usage 注入)
   *
   * - knowledge (agent_usage=1): 透传 type/networkSearch/knowledgeGraph/library/modelId
   * - work-ai (agent_usage=4):   透传 type/library/networkSearch/modelId
   * - 其他:                       不传(ChatView 维持默认精简模式)
   *
   * ChatView 的 handleSend 会原样把这些字段转发给 useChatSend().sendMessage(),
   * 确保共享组件对业务参数的处理与原 knowledge/chat.tsx / work-ai 一致。
   */
  sendContext?: SendContext

  // === 其他 ===
  /** 超时时间（毫秒） */
  timeout?: number
  /** 容器类名 */
  boxClassName?: string
}

export interface ChatViewRef {
  reload: () => void
  newConversation: () => void
  openHistory: () => void
  showShare: () => void
  sendMessage: (content: string) => void
  setPrompt: (content: string) => void
  /**
   * 用 updater 局部更新消息列表。
   * 典型用例：在外部更新单条消息的 `outputFiles[*].is_favorite` 状态。
   */
  updateMessage: (updater: (message: Message) => Message) => void
}
