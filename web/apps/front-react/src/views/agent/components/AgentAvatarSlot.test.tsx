import { fireEvent, render, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { AgentAvatarSlot } from './AgentAvatarSlot'

vi.mock('@/components/PresetIconPicker', () => ({
  default: ({
    value,
    onChange,
    defaultIconUrl,
  }: {
    value?: string
    onChange?: (value: string) => void
    defaultIconUrl?: string
  }) => (
    <div>
      <span data-testid="avatar-value">{value}</span>
      <span data-testid="avatar-default">{defaultIconUrl}</span>
      <button
        type="button"
        onClick={() => onChange?.('https://km.example.com/api/preset-icon?icon=12&bg=%232563EB1A&fg=%232563EB')}
      >
        choose-preset
      </button>
    </div>
  ),
}))

describe('AgentAvatarSlot', () => {
  it('delegates the current value and change handler to the preset icon picker', () => {
    const onChange = vi.fn()
    render(<AgentAvatarSlot value="/api/preview/original.png" onChange={onChange} />)

    expect(screen.getByTestId('avatar-value')).toHaveTextContent('/api/preview/original.png')
    expect(screen.getByTestId('avatar-default').textContent).toMatch(/\/api\/images\/agent\/workbench\.png$/)

    fireEvent.click(screen.getByRole('button', { name: 'choose-preset' }))

    expect(onChange).toHaveBeenCalledWith(
      'https://km.example.com/api/preset-icon?icon=12&bg=%232563EB1A&fg=%232563EB'
    )
  })
})
