import { fireEvent, render, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'

vi.mock('@/locales', () => ({ t: (key: string) => key }))

import type { ResearchPendingAction } from '@/api/modules/research'
import { ResearchPendingActionsCard } from './ResearchPendingActionsCard'

const action = (overrides: Partial<ResearchPendingAction> = {}): ResearchPendingAction => ({
  action_id: 'pa-1',
  category: 'deep_dive',
  text: '建议内部跟进一次，做 2 天验证 spike',
  confidence: 'high',
  expires_at: Date.now() + 7 * 86400000,
  ...overrides
})

describe('ResearchPendingActionsCard', () => {
  it('renders nothing when there are no pending actions', () => {
    const { container } = render(
      <ResearchPendingActionsCard actions={[]} onConfirm={vi.fn()} onIgnore={vi.fn()} />
    )
    expect(container.firstChild).toBeNull()
  })

  it('shows each pending action with confirm and ignore controls', () => {
    render(
      <ResearchPendingActionsCard actions={[action()]} onConfirm={vi.fn()} onIgnore={vi.fn()} />
    )
    expect(screen.getByText('建议内部跟进一次，做 2 天验证 spike')).toBeTruthy()
    expect(screen.getByTestId('pending-confirm-pa-1')).toBeTruthy()
    expect(screen.getByTestId('pending-ignore-pa-1')).toBeTruthy()
  })

  it('calls confirm and ignore with the action id', () => {
    const onConfirm = vi.fn()
    const onIgnore = vi.fn()
    render(
      <ResearchPendingActionsCard
        actions={[action(), action({ action_id: 'pa-2', category: 'verify' })]}
        onConfirm={onConfirm}
        onIgnore={onIgnore}
      />
    )
    fireEvent.click(screen.getByTestId('pending-confirm-pa-1'))
    expect(onConfirm).toHaveBeenCalledWith('pa-1')
    fireEvent.click(screen.getByTestId('pending-ignore-pa-2'))
    expect(onIgnore).toHaveBeenCalledWith('pa-2')
  })

  it('disables controls while busy', () => {
    render(
      <ResearchPendingActionsCard
        actions={[action()]}
        onConfirm={vi.fn()}
        onIgnore={vi.fn()}
        busy
      />
    )
    expect((screen.getByTestId('pending-confirm-pa-1') as HTMLButtonElement).disabled).toBe(true)
  })
})
