import { afterEach, describe, expect, it, vi } from 'vitest'

type TestPort = {
  onmessage: ((event: MessageEvent<{ type: string }>) => void) | null
  postMessage: ReturnType<typeof vi.fn>
}

type TestProcessor = {
  port: TestPort
  process(inputs: Float32Array[][]): boolean
}

async function createProcessor(rate: number): Promise<TestProcessor> {
  vi.resetModules()
  const registered: { ctor?: new () => TestProcessor } = {}

  class FakeAudioWorkletProcessor {
    port: TestPort = {
      onmessage: null,
      postMessage: vi.fn(),
    }
  }

  vi.stubGlobal('AudioWorkletProcessor', FakeAudioWorkletProcessor)
  vi.stubGlobal('sampleRate', rate)
  vi.stubGlobal('registerProcessor', (_name: string, ctor: new () => TestProcessor) => {
    registered.ctor = ctor
  })

  await import('../pcm-worklet')
  const Processor = registered.ctor
  if (!Processor) throw new Error('AudioWorklet processor was not registered')
  return new Processor()
}

function sendControl(processor: TestProcessor, type: string, requestId = 1): void {
  processor.port.onmessage?.({ data: { type, requestId } } as MessageEvent<{ type: string }>)
}

afterEach(() => {
  vi.unstubAllGlobals()
  vi.resetModules()
})

describe('pcm-downsample-worklet tail handling', () => {
  it('flushes the final sub-1024 block on the 48k integer-ratio path before ack', async () => {
    const processor = await createProcessor(48000)
    processor.process([[new Float32Array(128).fill(0.25)]])

    expect(processor.port.postMessage).not.toHaveBeenCalled()
    sendControl(processor, 'flush', 7)

    const [pcm, ack] = processor.port.postMessage.mock.calls.map(([message]) => message)
    expect(pcm).toBeInstanceOf(Float32Array)
    expect(pcm).toHaveLength(42)
    expect(pcm[0]).toBeCloseTo(0.25)
    expect(ack).toEqual({ type: 'flushed', requestId: 7 })
  })

  it('flushes the interpolation accumulator and drops only the un-interpolable input tail', async () => {
    const processor = await createProcessor(44100)
    processor.process([[new Float32Array(128).fill(0.5)]])

    expect(processor.port.postMessage).not.toHaveBeenCalled()
    sendControl(processor, 'flush', 8)

    const [pcm, ack] = processor.port.postMessage.mock.calls.map(([message]) => message)
    expect(pcm).toBeInstanceOf(Float32Array)
    expect(pcm.length).toBeGreaterThan(0)
    expect(pcm.length).toBeLessThan(1024)
    expect(pcm[0]).toBeCloseTo(0.5)
    expect(ack).toEqual({ type: 'flushed', requestId: 8 })
  })

  it('flushes before pause, ignores microphone input while paused, and resumes cleanly', async () => {
    const processor = await createProcessor(48000)
    processor.process([[new Float32Array(128).fill(0.25)]])
    sendControl(processor, 'pause', 11)

    expect(processor.port.postMessage.mock.calls.at(-1)?.[0]).toEqual({ type: 'paused', requestId: 11 })
    const countAfterPause = processor.port.postMessage.mock.calls.length
    processor.process([[new Float32Array(128).fill(0.75)]])
    expect(processor.port.postMessage).toHaveBeenCalledTimes(countAfterPause)

    sendControl(processor, 'resume')
    expect(processor.port.postMessage.mock.calls.at(-1)?.[0]).toEqual({ type: 'resumed' })
    processor.process([[new Float32Array(128).fill(0.75)]])
    sendControl(processor, 'flush', 12)

    const lastPcm = processor.port.postMessage.mock.calls.at(-2)?.[0]
    expect(lastPcm).toBeInstanceOf(Float32Array)
    expect(lastPcm[0]).toBeCloseTo(0.75)
    expect(processor.port.postMessage.mock.calls.at(-1)?.[0]).toEqual({ type: 'flushed', requestId: 12 })
  })
})
