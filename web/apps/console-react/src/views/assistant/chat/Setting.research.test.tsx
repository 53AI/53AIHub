import { render, screen, waitFor, fireEvent } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { AGENT_USAGES } from '@/constants/agent'
import { diffSkillChanges } from './Setting'

const mocks = vi.hoisted(() => ({
  list: vi.fn(),
  modelsList: vi.fn(),
  groupList: vi.fn(),
  promptList: vi.fn(),
  platformFind: vi.fn(),
  messageSuccess: vi.fn(),
  messageError: vi.fn(),
  loadModels: vi.fn(),
  skillGet: vi.fn(),
  skillAdd: vi.fn(),
  skillDelete: vi.fn(),
  agentUpdate: vi.fn(),
  agentCreate: vi.fn(),
}))

vi.mock('@/locales', () => ({ t: (key: string) => key }))
vi.mock('@/api/modules/agents/index', () => ({
  default: {
    list: mocks.list,
    status: vi.fn(),
    update: mocks.agentUpdate,
    create: mocks.agentCreate,
    models: { list: mocks.modelsList, batch: vi.fn() },
  },
}))
vi.mock('@/api/modules/agents/transform', () => ({
  transformAgentInfo: (a: any) => a,
}))
vi.mock('@/api/modules/group', () => ({ default: { list: mocks.groupList } }))
vi.mock('@/api/modules/platform-settings', () => ({ default: { find: mocks.platformFind } }))
vi.mock('@/api/modules/platform-settings/transform', () => ({
  transformPlatformSetting: (x: any) => x,
}))
vi.mock('@/api/modules/prompt', () => ({ default: { list: mocks.promptList } }))
vi.mock('@/api/modules/skill', () => ({
  default: {
    getAgentBuiltinSkills: mocks.skillGet,
    addAgentBuiltinSkill: mocks.skillAdd,
    deleteAgentBuiltinSkill: mocks.skillDelete,
  },
}))
vi.mock('@/stores/modules/enterprise', () => ({
  useEnterpriseStore: () => ({ info: { name: '' } }),
}))
vi.mock('@/components/Model/select-popover', () => ({
  default: () => null,
  supportsConfiguredModelsWebSearch: () => false,
  supportsModelWebSearch: () => false,
}))
vi.mock('@/components/Model/index', () => ({ loadModels: mocks.loadModels }))
vi.mock('@/components/SelectPlus', () => ({ default: () => null }))
vi.mock('@km/shared-components-react', () => ({
  SafeImage: ({ src, alt }: any) => <img src={src} alt={alt} />,
  SvgIcon: ({ name }: any) => <span data-testid="svg-icon">{name}</span>,
}))
vi.mock('@ant-design/icons', () => ({
  DeleteOutlined: () => <span>delete</span>,
}))
vi.mock('@/components/SkillPicker', () => ({
  SkillPicker: ({ onChange }: any) => (
    <button
      data-testid="skill-picker-add"
      onClick={() => onChange([{ skill_library_id: 100, skill_name: 'web-search', display_name: 'web-search' }])}
    >
      add
    </button>
  ),
}))
vi.mock('./components/QuickerDialog', () => ({ default: () => null, QuickerDialogRef: class {} }))
vi.mock('./components/SlideDialog', () => ({ default: () => null, SlideDialogRef: class {} }))
vi.mock('antd', () => ({
  Checkbox: ({ children }: any) => <label>{children}</label>,
  Switch: () => <input type="checkbox" readOnly />,
  Button: ({ children, onClick, icon, ...rest }: any) => (
    <button onClick={onClick} data-testid={rest['data-testid']}>
      {icon}
      {children}
    </button>
  ),
  Slider: () => <div />,
  Spin: ({ children }: any) => <div>{children}</div>,
  Tag: ({ children }: any) => <span>{children}</span>,
  message: { success: mocks.messageSuccess, error: mocks.messageError },
}))

import { ChatSetting } from './Setting'

const setupMocks = () => {
  mocks.list.mockResolvedValue({ agents: [{ agent_id: 9, agent_usage: AGENT_USAGES.RESEARCH }] })
  mocks.modelsList.mockResolvedValue({ agent_models: [] })
  mocks.platformFind.mockResolvedValue([])
  mocks.loadModels.mockResolvedValue([])
  mocks.groupList.mockResolvedValue([])
  mocks.promptList.mockResolvedValue({ list: [] })
}

describe('ChatSetting 定时研究智能体', () => {
  beforeEach(() => vi.clearAllMocks())

  it('usage=6 隐藏五个聊天功能、按 workbench 样式渲染挂载技能卡片', async () => {
    setupMocks()
    mocks.skillGet.mockResolvedValue([
      { binding_id: 3, skill_library_id: 7, skill_name: 'continuous-research', display_name: 'continuous-research', description: '定时研究技能' },
    ])

    render(<ChatSetting agentUsage={AGENT_USAGES.RESEARCH} />)

    await waitFor(() => expect(screen.queryByText('module.web_search')).not.toBeNull())

    expect(screen.queryByText('module.question_rewrite')).toBeNull()
    expect(screen.queryByText('module.generate_summary')).toBeNull()
    expect(screen.queryByText('module.generate_suggested_questions')).toBeNull()
    expect(screen.queryByText('module.quick_command')).toBeNull()
    expect(screen.queryByText('module.slide_command')).toBeNull()

    // 模型设置简化：只保留「模型设置」，不再显示「快速回答」「深度思考」
    expect(screen.queryByText('module.model_setting')).not.toBeNull()
    expect(screen.queryByText('model.fast_reasoning')).toBeNull()
    expect(screen.queryByText('model.deep_thinking')).toBeNull()

    expect(screen.queryByText('module.research_skills')).not.toBeNull()
    await waitFor(() => expect(mocks.skillGet).toHaveBeenCalledWith(9))
    await waitFor(() => expect(screen.getByText('continuous-research')).not.toBeNull())
    // 锁定卡常驻：显示平台提供说明，且无删除按钮
    expect(screen.getByText('module.research_skill_locked')).not.toBeNull()
    expect(screen.queryByTestId('skill-remove')).toBeNull()
    expect(screen.getByTestId('skill-picker-add')).not.toBeNull()
    expect(screen.getByTestId('svg-icon')).not.toBeNull()
  })

  it('usage=6 continuous-research 为只读锁定卡片：常驻且不可删除，其他技能可增删', async () => {
    setupMocks()
    mocks.skillGet.mockResolvedValue([
      { binding_id: 3, skill_library_id: 7, display_name: 'continuous-research' },
      { binding_id: 4, skill_library_id: 8, display_name: 'other-skill' },
    ])

    render(<ChatSetting agentUsage={AGENT_USAGES.RESEARCH} />)

    await waitFor(() => expect(screen.getByText('continuous-research')).not.toBeNull())
    // 锁定卡常驻且带平台提供标记；只有 1 个删除按钮（属于 other-skill）
    expect(screen.getByText('module.research_skill_locked')).not.toBeNull()
    const removeButtons = screen.getAllByTestId('skill-remove')
    expect(removeButtons).toHaveLength(1)
    fireEvent.click(removeButtons[0])
    await waitFor(() => expect(screen.queryByText('other-skill')).toBeNull())
    // 删除其他技能后锁定卡仍在
    expect(screen.getByText('continuous-research')).not.toBeNull()
  })

  it('usage=6 未绑定 continuous-research 时锁定卡仍显示（自动挂载，不可遗漏）', async () => {
    setupMocks()
    mocks.skillGet.mockResolvedValue([])

    render(<ChatSetting agentUsage={AGENT_USAGES.RESEARCH} />)

    await waitFor(() => expect(mocks.skillGet).toHaveBeenCalledWith(9))
    expect(screen.getByText('module.research_skill_locked')).not.toBeNull()
    expect(screen.queryByTestId('skill-remove')).toBeNull()
  })

  it('BUG-003 回归：勾选技能后点保存，即使未配模型也要提交技能绑定', async () => {
    setupMocks()
    mocks.skillGet.mockResolvedValue([])
    mocks.agentUpdate.mockResolvedValue({})

    render(<ChatSetting agentUsage={AGENT_USAGES.RESEARCH} />)
    await waitFor(() => expect(screen.queryByText('module.web_search')).not.toBeNull())

    // 勾选一个技能（SkillPicker mock 会回调 onChange 写入 skills）
    fireEvent.click(screen.getByTestId('skill-picker-add'))
    await waitFor(() => expect(screen.getByText('web-search')).not.toBeNull())

    // 未配置快速思考模型，直接点保存
    const saveBtn = screen.getAllByText('action_save').pop() as HTMLElement
    fireEvent.click(saveBtn)

    // BUG-003：模型校验早退导致 skillAdd 从未被调用
    await waitFor(() => expect(mocks.skillAdd).toHaveBeenCalledWith(9, '100'))
  })

  it('usage=5 文档助手仍展示五个功能、不显示挂载技能', async () => {
    setupMocks()
    mocks.list.mockResolvedValue({ agents: [{ agent_id: 10, agent_usage: AGENT_USAGES.KM_RECORDING_CHAT }] })
    mocks.skillGet.mockResolvedValue([])

    render(<ChatSetting agentUsage={AGENT_USAGES.KM_RECORDING_CHAT} />)

    await waitFor(() => expect(screen.queryByText('module.web_search')).not.toBeNull())

    expect(screen.queryByText('module.question_rewrite')).not.toBeNull()
    expect(screen.queryByText('module.generate_summary')).not.toBeNull()
    expect(screen.queryByText('module.generate_suggested_questions')).not.toBeNull()
    expect(screen.queryByText('module.quick_command')).not.toBeNull()
    expect(screen.queryByText('module.slide_command')).not.toBeNull()
    // 文档助手保留快速回答+深度思考两块
    expect(screen.queryByText('model.fast_reasoning')).not.toBeNull()
    expect(screen.queryByText('model.deep_thinking')).not.toBeNull()
    expect(screen.queryByText('module.research_skills')).toBeNull()
    expect(mocks.skillGet).not.toHaveBeenCalled()
  })
})

describe('diffSkillChanges 技能绑定差异计算', () => {
  it('按 skill_library_id 区分新增与删除', () => {
    expect(
      diffSkillChanges(
        [{ skill_library_id: 2 }, { skill_library_id: 1 }],
        [{ skill_library_id: 1 }, { skill_library_id: 3 }],
      ),
    ).toEqual({
      toAdd: [{ skill_library_id: 2 }],
      toDelete: [{ skill_library_id: 3 }],
    })
  })

  it('无差异时返回空数组', () => {
    expect(
      diffSkillChanges(
        [{ skill_library_id: 1 }],
        [{ skill_library_id: 1 }],
      ),
    ).toEqual({ toAdd: [], toDelete: [] })
  })
})
