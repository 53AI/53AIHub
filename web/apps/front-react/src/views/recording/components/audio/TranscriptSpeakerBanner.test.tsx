import { fireEvent, render, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import type { TranscriptSpeakerStats } from '@/api/modules/recording/types'
import { TranscriptSpeakerBanner } from './TranscriptSpeakerBanner'

function stats(summary: string, total = 4, confirmed = 2): TranscriptSpeakerStats {
  return { total, confirmed, unconfirmed: total - confirmed, summary }
}

describe('TranscriptSpeakerBanner', () => {
  it('用后端 summary 展示「已确认 / 待关联」，并把「发言人」后的空格换成全角逗号', () => {
    render(
      <TranscriptSpeakerBanner
        speakerStats={stats('识别到4位发言人 2人已确认·2人待关联')}
        fallbackTotal={4}
      />,
    )
    expect(screen.getByText('识别到4位发言人，2人已确认·2人待关联')).toBeTruthy()
  })

  it('后端未下发统计时降级为只显示总数', () => {
    render(<TranscriptSpeakerBanner speakerStats={null} fallbackTotal={3} />)
    expect(screen.getByText('识别到 3 位发言人')).toBeTruthy()
  })

  it('不传 onOpen（只读场景）时不渲染箭头、点击无副作用', () => {
    const { container } = render(
      <TranscriptSpeakerBanner speakerStats={stats('识别到4位发言人 全部已确认')} fallbackTotal={4} />,
    )
    // people 图标 + 无箭头 = 只有 1 个 svg
    expect(container.querySelectorAll('svg').length).toBe(1)
    fireEvent.click(container.firstElementChild as HTMLElement)
  })

  it('传 onOpen 时整条可点，点击触发一次回调', () => {
    const onOpen = vi.fn()
    const { container } = render(
      <TranscriptSpeakerBanner
        speakerStats={stats('识别到4位发言人 2人已确认·2人待关联')}
        fallbackTotal={4}
        onOpen={onOpen}
      />,
    )
    // 可点时多一个右箭头
    expect(container.querySelectorAll('svg').length).toBe(2)
    fireEvent.click(screen.getByText('识别到4位发言人，2人已确认·2人待关联'))
    expect(onOpen).toHaveBeenCalledTimes(1)
  })
})
