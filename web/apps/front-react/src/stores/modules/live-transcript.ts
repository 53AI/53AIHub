/**
 * 录音实时转写 store（端侧，音频不出设备）。
 *
 * 架构对齐移动端 KM-Record 的「第三个订阅者」模式（asr-technical-options.md §6.2）：
 *   订阅1 MediaRecorder → 云端分段上传（recording-bridge，不动）
 *   订阅2 本 store ← bridge 'pcmTap' 事件（同一麦克风流并行消费）
 *     → AudioContext(48k) + AudioWorklet(降采样 16k)
 *     → sherpa-worker（public/asr/sherpa-worker.js，配置驱动）：
 *       silero-vad 切句 → zipformer 流式 / paraformer 整句推理 + wespeaker 声纹
 *     → lines / partial / latestLine → RecordingFloat 渲染
 *
 * 降级红线（对齐移动端 §6.5）：ASR 任何失败（模型未加载/加载失败/推理错误）
 * 只影响转写展示，永不阻断录音主流程。
 *
 * 开关：localStorage `km-live-transcript-disabled=1` 可关闭（默认开启）；
 * 模型首次下载（zipformer 24MB / paraformer 232MB，OSS），文件由 sherpa-worker.js 按
 * 「版本|完整URL」缓存进 IndexedDB，刷新后直接读本地秒开；缓存不可用时静默回退网络。
 */

import { create } from 'zustand'
import type { RecordingBridge } from '@/services/recording-bridge'
import { recordingIdbService } from '@/services/recording-idb'
import type { ClientTranscriptSentence } from '@/api/modules/recording/types'
import { asr_models_base_url, getPublicPath } from '@/utils/config'
import workletUrl from '@/services/live-transcript/pcm-worklet.ts?worker&url'
const DISABLED_KEY = 'km-live-transcript-disabled'
/** 手动档位覆盖（调试/用户自救：如核显 WebGPU 驱动有数值问题时强制 cpu 档） */
const TIER_OVERRIDE_KEY = 'km-live-transcript-tier'

export type LiveTranscriptStatus = 'idle' | 'loading' | 'running' | 'failed'

export type LiveTranscriptLine = {
  id: number
  speaker: number
  startSec: number
  text: string
}

/** sherpa worker 消息协议（public/asr/sherpa-worker.js，纯 JS 无类型，此处单源定义）
 *  配置驱动三模型（zipformer/paraformer/sensevoice）共用同一协议 */
type WorkerOut =
  | { type: 'status'; stage: 'loading' | 'ready' | 'error'; detail: string }
  | { type: 'vad'; speaking: boolean }
  | { type: 'partial'; text: string }
  /** 句推理耗时上报（首句 first=true：cpu-strong 实测超时降级 cpu-weak） */
  | { type: 'infer'; sec: number; audioSec: number; first: boolean }
  /** native-strong 档：worker VAD 切句后 PCM 回传（transferable），主线程走 IPC 推理 */
  | { type: 'native-sentence'; pcm: Float32Array; speaker: number; similarity: number; startSec: number; endSec: number }
  | { type: 'sentence'; speaker: number; startSec: number; endSec: number; text: string; similarity: number }
  | { type: 'flushed' }

type LiveTranscriptState = {
  status: LiveTranscriptStatus
  statusDetail: string
  speaking: boolean
  lines: LiveTranscriptLine[]
  /** zipformer 流式档：当前句未定稿文本（边说边出，定稿进 lines 后清空） */
  partial: string
  /** 模型是否已就绪（跨录音会话复用，避免重复下载） */
  modelReady: boolean
  /** 当前档位（页面加载即判定，不必等录音；实测降级时更新） */
  tier: AsrTier
}

type LiveTranscriptActions = {
  attach: (stream: MediaStream) => Promise<void>
  detach: () => void
  setRecordingId: (recordingId: string | null, baseOffsetMs?: number) => Promise<void>
  flush: () => Promise<ClientTranscriptSentence[]>
  pause: () => Promise<void>
  resume: () => void
  preload: () => void
  isEnabled: () => boolean
}

/**
 * 在 recording store 的 registerBridgeHandlers 里调用（bridge 每次录音都是新实例，
 * 不能模块级订阅）。返回解绑函数。
 */
export function registerLiveTranscriptHandlers(bridge: RecordingBridge): () => void {
  const offTap = bridge.on('pcmTap', (stream: MediaStream) => {
    console.info('[live-transcript] ② pcmTap 收到流:', stream.id)
    const recordingId = bridge.getRecordingInfo()?.jobId
    const baseOffsetMs = bridge.getRecordingBaseOffsetMs()
    void (async () => {
      if (recordingId) {
        await useLiveTranscriptStore.getState().setRecordingId(recordingId, baseOffsetMs)
      }
      await useLiveTranscriptStore.getState().attach(stream)
    })()
  })
  // MediaRecorder.pause() 不会停止麦克风 MediaStream；必须显式暂停旁路。
  const offPaused = bridge.on('paused', () => {
    void useLiveTranscriptStore.getState().pause()
  })
  const offResumed = bridge.on('resumed', () => {
    useLiveTranscriptStore.getState().resume()
  })
  const offStopped = bridge.on('stopped', () => {
    useLiveTranscriptStore.getState().detach()
  })
  const offInterrupted = bridge.on('interrupted', () => {
    useLiveTranscriptStore.getState().detach()
  })
  return () => {
    offTap()
    offPaused()
    offResumed()
    offStopped()
    offInterrupted()
  }
}
// ============ 模块级单例资源（不进 React 状态） ============

let worker: Worker | null = null
let audioCtx: AudioContext | null = null
let workletNode: AudioWorkletNode | null = null
let lineId = 0
let modelReady = false
let loading = false
let currentStream: MediaStream | null = null
let activeRecordingId: string | null = null
let transcriptBaseOffsetMs = 0
let transcriptRestorePromise: Promise<void> = Promise.resolve()
let transcriptWriteQueue: Promise<void> = Promise.resolve()
let nativeQueue: Promise<void> = Promise.resolve()
let flushResolver: (() => void) | null = null
let workletControlResolver: ((ack: string, requestId?: number) => void) | null = null
let workletControlSequence = 0
let capturePaused = false
let pausePromise: Promise<void> | null = null
let asrProgressSubscribed = false
const isDisabled = (): boolean => {
  try {
    return localStorage.getItem(DISABLED_KEY) === '1'
  } catch {
    return false
  }
}

function waitForWorkerFlush(w: Worker, type: 'flush' | 'pause'): Promise<void> {
  return new Promise<void>((resolve) => {
    flushResolver?.()
    let timer: number | undefined
    const done = () => {
      if (timer !== undefined) window.clearTimeout(timer)
      if (flushResolver === done) flushResolver = null
      resolve()
    }
    flushResolver = done
    timer = window.setTimeout(done, 8000)
    w.postMessage({ type })
  })
}

function waitForWorkletControl(
  node: AudioWorkletNode,
  command: 'flush' | 'pause',
  expectedAck: 'flushed' | 'paused',
): Promise<boolean> {
  return new Promise<boolean>((resolve) => {
    workletControlResolver?.('superseded')
    const requestId = ++workletControlSequence
    let timer: number | undefined
    const done = (ack: string, ackRequestId?: number) => {
      // AudioWorklet 的旧 ack 可能在 timeout / 快速 pause-resume 后才到达，
      // 不能让它误完成下一次 flush/pause 屏障。
      if (ack !== 'superseded' && ackRequestId !== requestId) return
      if (timer !== undefined) window.clearTimeout(timer)
      if (workletControlResolver === done) workletControlResolver = null
      resolve(ack === expectedAck)
    }
    workletControlResolver = done
    timer = window.setTimeout(() => done('timeout', requestId), 2000)
    node.port.postMessage({ type: command, requestId })
  })
}

const handleWorkerMessage = (e: MessageEvent<WorkerOut>): void => {
  const msg = e.data
  if (msg.type === 'status') {
    console.info(`[live-transcript] worker 状态: ${msg.stage} — ${msg.detail}`)
    if (msg.stage === 'ready') {
      modelReady = true
      loading = false
      useLiveTranscriptStore.setState((s) =>
        s.status === 'failed'
          ? { modelReady: true }
          : { status: 'running', statusDetail: msg.detail, modelReady: true },
      )
    } else if (msg.stage === 'loading') {
      useLiveTranscriptStore.setState((s) =>
        s.status === 'failed' ? { statusDetail: msg.detail } : { status: 'loading', statusDetail: msg.detail },
      )
    } else if (msg.stage === 'error') {
      loading = false
      useLiveTranscriptStore.setState({ status: 'failed', statusDetail: msg.detail })
    }
  } else if (msg.type === 'vad') {
    useLiveTranscriptStore.setState({ speaking: msg.speaking })
  } else if (msg.type === 'partial') {
    useLiveTranscriptStore.setState({ partial: msg.text })
  } else if (msg.type === 'infer') {
    if (msg.first && msg.sec > 3 && useLiveTranscriptStore.getState().tier === 'cpu-strong') {
      console.warn(`[live-transcript] paraformer 首句推理 ${msg.sec.toFixed(1)}s 超阈值（3s），CPU 算力不足，自动降级 cpu-weak（zipformer 流式）`)
      downgradeToCpu('cpu-weak')
    }
  } else if (msg.type === 'native-sentence') {
    transcribeViaDesktop(msg)
  } else if (msg.type === 'sentence') {
    lineId += 1
    const line: LiveTranscriptLine = {
      id: lineId,
      speaker: msg.speaker,
      startSec: msg.startSec + transcriptBaseOffsetMs / 1000,
      text: msg.text,
    }
    const { lines } = useLiveTranscriptStore.getState()
    const next = lines.length >= 500 ? [...lines.slice(-499), line] : [...lines, line]
    useLiveTranscriptStore.setState({ lines: next, partial: '' })
    persistFinalSentence(msg.startSec, msg.endSec, msg.text, msg.speaker)
  } else if (msg.type === 'flushed') {
    flushResolver?.()
    flushResolver = null
  }
}
function persistFinalSentence(startSec: number, endSec: number, text: string, speaker: number): void {
  if (!activeRecordingId || !text.trim()) return
  const offsetMs = transcriptBaseOffsetMs
  const sentence: ClientTranscriptSentence = {
    begin_time: Math.max(0, Math.round(startSec * 1000 + offsetMs)),
    end_time: Math.max(0, Math.round(endSec * 1000 + offsetMs)),
    text: text.trim(),
    speaker_id: Math.trunc(speaker),
  }
  const recordingId = activeRecordingId
  transcriptWriteQueue = transcriptWriteQueue
    .then(() => recordingIdbService.addTranscriptSentence(recordingId, sentence))
    .catch((error) => console.warn('[live-transcript] 持久化候选转写失败（录音不受影响）:', error))
}
let nativeInferReported = false

function transcribeViaDesktop(msg: Extract<WorkerOut, { type: 'native-sentence' }>): void {
  const desktop =
    typeof window !== 'undefined'
      ? (window as { erhaoDesktop?: ErhaoDesktopLike }).erhaoDesktop
      : undefined
  if (!desktop?.asrTranscribe) {
    console.warn('[live-transcript] native 档无 asrTranscribe 桥，降级 cpu-strong')
    downgradeToCpu('cpu-strong')
    return
  }
  const transcribe = desktop.asrTranscribe
  nativeQueue = nativeQueue
    .then(async () => {
      const t0 = performance.now()
      const r = await transcribe(msg.pcm)
      const sec = (performance.now() - t0) / 1000
      if (!nativeInferReported) {
        nativeInferReported = true
        console.info(`[live-transcript] Qwen3-ASR 首句推理 ${sec.toFixed(1)}s（音频 ${msg.endSec - msg.startSec}s）`)
        if (sec > 5) {
          console.warn(`[live-transcript] Qwen3-ASR 首句推理 ${sec.toFixed(1)}s 超阈值（5s），降级 cpu-strong（paraformer）`)
          downgradeToCpu('cpu-strong')
          return
        }
      }
      const text = (r.text ?? '').trim()
      // 与 'sentence' 分支一致地递增行号：native 档此前恒用同一个 lineId，
      // 连续句子 React key 重复会让悬浮条/转写列表渲染错乱。
      lineId += 1
      const line: LiveTranscriptLine = {
        id: lineId,
        speaker: msg.speaker,
        startSec: msg.startSec + transcriptBaseOffsetMs / 1000,
        text,
      }
      persistFinalSentence(msg.startSec, msg.endSec, text, msg.speaker)
      const { lines } = useLiveTranscriptStore.getState()
      const next = lines.length >= 500 ? [...lines.slice(-499), line] : [...lines, line]
      useLiveTranscriptStore.setState({ lines: next, partial: '' })
    })
    .catch((err) => {
      console.warn('[live-transcript] Qwen3-ASR 推理失败，降级 cpu-strong:', err)
      downgradeToCpu('cpu-strong')
    })
}

async function ensureWorker(): Promise<Worker> {
  if (worker) return worker
  // sherpa 系统一 worker（配置驱动，见 public/asr/sherpa-worker.js）：
  // 经典 worker（importScripts 加载 UMD 引擎），load 时按档位传模型 key
  worker = new Worker(`${getPublicPath('asr')}/sherpa-worker.js`)
  worker.onmessage = (e: MessageEvent<WorkerOut>) => handleWorkerMessage(e)
  return worker
}

/** 档位缓存：检测有开销，attach/preload 共用一次结果；同步到 store.tier 供 UI 展示 */
let tierCache: AsrTier | null = null
async function ensureTier(): Promise<AsrTier> {
  if (tierCache) return tierCache
  tierCache = await pickTier()
  useLiveTranscriptStore.setState({ tier: tierCache })
  return tierCache
}

/** 实测不达标 → 降级并重接流（tier 指定目标档）：
 *  换对应 worker 重新加载，录音中已说的话丢失（降级前无产出），
 *  之后实时恢复。降级决策缓存到 tierCache，本次会话不再回高档。 */
function downgradeToCpu(tier: 'cpu-strong' | 'cpu-weak'): void {
  try {
    worker?.terminate()
  } catch {
    // terminate 失败忽略（worker 可能已退出）
  }
  worker = null
  modelReady = false
  loading = false
  tierCache = tier
  useLiveTranscriptStore.setState({ tier })
  if (currentStream) {
    void useLiveTranscriptStore.getState().attach(currentStream)
  } else {
    // 无流（预加载阶段发现）：下次录音生效
    useLiveTranscriptStore.setState({ status: 'idle', statusDetail: '' })
  }
}

async function ensureModel(w: Worker, tier: AsrTier): Promise<void> {
  if (modelReady || loading) return
  loading = true
  useLiveTranscriptStore.setState({ status: 'loading', statusDetail: '加载转写模型…' })
  // 模型同源自托管（public/models/，对齐 loadLib 模式）；worker 内无 window，主线程算好路径传入
  // 模型基址：同源 public 或 CDN（window.asr_models_base_url / VITE_ASR_MODELS_BASE_URL 可覆盖）
  // native-strong → worker 只加载 VAD+声纹（推理在主进程）；cpu-strong → paraformer-large；cpu-weak → zipformer
  const model = tier === 'native-strong' ? 'native' : tier === 'cpu-strong' ? 'paraformer' : 'zipformer'
  w.postMessage({ type: 'load', model, modelsBaseUrl: asr_models_base_url })
}

/** 桌面端 bridge（Electron preload 注入，见 53ai-desktop electron/preload.js） */
type ErhaoDesktopLike = {
  getEnvironment?: () => Promise<{
    isDesktop: boolean
    platform: string
    appVersion: string
    cpuCores?: number
    memGB?: number
    cpuModel?: string
  }>
  /** 端侧 ASR（native-strong 档，Qwen3-ASR 主进程原生推理） */
  asrStatus?: () => Promise<{ state: string; progress: number; error?: string; installed?: boolean }>
  asrEnsure?: () => Promise<{ state: string; progress: number; error?: string }>
  asrTranscribe?: (samples: Float32Array) => Promise<{ text: string; durationMs: number }>
  onAsrProgress?: (cb: (st: { state: string; progress: number; error?: string }) => void) => () => void
}

/** ASR 设备档位（浏览器统一 sherpa 系，whisper WebGPU 档已下线——消费级核显
 *  实测不可靠：慢/驱动数值错/UI 卡，误判面大；强 GPU 用户由 paraformer 质量覆盖）
 *  - native-strong：Electron + 内存≥16GB + 模型已就绪 → worker VAD/声纹 +
 *    主进程 Qwen3-ASR 0.6B 原生推理（质量四档最高，LLM 级纠错+标点）
 *  - cpu-strong：≥8 逻辑核 → paraformer-large（句级 0.3-1.6s，专有名词质量最优）
 *  - cpu-weak：弱机 → zipformer zh-14M（24MB 流式，边说边出，弱机实时）
 *  实测兑底：cpu-strong 首句推理 >3s 自动降级 cpu-weak（逻辑核高估算力，
 *  如 i3 4核8线程被判 8 核；超线程对推理加成远低于物理核） */
export type AsrTier = 'native-strong' | 'cpu-strong' | 'cpu-weak'

/** 档位判定：Electron native-strong 优先，否则 CPU 核数（桌面端真实硬件优先，
 *  浏览器 hardwareConcurrency 兜底）。静态检测必然误判，实测兑底才是裁判。 */
async function pickTier(): Promise<AsrTier> {
  // 手动覆盖优先（localStorage：native-strong / cpu-strong / cpu-weak）——自动判断不合意时的自救开关
  try {
    const override = localStorage.getItem(TIER_OVERRIDE_KEY)
    if (override === 'native-strong' || override === 'cpu-strong' || override === 'cpu-weak') {
      console.info(`[live-transcript] 档位: ${override}（localStorage 手动覆盖）`)
      return override
    }
  } catch {
    // localStorage 不可用时走自动检测
  }
  // 桌面端配置优先（虚拟机/远程桌面下浏览器 API 可能失真）
  const desktop =
    typeof window !== 'undefined'
      ? (window as { erhaoDesktop?: ErhaoDesktopLike }).erhaoDesktop
      : undefined
  const env = await desktop?.getEnvironment?.().catch(() => null)
  // Electron native-strong：内存≥16GB 且主进程 Qwen3-ASR 已就绪（preload 触发
  // asrEnsure 后台下载，下载中不阻塞档位判定——期间用浏览器档，完成后下次录音生效）
  if (desktop?.asrStatus && env?.memGB && env.memGB >= 16) {
    const st = await desktop.asrStatus().catch(() => null)
    if (st?.state === 'ready') {
      console.info(`[live-transcript] 档位: native-strong（Electron 主进程 Qwen3-ASR，${env.cpuModel ?? ''}）`)
      return 'native-strong'
    }
  }
  const cores = env?.cpuCores ?? (typeof navigator !== 'undefined' ? navigator.hardwareConcurrency : 4)
  console.info(
    `[live-transcript] 档位: ${cores >= 8 ? 'cpu-strong' : 'cpu-weak'}（cores=${cores}${env?.cpuModel ? '，' + env.cpuModel : ''}）`,
  )
  return cores >= 8 ? 'cpu-strong' : 'cpu-weak'
}

// ============ store ============

export const useLiveTranscriptStore = create<LiveTranscriptState & LiveTranscriptActions>()((set, get) => ({
  status: 'idle',
  statusDetail: '',
  speaking: false,
  lines: [],
  partial: '',
  modelReady: false,
  tier: 'cpu-weak',
  setRecordingId: async (recordingId, baseOffsetMs = 0) => {
    const changed = activeRecordingId !== recordingId
    if (changed) {
      transcriptWriteQueue = Promise.resolve()
      lineId = 0
      set({ lines: [], partial: '', speaking: false })
      activeRecordingId = recordingId
      transcriptRestorePromise = recordingId
        ? recordingIdbService.getDraft(recordingId).then((draft) => {
            if (activeRecordingId !== recordingId) return
            const sentences = draft?.clientTranscriptSentences ?? []
            lineId = sentences.length
            const visible = sentences.slice(-500)
            const firstVisibleIndex = sentences.length - visible.length
            set({
              lines: visible.map((sentence, index) => ({
                id: firstVisibleIndex + index + 1,
                speaker: sentence.speaker_id,
                startSec: sentence.begin_time / 1000,
                text: sentence.text,
              })),
              partial: '',
            })
          }).catch((error) => {
            console.warn('[live-transcript] 恢复本地候选转写失败（录音不受影响）:', error)
          })
        : Promise.resolve()
    }
    transcriptBaseOffsetMs = recordingId && Number.isFinite(baseOffsetMs) ? Math.max(0, baseOffsetMs) : 0
    capturePaused = false
    await transcriptRestorePromise
  },
  flush: async () => {
    if (pausePromise) await pausePromise
    const node = workletNode
    if (node) {
      try {
        const drained = await waitForWorkletControl(node, 'flush', 'flushed')
        if (!drained) console.warn('[live-transcript] AudioWorklet flush 超时，继续服务端录音收尾')
      } catch (error) {
        console.warn('[live-transcript] AudioWorklet flush 失败，继续服务端录音收尾:', error)
      }
    }
    capturePaused = true
    const w = worker
    if (w && modelReady) {
      try {
        await waitForWorkerFlush(w, 'flush')
      } catch (error) {
        // 本地 ASR 是旁路能力，Worker 异常不能阻断正式录音 finalize。
        flushResolver = null
        console.warn('[live-transcript] flush 失败，继续正式录音收尾:', error)
      }
    }
    await nativeQueue
    await transcriptWriteQueue
    if (!activeRecordingId) return []
    const draft = await recordingIdbService.getDraft(activeRecordingId).catch(() => null)
    // 句子曾超过 5000 条上限被丢弃过 → 候选不完整。返回空让上层拿不到 payload，
    // 而不是把截断内容当完整正式结果提交（服务端 ASR 仍照常工作）。
    if (draft?.clientTranscriptTruncated) return []
    return draft?.clientTranscriptSentences ?? []
  },

  pause: async () => {
    if (pausePromise) return pausePromise
    pausePromise = (async () => {
      const node = workletNode
      if (node) {
        try {
          const drained = await waitForWorkletControl(node, 'pause', 'paused')
          if (!drained) console.warn('[live-transcript] AudioWorklet pause 超时，继续暂停录音')
        } catch (error) {
          // 本地 ASR 是旁路能力；Worklet 关闭或通道异常不能阻断正式录音暂停。
          console.warn('[live-transcript] AudioWorklet pause 失败，继续暂停录音:', error)
        }
      }
      capturePaused = true
      const w = worker
      if (w && modelReady) {
        try {
          await waitForWorkerFlush(w, 'pause')
        } catch (error) {
          flushResolver = null
          console.warn('[live-transcript] pause flush 失败，继续暂停录音:', error)
        }
      }
      await nativeQueue
      await transcriptWriteQueue
    })()
    try {
      await pausePromise
    } finally {
      pausePromise = null
    }
  },
  resume: () => {
    void (async () => {
      // pause 的 Worklet/Worker 双级收尾尚未完成时，先等它结束，避免快速
      // pause→resume 让迟到的 pause ack 把已经恢复的采集再次关掉。
      if (pausePromise) await pausePromise
      capturePaused = false
      worker?.postMessage({ type: 'resume' })
      workletNode?.port.postMessage({ type: 'resume' })
    })().catch((error) => console.warn('[live-transcript] 恢复本地 ASR 旁路失败:', error))
  },
  attach: async (stream: MediaStream) => {
    if (isDisabled()) {
      console.info('[live-transcript] 已被 localStorage 开关关闭')
      return
    }
    try {
      console.info('[live-transcript] ③ attach 开始')
      // 上一路未清理时先清（快速连续开始录音的边界）。本次 pcmTap 代表新录音已开始。
      get().detach()
      capturePaused = false

      const tier = await ensureTier()
      const w = await ensureWorker()
      console.info(`[live-transcript] ④ worker 就绪（${tier}）`)
      await ensureModel(w, tier)
      w.postMessage({ type: 'reset', knownK: null })

      // 48k 是 worklet 整除抽取的最优路径；某些声卡/蓝牙驱动不支持时降级
      // 默认采样率（如 44100），worklet 走线性插值精确重采样，链路不受影响
      let ctx: AudioContext
      try {
        ctx = new AudioContext({ sampleRate: 48000 })
      } catch {
        console.warn(`[live-transcript] AudioContext 48k 不被支持，降级默认采样率（worklet 走插值重采样）`)
        ctx = new AudioContext()
      }
      await ctx.resume()
      await ctx.audioWorklet.addModule(workletUrl)
      console.info('[live-transcript] ⑤ worklet 已加载')
      // 麦克风实际配置（蓝牙 HFP 常见 8k/16k；采样率异常直接影响 VAD/识别）
      const track = stream.getAudioTracks()[0]
      if (track) {
        const st = track.getSettings()
        console.info(
          `[live-transcript] 麦克风: sampleRate=${st.sampleRate ?? '?'}Hz echoCancellation=${st.echoCancellation ?? '?'} noiseSuppression=${st.noiseSuppression ?? '?'} | AudioContext=${ctx.sampleRate}Hz`,
        )
      }
      const source = ctx.createMediaStreamSource(stream)
      const node = new AudioWorkletNode(ctx, 'pcm-downsample-worklet')
      // 输入 RMS 自检（每 5s 一次共 6 次）：区分「无声音进来」（设备/权限/降噪误杀）
      // 与「有声音但 VAD 不开嗓」（语音质量/采样率问题）
      let rmsSum = 0
      let rmsN = 0
      let rmsLogAt = Date.now() + 5000
      let rmsLogs = 0
      node.port.onmessage = (e: MessageEvent<Float32Array | { type: string }>) => {
        if (!(e.data instanceof Float32Array)) {
          if (e.data?.type === 'flushed' || e.data?.type === 'paused' || e.data?.type === 'resumed') {
            workletControlResolver?.(e.data.type, (e.data as { requestId?: number }).requestId)
          }
          return
        }
        if (capturePaused || workletNode !== node) return
        if (rmsLogs < 6) {
          const d = e.data
          for (let i = 0; i < d.length; i += 31) {
            rmsSum += d[i] * d[i]
            rmsN++
          }
          if (Date.now() > rmsLogAt) {
            const rms = Math.sqrt(rmsSum / Math.max(1, rmsN))
            console.info(
              `[live-transcript] 输入 RMS=${rms.toFixed(4)}${rms < 0.001 ? '（疑似静音：设备被占用/降噪误杀/权限）' : ''}`,
            )
            rmsSum = 0
            rmsN = 0
            rmsLogAt = Date.now() + 5000
            rmsLogs++
          }
        }
        w.postMessage({ type: 'pcm', data: e.data }, [e.data.buffer])
      }
      source.connect(node)
      audioCtx = ctx
      workletNode = node
      currentStream = stream
      lineId = 0
      set({ lines: [], speaking: false, partial: '', status: modelReady ? 'running' : 'loading' })
      console.info('[live-transcript] ⑥ 接流完成，等待语音')
    } catch (err) {
      // 降级红线：任何失败不抛出，录音继续
      console.warn('[live-transcript] 接流失败（录音不受影响）:', err)
      set({ status: 'failed', statusDetail: err instanceof Error ? err.message : String(err) })
    }
  },

  detach: () => {
    capturePaused = true
    workletControlResolver?.('detached', workletControlSequence)
    workletControlResolver = null
    try {
      workletNode?.disconnect()
      workletNode = null
      void audioCtx?.close()
      audioCtx = null
      currentStream = null
    } catch {
      // 忽略清理异常
    }
    set({ speaking: false, partial: '' })
  },

  preload: () => {
    if (isDisabled()) return
    // Electron：触发主进程 Qwen3-ASR 下载/加载（982MB，后台；完成后下次录音升 native-strong）。
    // 下载中不阻塞浏览器档预加载——用户当下录音用浏览器档，模型就绪后无缝升级。
    const desktop =
      typeof window !== 'undefined'
        ? (window as { erhaoDesktop?: ErhaoDesktopLike }).erhaoDesktop
        : undefined
    if (desktop?.asrEnsure && !asrProgressSubscribed) {
      asrProgressSubscribed = true
      void desktop.asrEnsure().catch(() => {})
      desktop.onAsrProgress?.((st) => {
        if (st.state === 'downloading') {
          console.info(`[live-transcript] Qwen3-ASR 模型下载 ${(st.progress * 100).toFixed(0)}%`)
        } else if (st.state === 'ready') {
          // 就绪后刷新档位缓存；录音中不打断（降级红线），下次 attach 生效
          console.info('[live-transcript] Qwen3-ASR 就绪，下次录音启用 native-strong')
          tierCache = null
          void ensureTier()
        } else if (st.state === 'error') {
          console.warn('[live-transcript] Qwen3-ASR 加载失败（浏览器档不受影响）:', st.error)
        }
      })
    }
    if (modelReady || loading) return
    console.info('[live-transcript] 预加载：提前拉取转写模型')
    void (async () => {
      try {
        const tier = await ensureTier()
        const w = await ensureWorker()
        await ensureModel(w, tier)
      } catch (err) {
        // 降级红线：预加载失败不影响页面，录音开始时 attach 会重试
        console.warn('[live-transcript] 预加载失败（录音时会重试）:', err)
      }
    })()
  },

  isEnabled: () => !isDisabled(),
}))

// 模块加载即预判档位（纯本地检测，零成本；不必等 preload/录音）——
// UI 可立即展示当前引擎，用户进页面就知道自己是 paraformer 还是 zipformer
void ensureTier()
