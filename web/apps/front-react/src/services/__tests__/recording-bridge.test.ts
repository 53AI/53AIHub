import { beforeEach, describe, expect, it, vi } from 'vitest'

const mocks = vi.hoisted(() => ({
  getById: vi.fn(),
  getFfmpegHealth: vi.fn(),
  getMissingSegments: vi.fn(),
  uploadSegment: vi.fn(),
  getDraft: vi.fn(),
  removeChunk: vi.fn(),
  clearChunks: vi.fn(),
  deleteDraft: vi.fn(),
  updateStatus: vi.fn(),
  updateState: vi.fn(),
}))

vi.mock('@/api/modules/recording', () => ({
  recordingApi: {
    getById: mocks.getById,
    getFfmpegHealth: mocks.getFfmpegHealth,
    getMissingSegments: mocks.getMissingSegments,
    uploadSegment: mocks.uploadSegment,
    updateState: mocks.updateState,
  },
}))

vi.mock('@/services/recording-idb', () => ({
  recordingIdbService: {
    getDraft: mocks.getDraft,
    removeChunk: mocks.removeChunk,
    clearChunks: mocks.clearChunks,
    deleteDraft: mocks.deleteDraft,
    updateStatus: mocks.updateStatus,
  },
}))

import { RecordingBridge } from '../recording-bridge'

describe('RecordingBridge.prepareFinalizeFromLocalDraft', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mocks.getById.mockResolvedValue({
      id: 'job-1',
      status: 'paused',
      recovery_error: '',
      recovery_state: 'ready',
      uploaded_segment_count: 1,
      uploaded_recorded_ms: 3000,
      upload_interval_ms: 3000,
    })
    mocks.getFfmpegHealth.mockResolvedValue({ available: true })
    mocks.getMissingSegments.mockResolvedValue({ missing_segments: [] })
    mocks.uploadSegment.mockResolvedValue({})
    mocks.updateState.mockResolvedValue(undefined)
    mocks.updateStatus.mockResolvedValue(undefined)
    mocks.deleteDraft.mockResolvedValue(undefined)
    mocks.removeChunk.mockImplementation(async (_jobId: string, index: number) => {
      const draft = await mocks.getDraft.mock.results[0]?.value
      if (draft?.chunks) {
        draft.chunks = draft.chunks.filter((chunk: { index: number }) => chunk.index !== index)
      }
    })
    mocks.clearChunks.mockImplementation(async (jobId: string) => {
      const draft = await mocks.getDraft.mock.results[0]?.value
      if (draft?.chunks) draft.chunks = []
    })
  })

  it('uploads unacknowledged chunks and then repairs server-reported gaps without reopening the microphone', async () => {
    const chunks = [
      { index: 0, data: new ArrayBuffer(4), durationMs: 3000, startOffsetMs: 0, endOffsetMs: 3000 },
      { index: 1, data: new ArrayBuffer(4), durationMs: 3000, startOffsetMs: 3000, endOffsetMs: 6000 },
    ]
    const draft = { chunks, clientTranscriptSentences: [{ begin_time: 0, end_time: 1000, text: 'hello', speaker_id: 0 }] }
    mocks.getDraft.mockResolvedValue(draft)
    mocks.getMissingSegments
      .mockResolvedValueOnce({ missing_segments: [0] })
      .mockResolvedValueOnce({ missing_segments: [] })

    await new RecordingBridge().prepareFinalizeFromLocalDraft('job-1')
    expect(mocks.uploadSegment).toHaveBeenCalledTimes(2)
    expect(mocks.uploadSegment.mock.calls.map((call) => call[0].segment_index)).toEqual([1, 0])
    expect(mocks.removeChunk).toHaveBeenCalledWith('job-1', 1)
    expect(mocks.removeChunk).toHaveBeenCalledWith('job-1', 0)
    expect(mocks.clearChunks).toHaveBeenCalledWith('job-1')
    expect(draft.clientTranscriptSentences).toHaveLength(1)
  })

  it('does not clear local chunks when the server still reports a segment that is unavailable locally', async () => {
    mocks.getDraft.mockResolvedValue(null)
    mocks.getMissingSegments.mockResolvedValue({ missing_segments: [5] })

    await expect(new RecordingBridge().prepareFinalizeFromLocalDraft('job-1')).rejects.toThrow('分段 5 数据丢失')
    expect(mocks.clearChunks).not.toHaveBeenCalled()
  })

  it('does not upload chunks again when the server is already finalizing', async () => {
    mocks.getById.mockResolvedValue({ id: 'job-1', status: 'finalizing' })

    await new RecordingBridge().prepareFinalizeFromLocalDraft('job-1')
    expect(mocks.getDraft).not.toHaveBeenCalled()
    expect(mocks.uploadSegment).not.toHaveBeenCalled()
  })

  it('emits pause and resume events for the local ASR subscriber', () => {
    const bridge = new RecordingBridge()
    let recorderState: 'recording' | 'paused' = 'recording'
    const recorder = {
      get state() { return recorderState },
      requestData: vi.fn(),
      pause: vi.fn(() => { recorderState = 'paused' }),
      resume: vi.fn(() => { recorderState = 'recording' }),
    }
    ;(bridge as any).mediaRecorder = recorder
    ;(bridge as any).stopDurationTimer = vi.fn()
    ;(bridge as any).startDurationTimer = vi.fn()
    ;(bridge as any).stopHeartbeat = vi.fn()
    ;(bridge as any).startHeartbeat = vi.fn()
    const paused = vi.fn()
    const resumed = vi.fn()
    bridge.on('paused', paused)
    bridge.on('resumed', resumed)

    bridge.pause()
    bridge.resume()

    expect(paused).toHaveBeenCalledOnce()
    expect(resumed).toHaveBeenCalledOnce()
  })

  it('keeps the local draft until the store observes completed finalization', async () => {
    const bridge = new RecordingBridge()
    const recorder = {
      state: 'recording',
      stop: vi.fn(function (this: { onstop?: () => void }) { this.onstop?.() }),
    }
    const track = { stop: vi.fn() }
    ;(bridge as any).mediaRecorder = recorder
    ;(bridge as any).mediaStream = { getTracks: () => [track] }
    ;(bridge as any).recordingInfo = { jobId: 'job-1' }
    ;(bridge as any).prepareFinalizeFromLocalDraft = vi.fn().mockResolvedValue(undefined)
    ;(bridge as any).callFinalize = vi.fn().mockResolvedValue(undefined)
    ;(bridge as any).resetState = vi.fn()

    await bridge.finish(async () => undefined)

    expect(track.stop).toHaveBeenCalledOnce()
    expect(mocks.deleteDraft).not.toHaveBeenCalled()
  })
})
