/**
 * sherpa-onnx 引擎 Worker（配置驱动，经典 worker + importScripts）。
 *
 * 一套引擎（sherpa-onnx-wasm-web）支持多模型，MODEL_CONFIGS 配置表驱动：
 *   zipformer  : online  流式 transducer（zh-14M 24MB，弱机档）→ partial 边说边出
 *   paraformer : offline 句级（paraformer-large 232MB，cpu-strong 档）→ VAD 切句整句推理
 *   sensevoice : offline 句级（SenseVoice-small 228MB，备选）→ 同 paraformer 管线
 *
 * 为什么是经典 worker 而非 module worker：sherpa 引擎是 Emscripten UMD
 * （var SherpaOnnx = ...; module.exports = ...），module worker 的 ESM import
 * 拿不到无 export 的 UMD 全局，importScripts 又被 module worker 禁用——只能走
 * 经典 worker。故本文件是纯 JS（不经 Vite 编译），随 public/asr/ 入库部署；
 * 引擎与模型在 public/models/<dir>/（gitignore，download-asr-models.mjs 下发）。
 *
 * 流式管线（online）：acceptWaveform → while(isReady) decode → getResult
 *   （partial 实时上报）→ isEndpoint 定稿 sentence → reset 开新句
 * 非流式管线（offline）：silero-VAD 切句（开嗓/句尾状态机，对齐 asr.worker.ts
 *   参数）→ 句尾整句 OfflineRecognizer 推理 → sentence。无 partial（句级延迟）。
 *
 * 消息协议（与 asr.worker.ts 对齐，store 统一处理）：
 *   主 → worker：{ type: 'load', model, modelsBaseUrl } | { type: 'pcm', data }
 *              | { type: 'reset' }
 *   worker → 主：{ type: 'status', stage, detail } | { type: 'partial', text }
 *              | { type: 'sentence', speaker, startSec, endSec, text, similarity }
 */

/* eslint-disable */
var SAMPLE_RATE = 16000

// ============ 模型配置表（新增模型 = 加一项；引擎/管线零改动） ============

var MODEL_CONFIGS = {
  // 流式 zipformer zh-14M（弱机档）：24MB，边说边出
  zipformer: {
    type: 'online',
    dir: 'sherpa',
    files: [
      'encoder-epoch-99-avg-1.int8.onnx',
      'decoder-epoch-99-avg-1.int8.onnx',
      'joiner-epoch-99-avg-1.int8.onnx',
      'tokens.txt',
    ],
    buildConfig: function (dir) {
      return {
        featConfig: { sampleRate: SAMPLE_RATE, featureDim: 80 },
        modelConfig: {
          transducer: {
            encoder: dir + '/encoder-epoch-99-avg-1.int8.onnx',
            decoder: dir + '/decoder-epoch-99-avg-1.int8.onnx',
            joiner: dir + '/joiner-epoch-99-avg-1.int8.onnx',
          },
          tokens: dir + '/tokens.txt',
          numThreads: 1,
          provider: 'cpu',
          debug: 0,
          modelType: '',
          modelingUnit: 'cjkchar',
          bpeVocab: '',
        },
        decodingMethod: 'greedy_search',
        maxActivePaths: 4,
        // endpoint（句尾检测，安卓端同值）：rule1 句尾静音 1.2s 定稿
        enableEndpoint: 1,
        rule1MinTrailingSilence: 1.2,
        rule2MinTrailingSilence: 2.4,
        rule3MinUtteranceLength: 20,
        hotwordsFile: '',
        hotwordsScore: 1.5,
        ctcFstDecoderConfig: { graph: '', maxActive: 3000 },
        ruleFsts: '',
        ruleFars: '',
      }
    },
  },

  // 非流式 paraformer-large（cpu-strong 档）：232MB，FunASR 中文质量档
  paraformer: {
    type: 'offline',
    dir: 'paraformer',
    files: ['model.int8.onnx', 'tokens.txt'],
    buildConfig: function (dir) {
      return {
        featConfig: { sampleRate: SAMPLE_RATE, featureDim: 80 },
        modelConfig: {
          paraformer: { model: dir + '/model.int8.onnx' },
          tokens: dir + '/tokens.txt',
          numThreads: 1,
          provider: 'cpu',
          debug: 0,
        },
        decodingMethod: 'greedy_search',
      }
    },
  },

  // 非流式 SenseVoice-small（备选，另一会话验证 RTF 0.153）：228MB
  sensevoice: {
    type: 'offline',
    dir: 'sensevoice',
    files: ['model.int8.onnx', 'tokens.txt'],
    buildConfig: function (dir) {
      return {
        featConfig: { sampleRate: SAMPLE_RATE, featureDim: 80 },
        modelConfig: {
          senseVoice: {
            model: dir + '/model.int8.onnx',
            useInverseTextNormalization: 1,
          },
          tokens: dir + '/tokens.txt',
          numThreads: 1,
          provider: 'cpu',
          debug: 0,
        },
        decodingMethod: 'greedy_search',
      }
    },
  },

  // native-strong 档（Electron 专属）：worker 只跑 VAD 切句 + wespeaker 声纹聚类，
  // 不加载 ASR 模型；句尾 PCM 回传主线程 → IPC asr_transcribe →
  // Electron 主进程 Qwen3-ASR 0.6B 原生推理（质量四档最高，LLM 级纠错+标点）。
  // 引擎/声纹模型复用 sherpa 目录（与 zipformer 档同源）。
  native: {
    type: 'native',
    dir: 'sherpa',
    files: [],
    buildConfig: function () {
      return null
    },
  },
}

// ============ 说话人分离（句级声纹 + 增量聚类）============

// 声纹启用条件：offline 档（cpu-strong，内存余量够）且 wespeaker 模型就位；
// online 档（cpu-weak 弱机）不启用——wespeaker 26MB 双副本 +80MB 内存超红线。
// 声纹模型：wespeaker-cnceleb-resnet34-LM（256 维，中文 CN-Celeb，判别余量 0.300）

var embeddingExtractor = null
var cluster = null

/** K 未知时新建说话人的相似度阈值。
 *  用真实麦克风连续录音标定的 0.55（与 Flutter sherpa_onnx_asr_engine.dart 对齐）：
 *  真实会议异人 sim≈0.448~0.465，0.45 会把两人并成一簇（实测主讲+插话/低音量场景），
 *  0.55 才分得开。旧的 0.45 依据是 cnceleb 跨录音数据集（同人≥0.995），
 *  与"同一麦克风连续录音"分布不符，不可套用。 */
var AUTO_NEW_SPEAKER_SIM = 0.55
/** 中心 EMA 更新系数 */
var CENTER_EMA = 0.2

/** 墰量聚类（从 asr.worker.ts SpeakerCluster 移植，纯 JS）：
 *  首句开第一个中心；后续 cosine 最大者归属，低于阈值新建；
 *  归属时 EMA 更新中心（越用越准）。 */
function SpeakerCluster() {
  this.centers = []
  this.counts = []
}

SpeakerCluster.prototype.classify = function (embRaw) {
  var emb = normalizeVec(embRaw)
  if (this.centers.length === 0) {
    this.centers.push(emb)
    this.counts.push(1)
    return { speaker: 0, similarity: 1 }
  }
  var best = 0
  var bestSim = -1
  for (var i = 0; i < this.centers.length; i++) {
    var sim = cosineVec(emb, this.centers[i])
    if (sim > bestSim) {
      bestSim = sim
      best = i
    }
  }
  if (bestSim < AUTO_NEW_SPEAKER_SIM) {
    this.centers.push(emb)
    this.counts.push(1)
    return { speaker: this.centers.length - 1, similarity: 1 }
  }
  // EMA 更新中心
  var center = this.centers[best]
  for (var j = 0; j < emb.length; j++) {
    center[j] = center[j] * (1 - CENTER_EMA) + emb[j] * CENTER_EMA
  }
  normalizeVec(center, true)
  this.counts[best]++
  return { speaker: best, similarity: bestSim }
}

SpeakerCluster.prototype.reset = function () {
  this.centers = []
  this.counts = []
}

function normalizeVec(v, inPlace) {
  var out = inPlace ? v : new Float32Array(v)
  var norm = 0
  for (var i = 0; i < v.length; i++) norm += v[i] * v[i]
  norm = Math.sqrt(norm) || 1
  for (var j = 0; j < out.length; j++) out[j] /= norm
  return out
}

function cosineVec(a, b) {
  var s = 0
  for (var i = 0; i < a.length; i++) s += a[i] * b[i]
  return s
}

/** 句级声纹：整句提嵌入 + 聚类归属。短句（<2s 声纹不稳）返回 null 沿用上句标签。 */
var lastSpeaker = 0
function classifySpeaker(audio) {
  if (!embeddingExtractor) return null
  // 声纹不稳红线：句子 <2s（约 200 帧）不参与聚类，沿用上句标签
  if (audio.length < SAMPLE_RATE * 2) return null
  var s = null
  try {
    s = embeddingExtractor.createStream()
    s.acceptWaveform(SAMPLE_RATE, audio)
    if (!embeddingExtractor.isReady(s)) return null
    var emb = embeddingExtractor.computeEmbedding(s)
    var r = cluster.classify(emb)
    lastSpeaker = r.speaker
    return r
  } catch (err) {
    console.info('[sherpa] 声纹异常（降级沿用上句标签）: ' + (err && err.message ? err.message : String(err)))
    return null
  } finally {
    if (s) {
      try { s.free() } catch (e) { /* 忽略 */ }
    }
  }
}

// ============ 说话人分块（累积语音时长 ≥3s 才定人）============
// 根因：单句 VAD 语音常 0.65~1.96s，campplus 逐句 embedding 极不稳
// （真实录音 6 句两两相似度中位仅 0.249），同一人被切成多簇。
// 按"停顿切轮"也无效：单人思考停顿可达 3.8s。实测拼到 ≥3s 后声纹稳定：
// 同人块间 sim=0.643 归 1 簇、双人块间 sim=0.448 分 2 簇 —— 起作用的是
// 语音长度不是停顿。换人只在块边界识别，延迟最多一块（≤3s 语音）。
// 与 Flutter sherpa_onnx_asr_engine.dart 的分块实现保持一致。
var MIN_BLOCK_SEC = 3
var blockSegments = []
var blockSamples = 0

/** 把一段 VAD 语音缓存进当前块；累积够 3s 才在 closeBlock 定人发射。 */
function queueSegment(audio, startSec, text, kind) {
  var endSec = startSec + audio.length / SAMPLE_RATE
  blockSegments.push({ audio: audio, startSec: startSec, endSec: endSec, text: text, kind: kind })
  blockSamples += audio.length
  if (blockSamples >= SAMPLE_RATE * MIN_BLOCK_SEC) closeBlock()
}

/** 封口当前块：整块 PCM 提一次 embedding → 聚类 → 整块共享 speaker 发射。
 *  短块（<3s，通常是尾块）声纹不可信：沿用上一 speaker，不聚类。 */
function closeBlock() {
  if (!blockSegments.length) return
  var longEnough = blockSamples >= SAMPLE_RATE * MIN_BLOCK_SEC
  var speaker = lastSpeaker
  var similarity = 0
  if (longEnough) {
    var total = 0
    for (var i = 0; i < blockSegments.length; i++) total += blockSegments[i].audio.length
    var merged = new Float32Array(total)
    var off = 0
    for (var i = 0; i < blockSegments.length; i++) {
      merged.set(blockSegments[i].audio, off)
      off += blockSegments[i].audio.length
    }
    var sp = classifySpeaker(merged)
    if (sp) {
      speaker = sp.speaker
      similarity = sp.similarity
      lastSpeaker = sp.speaker
    }
  }
  for (var i = 0; i < blockSegments.length; i++) {
    var seg = blockSegments[i]
    if (seg.kind === 'native') {
      post(
        {
          type: 'native-sentence',
          pcm: seg.audio,
          speaker: speaker,
          similarity: similarity,
          startSec: seg.startSec,
          endSec: seg.endSec,
        },
        [seg.audio.buffer],
      )
    } else {
      post({
        type: 'sentence',
        speaker: speaker,
        startSec: seg.startSec,
        endSec: seg.endSec,
        text: seg.text,
        similarity: similarity,
      })
    }
  }
  blockSegments = []
  blockSamples = 0
}

// ============ 运行时状态 ============

var currentModel = null   // 当前配置（MODEL_CONFIGS[key]）
var recognizer = null
var stream = null
var totalSamples = 0
var vadSyntheticSamples = 0
// online 档解码时钟：真实音频与 totalSamples 同步推进，flush 注入的 synthetic 静音也推进。
// 与 totalSamples 分离的原因：synthetic 只用于推动 endpoint 完成尾句，不计入真实录音时长，
// 但若完全不推进时钟，flush 两次静音会让尾句 endSec 落在 sentenceStartSec 上（零长度），
// 进而使整个客户端候选 envelope 被服务端判废。
var onlineDecodeSamples = 0
var paused = false
var sessionEpoch = 0
var busy = false          // offline 档：句推理中（推理期间新段丢弃，POC 简化）
// 流式档状态
var sentenceStartSec = 0
var lastPartial = ''

// 非流式档：silero-VAD 段级检测（sherpa Vad 封装内置开嗓/闭嗓/padding 状态机）
var vadModel = null

function post(obj, transfer) {
  self.postMessage(obj, transfer || [])
}

function postStatus(stage, detail) {
  post({ type: 'status', stage: stage, detail: detail })
}

self.onmessage = function (e) {
  var msg = e.data
  try {
    if (msg.type === 'load') {
      loadModels(msg.model, msg.modelsBaseUrl)
    } else if (msg.type === 'reset') {
      resetState()
    } else if (msg.type === 'pcm') {
      if (paused || !currentModel) return
      if (currentModel.type !== 'native' && (!recognizer || !stream)) return
      if (currentModel.type === 'online') consumePcmOnline(msg.data, false)
      else consumePcmOffline(msg.data, false)
    } else if (msg.type === 'flush') {
      flushCurrentUtterance()
    } else if (msg.type === 'pause') {
      flushCurrentUtterance()
      paused = true
    } else if (msg.type === 'resume') {
      paused = false
    }
  } catch (err) {
    // onmessage 顶层异常静默会吞掉一切线索（worker console 不透传主页面），必须上报
    postStatus('error', '消息处理异常[' + msg.type + ']: ' + (err && err.message ? err.message : String(err)))
  }
}
// ============ 模型文件缓存（IndexedDB）============
// 模型默认从 OSS 拉取（paraformer 232MB），此前每次刷新都裸 fetch 重下。
// 这里把每个模型文件按「版本|完整URL」缓存进 IndexedDB，刷新后直接读本地。
// 降级红线：IDB 不可用/配额不足一律静默回退裸 fetch，绝不阻断录音。
var MODEL_CACHE_VERSION = 1
var MODEL_DB = 'km-asr-model-cache'
var MODEL_STORE = 'files'
var modelDbPromise = null
var modelInflight = {}

function openModelDb() {
  if (modelDbPromise) return modelDbPromise
  modelDbPromise = new Promise(function (resolve, reject) {
    var req = indexedDB.open(MODEL_DB, 1)
    req.onupgradeneeded = function () {
      req.result.createObjectStore(MODEL_STORE)
    }
    req.onsuccess = function () { resolve(req.result) }
    req.onerror = function () { reject(req.error) }
  })
  // 打开失败时清掉 promise，下次可重试
  modelDbPromise.catch(function () { modelDbPromise = null })
  return modelDbPromise
}

function idbGet(key) {
  return openModelDb().then(function (db) {
    return new Promise(function (resolve, reject) {
      var req = db.transaction(MODEL_STORE, 'readonly').objectStore(MODEL_STORE).get(key)
      req.onsuccess = function () { resolve(req.result || null) }
      req.onerror = function () { reject(req.error) }
    })
  })
}

function idbPut(key, buf) {
  return openModelDb().then(function (db) {
    return new Promise(function (resolve, reject) {
      var tx = db.transaction(MODEL_STORE, 'readwrite')
      tx.objectStore(MODEL_STORE).put(buf, key)
      tx.oncomplete = function () { resolve() }
      tx.onerror = function () { reject(tx.error) }
      tx.onabort = function () { reject(tx.error) }
    })
  })
}

function fetchModel(base, file) {
  var url = base + '/' + file
  // key 带版本+完整 URL：换模型基址(OSS/私有化)或 bump MODEL_CACHE_VERSION 自动失效
  var key = MODEL_CACHE_VERSION + '|' + url
  if (modelInflight[key]) return modelInflight[key]

  var fromNetwork = function () {
    return fetch(url).then(function (res) {
      if (!res.ok) throw new Error(file + ' HTTP ' + res.status)
      return res.arrayBuffer()
    }).then(function (buf) {
      // 写缓存失败（配额不足等）不阻断，本次仍用 buf
      return idbPut(key, buf).catch(function () {}).then(function () {
        return { data: buf, fromCache: false }
      })
    })
  }

  modelInflight[key] = idbGet(key).then(function (cached) {
    if (cached) return { data: cached, fromCache: true }
    return fromNetwork()
  }, function () {
    // IDB 整体不可用（隐私模式等）：直接走网络
    return fromNetwork()
  }).then(function (r) {
    delete modelInflight[key]
    return r
  }, function (e) {
    delete modelInflight[key]
    throw e
  })
  return modelInflight[key]
}

function loadModels(modelKey, modelsBaseUrl) {
  var cfg = MODEL_CONFIGS[modelKey]
  if (!cfg) {
    postStatus('error', '未知模型: ' + modelKey)
    return
  }
  var base = (modelsBaseUrl || '/models').replace(/\/$/, '') + '/' + cfg.dir
  Promise.resolve()
    .then(function () {
      postStatus('loading', '加载 ' + modelKey + ' 引擎…')
      // importScripts 完整 URL：引擎 JS 所在目录决定 wasm 解析路径
      importScripts(base + '/sherpa-onnx-wasm-web.js', base + '/sherpa-onnx-asr.js')
      // MODULARIZE 工厂。必须传 locateFile——Emscripten 用 worker 自身 URL
      // 推导 scriptDirectory，不覆盖会去 /asr/ 找 wasm 而 404
      return SherpaOnnx({
        locateFile: function (path) { return base + '/' + path },
        // wasm 内部 stdout/stderr 透传（onnxruntime/sherpa abort 前的错误消息
        // 只走这里；abort 后再进 wasm 解码指针会挂死，必须在源头接）
        print: function (t) { if (String(t).indexOf('wasm') < 0) postStatus('loading', '[wasm] ' + t) },
        printErr: function (t) { postStatus('error', '[wasm-err] ' + t) },
      })
    })
    .then(function (Module) {
      postStatus('loading', '加载 ' + modelKey + ' 模型…')
      var files = cfg.files.slice()
      // 非流式/native 档：VAD 切句需要 silero 模型
      if (cfg.type === 'offline' || cfg.type === 'native') files.push('silero-vad.onnx')
      // 说话人分离：wespeaker 声纹模型（offline/native 档；online 弱机档内存红线不启用）
      var withSpeaker = cfg.type === 'offline' || cfg.type === 'native'
      if (withSpeaker) files.push('wespeaker.onnx')
      return Promise.all(files.map(function (f) { return fetchModel(base, f) }))
        .then(function (results) {
          // 按缓存命中情况打日志：全命中明确标"缓存"，刷新后能直观看到不再重下
          var cachedCount = results.filter(function (r) { return r.fromCache }).length
          postStatus('loading', cachedCount === results.length
            ? '命中缓存：' + modelKey + ' 模型（秒开）'
            : (cachedCount > 0 ? '部分缓存：' + modelKey + ' 模型' : '下载 ' + modelKey + ' 模型…'))
          for (var i = 0; i < files.length; i++) {
            // fetchModel 返回 {data, fromCache}，写 FS 用 .data
            Module.FS.writeFile('/' + files[i], new Uint8Array(results[i].data))
          }
          return Module
        })
    })
    .then(function (Module) {
      postStatus('loading', '初始化识别器…')
      currentModel = cfg
      var config = cfg.buildConfig('/')
      if (cfg.type === 'online') {
        recognizer = createOnlineRecognizer(Module, config)
      } else {
        // native 档不创建 ASR recognizer（推理在 Electron 主进程），只初始化 VAD + 声纹
        if (cfg.type !== 'native') {
          postStatus('loading', '初始化 OfflineRecognizer…')
          recognizer = new OfflineRecognizer(config, Module)
        }
        postStatus('loading', '初始化 VAD…')
        // silero-VAD 段级检测（sherpa 配套 644KB 版模型，scripts/assets/ 下发）
        importScripts(base + '/sherpa-onnx-vad.js')
        vadModel = createVad(Module, {
          sileroVad: { model: '/silero-vad.onnx' },
          sampleRate: SAMPLE_RATE,
          windowSize: 512,
          threshold: 0.5,
        })
        postStatus('loading', 'VAD 就绪')
        // 说话人分离：声纹提取器 + 聚类（wespeaker.onnx 已随模型下发写入 MEMFS）。
        // 降级红线：声纹初始化失败（如旧版 wasm 未导出 embedding API）不阻断转写，
        // 仅说话人标签退化为恒 0；新 wasm（km-web 构建）到位后自动启用。
        try {
          importScripts('speaker-embedding.js')
          embeddingExtractor = createSpeakerEmbeddingExtractor(Module, {
            model: '/wespeaker.onnx',
            numThreads: 1,
            debug: 0,
            provider: 'cpu',
          })
          cluster = new SpeakerCluster()
          postStatus('loading', '声纹就绪：dim=' + embeddingExtractor.getDim())
        } catch (embErr) {
          embeddingExtractor = null
          postStatus('loading', '声纹不可用（降级：说话人标签恒 0）：' + (embErr && embErr.message ? embErr.message : String(embErr)))
        }
      }
      if (recognizer) stream = recognizer.createStream()
      postStatus(
        'ready',
        modelKey +
          ' 就绪（' +
          (cfg.type === 'online'
            ? '流式，边说边出'
            : cfg.type === 'native'
              ? '句级，主进程 Qwen3-ASR 推理' + (embeddingExtractor ? '+说话人' : '')
              : '句级，VAD 切句' + (embeddingExtractor ? '+说话人' : '')) +
          ')',
      )
    })
    .catch(function (err) {
      // wasm abort 抛的是指针（数字）：用 UTF8ToString 解码真实错误消息
      postStatus('error', modelKey + ' 加载失败：' + (err && err.message ? err.message : String(err)))
    })
}

function resetState() {
  sessionEpoch++
  totalSamples = 0
  vadSyntheticSamples = 0
  onlineDecodeSamples = 0
  paused = false
  sentenceStartSec = 0
  lastPartial = ''
  busy = false
  lastSpeaker = 0
  blockSegments = []
  blockSamples = 0
  if (cluster) cluster.reset()
  // reset 仅 OnlineRecognizer 有；OfflineRecognizer 每句独立 createStream/free
  // 无需重置（epoch 守卫已丢弃旧会话在途结果）
  if (currentModel && currentModel.type === 'online' && recognizer && stream) {
    recognizer.reset(stream)
  }
  if (vadModel) vadModel.clear()
}

// 结束前注入静音，推动 online endpoint / offline VAD 完成最后一句。
// 注入的静音只推进 VAD 状态，不计入录音时间轴。
function flushCurrentUtterance() {
  if (!currentModel) { post({ type: 'flushed' }); return }
  // 16384 = 32 × 512 samples, so the next real PCM frame starts on a VAD window boundary.
  var silence = new Float32Array(16384)
  if (currentModel.type === 'online' && recognizer && stream) {
    consumePcmOnline(silence, true)
    consumePcmOnline(silence, true)
  } else if (vadModel) {
    consumePcmOffline(silence, true)
    consumePcmOffline(silence, true)
    // 静音推动 VAD 吐出尾句后进了分块缓存，必须封口发射，否则尾句被吞。
    closeBlock()
  }
  post({ type: 'flushed' })
}
// ============ 流式管线（online：zipformer） ============

function consumePcmOnline(pcm, synthetic) {
  var epoch = sessionEpoch
  try {
    // synthetic 静音在 endpoint 判定前推进解码时钟、但不推进真实录音时长，
    // 保证 flush 触发的尾句 endSec 严格大于句首，避免零长度候选作废整包。
    if (synthetic) onlineDecodeSamples += pcm.length
    // JS 版签名：acceptWaveform(sampleRate, samples)（顺序勿反，反了除零）
    stream.acceptWaveform(SAMPLE_RATE, pcm)
    while (recognizer.isReady(stream)) {
      recognizer.decode(stream)
    }
    var text = recognizer.getResult(stream).text
    if (text && text !== lastPartial) {
      lastPartial = text
      post({ type: 'partial', text: text })
    }
    if (recognizer.isEndpoint(stream)) {
      if (text && epoch === sessionEpoch) {
        post({
          type: 'sentence',
          speaker: 0,
          startSec: sentenceStartSec,
          endSec: onlineDecodeSamples / SAMPLE_RATE,
          text: text,
          similarity: 1.0,
        })
      }
      recognizer.reset(stream)
      lastPartial = ''
      sentenceStartSec = onlineDecodeSamples / SAMPLE_RATE
    }
    if (!synthetic) {
      totalSamples += pcm.length
      // 解码时钟必须严格单调：pause 会先 flush 注入 synthetic 推进 onlineDecodeSamples，
      // 若此处把时钟拉回 totalSamples（不含 synthetic）会造成时钟倒退，令下一句
      // endSec < sentenceStartSec 形成负长度句、被 candidate validator 丢弃。
      // 真实帧同样用 += 推进，与 synthetic 一起构成单调递增的解码时间轴；
      // synthetic 注入量很小（每次 flush ~0.68s），带来的轻微时间戳偏移对
      // 仅作兜底的端侧候选可接受，正式结果仍以服务端 ASR 为准。
      onlineDecodeSamples += pcm.length
    }
  } catch (err) {
    postStatus('error', '推理异常：' + (err && err.message ? err.message : String(err)))
  }
}
// ============ 非流式管线（offline：paraformer / sensevoice） ============
// sherpa Vad 段级 API：acceptWaveform 喂 PCM，检测到完整语音段（内置开嗓/
// 闭嗓/padding 状态机）后入队，front() 取 {samples, start} 整段推理。

function consumePcmOffline(pcm, synthetic) {
  var epoch = sessionEpoch
  try {
    vadModel.acceptWaveform(pcm)
    // speaking 状态上报（悬浮条「聆听中」指示）
    var detected = vadModel.isDetected()
    if (detected !== lastDetected) {
      lastDetected = detected
      post({ type: 'vad', speaking: detected })
    }
    while (!vadModel.isEmpty()) {
      var seg = vadModel.front()
      vadModel.pop()
      if (seg.samples.length >= SAMPLE_RATE * 0.2 && epoch === sessionEpoch) {
        // VAD 的绝对 sample offset 包含 flush 注入的静音；扣除后才是录音时间轴。
        transcribeOffline(seg.samples, Math.max(0, (seg.start - vadSyntheticSamples) / SAMPLE_RATE))
      }
    }
    if (synthetic) vadSyntheticSamples += pcm.length
    else totalSamples += pcm.length
  } catch (err) {
    postStatus('error', '推理异常：' + (err && err.message ? err.message : String(err)))
  }
}
var lastDetected = false
/** 首句推理耗时已上报（store 据此做性能自检，仅首句） */
var inferReported = false

function transcribeOffline(audio, startSec) {
  // native-strong 档：不跑 ASR，直接把 VAD 句缓存进分块；累积够 3s 时
  // 用整块 PCM 提一次 embedding 定 speaker，再把每句 PCM transferable 回传。
  if (currentModel.type === 'native') {
    queueSegment(audio, startSec, null, 'native')
    return
  }
  if (busy) {
    console.info('[sherpa] 丢弃句子 @' + startSec.toFixed(1) + 's：上句推理中（busy）')
    return
  }
  busy = true
  try {
    var t0 = performance.now()
    var s = recognizer.createStream()
    s.acceptWaveform(SAMPLE_RATE, audio)
    recognizer.decode(s)
    var result = recognizer.getResult(s)
    s.free()
    var inferSec = (performance.now() - t0) / 1000
    var text = (result.text || '').trim()
    if (text) {
      // 定 speaker 推迟到整块封口：本句只缓存，避免逐句 embedding 不稳。
      queueSegment(audio, startSec, text, 'sentence')
    }
    console.info('[sherpa] 句推理 ' + inferSec.toFixed(1) + 's（' + (audio.length / SAMPLE_RATE).toFixed(1) + 's 音频）')
    if (!inferReported) {
      inferReported = true
      post({ type: 'infer', sec: inferSec, audioSec: audio.length / SAMPLE_RATE, first: true })
    }
  } catch (err) {
    postStatus('error', '句推理异常：' + (err && err.message ? err.message : String(err)))
  } finally {
    busy = false
  }
}
