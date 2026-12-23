import type { ClientTranscriptPayload, ClientTranscriptSentence } from '@/api/modules/recording/types'

const MAX_SENTENCES = 5000
const MAX_PAYLOAD_BYTES = 4 * 1024 * 1024
const MAX_DURATION_MS = 8 * 60 * 60 * 1000
const MAX_TEXT_BYTES = 4096
const MAX_SPEAKER_ID = 128

export function buildClientTranscriptPayload(
  sentences: readonly ClientTranscriptSentence[] | undefined,
): ClientTranscriptPayload | undefined {
  if (!sentences?.length || sentences.length > MAX_SENTENCES) return undefined

  const encoder = new TextEncoder()
  // 逐句过滤而非整包判废：尾句零长度等局部缺陷不应连带此前所有合法候选一起作废。
  // 这与移动端 toClientTranscriptPayload() 的行为对齐（按句剔除 endTime<=beginTime）。
  const valid: ClientTranscriptSentence[] = []
  for (const sentence of sentences) {
    if (
      !Number.isInteger(sentence.begin_time) ||
      !Number.isInteger(sentence.end_time) ||
      sentence.begin_time < 0 ||
      sentence.end_time <= sentence.begin_time ||
      sentence.end_time > MAX_DURATION_MS ||
      !Number.isInteger(sentence.speaker_id) ||
      sentence.speaker_id < 0 ||
      sentence.speaker_id > MAX_SPEAKER_ID ||
      !sentence.text.trim() ||
      encoder.encode(sentence.text).byteLength > MAX_TEXT_BYTES
    ) {
      continue
    }
    valid.push(sentence)
  }
  if (!valid.length) return undefined

  const payload: ClientTranscriptPayload = {
    transcripts: [{ sentences: valid }],
  }
  return encoder.encode(JSON.stringify(payload)).byteLength <= MAX_PAYLOAD_BYTES ? payload : undefined
}
