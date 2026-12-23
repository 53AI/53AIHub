import { render, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import type { TranscriptItem } from '../../hooks/useFileParse'
import { TranscriptPanel } from './TranscriptPanel'

vi.mock('@km/shared-components-react', () => ({
  SvgIcon: () => <svg data-testid="svg-icon" />,
}))

const item: TranscriptItem = {
  id: 'line-1',
  speaker: '说话人1',
  speakerNum: 1,
  time: '00:00',
  content: '本地识别的文字',
  seconds: 0,
}

function renderPanel(transcriptionSource?: string | null) {
  return render(
    <TranscriptPanel
      transcriptList={[item]}
      currentTranscriptId="line-1"
      onTranscriptClick={() => {}}
      noVoiceModel={false}
      stages={{ transcription: { status: 'completed', updated_at: 0 } }}
      showTranscriptPending={false}
      initialLoadDone
      generating={false}
      transcriptionSource={transcriptionSource}
    />,
  )
}

describe('TranscriptPanel 临时候选标记', () => {
  it('client_provisional 时展示本地候选提示', () => {
    renderPanel('client_provisional')
    expect(screen.getByText(/设备本地识别的临时文字稿/)).toBeTruthy()
  })

  it('server_asr 正式结果不展示临时提示', () => {
    renderPanel('server_asr')
    expect(screen.queryByText(/设备本地识别的临时文字稿/)).toBeNull()
  })

  it('client_fallback 兜底正式结果不展示临时提示', () => {
    renderPanel('client_fallback')
    expect(screen.queryByText(/设备本地识别的临时文字稿/)).toBeNull()
  })
})
