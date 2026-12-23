import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { forwardRef } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { Record } from './Record'

const mocks = vi.hoisted(() => ({
  getMessageList: vi.fn(),
  getMessageStats: vi.fn(),
  fetchInternalUsers: vi.fn(),
}))

vi.mock('@/locales', () => ({
  t: (key: string) => key,
}))
vi.mock('@/api/modules/record', () => ({
  default: {
    getMessageList: mocks.getMessageList,
    getMessageStats: mocks.getMessageStats,
  },
}))
vi.mock('@/api/modules/record/index', () => ({
  default: {
    getMessageList: mocks.getMessageList,
    getMessageStats: mocks.getMessageStats,
  },
}))
vi.mock('@/api/modules/user', () => {
  const userApi = { fetch_internal_user: mocks.fetchInternalUsers }
  return { default: userApi, userApi }
})
vi.mock('@/components/Filter/Asker', () => ({
  default: () => <button type="button">mock-select-asker</button>,
}))
vi.mock('@/components/Filter/date-range', () => ({
  DateRangeFilter: () => null,
  default: () => null,
}))
vi.mock('@km/shared-components-react', () => ({
  SvgIcon: () => null,
  Search: () => <input aria-label="mock-search" />,
  IconAction: () => null,
}))
vi.mock('@/views/search/components/detail', () => ({
  default: forwardRef(() => null),
}))

describe('AI search record web search statistic', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mocks.getMessageList.mockResolvedValue({ messages: [], total: 0 })
    mocks.getMessageStats.mockResolvedValue({
      total_questions: 0,
      no_search_results: 0,
      quick_answers: 0,
      deep_thinking: 0,
      web_search_count: 42,
      conversations: 0,
      total_tokens: 0,
      avg_duration_ms: 0,
    })
    mocks.fetchInternalUsers.mockResolvedValue({ list: [] })
  })

  it('shows the web search usage count from message stats', async () => {
    render(<Record agentId="agent-a" />)

    expect(await screen.findByText('42')).toBeInTheDocument()
    expect(screen.getByText('search-record.web_search_count')).toBeInTheDocument()
  })

  it('filters the detail list by web knowledge type when the card is clicked', async () => {
    render(<Record agentId="agent-a" />)

    fireEvent.click(await screen.findByText('search-record.web_search_count'))

    await waitFor(() => {
      expect(mocks.getMessageList).toHaveBeenLastCalledWith(
        expect.objectContaining({ knowledge_type: 2 }),
      )
    })
  })
})
