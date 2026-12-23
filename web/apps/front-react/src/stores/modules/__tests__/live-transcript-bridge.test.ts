const idbMocks = vi.hoisted(() => ({
  getDraft: vi.fn(),
  addTranscriptSentence: vi.fn(),
}))

vi.mock('@/services/recording-idb', () => ({
  recordingIdbService: {
    getDraft: idbMocks.getDraft,
    addTranscriptSentence: idbMocks.addTranscriptSentence,
  },
}))

import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { RecordingBridge } from '@/services/recording-bridge'
import { registerLiveTranscriptHandlers, useLiveTranscriptStore } from '../live-transcript'

type Handler = (...args: unknown[]) => unknown

class FakeBridge {
  private handlers = new Map<string, Set<Handler>>()

  on(event: string, handler: Handler): () => void {
    const handlers = this.handlers.get(event) ?? new Set<Handler>()
    handlers.add(handler)
    this.handlers.set(event, handlers)
    return () => handlers.delete(handler)
  }

  getRecordingInfo() {
    return { jobId: 'job-1' }
  }

  getRecordingBaseOffsetMs() {
    return 5000
  }

  async emit(event: string, ...args: unknown[]) {
    await Promise.all([...(this.handlers.get(event) ?? [])].map((handler) => handler(...args)))
  }
}

describe('registerLiveTranscriptHandlers', () => {
  const actions = {
    attach: vi.fn(),
    detach: vi.fn(),
    pause: vi.fn(),
    resume: vi.fn(),
  }

  beforeEach(async () => {
    vi.clearAllMocks()
    idbMocks.getDraft.mockResolvedValue({
      clientTranscriptSentences: [
        { begin_time: 1000, end_time: 2200, text: 'earlier sentence', speaker_id: 2 },
      ],
    })
    idbMocks.addTranscriptSentence.mockResolvedValue(undefined)
    useLiveTranscriptStore.setState(actions as any)
    await useLiveTranscriptStore.getState().setRecordingId(null)
  })
  it('restores saved transcript and pauses/resumes the ASR sidecar with the bridge', async () => {
    const bridge = new FakeBridge()
    const stream = { id: 'mic-stream' } as MediaStream
    const setRecordingId = vi.spyOn(useLiveTranscriptStore.getState(), 'setRecordingId')
    const off = registerLiveTranscriptHandlers(bridge as unknown as RecordingBridge)

    await bridge.emit('pcmTap', stream)
    await bridge.emit('paused')
    await bridge.emit('resumed')
    await bridge.emit('stopped')

    expect(setRecordingId).toHaveBeenCalledWith('job-1', 5000)
    expect(idbMocks.getDraft).toHaveBeenCalledWith('job-1')
    expect(actions.attach).toHaveBeenCalledWith(stream)
    expect(actions.pause).toHaveBeenCalledOnce()
    expect(actions.resume).toHaveBeenCalledOnce()
    expect(actions.detach).toHaveBeenCalledOnce()
    expect(useLiveTranscriptStore.getState().lines).toEqual([
      { id: 1, speaker: 2, startSec: 1, text: 'earlier sentence' },
    ])

    off()
    await bridge.emit('paused')
    expect(actions.pause).toHaveBeenCalledOnce()
  })
})
