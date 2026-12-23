import { ChatMessages, type Message } from '@km/shared-business/chat'
import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

const agentInfo = {
  agent_id: 2,
  name: 'OpenClaw',
  logo: '',
  custom_config_obj: {},
  settings_obj: {}
} as any

describe('UserMessage rendering', () => {
  it('renders numeric-looking plain text questions such as 1', () => {
    const message = {
      id: 'assistant-numeric-question',
      role: 'assistant',
      question: '1',
      answer: '收到'
    } as Message

    render(
      <ChatMessages
        messageList={[message]}
        agentInfo={agentInfo}
        isStreaming={false}
        features={{ menu: { copy: false } }}
      />
    )

    expect(screen.getByText('1')).toBeInTheDocument()
  })

  it('does not render an empty assistant menu for OpenClaw user-only turns', () => {
    const message = {
      id: 'agent:main:dashboard:test:user:267',
      role: 'assistant',
      question: '1',
      answer: '',
      openclawTimelineItems: [],
      raw_user_message: {
        id: 'agent:main:dashboard:test:user:267',
        role: 'user',
        content: '1'
      }
    } as any as Message

    render(
      <ChatMessages
        openclaw
        messageList={[message]}
        agentInfo={agentInfo}
        isStreaming={false}
        features={{ menu: { copy: true, addAsMd: true, regenerate: true } }}
      />
    )

    expect(screen.getByText('1')).toBeInTheDocument()
    expect(screen.queryByText('添加到')).not.toBeInTheDocument()
  })

  it('renders an OpenClaw skill tag using display_name (skill_name only 时不渲染)', () => {
    // 2026-06-24 f2b3da79 起技能标签改为「有 display_name 才显示、只显示 display_name」
    // （原实现在缺 display_name 时回退渲染 skill_name，该行为已被移除）。
    const withDisplayName = {
      id: 'agent:main:dashboard:test:user:skill',
      role: 'assistant',
      question: '测试技能效果',
      answer: '',
      skill: {
        skill_name: 'openclaw_pdf_probe',
        display_name: 'PDF Probe'
      },
      raw_user_message: {
        id: 'agent:main:dashboard:test:user:skill',
        role: 'user',
        content: '测试技能效果'
      }
    } as unknown as Message

    const { unmount } = render(
      <ChatMessages
        openclaw
        messageList={[withDisplayName]}
        agentInfo={agentInfo}
        isStreaming={false}
        features={{ menu: { copy: true } }}
      />
    )

    expect(screen.getByText('PDF Probe')).toBeInTheDocument()
    expect(screen.getByText('测试技能效果')).toBeInTheDocument()
    unmount()

    // 只有 skill_name 的场景：不再渲染技能标签
    const onlySkillName = {
      ...withDisplayName,
      id: 'agent:main:dashboard:test:user:skill-only-name',
      skill: { skill_name: 'openclaw_pdf_probe' }
    } as unknown as Message

    render(
      <ChatMessages
        openclaw
        messageList={[onlySkillName]}
        agentInfo={agentInfo}
        isStreaming={false}
        features={{ menu: { copy: true } }}
      />
    )

    expect(screen.queryByText('openclaw_pdf_probe')).not.toBeInTheDocument()
    expect(screen.getByText('测试技能效果')).toBeInTheDocument()
  })

  it('ignores blank OpenClaw raw assistant history records when there is no assistant surface', () => {
    const message = {
      id: 'agent:main:dashboard:test:user:268',
      role: 'assistant',
      question: 'write a long list',
      answer: '',
      content: 'error',
      openclawTimelineItems: [],
      process_records: [{ step: 'legacy-error' }],
      outputFiles: [{ id: 'legacy-file', file_name: 'legacy.txt' }],
      openclawProjection: {
        timelineItems: [],
        visibleAnswer: '',
        outputFiles: [],
        activities: [],
        interrupted: true,
        failed: false,
        isStreaming: false
      },
      raw_user_message: {
        id: 'agent:main:dashboard:test:user:268',
        role: 'user',
        content: 'write a long list'
      },
      raw_assistant_message: {
        id: 'agent:main:dashboard:test:assistant:269',
        role: 'assistant',
        content: 'error'
      }
    } as any as Message

    render(
      <ChatMessages
        openclaw
        messageList={[message]}
        agentInfo={agentInfo}
        isStreaming={false}
        features={{ menu: { copy: true, addAsMd: true, regenerate: true } }}
      />
    )

    expect(screen.getByText('write a long list')).toBeInTheDocument()
    expect(screen.queryByText('添加到')).not.toBeInTheDocument()
  })

  it('ignores legacy OpenClaw timeline-only assistant content without a ledger projection', () => {
    const message = {
      id: 'agent:main:dashboard:test:user:270',
      role: 'assistant',
      question: 'legacy-only question',
      answer: 'Legacy raw answer',
      openclawTimelineItems: [
        {
          key: 'legacy-answer',
          type: 'answer',
          content: 'Legacy raw answer'
        }
      ],
      raw_user_message: {
        id: 'agent:main:dashboard:test:user:270',
        role: 'user',
        content: 'legacy-only question'
      }
    } as any as Message

    render(
      <ChatMessages
        openclaw
        messageList={[message]}
        agentInfo={agentInfo}
        isStreaming={false}
        features={{ menu: { copy: true, addAsMd: true, regenerate: true } }}
      />
    )

    expect(screen.getByText('legacy-only question')).toBeInTheDocument()
    expect(screen.queryByText('Legacy raw answer')).not.toBeInTheDocument()
    expect(screen.queryByText('添加到')).not.toBeInTheDocument()
  })
})
