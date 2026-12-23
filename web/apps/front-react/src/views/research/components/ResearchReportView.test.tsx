import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import type { ResearchReportDetail } from '@/api/modules/research'
import { ResearchReportView } from './ResearchReportView'

describe('ResearchReportView', () => {
  it('renders available report sections and source links', () => {
    const detail = {
      report: { executive_summary: 'Latest conclusion', report_markdown: '' },
      events: [
        { event_key: 'fact', fact_status: 'verified', fact_summary: 'Verified detail', source_ids: ['s1'] },
        { event_key: 'inference', fact_status: 'inference', fact_summary: 'Inference detail', source_ids: [] },
      ],
      evidence: [{ evidence_id: 'e1', source_id: 's1', title: 'Source', url: 'https://example.com' }],
      notification_recommendation: { reason: 'Suggested action' },
    } as unknown as ResearchReportDetail

    render(<ResearchReportView detail={detail} />)

    expect(screen.getByText('Latest conclusion')).toBeTruthy()
    expect(screen.getByText('Verified detail')).toBeTruthy()
    expect(screen.getByText('Inference detail')).toBeTruthy()
    expect(screen.getByText('Suggested action')).toBeTruthy()
    expect(screen.getByRole('link', { name: 'Source' }).getAttribute('href')).toBe('https://example.com')
  })
})
