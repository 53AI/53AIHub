package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/model"
)

// 上传后自动认人：按「转写段号」取该段音频的 16k 单声道 PCM。
//
// ## 为什么需要这个接口
//
// 录音上传后由云端 ASR（通义听悟）转写并做说话人分离，产出
// `A说话人 / B说话人` 这样的匿名标签。端侧声纹库知道「谁是张智伟」，
// 但云端不知道 —— 所以要在转写完成后，让端侧对着**云端自己的分段**
// 再认一遍，命中的自动调 bind-speaker 绑定。
//
// ## 为什么不复用端侧的时间轴
//
// 端侧（paraformer + silero VAD）和云端（通义听悟 diarization）的分段
// **完全不一样**：切句边界、句数、说话人编号都不同。拿端侧时间轴去映射
// 云端段落必然错位。所以这里按「云端转写的段号」取音频：
// 段号 → 该段在转写里的时间区间 → 从原音频切出来。
//
// ## 为什么切成 PCM 而不是回 mp3
//
// 与 OpenSpeakerBaselinePCM 同因：端侧 campplus 只吃 16kHz 单声道 PCM，
// App 侧没有 mp3 解码能力。

const (
	// speakerBaselineSegmentPCMMaxDurationMs 单段最长时长。
	//
	// 一段转写通常几秒，但云端偶尔会把长静音并进同一段（几十秒）。
	// 声纹判定只需要 2~3 秒有效语音，切太长只是白花转码时间和带宽。
	// 超过这个长度就截前 N 秒 —— 对声纹来说足够，且避免端侧一次拉几十 MB。
	speakerBaselineSegmentPCMMaxDurationMs int64 = 15_000

	// speakerBaselineSegmentPCMMinDurationMs 单段最短时长。
	// 太短的段声纹不可靠（端侧有同样的 1.5s 门槛），直接判「不值得认」。
	speakerBaselineSegmentPCMMinDurationMs int64 = 500
)

var (
	// ErrSpeakerBaselineSegmentInvalid 段号越界 / 该段没有时间戳。
	ErrSpeakerBaselineSegmentInvalid = errors.New("转写段号不合法或该段没有时间信息")
	// ErrSpeakerBaselineSegmentTooShort 该段太短，声纹不可靠。
	ErrSpeakerBaselineSegmentTooShort = errors.New("该段语音太短，无法用于声纹识别")
)

// TranscriptSegmentAudio 按段号取到的音频。
type TranscriptSegmentAudio struct {
	Data []byte
	Mime string
	// StartMs/EndMs 是**实际切片**的区间（可能因超长被截断）。
	StartMs int64
	EndMs   int64
	// SegmentIndex 段号（1 基，与前端渲染的段落一致）。
	SegmentIndex int
	// SpeakerLabel 该段的原始说话人标签（如 `A说话人`），端侧据此决定绑给谁。
	SpeakerLabel string
}

// OpenTranscriptSegmentPCM 取转写第 segmentIndex 段（1 基）的音频，返回 16k 单声道 wav。
//
// 段号与时间戳都取自**云端转写本身**（`ParseTranscriptSegments` 的解析结果），
// 因此与 bind-speaker 的 `segments[].index/time` 完全同源 —— 端侧拿到音频
// 认出人之后，可以原样把段号回传给 bind-speaker。
func OpenTranscriptSegmentPCM(ctx context.Context, eid, userID, fileID int64, segmentIndex int) (*TranscriptSegmentAudio, error) {
	if segmentIndex <= 0 {
		return nil, ErrSpeakerBaselineSegmentInvalid
	}
	file, err := GetViewableRecordingFile(ctx, eid, userID, fileID)
	if err != nil {
		return nil, err
	}

	segments, err := loadTranscriptSegments(ctx, eid, file)
	if err != nil {
		return nil, err
	}
	if segmentIndex > len(segments) {
		return nil, ErrSpeakerBaselineSegmentInvalid
	}
	seg := segments[segmentIndex-1]
	if seg.StartMs <= 0 && strings.TrimSpace(seg.Time) == "" {
		// 没有时间戳的段落（老数据 / 纯文本转写）切不出来。
		return nil, ErrSpeakerBaselineSegmentInvalid
	}

	endMs := SpeakerSegmentEndMs(segments, seg, file.DurationMs)
	startMs := seg.StartMs
	// 末段且 file.DurationMs 未知（老数据 / 时长探测失败）时，
	// SpeakerSegmentEndMs 会回退到 0，此时不能直接判「段号不合法」——
	// 那是数据缺时长，不是段号错。用「起始 + 默认段长」兜底切一小段：
	// 声纹只需要 2~3 秒有效语音，切到哪算到哪，ffmpeg 超出音频尾部
	// 也只会产出更短的产物（不会报错）。
	if endMs <= startMs {
		endMs = startMs + speakerBaselineSegmentPCMMaxDurationMs
	}
	if endMs-startMs < speakerBaselineSegmentPCMMinDurationMs {
		return nil, ErrSpeakerBaselineSegmentTooShort
	}
	// 超长段只取前 N 秒：声纹判定不需要整段。
	if endMs-startMs > speakerBaselineSegmentPCMMaxDurationMs {
		endMs = startMs + speakerBaselineSegmentPCMMaxDurationMs
	}

	_, audioKey := resolveRecordingAudioKey(file)
	if strings.TrimSpace(audioKey) == "" {
		return nil, ErrSpeakerBaselineAudioMissing
	}

	data, err := transcodeSpeakerBaselineSegmentPCM(ctx, audioKey, startMs, endMs)
	if err != nil {
		return nil, err
	}
	return &TranscriptSegmentAudio{
		Data:         data,
		Mime:         speakerBaselinePCMMime,
		StartMs:      startMs,
		EndMs:        endMs,
		SegmentIndex: segmentIndex,
		SpeakerLabel: seg.Speaker,
	}, nil
}

// loadTranscriptSegments 读出该录音的转写段落（与 bind-speaker 同源）。
//
// 优先 FileBody，为空时从 Summary(-1) 渲染自愈 —— 与
// BindTranscriptSpeakerToContact 的取法保持一致，避免两处对「转写是什么」
// 产生不同理解（否则端侧认出的段号与绑定时的段号会错位）。
func loadTranscriptSegments(ctx context.Context, eid int64, file *model.File) ([]TranscriptSegment, error) {
	var content string
	if fileBody, err := model.GetLastFileBodyByFileID(eid, file.ID); err == nil && fileBody != nil {
		content, _ = fileBody.GetContent()
	}
	if strings.TrimSpace(content) == "" {
		if summary, serr := model.GetSummaryByTemplateID(file.ID, -1); serr == nil && summary != nil {
			if rendered, rerr := RenderTranscriptMarkdown(
				string(summary.SummaryContent), strings.TrimSpace(file.GetAccurateFileName()),
			); rerr == nil {
				content = rendered
			}
		}
	}
	if strings.TrimSpace(content) == "" {
		return nil, ErrRecordingTranscriptEmpty
	}
	return ParseTranscriptSegments(content), nil
}

// transcodeSpeakerBaselineSegmentPCM 从原音频切 [startMs,endMs) 并转成 16k 单声道 wav。
//
// 与 transcodeSpeakerBaselinePCM 的区别：那个转的是**已经切好的 mp3 切片**，
// 这个直接从**整段原音频**按时间切 + 重采样一步完成，少一次中间落盘。
func transcodeSpeakerBaselineSegmentPCM(ctx context.Context, audioKey string, startMs, endMs int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, speakerBaselinePCMRunTimeout)
	defer cancel()

	ffmpegPath, err := speakerBaselineFFmpegPath()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrFFmpegNotAvailable, err)
	}

	// 优先 ffmpeg 直读签名地址（HTTP Range 按需读，不必先下整段录音）。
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
			logger.SysErrorf("【段音频】原音频 %s 直读失败，改为下载后切片（%s）",
				audioKey, sanitizeSpeakerBaselineError(runErr))
		}
	}

	inputPath, cleanup, err := materializeSpeakerBaselinePCMInput(audioKey)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	return runSpeakerBaselineSegmentPCMFFmpeg(ctx, ffmpegPath, inputPath, startMs, endMs)
}

// runSpeakerBaselineSegmentPCMFFmpeg 切片 + 重采样为 16k 单声道 wav。
func runSpeakerBaselineSegmentPCMFFmpeg(ctx context.Context, ffmpegPath, input string, startMs, endMs int64) ([]byte, error) {
	workDir, err := os.MkdirTemp("", "speaker-seg-pcm-*")
	if err != nil {
		return nil, fmt.Errorf("创建段音频临时目录失败: %w", err)
	}
	defer os.RemoveAll(workDir)

	outputPath := filepath.Join(workDir, "segment."+speakerBaselinePCMFormat)
	args := []string{
		"-y",
		"-ss", strconv.FormatFloat(float64(startMs)/1000, 'f', 3, 64),
		"-t", strconv.FormatFloat(float64(endMs-startMs)/1000, 'f', 3, 64),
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
		return nil, fmt.Errorf("%w: 读取段音频失败: %v", ErrSpeakerBaselinePCMUnavailable, err)
	}
	if len(data) <= 44 {
		// 只有 wav header：该区间是静音或切片失败。
		return nil, ErrSpeakerBaselineSoundUnknown
	}
	return data, nil
}
