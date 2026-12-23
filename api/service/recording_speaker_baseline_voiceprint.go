package service

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/common/utils/hashids"
	"github.com/53AI/53AIHub/model"
	"golang.org/x/sync/semaphore"
	"golang.org/x/sync/singleflight"
	"gorm.io/gorm"
)

// 声纹识别相关的派生接口。
//
// 背景：端侧实时字幕已经能算出**声纹向量**（campplus），但只有匿名聚类编号，
// 分不出「谁是张总」。要认人必须有一份「人 → 声纹向量」的库，而库里向量的
// 来源是已有的人员基准片段（recording_speaker_baselines.storage_key）。
//
// 由此需要两个服务：
//  1. 把基准 mp3 转成 16k 单声道 PCM（端侧声纹模型只吃 PCM，App 侧没有
//     mp3 解码能力，后端 ffmpeg 现成）；
//  2. 提供「本企业已完成的基准 ID 列表」，让端侧能增量同步自己的声纹库 ——
//     否则 App 不知道有哪些人注册过。

const (
	// speakerBaselinePCMFormat 端侧声纹模型要求的采样参数：
	// campplus 训练时就是 16kHz 单声道 Float32，喂别的采样率会得到垃圾向量。
	// 这里统一输出 wav(pcm_s16le) 而不是裸 PCM —— 让端侧少写一个容器头解析器。
	speakerBaselinePCMFormat   = "wav"
	speakerBaselinePCMMime     = "audio/wav"
	speakerBaselinePCMEncoder  = "pcm_s16le"
	speakerBaselinePCMSampleHz = "16000"

	// PCM 产物是纯派生物（可直接从 mp3 重建），缓存比 mp3 更激进：
	// 一个人可能被反复同步，重算一次要跑一次 ffmpeg（秒级）。
	speakerBaselinePCMCacheDirName = "53aihub-speaker-baseline-pcm-cache"
	speakerBaselinePCMCacheTTL     = 24 * time.Hour

	// 进程内内存缓存上限。磁盘那层已经有 1GB 上限，但内存这层原来是无界的
	// map —— 5000 条 5s 基准就是 ~780MB 常驻，长跑实例会被 OOM 打掉。
	//
	// 定 64MB：单条约 160KB（5s），够放 400 条热数据，覆盖「一个企业刚
	// 同步完一轮」的访问模式；超过就整表清空（不是 LRU —— 这里的访问模式
	// 是「同步时连续读一大批」，逐条淘汰的收益远小于实现复杂度）。
	speakerBaselinePCMMemCacheLimitDefault = int64(64) << 20
)

// speakerBaselinePCMCacheSize 磁盘缓存上限，超了按 LRU 淘汰。
// 变量而非常量，供单测收小验证淘汰（与 speakerBaselinePCMMemCacheLimit 同模式）。
var speakerBaselinePCMCacheSize = int64(1) << 30

// speakerBaselinePCMMemCacheLimit 内存缓存上限（变量，供单测收小验证淘汰）。
var speakerBaselinePCMMemCacheLimit = speakerBaselinePCMMemCacheLimitDefault

// speakerBaselinePCMCacheDir PCM 缓存目录（包级变量，单测可重定向到 t.TempDir）。
var speakerBaselinePCMCacheDir = filepath.Join(os.TempDir(), speakerBaselinePCMCacheDirName)

var (
	// ErrSpeakerBaselinePCMUnavailable 表示切片存在但转 PCM 失败（多为 ffmpeg 缺失或产物损坏）。
	ErrSpeakerBaselinePCMUnavailable = errors.New("基准片段转 PCM 失败")
	// ErrSpeakerBaselineBusy 表示转码并发已满、排队等不到名额（不是转码超时）。
	ErrSpeakerBaselineBusy = errors.New("声纹转码繁忙，请稍后重试")
	// ErrSpeakerBaselineSoundUnknown 表示基准片段没有任何可播放内容。
	ErrSpeakerBaselineSoundUnknown = errors.New("基准片段无可识别音频")
)

// OpenSpeakerBaselinePCM 返回基准切片的 16kHz 单声道 wav 字节。
//
// 与 OpenSpeakerBaselineAudio 的区别：那个回原始播放用 mp3（可能在设备上直接播放）；
// 这个回端侧声纹模型唯一能接受的采样格式。二者共用同一套权限校验。
func OpenSpeakerBaselinePCM(ctx context.Context, eid, userID, baselineID int64) ([]byte, string, error) {
	baseline, err := model.GetSpeakerBaselineByID(ctx, eid, baselineID)
	if err != nil {
		// 与 OpenSpeakerBaselineAudio 同口径：记录不存在是 404，不是 500。
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, "", ErrSpeakerBaselineNotFound
		}
		return nil, "", err
	}
	// 手动录制的声音基准（file_id = 0）没有来源录音，也不没 start/end，
	// 天然走下面的「直接转切片」分支；这里只需跳过来源录音的权限校验。
	var file *model.File
	if baseline.FileID > 0 {
		if file, err = GetViewableRecordingFile(ctx, eid, userID, baseline.FileID); err != nil {
			return nil, "", err
		}
	} else if err := ensureManualContactOwned(ctx, eid, userID, baseline.ContactID); err != nil {
		// 手动样本：声纹 PCM 同样只给人员归属者，与列表 / 播放口径一致。
		return nil, "", err
	}
	key := baseline.StorageKey
	if !model.IsSpeakerBaselineFinished(key) {
		// 切片还没做出来（后台任务态），对端来说等价于「这个人暂时没有声纹样本」。
		return nil, "", ErrSpeakerBaselineNotFound
	}

	// 声纹样本从**原音频**全带宽重切，不走 mp3 切片（切片是有损播放产物，
	// 带宽只有 5.7kHz，与段音频链路的 8kHz 不一致）。详见
	// transcodeSpeakerBaselinePCMFromSource 的注释。
	//
	// 老数据兜底：极早期记录可能没有 start/end（default 0）。
	// 那种情况回退到「转切片」—— 切片本身就是对的音频，只是带宽窄一些，
	// 总比直接报错、让这条基准永久不可用好。
	fromSource := baseline.StartMs > 0 && baseline.EndMs > baseline.StartMs
	var audioKey string
	if fromSource {
		if _, audioKey = resolveRecordingAudioKey(file); strings.TrimSpace(audioKey) == "" {
			// 原音频丢了，但切片还在：退回转切片，别让这条基准彻底不可用。
			fromSource = false
		}
	}

	cacheKey := speakerBaselinePCMCacheKey(eid, baselineID, key, fromSource)
	if data, ok := loadSpeakerBaselinePCMFromCache(cacheKey); ok {
		return data, speakerBaselinePCMMime, nil
	}

	// 合并同一条基准的并发转码：端侧换机同步会并发拉几十条，若同一 baseline
	// 有多个请求同时 miss（重复点击 / 客户端重试），不合并就会各跑一次 ffmpeg。
	// 用 singleflight 让后来的请求直接等第一个的结果。
	//
	// 注意：只合并**同 key** 的请求，不同 baseline 仍并发执行（互不影响）。
	//
	// 两个并发陷阱必须避开：
	//  1. shared 转码不能用首个调用者的 ctx —— 那个人断开就会把所有等待者
	//     一起拖死（singleflight 不会重跑 fn）。用 WithoutCancel 切掉取消信号，
	//     硬超时仍在 transcodeSpeakerBaselinePCM 内部兜底。
	//  2. 等待者自己断开时要立即返回，不能傻等 shared 跑完（否则请求已取消，
	//     goroutine 还挂着）。用 DoChan + select 让每个等待者各自看自己的 ctx。
	flightKey := cacheKey
	type pcmResult struct {
		data []byte
		err  error
	}
	ch := speakerBaselinePCMFlight.DoChan(flightKey, func() (any, error) {
		// 双检：等待期间可能已被别的请求写入缓存。
		if data, ok := loadSpeakerBaselinePCMFromCache(cacheKey); ok {
			return pcmResult{data: data}, nil
		}
		var (
			data []byte
			err  error
		)
		if fromSource {
			data, err = transcodeSpeakerBaselinePCMFromSource(
				context.WithoutCancel(ctx), audioKey, baseline.StartMs, baseline.EndMs)
		} else {
			data, err = transcodeSpeakerBaselinePCM(context.WithoutCancel(ctx), key)
		}
		if err != nil {
			return pcmResult{err: err}, nil
		}
		storeSpeakerBaselinePCMCache(cacheKey, data)
		return pcmResult{data: data}, nil
	})
	select {
	case <-ctx.Done():
		return nil, "", fmt.Errorf("%w: %v", ErrSpeakerBaselineTimeout, ctx.Err())
	case val := <-ch:
		res, _ := val.Val.(pcmResult)
		if res.err != nil {
			return nil, "", res.err
		}
		return res.data, speakerBaselinePCMMime, nil
	}
}

// speakerBaselinePCMFlight 合并同一 baseline 的并发转码（见 OpenSpeakerBaselinePCM）。
var speakerBaselinePCMFlight singleflight.Group

// speakerBaselinePCMRunTimeout 单次 PCM 转码的硬超时。
//
// 为什么 HTTP 路径需要它（worker 那边已有 speakerBaselineClipRunTimeout）：
// 转码可能走 ffmpeg 直读签名 URL，源站不响应 / 网络抖动时 ffmpeg 会挂很久，
// 而 gin 没有全局请求超时中间件 —— 一个卡住的请求会占着连接直到客户端放弃。
// 切片只有几秒音频，正常转码是毫秒级，给 60s 已经极其宽松。
const speakerBaselinePCMRunTimeout = 60 * time.Second

// speakerBaselinePCMTranscodeConcurrency 全局同时进行的 ffmpeg 转码上限。
//
// singleflight 只合并**同一条基准**的并发请求，不同 baseline 仍会各起一个
// ffmpeg。端侧换机同步会并发拉几十条基准，若不加限流就是几十个 ffmpeg
// 同时抢 CPU，把录音转写/解析一起拖慢。档位取 2 的幂方便运维心算，
// 超出的请求在信号量上排队，仍受 speakerBaselinePCMRunTimeout 兜底
// （排队超时归为 ErrSpeakerBaselineBusy，与真正的转码超时分开，
// 否则日志里「转码超时」会把根本没开始转码的排队等待误报成 ffmpeg 卡住）。
const speakerBaselinePCMTranscodeConcurrency = 4

// speakerBaselinePCMTranscodeGate 限制全局并发转码数，见常量注释。
var speakerBaselinePCMTranscodeGate = semaphore.NewWeighted(speakerBaselinePCMTranscodeConcurrency)

// transcodeSpeakerBaselinePCMFromSource 从**原音频**按基准区间重切出 16k 单声道 wav。
//
// ## 为什么不复用已切好的 mp3 切片
//
// 切片是给人听的播放产物（mp3，有损）。mp3 会把 16kHz 音频的有效带宽从
// 8kHz 砍到约 5.7kHz，而端侧声纹的**另一条**输入链路（按转写段号取段音频，
// 见 OpenTranscriptSegmentPCM）是从原音频直转 PCM，带宽 8kHz。
//
// 两条链路带宽不一致时，campplus 算出的向量会系统性偏移：
// 同一个人跨录音相似度被整体拉低（实测同人 mean 0.474，
// 而全带宽链路 0.618），于是「本来能认出」的变成「卡在阈值边缘」。
//
// 所以声纹这条链路必须绕过 mp3 切片，直接从原音频重切 —— 与段音频链路同构。
//
// ## 提纯必须重做
//
// 切片的 mp3 里已经用 silenceremove 去过静音，但那是**切片的**产物。
// 这里从原音频重切，必须重跑同一套 silenceremove，否则基准会重新
// 包含静音段，提纯白做（实测一条 11.76s 的基准里 48% 是静音）。
func transcodeSpeakerBaselinePCMFromSource(ctx context.Context, audioKey string, startMs, endMs int64) ([]byte, error) {
	// 调用方（HTTP handler）传的是请求 ctx，客户端断开时会取消；这里再加一层
	// 硬超时，防止客户端一直挂着不断开。排队等信号量也算在这 60s 内。
	ctx, cancel := context.WithTimeout(ctx, speakerBaselinePCMRunTimeout)
	defer cancel()

	if err := speakerBaselinePCMTranscodeGate.Acquire(ctx, 1); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSpeakerBaselineBusy, err)
	}
	defer speakerBaselinePCMTranscodeGate.Release(1)

	ffmpegPath, err := speakerBaselineFFmpegPath()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrFFmpegNotAvailable, err)
	}

	// 原音频在对象存储里：优先让 ffmpeg 直读签名地址（HTTP Range 按需读），
	// 失败再整段落盘。与段音频链路同一套直读降级策略。
	if !speakerBaselineDirectReadBlocked(audioKey) {
		if rawURL, ok := speakerBaselineSignedURL(audioKey); ok {
			data, runErr := runSpeakerBaselineSegmentPCMFFmpeg(ctx, ffmpegPath, rawURL, startMs, endMs)
			if runErr == nil {
				return data, nil
			}
			if ctx.Err() != nil {
				return nil, fmt.Errorf("%w: %v", ErrSpeakerBaselineTimeout, ctx.Err())
			}
			blockSpeakerBaselineDirectRead(audioKey)
			logger.SysErrorf("【声纹 PCM】原音频 %s 直读失败，改为下载后重切（%s）",
				audioKey, sanitizeSpeakerBaselineError(runErr))
		}
	}

	inputPath, cleanup, err := materializeSpeakerBaselinePCMInput(audioKey)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	return runSpeakerBaselinePCMFromSourceFFmpeg(ctx, ffmpegPath, inputPath, startMs, endMs)
}

// runSpeakerBaselinePCMFromSourceFFmpeg 从原音频切 [startMs,endMs) 并提纯成 16k 单声道 wav。
//
// 与 runSpeakerBaselineSegmentPCMFFmpeg（段音频链路）的区别只有一个：
// 这里多了 silenceremove。段音频的边界来自云端 ASR 的说话人分段，天然不含大段静音；
// 而基准区间是用户在转写里**框选**的，很容易框进大段静音（实测 48%），
// 不剔掉的话向量会被静音污染。
//
// silenceremove 的参数必须与切片链路（runSpeakerBaselineFFmpeg）完全一致，
// 否则「播放的样本」与「声纹用的样本」不是同一段东西，排查时会很困惑。
func runSpeakerBaselinePCMFromSourceFFmpeg(ctx context.Context, ffmpegPath, input string, startMs, endMs int64) ([]byte, error) {
	workDir, err := os.MkdirTemp("", "speaker-baseline-src-pcm-*")
	if err != nil {
		return nil, fmt.Errorf("创建基准音频临时目录失败: %w", err)
	}
	defer os.RemoveAll(workDir)

	outputPath := filepath.Join(workDir, "baseline."+speakerBaselinePCMFormat)
	args := []string{
		"-y",
		"-ss", strconv.FormatFloat(float64(startMs)/1000, 'f', 3, 64),
		"-t", strconv.FormatFloat(float64(endMs-startMs)/1000, 'f', 3, 64),
		"-i", input,
		"-vn",
		"-ac", "1",
		"-ar", speakerBaselinePCMSampleHz,
		// 与切片链路同参数：去掉首尾与中间静音。
		"-af", "silenceremove=stop_periods=-1:stop_duration=0.3:stop_threshold=-35dB",
		"-c:a", speakerBaselinePCMEncoder,
		"-f", speakerBaselinePCMFormat,
		outputPath,
	}
	if err := speakerBaselineRunner.Run(ctx, ffmpegPath, args...); err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("%w: %v", ErrSpeakerBaselineTimeout, ctx.Err())
		}
		return nil, fmt.Errorf("%w: %s", ErrSpeakerBaselinePCMUnavailable, sanitizeSpeakerBaselineError(err))
	}
	data, err := os.ReadFile(outputPath)
	if err != nil {
		return nil, fmt.Errorf("%w: 读取基准音频失败: %v", ErrSpeakerBaselinePCMUnavailable, err)
	}
	if len(data) <= 44 {
		// 只有 wav header：该区间提纯后什么都没剩（纯静音）。
		return nil, ErrSpeakerBaselineSoundUnknown
	}
	return data, nil
}

// transcodeSpeakerBaselinePCM 把一个已完成的切片 key 转成 16k 单声道 wav。
func transcodeSpeakerBaselinePCM(ctx context.Context, storageKey string) ([]byte, error) {
	// 调用方（HTTP handler）传的是请求 ctx，客户端断开时会取消；这里再加一层
	// 硬超时，防止客户端一直挂着不断开。排队等信号量也算在这 60s 内。
	ctx, cancel := context.WithTimeout(ctx, speakerBaselinePCMRunTimeout)
	defer cancel()

	// 全局并发闸门：不同基准的请求在这里排队，避免几十个 ffmpeg 同时抢 CPU。
	// 客户端提前断开时 ctx 取消会让排队立即退出，不会白占一个名额。
	// 排队等不到名额不是转码超时（ffmpeg 根本还没启动），单独归类，
	// 否则排查时会对着一条「转码超时」日志查一个不存在的慢 ffmpeg。
	if err := speakerBaselinePCMTranscodeGate.Acquire(ctx, 1); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSpeakerBaselineBusy, err)
	}
	defer speakerBaselinePCMTranscodeGate.Release(1)

	ffmpegPath, err := speakerBaselineFFmpegPath()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrFFmpegNotAvailable, err)
	}

	// 切片本身在对象存储里：优先让 ffmpeg 直读签名地址，失败再落盘。
	if !speakerBaselineDirectReadBlocked(storageKey) {
		if rawURL, ok := speakerBaselineSignedURL(storageKey); ok {
			data, runErr := runSpeakerBaselinePCMFFmpeg(ctx, ffmpegPath, rawURL)
			if runErr == nil {
				return data, nil
			}
			if ctx.Err() != nil {
				return nil, fmt.Errorf("%w: %v", ErrSpeakerBaselineTimeout, ctx.Err())
			}
			blockSpeakerBaselineDirectRead(storageKey)
			logger.SysErrorf("【声纹 PCM】切片 %s 直读失败，改为下载后转码（%s）",
				storageKey, sanitizeSpeakerBaselineError(runErr))
		}
	}

	inputPath, cleanup, err := materializeSpeakerBaselinePCMInput(storageKey)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	return runSpeakerBaselinePCMFFmpeg(ctx, ffmpegPath, inputPath)
}

// materializeSpeakerBaselinePCMInput 把切片落成 ffmpeg 可寻址的输入。
//
// 直接复用切片链路已有的源音频缓存（loadSpeakerBaselineSource）：同一份 mp3
// 没必要存两份（两份缓存 = 磁盘翻倍 + 两套 TTL 各自过期），而且那边已经处理了
// key 去空格与「对象不存在 / 存储抖动」的错误分类，重复实现只会让两边慢慢分叉。
func materializeSpeakerBaselinePCMInput(storageKey string) (string, func(), error) {
	path, err := loadSpeakerBaselineSource(storageKey)
	if err != nil {
		return "", func() {}, err
	}
	return path, func() {}, nil
}

// runSpeakerBaselinePCMFFmpeg 重采样为 16k 单声道并读回 wav。
func runSpeakerBaselinePCMFFmpeg(ctx context.Context, ffmpegPath, input string) ([]byte, error) {
	workDir, err := os.MkdirTemp("", "speaker-pcm-*")
	if err != nil {
		return nil, fmt.Errorf("创建 PCM 临时目录失败: %w", err)
	}
	defer os.RemoveAll(workDir)

	outputPath := filepath.Join(workDir, "voiceprint."+speakerBaselinePCMFormat)
	args := []string{
		"-y",
		"-i", input,
		"-vn",
		"-ac", "1",
		"-ar", speakerBaselinePCMSampleHz,
		"-c:a", speakerBaselinePCMEncoder,
		"-f", speakerBaselinePCMFormat,
		outputPath,
	}
	if err := speakerBaselineRunner.Run(ctx, ffmpegPath, args...); err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("%w: %v", ErrSpeakerBaselineTimeout, ctx.Err())
		}
		return nil, fmt.Errorf("%w: %s", ErrSpeakerBaselinePCMUnavailable, sanitizeSpeakerBaselineError(err))
	}
	data, err := os.ReadFile(outputPath)
	if err != nil {
		return nil, fmt.Errorf("%w: 读取 PCM 产物失败: %v", ErrSpeakerBaselinePCMUnavailable, err)
	}
	if len(data) <= 44 {
		// 只有 wav header、没有采样数据：切片本身是静音或损坏。
		return nil, ErrSpeakerBaselineSoundUnknown
	}
	return data, nil
}

// ============= PCM 缓存（进程内 + 磁盘，按 baselineID+版本隔离） =============

var speakerBaselinePCMMemMu sync.Mutex
var speakerBaselinePCMMemCache = map[string][]byte{}
var speakerBaselinePCMMemBytes int64

// speakerBaselinePCMCacheKey 用 baselineID + 切片 key + 取音来源组成缓存键。
//
// 为什么要把「来源」也编进 key：同一条基准有两条取音路径 ——
// 从原音频全带宽重切（正常）与转 mp3 切片（老数据 / 原音频丢失兜底）。
// 两条路径产出的带宽不同，向量也不同。若共用一个 key，先跑的那条会把
// 另一条的结果顶掉，导致「同一条基准的相似度忽高忽低」这种难查的问题。
//
// 切片 key 仍参与 hash：同一条基准被重新切片（版本变化）后 key 会变，缓存自然失效。
func speakerBaselinePCMCacheKey(eid, baselineID int64, storageKey string, fromSource bool) string {
	source := "clip"
	if fromSource {
		source = "src"
	}
	sum := sha1.Sum([]byte(storageKey))
	return fmt.Sprintf("%d-%d-%s-%s", eid, baselineID, hex.EncodeToString(sum[:8]), source)
}

func speakerBaselinePCMDiskPath(key string) string {
	return filepath.Join(speakerBaselinePCMCacheDir, key+"."+speakerBaselinePCMFormat)
}

func loadSpeakerBaselinePCMFromCache(key string) ([]byte, bool) {
	speakerBaselinePCMMemMu.Lock()
	if data, ok := speakerBaselinePCMMemCache[key]; ok {
		speakerBaselinePCMMemMu.Unlock()
		return data, true
	}
	speakerBaselinePCMMemMu.Unlock()

	path := speakerBaselinePCMDiskPath(key)
	info, err := os.Stat(path)
	if err != nil || time.Since(info.ModTime()) >= speakerBaselinePCMCacheTTL {
		return nil, false
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) <= 44 {
		return nil, false
	}
	_ = os.Chtimes(path, time.Now(), time.Now())
	speakerBaselinePCMMemMu.Lock()
	if _, exists := speakerBaselinePCMMemCache[key]; !exists {
		speakerBaselinePCMMemBytes += int64(len(data))
	}
	speakerBaselinePCMMemCache[key] = data
	if speakerBaselinePCMMemBytes > speakerBaselinePCMMemCacheLimit {
		speakerBaselinePCMMemCache = map[string][]byte{}
		speakerBaselinePCMMemBytes = 0
	}
	speakerBaselinePCMMemMu.Unlock()
	return data, true
}

func storeSpeakerBaselinePCMCache(key string, data []byte) {
	speakerBaselinePCMMemMu.Lock()
	if _, exists := speakerBaselinePCMMemCache[key]; !exists {
		speakerBaselinePCMMemBytes += int64(len(data))
	}
	speakerBaselinePCMMemCache[key] = data
	// 超上限整表清空：见 speakerBaselinePCMMemCacheLimit 的注释。
	if speakerBaselinePCMMemBytes > speakerBaselinePCMMemCacheLimit {
		speakerBaselinePCMMemCache = map[string][]byte{}
		speakerBaselinePCMMemBytes = 0
	}
	speakerBaselinePCMMemMu.Unlock()

	path := speakerBaselinePCMDiskPath(key)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		logger.SysErrorf("【声纹 PCM】缓存落盘失败 %s: %v", path, err)
		return
	}
	speakerBaselinePCMEvictTick.Add(1)
	if speakerBaselinePCMEvictTick.Load()%speakerBaselinePCMEvictEvery == 0 {
		evictSpeakerBaselinePCMCache()
	}
}

// speakerBaselinePCMEvictEvery 每落盘这么多次才扫一次目录做容量淘汰。
//
// 淘汰要 ReadDir 扫全目录并排序（1GB 上限下约数千个文件）。端侧同步会连续落盘
// 几十条，逐次全扫就是几十轮 O(n log n)，比转码本身还贵。缓存是纯派生物，
// 多留一会儿只占磁盘，不影响正确性，所以攒批淘汰。
const speakerBaselinePCMEvictEvery = 32

// speakerBaselinePCMEvictTick 落盘计数，见 speakerBaselinePCMEvictEvery。
//
// 必须原子：storeSpeakerBaselinePCMCache 由不同基准的并发转码共同调用
// （闸门允许 4 个），普通 int 自增就是数据竞争。
var speakerBaselinePCMEvictTick atomic.Int64

// evictSpeakerBaselinePCMCache 超过容量上限时按最久未用淘汰（与源音频缓存同策略）。
func evictSpeakerBaselinePCMCache() {
	dir := speakerBaselinePCMCacheDir
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type cachedPCM struct {
		path    string
		modTime time.Time
		size    int64
	}
	items := make([]cachedPCM, 0, len(entries))
	var total int64
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		info, statErr := entry.Info()
		if statErr != nil {
			continue
		}
		items = append(items, cachedPCM{
			path:    filepath.Join(dir, entry.Name()),
			modTime: info.ModTime(),
			size:    info.Size(),
		})
		total += info.Size()
	}
	if total <= speakerBaselinePCMCacheSize {
		return
	}
	// 最久未用的先删（entries 顺序不保证，显式排序取稳定语义）。
	sort.Slice(items, func(i, j int) bool { return items[i].modTime.Before(items[j].modTime) })
	for _, item := range items {
		if total <= speakerBaselinePCMCacheSize {
			break
		}
		if err := os.Remove(item.path); err != nil {
			continue
		}
		total -= item.size
	}
}

// ============= 声纹库增量同步 =============

// SpeakerBaselineRegistryItem 声纹库同步的一行：谁、哪条基准、能否现在就取。
type SpeakerBaselineRegistryItem struct {
	BaselineID  string `json:"baseline_id"`
	ContactID   string `json:"contact_id"`
	ContactName string `json:"contact_name,omitempty"`
	CreatedTime int64  `json:"created_time"`
}

// SpeakerBaselineRegistryPage 增量同步的一页。
type SpeakerBaselineRegistryPage struct {
	Items      []SpeakerBaselineRegistryItem `json:"items"`
	NextCursor string                        `json:"next_cursor"`
	// HasMore 为 true 时下次还用 next_cursor 拉，为 false 表示已扫到尾部。
	HasMore bool `json:"has_more"`
}

// speakerBaselineRegistryMaxLimit 单页上限。声纹同步是后台低优先级动作，
// 单页太大只会让端侧一次算几十条向量卡住 UI。
const speakerBaselineRegistryMaxLimit = 100

// ListSpeakerBaselineRegistry 按游标列本企业已切片完成的基准（端侧声纹库增量同步用）。
//
// 与 ListSpeakerBaselines 的区别：
//   - 这里**不按 contact 过滤**，一次给出全企业的增量，端侧自己决定要谁；
//   - 只回最小身份信息，音频由端侧按 baseline_id 逐条取（避免一次几十 MB）；
//   - 仍按录音库权限过滤：看不见来源录音的人，不该拿到它的声音样本。
func ListSpeakerBaselineRegistry(ctx context.Context, eid, userID, afterBaselineID int64, limit int) (*SpeakerBaselineRegistryPage, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > speakerBaselineRegistryMaxLimit {
		limit = speakerBaselineRegistryMaxLimit
	}

	// 逐页往后翻：被权限过滤掉的行不能让端侧卡在一个空游标上。
	//
	// 但有翻页上限：一个「看得见 0 条录音」的用户，如果企业里有一万条基准，
	// 不加限制就会在一次 HTTP 请求里扫完整张表（每页还要批量查文件 + 人员 +
	// 权限）。扫到上限就返回「本次没有，游标已前进」，端侧下次接着翻即可 ——
	// 语义上不会漏人，只是分多次返回。
	const maxRegistryScanPages = 10
	cursor := afterBaselineID
	for page := 0; page < maxRegistryScanPages; page++ {
		refs, err := model.ListFinishedSpeakerBaselineIDs(ctx, eid, cursor, limit)
		if err != nil {
			return nil, err
		}
		if len(refs) == 0 {
			return &SpeakerBaselineRegistryPage{Items: []SpeakerBaselineRegistryItem{}, HasMore: false}, nil
		}

		items, err := filterSpeakerBaselineRegistryVisible(ctx, eid, userID, refs)
		if err != nil {
			return nil, err
		}

		cursor = refs[len(refs)-1].ID
		hasMore := len(refs) == limit
		if len(items) > 0 || !hasMore {
			return &SpeakerBaselineRegistryPage{
				Items:      items,
				NextCursor: encodeHashID(cursor),
				HasMore:    hasMore,
			}, nil
		}
	}
	// 扫到上限仍全被过滤。
	//
	// **必须返回 has_more=false**，不能返回 true：端侧只按 has_more 决定
	// 是否继续翻，若这里恒为 true 且一条都返回不了（例如用户对全部录音库
	// 都无权限），端侧会无限翻页 —— 每轮扫 10 页 × 100 条，永远翻不到头。
	//
	// 代价：本次没扫到的部分要等下次调用（端侧下次同步会从 afterBaselineID
	// 重新开始，因为没有游标可存）。这是「宁可这次少给，也不能让端侧卡死」
	// 的取舍 —— 权限全无的用户本来也拿不到任何数据。
	return &SpeakerBaselineRegistryPage{
		Items:      []SpeakerBaselineRegistryItem{},
		NextCursor: encodeHashID(cursor),
		HasMore:    false,
	}, nil
}

// filterSpeakerBaselineRegistryVisible 批量做一次录音库权限判定，避免逐条查库。
func filterSpeakerBaselineRegistryVisible(ctx context.Context, eid, userID int64, refs []model.SpeakerBaselineRef) ([]SpeakerBaselineRegistryItem, error) {
	baselineIDs := make([]int64, 0, len(refs))
	for _, ref := range refs {
		baselineIDs = append(baselineIDs, ref.ID)
	}
	var rows []model.RecordingSpeakerBaseline
	if err := model.DB.WithContext(ctx).
		Where("eid = ? AND id IN ?", eid, baselineIDs).
		Find(&rows).Error; err != nil {
		return nil, err
	}
	rowByID := make(map[int64]*model.RecordingSpeakerBaseline, len(rows))
	fileIDs := make([]int64, 0, len(rows))
	for i := range rows {
		rowByID[rows[i].ID] = &rows[i]
		fileIDs = append(fileIDs, rows[i].FileID)
	}
	files, err := model.GetFilesByIDs(eid, fileIDs)
	if err != nil {
		return nil, err
	}
	fileByID := make(map[int64]*model.File, len(files))
	for i := range files {
		fileByID[files[i].ID] = &files[i]
	}

	// 人员名一次性批量取，避免一人一次查询（一页最多 100 人）。
	contactIDs := make([]int64, 0, len(rows))
	seenContact := map[int64]bool{}
	for i := range rows {
		if seenContact[rows[i].ContactID] {
			continue
		}
		seenContact[rows[i].ContactID] = true
		contactIDs = append(contactIDs, rows[i].ContactID)
	}
	// 人员名与归属一次性批量取：手动样本（file_id = 0）的可见性取决于归属，
	// 不能在逐条循环里再查一次。
	nameByContact := map[int64]string{}
	ownerByContact := map[int64]int64{}
	if len(contactIDs) > 0 {
		var contacts []model.RecordingMemoryEntity
		if err := model.DB.WithContext(ctx).
			Where("eid = ? AND id IN ? AND is_deleted = ? AND merged_into_id = 0 AND entity_type = 'person'", eid, contactIDs, false).
			Find(&contacts).Error; err == nil {
			for i := range contacts {
				nameByContact[contacts[i].ID] = contacts[i].CanonicalName
				ownerByContact[contacts[i].ID] = contacts[i].OwnerID
			}
		}
	}

	// 权限一次批量解析：逐库调 GetUserPermission 会为每个 library 新建一次
	// resolver（重查用户 / 空间 / 权限表），一页 100 条不同库就是 100 轮。
	libraryIDs := make([]int64, 0, len(fileByID))
	seenLibrary := map[int64]bool{}
	for _, file := range fileByID {
		if seenLibrary[file.LibraryID] {
			continue
		}
		seenLibrary[file.LibraryID] = true
		libraryIDs = append(libraryIDs, file.LibraryID)
	}
	permissions, permErr := BatchGetUserPermissions(
		eid, model.RESOURCE_TYPE_LIBRARY, libraryIDs, userID, ctx,
	)
	if permErr != nil {
		// fail-closed：权限解析不出来就一条不给。但不记日志的话，
		// 「权限服务故障」会被伪装成「你什么都看不见」，端侧还会一直翻页。
		logger.SysErrorf("【声纹库】用户%d（企业%d）解析知识库权限：失败（%v），本次同步按无权限处理", userID, eid, permErr)
	}

	items := make([]SpeakerBaselineRegistryItem, 0, len(refs))
	for _, ref := range refs {
		row := rowByID[ref.ID]
		if row == nil {
			continue
		}
		// 人员被合并/删除后，旧基准不该再进入端侧声纹库（会让一个人有两个名字）。
		if _, ok := nameByContact[row.ContactID]; !ok {
			continue
		}
		// 手动录制的声音基准没有来源录音（file_id = 0），权限跟着**人员归属**走：
		// 只有人员的主人才能把这条样本同步进自己设备的声纹库。
		//
		// 注意 ownerByContact 里已经按「未删除 / 未合并 / person」筛过，
		// 所以这里只需要比 owner，不用再查一次实体。
		if row.FileID <= 0 {
			if ownerByContact[row.ContactID] != userID {
				continue
			}
			items = append(items, SpeakerBaselineRegistryItem{
				BaselineID:  encodeHashID(row.ID),
				ContactID:   encodeHashID(row.ContactID),
				ContactName: nameByContact[row.ContactID],
				CreatedTime: row.CreatedTime,
			})
			continue
		}
		file := fileByID[row.FileID]
		if file == nil {
			continue
		}
		// 来源录音已软删：它的声纹样本不该再进端侧库（否则删掉的会议仍能被认出人）。
		// GetFilesByIDs 是全仓通用查询、不过滤软删，所以在这里显式挡。
		if file.IsDeleted {
			continue
		}
		if permissions[file.LibraryID] < model.PERMISSION_VIEW_ONLY {
			continue
		}
		items = append(items, SpeakerBaselineRegistryItem{
			BaselineID:  encodeHashID(row.ID),
			ContactID:   encodeHashID(row.ContactID),
			ContactName: nameByContact[row.ContactID],
			CreatedTime: row.CreatedTime,
		})
	}
	return items, nil
}

// DecodeSpeakerBaselineRegistryCursor 游标是 HashID。
//
// 不能直接用 hashids.TryParseID：它会把任意垃圾字符串也解成一个数字，
// 端侧传个脏游标就会静默跳过一大批人（声纹库里永远缺几个人）。
// 这里要求「解码后再编码 == 原串」，不满足就当从头开始（宁可重算，不漏人）。
func DecodeSpeakerBaselineRegistryCursor(cursor string) int64 {
	trimmed := strings.TrimSpace(cursor)
	if trimmed == "" {
		return 0
	}
	id, err := hashids.Decode(trimmed)
	if err != nil || id <= 0 {
		return 0
	}
	if again, encErr := hashids.Encode(id); encErr != nil || again != trimmed {
		return 0
	}
	return id
}
