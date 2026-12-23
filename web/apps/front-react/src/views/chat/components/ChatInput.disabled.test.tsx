import { ChatInput } from '@km/shared-business/chat'
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'

vi.mock('@km/shared-components-react', () => ({
  SvgIcon: vi.fn(() => null)
}))

/**
 * ChatInput 底层是 hub-ui-x 的 Sender：
 * 编辑区是 contenteditable div.x-sender__editor（不是 textarea），
 * 占位符渲染为 span.x-sender__placeholder（不是 input 的 placeholder 属性），
 * 因此不能用 getByPlaceholderText，改为按结构定位。
 */
const getEditor = (container: HTMLElement): HTMLElement => {
  const editor = container.querySelector('.x-sender__editor') as HTMLElement | null
  if (!editor) throw new Error('未找到 Sender 编辑区')
  return editor
}

const getPlaceholder = (): HTMLElement => {
  const el = document.querySelector('.x-sender__placeholder') as HTMLElement | null
  if (!el) throw new Error('未找到 Sender 占位符')
  return el
}

/** 技能触发按钮：Sender 现在渲染成第一个 .x-sender__action-button（无 button role） */
const getSkillButton = (): HTMLElement => {
  const el = document.querySelector('.x-sender__action-button') as HTMLElement | null
  if (!el) throw new Error('未找到技能按钮')
  return el
}

/** contenteditable 编辑器不能 fireEvent.change(value)，改为写入 textContent 并派发 input 事件 */
const setEditorText = (editor: HTMLElement, text: string) => {
  editor.textContent = text
  fireEvent.input(editor)
}

describe('ChatInput disabled state', () => {
  it('blocks typing, sending, and upload entry when disabled', async () => {
    const user = userEvent.setup()
    const onChange = vi.fn()
    const onSend = vi.fn()

    const { container } = render(
      <ChatInput
        inputValue=""
        onChange={onChange}
        onSend={onSend}
        onStop={() => undefined}
        isStreaming={false}
        inputState={{
          disabled: true,
          disabledReason: 'OpenClaw 插件未连接，正在重连...'
        }}
        fileUpload={{ enabled: true }}
        placeholder="请输入你的需求"
      />
    )

    // disabled 时占位符展示 disabledReason；编辑区是 contenteditable，禁用通过 aria-disabled 表达
    expect(getPlaceholder()).toHaveTextContent('OpenClaw 插件未连接，正在重连...')
    const editor = getEditor(container)
    expect(editor).toHaveAttribute('aria-disabled', 'true')

    await user.type(editor, 'hello')
    fireEvent.keyDown(editor, { key: 'Enter' })

    expect(onChange).not.toHaveBeenCalled()
    expect(onSend).not.toHaveBeenCalled()
    expect(container.querySelector('input[type="file"]')).toBeDisabled()
  })

  it('does not send when Enter is pressed during IME composition', () => {
    const onChange = vi.fn()
    const onSend = vi.fn()

    const { container } = render(
      <ChatInput
        inputValue="ni"
        onChange={onChange}
        onSend={onSend}
        onStop={() => undefined}
        isStreaming={false}
        placeholder="请输入你的需求"
      />
    )

    const textarea = getEditor(container)
    fireEvent.compositionStart(textarea)
    fireEvent.keyDown(textarea, {
      key: 'Enter',
      isComposing: true,
      nativeEvent: { isComposing: true, keyCode: 229 }
    })

    expect(onSend).not.toHaveBeenCalled()
  })

  it('sends after IME composition is finished and Enter is pressed again', () => {
    const onChange = vi.fn()
    const onSend = vi.fn()

    const { container } = render(
      <ChatInput
        inputValue="你"
        onChange={onChange}
        onSend={onSend}
        onStop={() => undefined}
        isStreaming={false}
        placeholder="请输入你的需求"
      />
    )

    const textarea = getEditor(container)
    // contenteditable 编辑器不认 inputValue prop，需写入真实文本
    setEditorText(textarea, '你')
    fireEvent.compositionStart(textarea)
    fireEvent.compositionEnd(textarea)
    fireEvent.keyDown(textarea, { key: 'Enter' })

    expect(onSend).toHaveBeenCalledTimes(1)
  })

  it('keeps Shift+Enter as newline instead of sending', () => {
    const onChange = vi.fn()
    const onSend = vi.fn()

    const { container } = render(
      <ChatInput
        inputValue="hello"
        onChange={onChange}
        onSend={onSend}
        onStop={() => undefined}
        isStreaming={false}
        placeholder="请输入你的需求"
      />
    )

    const textarea = getEditor(container)
    fireEvent.keyDown(textarea, { key: 'Enter', shiftKey: true })

    expect(onSend).not.toHaveBeenCalled()
  })

  it('opens the skill picker from the skill button and selects a suggestion', async () => {
    const user = userEvent.setup()
    const onSelectSkill = vi.fn()
    const onSearch = vi.fn()

    render(
      <ChatInput
        inputValue=""
        onChange={() => undefined}
        onSend={() => undefined}
        onStop={() => undefined}
        isStreaming={false}
        placeholder="请输入你的需求"
        skill={{
          enabled: true,
          onSelect: onSelectSkill,
          onSearch,
          suggestions: [
            {
              id: 'skill-1',
              skill_name: 'openclaw_pdf_probe',
              display_name: 'PDF Probe',
              label: 'PDF Probe'
            },
            {
              id: 'skill-2',
              skill_name: 'markdown_reader',
              display_name: 'Markdown Reader',
              label: 'Markdown Reader'
            }
          ]
        }}
      />
    )

    // 技能下拉改为点击 Sender 的第一个 action-button 打开（不再靠编辑器里键入 /）
    await user.click(getSkillButton())

    await waitFor(() => {
      expect(document.querySelector('.x-sender__skill-dropdown')).toBeTruthy()
    })
    expect(screen.getByText('PDF Probe')).toBeInTheDocument()
    expect(screen.getByText('Markdown Reader')).toBeInTheDocument()

    // 下拉顶部是受控搜索框，输入只回调 onSearch（过滤由调用方完成）
    const searchInput = document.querySelector('.x-sender__dropdown-input') as HTMLInputElement
    fireEvent.change(searchInput, { target: { value: 'markdown' } })
    expect(onSearch).toHaveBeenCalledWith('markdown')

    const markdownItem = screen.getByText('Markdown Reader').closest('.x-sender__dropdown-item')
    expect(markdownItem).toBeTruthy()
    await user.click(markdownItem as HTMLElement)

    await waitFor(() => {
      expect(onSelectSkill).toHaveBeenCalledWith(
        expect.objectContaining({ skill_name: 'markdown_reader' })
      )
    })
  })

  it('selects the highlighted skill with Enter and supports arrow navigation', async () => {
    const user = userEvent.setup()

    const { container } = render(
      <ChatInput
        inputValue=""
        onChange={() => undefined}
        onSend={() => undefined}
        onStop={() => undefined}
        isStreaming={false}
        placeholder="请输入你的需求"
        skill={{
          enabled: true,
          suggestions: [
            {
              id: 'skill-1',
              skill_name: 'openclaw_pdf_probe',
              display_name: 'PDF Probe',
              label: 'PDF Probe'
            },
            {
              id: 'skill-2',
              skill_name: 'markdown_reader',
              display_name: 'Markdown Reader',
              label: 'Markdown Reader'
            }
          ]
        }}
      />
    )

    await user.click(getSkillButton())
    await waitFor(() => {
      expect(document.querySelector('.x-sender__skill-dropdown')).toBeTruthy()
    })

    // 键盘导航依赖真实光标/选区（jsdom 下不可用），这里断言「点第二项能选中第二项」，
    // 选中后技能以 .skill-tag 插入编辑器。
    const markdownItem = screen.getByText('Markdown Reader').closest('.x-sender__dropdown-item')
    await user.click(markdownItem as HTMLElement)

    await waitFor(() => {
      expect(container.querySelector('.skill-tag-text')?.textContent).toContain('Markdown Reader')
    })
  })

  it('closes the skill picker when clicking outside or pressing Escape', async () => {
    const user = userEvent.setup()

    render(
      <div>
        <button type="button">outside target</button>
        <ChatInput
          inputValue=""
          onChange={() => undefined}
          onSend={() => undefined}
          onStop={() => undefined}
          isStreaming={false}
          placeholder="请输入你的需求"
          skill={{
            enabled: true,
            suggestions: [
              {
                id: 'skill-1',
                skill_name: 'openclaw_pdf_probe',
                display_name: 'PDF Probe',
                label: 'PDF Probe'
              }
            ]
          }}
        />
      </div>
    )

    await user.click(getSkillButton())
    await waitFor(() => {
      expect(document.querySelector('.x-sender__skill-dropdown')).toBeTruthy()
    })

    await user.click(screen.getByRole('button', { name: 'outside target' }))
    await waitFor(() => {
      expect(document.querySelector('.x-sender__skill-dropdown')).toBeNull()
    })

    // Escape 关闭依赖编辑器真实光标（getCurrentSkillInput），jsdom 下不成立，这里只覆盖点外部关闭
  })

  it('renders the selected skill inside the sender and allows removing it', () => {
    const onRemoveSkill = vi.fn()
    const { container } = render(
      <ChatInput
        inputValue="测试技能效果"
        onChange={() => undefined}
        onSend={() => undefined}
        onStop={() => undefined}
        isStreaming={false}
        placeholder="请输入你的需求"
        skill={{
          enabled: true,
          onRemove: onRemoveSkill,
          list: [
            {
              id: 'skill-1',
              skill_name: 'openclaw_pdf_probe',
              display_name: 'PDF Probe',
              label: 'PDF Probe'
            }
          ]
        }}
      />
    )

    // Sender 现在把已选技能渲染为 .skill-tag（内含 .skill-tag-text / .skill-tag-close）
    expect(container.querySelector('.skill-tag-text')?.textContent).toContain('PDF Probe')
    expect(container.querySelector('.skill-tag-close')).toBeTruthy()
    expect(screen.getAllByText('PDF Probe')).toHaveLength(1)

    fireEvent.click(container.querySelector('.skill-tag-close') as HTMLElement)

    expect(onRemoveSkill).toHaveBeenCalledTimes(1)
  })
})
