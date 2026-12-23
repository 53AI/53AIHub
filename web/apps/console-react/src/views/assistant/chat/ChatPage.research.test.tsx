import { render, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'

const mocks = vi.hoisted(() => ({
  searchParams: new URLSearchParams('usage=6&from=recording'),
}))

vi.mock('react-router-dom', () => ({
  useNavigate: () => vi.fn(),
  useSearchParams: () => [mocks.searchParams],
}))
vi.mock('@/locales', () => ({ t: (key: string) => key }))
vi.mock('@/components/PageLayout', () => ({
  PageLayoutContent: ({ header, children }: any) => (
    <div><h1>{header?.title}</h1>{children}</div>
  ),
  PageLayoutTabs: ({ tabs }: any) => (
    <div>{tabs?.map((tab: any) => <div key={tab.key}>{tab.children}</div>)}</div>
  ),
}))
vi.mock('@km/shared-components-react', () => ({ SafeImage: () => <img alt="" /> }))
vi.mock('antd', () => ({
  Spin: ({ children }: any) => <div>{children}</div>,
  Switch: () => <input type="checkbox" readOnly />,
}))
vi.mock('./Setting', () => ({ default: () => null, ChatSetting: () => null }))
vi.mock('./Feedback', () => ({ default: () => null }))
vi.mock('./Statistic', () => ({ default: () => null }))

import { ChatPage } from './index'

describe('ChatPage 定时研究智能体标题', () => {
  it('usage=6 时展示「定时研究智能体」而非「文档助手」', () => {
    render(<ChatPage />)
    expect(screen.queryByText('module.document_assistant')).toBeNull()
    expect(screen.getByText('module.research_assistant')).toBeTruthy()
  })
})
