import { describe, expect, it } from 'vitest'
import { buildClientTranscriptPayload } from '../client-transcript'

describe('buildClientTranscriptPayload', () => {
  const valid = [{ begin_time: 0, end_time: 1200, text: 'hello', speaker_id: 1 }]

  it('builds the server-compatible fallback envelope', () => {
    expect(buildClientTranscriptPayload(valid)).toEqual({
      transcripts: [{ sentences: valid }],
    })
  })

  it('omits invalid candidates', () => {
    expect(buildClientTranscriptPayload([])).toBeUndefined()
    expect(buildClientTranscriptPayload([{ begin_time: 10, end_time: 10, text: 'x', speaker_id: 0 }])).toBeUndefined()
    expect(buildClientTranscriptPayload([{ begin_time: 0, end_time: 10, text: ' ', speaker_id: 0 }])).toBeUndefined()
    expect(buildClientTranscriptPayload([{ begin_time: 0, end_time: 10, text: 'x', speaker_id: 129 }])).toBeUndefined()
  })

  it('filters out only the invalid sentence instead of discarding the whole envelope', () => {
    // C1 回归：flush 产生的零长度尾句不应让此前所有合法句子一起作废。
    const zeroLengthTail = { begin_time: 2000, end_time: 2000, text: '尾句', speaker_id: 0 }
    expect(buildClientTranscriptPayload([...valid, zeroLengthTail])).toEqual({
      transcripts: [{ sentences: valid }],
    })
    // 多种局部缺陷都按句剔除，合法句保留。
    expect(
      buildClientTranscriptPayload([
        valid[0],
        { begin_time: 10, end_time: 10, text: 'x', speaker_id: 0 },
        { begin_time: 20, end_time: 30, text: 'x', speaker_id: 200 },
      ]),
    ).toEqual({ transcripts: [{ sentences: valid }] })
  })

  it('omits candidates exceeding count or UTF-8 text limits', () => {
    const tooMany = Array.from({ length: 5001 }, (_, index) => ({
      begin_time: index,
      end_time: index + 1,
      text: 'x',
      speaker_id: 0,
    }))
    expect(buildClientTranscriptPayload(tooMany)).toBeUndefined()
    expect(buildClientTranscriptPayload([{ begin_time: 0, end_time: 10, text: '中'.repeat(1366), speaker_id: 0 }])).toBeUndefined()
  })

  it('keeps valid sentences when only some exceed the UTF-8 text limit', () => {
    // 逐句过滤后，超长句被剔除、合法句保留（不再整包作废）。
    const tooLong = { begin_time: 20, end_time: 30, text: '中'.repeat(1366), speaker_id: 0 }
    expect(buildClientTranscriptPayload([valid[0], tooLong])).toEqual({
      transcripts: [{ sentences: valid }],
    })
  })
})
