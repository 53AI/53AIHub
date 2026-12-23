package service

import (
	"context"
	"crypto/rand"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/common/storage"
	"github.com/53AI/53AIHub/common/utils/hashids"
	"github.com/53AI/53AIHub/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// 基准片段约束：太短切不出有效样本，长度不设上限（由音频总时长兜住）
const (
	SpeakerBaselineMinDurationMs int64 = 1000

	// 切片保持 mp3：它是**给人听的播放产物**（端侧直接用播放器打开），
	// 不是声纹模型的输入。
	//
	// 声纹模型走的是另一个接口（?format=pcm16k），那条链路从**原音频**
	// 全带宽重切，不经过这个有损产物 —— 因为 mp3 会把 16kHz 音频的
	// 有效带宽从 8kHz 砍到约 5.7kHz，与段音频链路（直转 PCM）带宽不一致，
	// 会系统性拉低同一个人的跨录音相似度。
	//
	// 为什么不把切片也换成 flac：App 侧把切片字节硬编码成 `.mp3` 后缀
	// 落临时文件再播（speaker_baseline_list.dart），换格式会打破这个假设。
	// 播放用有损完全够用，没必要为此改客户端。
	speakerBaselineClipFormat = "mp3"
	speakerBaselineClipMime   = "audio/mpeg"

	// 直读地址在某些 ffmpeg 构建上不可用（例如静态构建的 getaddrinfo 缺陷），
	// 失败后短期改用下载整段，避免每次请求都白试一次。
	speakerBaselineDirectReadBackoff = 10 * time.Minute
	// ffmpeg 的 stderr 会带整段构建信息，日志只保留一行摘要。
	speakerBaselineErrorMaxRunes = 200
	// 同一录音常被连续绑定多个片段，缓存源音频，避免每次都整段下载（大文件一次 5 秒级）。
	speakerBaselineSourceCacheTTL  = time.Hour
	speakerBaselineSourceCacheSize = int64(2) << 30
)

// speakerBaselineSourceCacheDir 源音频缓存目录，仅本进程使用，权限收到最紧。
var speakerBaselineSourceCacheDir = filepath.Join(os.TempDir(), "53aihub-speaker-baseline-cache")

var (
	ErrSpeakerBaselineRangeInvalid = errors.New("基准片段区间不合法：须显式给出起止时间，时长不少于 1 秒且不超出音频总时长")
	ErrSpeakerBaselineNotFound     = errors.New("基准片段不存在")
	ErrSpeakerBaselineAudioMissing = errors.New("原音频不可用，无法生成基准片段")
	ErrSpeakerBaselineTimeout      = errors.New("音频切片超时，请稍后重试")
	// ErrSpeakerBaselineStorageUnavailable 对象存储读写失败（下载源音频、上传产物）：多为抖动，值得等等再试。
	ErrSpeakerBaselineStorageUnavailable = errors.New("对象存储暂不可用，稍后重试")
	ErrTranscriptChanged                 = errors.New("转写已变更，请刷新后重选")
	// ErrSpeakerBaselineSilentClip 提纯后剩余语音太少（框选的区间基本是静音）。
	ErrSpeakerBaselineSilentClip = errors.New("这段几乎没有语音，请选择有人说话的时间段")
)

// 外部依赖注入点：单测不启动 ffmpeg、不落真实对象存储。
var (
	speakerBaselineFFmpegPath               = ResolveFFmpegToolchainPath
	speakerBaselineRunner     commandRunner = osCommandRunner{}
	// speakerBaselineProbe 需要**读 stdout**（silencedetect 的结果在输出里），
	// 而 commandRunner 只回 error。单独一个注入点，不动既有接口。
	speakerBaselineProbe = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, name, args...)
		return cmd.CombinedOutput()
	}
	speakerBaselineSaveFile   = func(key string, data []byte) error { return storage.StorageInstance.Save(data, key) }
	speakerBaselineDeleteFile = func(key string) error { return storage.StorageInstance.Delete(key) }
	speakerBaselineLoadFile   = func(key string) ([]byte, error) { return storage.StorageInstance.Load(key) }
	// Exists 用来区分「对象不存在」和「存储服务不可用」：两者的 Load 都可能报错，
	// 但语义完全不同（前者是数据问题、重试无用，后者是抖动、值得再试）。
	speakerBaselineExistsFile = func(key string) bool { return storage.StorageInstance.Exists(key) }
	speakerBaselineSignedURL  = func(key string) (string, bool) {
		store, ok := storage.StorageInstance.(*storage.AliyunOSSStorage)
		if !ok {
			return "", false
		}
		url, err := store.SignedURL(key, time.Hour)
		if err != nil {
			return "", false
		}
		return url, true
	}
	// 直读失败后按文件退避的截止时间：单文件读不了，不该让其它文件改走下载。
	speakerBaselineDirectReadBlockMu    sync.Mutex
	speakerBaselineDirectReadBlockedIds = map[string]time.Time{}
)

// TranscriptSegment 转写中的一个段落（Markdown 每一段 = 一句发言），Index 从 1 开始。
// Time 取自段落行首时间戳；无时间戳段落（纯文本行）Time 为空。
type TranscriptSegment struct {
	Index      int
	Line       int // Markdown 中的 0 基行号
	Time       string
	StartMs    int64
	RawSpeaker string
	Speaker    string // 清洗后的说话人名称（已剥头像与隐藏注释）
	Text       string // 台词正文（已剥头像与隐藏注释）
}

// SpeakerSegmentRef 前端选中的段落（Index 为 1 基段号，Time 用于校验转写未变更）。
type SpeakerSegmentRef struct {
	Index int    `json:"index"`
	Time  string `json:"time"`
}

// ParseTranscriptSegments 把转写 Markdown 解析为有序段落，段号与页面渲染的段落一一对应。
func ParseTranscriptSegments(md string) []TranscriptSegment {
	if strings.TrimSpace(md) == "" {
		return nil
	}
	var segments []TranscriptSegment
	for i, rawLine := range strings.Split(md, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		seg := TranscriptSegment{Line: i}
		switch m := transcriptLineWithTimeRE.FindStringSubmatch(rawLine); {
		case m != nil:
			seg.Time = m[1]
			seg.RawSpeaker = firstNonEmpty(strings.TrimSpace(m[2]), strings.TrimSpace(m[3]))
			seg.Text = strings.TrimSpace(m[4])
		default:
			if m := transcriptLineNoTimeRE.FindStringSubmatch(rawLine); m != nil {
				seg.RawSpeaker = firstNonEmpty(strings.TrimSpace(m[1]), strings.TrimSpace(m[2]))
				seg.Text = strings.TrimSpace(m[3])
			} else {
				seg.Text = line
			}
			// URL 防护：https://... 的 "https:" 不是说话人
			if isTranscriptProtocolName(seg.RawSpeaker) && strings.HasPrefix(seg.Text, "//") {
				seg.RawSpeaker = ""
				seg.Text = line
			}
		}
		seg.Speaker = cleanSpeakerName(seg.RawSpeaker)
		seg.StartMs = parseTranscriptClockMs(seg.Time)
		seg.Index = len(segments) + 1
		segments = append(segments, seg)
	}
	return segments
}

// ResolveSpeakerSegments 校验并解析前端选中的段落；段号越界或时间戳不符即判定转写已变更。
func ResolveSpeakerSegments(segments []TranscriptSegment, refs []SpeakerSegmentRef) ([]TranscriptSegment, error) {
	if len(refs) == 0 {
		return nil, nil
	}
	resolved := make([]TranscriptSegment, 0, len(refs))
	seen := make(map[int]struct{}, len(refs))
	for _, ref := range refs {
		if ref.Index < 1 || ref.Index > len(segments) {
			return nil, ErrTranscriptChanged
		}
		seg := segments[ref.Index-1]
		if expect := strings.TrimSpace(ref.Time); expect != "" && expect != seg.Time {
			return nil, ErrTranscriptChanged
		}
		if _, dup := seen[seg.Index]; dup {
			continue
		}
		seen[seg.Index] = struct{}{}
		resolved = append(resolved, seg)
	}
	return resolved, nil
}

// SpeakerSegmentEndMs 取段落结束时间：后续第一个更晚的段落起始；末段回退音频时长。
func SpeakerSegmentEndMs(segments []TranscriptSegment, seg TranscriptSegment, fileDurationMs int64) int64 {
	for _, next := range segments[seg.Index:] {
		if next.StartMs > seg.StartMs {
			return next.StartMs
		}
	}
	if fileDurationMs > seg.StartMs {
		return fileDurationMs
	}
	return 0
}

// ValidateSpeakerBaselineRange 校验基准片段区间是否合法。
func ValidateSpeakerBaselineRange(startMs, endMs, fileDurationMs int64) error {
	if startMs < 0 || endMs <= startMs {
		return ErrSpeakerBaselineRangeInvalid
	}
	duration := endMs - startMs
	if duration < SpeakerBaselineMinDurationMs {
		return ErrSpeakerBaselineRangeInvalid
	}
	if fileDurationMs > 0 && endMs > fileDurationMs {
		return ErrSpeakerBaselineRangeInvalid
	}
	return nil
}

// transcriptTextInRange 取基准区间覆盖的转写台词，作为"当时那段声音说的是这句话"的快照。
func transcriptTextInRange(segments []TranscriptSegment, startMs, endMs, fileDurationMs int64) string {
	texts := make([]string, 0, 4)
	for _, seg := range segments {
		if SpeakerSegmentEndMs(segments, seg, fileDurationMs) > startMs && seg.StartMs < endMs {
			texts = append(texts, seg.Text)
		}
	}
	return strings.Join(texts, " ")
}

// parseTranscriptClockMs 解析转写时间戳 HH:MM:SS 为毫秒，非法格式返回 0。
func parseTranscriptClockMs(clock string) int64 {
	parts := strings.Split(strings.TrimSpace(clock), ":")
	if len(parts) != 3 {
		return 0
	}
	hours, errH := strconv.Atoi(parts[0])
	minutes, errM := strconv.Atoi(parts[1])
	seconds, errS := strconv.Atoi(parts[2])
	if errH != nil || errM != nil || errS != nil {
		return 0
	}
	return (int64(hours)*3600 + int64(minutes)*60 + int64(seconds)) * 1000
}

// SpeakerBaselineItem 基准片段对外结构；对外 ID 一律 Hashid 编码。
type SpeakerBaselineItem struct {
	BaselineID     string `json:"baseline_id"`
	ContactID      string `json:"contact_id"`
	ContactName    string `json:"contact_name,omitempty"`
	SpeakerLabel   string `json:"speaker_label"`
	StartMs        int64  `json:"start_ms"`
	EndMs          int64  `json:"end_ms"`
	DurationMs     int64  `json:"duration_ms"`
	TranscriptText string `json:"transcript_text"`
	FileID         string `json:"file_id"`
	FileName       string `json:"file_name,omitempty"`
	CreatedTime    int64  `json:"created_time"`
	// Deletable 前端是否应显示「删除」按钮。
	//
	// 与权限判定同源，避免前端自己猜：来自录音的基准是 true（跟着录音库权限，
	// 能看见这个列表就说明有权限）；手动样本只有**录制人**能删 —— 别人删等于
	// 替人销毁不可逆的声纹样本。
	//
	// 用 bool 而不是 `user_id`：端侧不需要知道「谁录的」，只需要知道能不能删；
	// 多下发一个用户 id 只是多一处可被拿去猜的标识。
	Deletable bool `json:"deletable"`
}

// toSpeakerBaselineItem 组对外结构；[viewerUserID] 用于算「这条能不能删」。
func toSpeakerBaselineItem(baseline *model.RecordingSpeakerBaseline, file *model.File, contactName string, viewerUserID int64) SpeakerBaselineItem {
	item := SpeakerBaselineItem{
		BaselineID:     encodeHashID(baseline.ID),
		ContactID:      encodeHashID(baseline.ContactID),
		ContactName:    contactName,
		SpeakerLabel:   baseline.SpeakerLabel,
		StartMs:        baseline.StartMs,
		EndMs:          baseline.EndMs,
		DurationMs:     baseline.DurationMs,
		TranscriptText: strings.TrimSpace(string(baseline.TranscriptText)),
		FileID:         encodeHashID(baseline.FileID),
		CreatedTime:    baseline.CreatedTime,
		// 来自录音的基准：能走到这个列表就已经过了录音库权限，可删。
		// 手动样本：只有录制人可删（与 DeleteSpeakerBaseline 的判据一致）。
		Deletable: baseline.FileID > 0 || baseline.UserID == viewerUserID,
	}
	if file != nil {
		item.FileName = strings.TrimSpace(file.GetAccurateFileName())
	}
	return item
}

// ListSpeakerBaselines 按人员列基准；按录音库权限过滤不可见的来源录音。
func ListSpeakerBaselines(ctx context.Context, eid, userID, contactID int64, limit, offset int) ([]SpeakerBaselineItem, int64, error) {
	if contactID <= 0 {
		return nil, 0, ErrRecordingContactNotFound
	}
	// 必须先过归属校验：手动样本没有来源录音，权限不能靠 file → library 那条链，
	// 不在这里挡就会让同企业的别人看到「你的人员有几段声音」。
	var contactName string
	var contact model.RecordingMemoryEntity
	if err := model.DB.WithContext(ctx).
		Where("id = ? AND eid = ? AND owner_id = ? AND is_deleted = ? AND merged_into_id = ? AND entity_type = 'person'",
			contactID, eid, userID, false, 0).
		First(&contact).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, 0, ErrRecordingContactNotFound
		}
		return nil, 0, err
	}
	contactName = strings.TrimSpace(contact.CanonicalName)

	// 一人基准数量有限，先全量取回再做权限过滤与分页，避免 N+1 权限查询
	baselines, _, err := model.ListSpeakerBaselinesByContact(ctx, eid, contactID, 0, 0)
	if err != nil {
		return nil, 0, err
	}
	if len(baselines) == 0 {
		return []SpeakerBaselineItem{}, 0, nil
	}

	fileIDs := make([]int64, 0, len(baselines))
	for _, baseline := range baselines {
		fileIDs = append(fileIDs, baseline.FileID)
	}
	files, err := model.GetFilesByIDs(eid, fileIDs)
	if err != nil {
		return nil, 0, err
	}
	fileByID := make(map[int64]*model.File, len(files))
	for i := range files {
		fileByID[files[i].ID] = &files[i]
	}

	visible := make([]SpeakerBaselineItem, 0, len(baselines))
	permissions := make(map[int64]int)
	for i := range baselines {
		// 手动录制的声音基准没有来源录音（file_id = 0）：音频是企业内用户自己
		// 录给这个人员的，不存在「看不见某个录音库」的问题，直接可见。
		if baselines[i].FileID <= 0 {
			visible = append(visible, toSpeakerBaselineItem(&baselines[i], nil, contactName, userID))
			continue
		}
		file := fileByID[baselines[i].FileID]
		if file == nil {
			continue
		}
		permission, ok := permissions[file.LibraryID]
		if !ok {
			permission, _ = GetUserPermission(eid, model.RESOURCE_TYPE_LIBRARY, file.LibraryID, userID)
			permissions[file.LibraryID] = permission
		}
		if permission < model.PERMISSION_VIEW_ONLY {
			continue
		}
		visible = append(visible, toSpeakerBaselineItem(&baselines[i], file, contactName, userID))
	}

	total := int64(len(visible))
	return paginateSpeakerBaselines(visible, limit, offset), total, nil
}

func paginateSpeakerBaselines(items []SpeakerBaselineItem, limit, offset int) []SpeakerBaselineItem {
	if offset < 0 {
		offset = 0
	}
	if offset >= len(items) {
		return []SpeakerBaselineItem{}
	}
	items = items[offset:]
	if limit > 0 && limit < len(items) {
		items = items[:limit]
	}
	return items
}

// DeleteSpeakerBaseline 软删基准并清理切片文件。
func DeleteSpeakerBaseline(ctx context.Context, eid, userID, baselineID int64) error {
	baseline, err := model.GetSpeakerBaselineByID(ctx, eid, baselineID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrSpeakerBaselineNotFound
		}
		return err
	}
	if baseline.FileID > 0 {
		// 来自录音的基准：权限跟着来源录音库走（原有口径不变）。
		if _, err := GetViewableRecordingFile(ctx, eid, userID, baseline.FileID); err != nil {
			return err
		}
	} else {
		// 手动样本没有来源录音，权限跟着**录制人**走。
		//
		// 为什么不是「人员归属即可删」：手动样本是某个人对着提示念的，删掉它
		// 等于替别人销毁他的声纹样本（不可逆）。所以只允许录制人自己删；
		// 别人看得见（人员可见）但不能删，由 [ErrSpeakerBaselineManualNotOwner]
		// 明确告知原因，而不是笼统一句「无权操作」。
		if baseline.UserID != userID {
			return ErrSpeakerBaselineManualNotOwner
		}
	}
	if _, err := model.SoftDeleteSpeakerBaseline(ctx, eid, baselineID); err != nil {
		return err
	}
	if key := strings.TrimSpace(baseline.StorageKey); model.IsSpeakerBaselineFinished(key) {
		if derr := speakerBaselineDeleteFile(key); derr != nil {
			logger.Warnf(ctx, "【基准片段】清理切片文件失败: baselineID=%d err=%v", baselineID, derr)
		}
	}
	return nil
}

// OpenSpeakerBaselineAudio 返回基准切片音频字节与 MIME，供接口流式播放。
func OpenSpeakerBaselineAudio(ctx context.Context, eid, userID, baselineID int64) ([]byte, string, error) {
	baseline, err := model.GetSpeakerBaselineByID(ctx, eid, baselineID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, "", ErrSpeakerBaselineNotFound
		}
		return nil, "", err
	}
	if baseline.FileID > 0 {
		if _, err := GetViewableRecordingFile(ctx, eid, userID, baseline.FileID); err != nil {
			return nil, "", err
		}
	} else if err := ensureManualContactOwned(ctx, eid, userID, baseline.ContactID); err != nil {
		// 手动样本：能听的前提是「这个人员归你」，与列表口径一致。
		return nil, "", err
	}
	if !model.IsSpeakerBaselineFinished(strings.TrimSpace(baseline.StorageKey)) {
		return nil, "", ErrSpeakerBaselineNotFound
	}
	data, err := speakerBaselineLoadFile(baseline.StorageKey)
	if err != nil || len(data) == 0 {
		return nil, "", fmt.Errorf("%w: %v", ErrSpeakerBaselineAudioMissing, err)
	}
	mime := baseline.MimeType
	if mime == "" {
		mime = speakerBaselineClipMime
	}
	return data, mime, nil
}

// speakerBaselineClip 切片产物
type speakerBaselineClip struct {
	StorageKey string
	MimeType   string
	SizeBytes  int64
}

// cutSpeakerBaselineClip 从原音频截取 [startMs, endMs) 并存入对象存储。
// 优先让 ffmpeg 直读原音频地址（HTTP Range 按需读取），失败再回落为下载整段音频。
func cutSpeakerBaselineClip(ctx context.Context, audioKey, storageKey string, startMs, endMs int64) (*speakerBaselineClip, error) {
	ffmpegPath, err := speakerBaselineFFmpegPath()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrFFmpegNotAvailable, err)
	}
	encoder, err := encoderForRecordingTargetFormat(speakerBaselineClipFormat)
	if err != nil {
		return nil, err
	}

	started := time.Now()
	data, via, err := sliceSpeakerBaselineClip(ctx, ffmpegPath, encoder, audioKey, startMs, endMs)
	if err != nil {
		return nil, err
	}
	if err := speakerBaselineSaveFile(storageKey, data); err != nil {
		return nil, fmt.Errorf("%w: 保存基准片段失败: %v", ErrSpeakerBaselineStorageUnavailable, err)
	}
	logger.Infof(ctx, "【基准片段】原音频 %s 的 %d~%d 毫秒片段：切片完成（来源：%s，耗时 %d 毫秒，产物 %d 字节）",
		audioKey, startMs, endMs, via, time.Since(started).Milliseconds(), len(data))
	return &speakerBaselineClip{StorageKey: storageKey, MimeType: speakerBaselineClipMime, SizeBytes: int64(len(data))}, nil
}

// sliceSpeakerBaselineClip 先直读远程地址，失败回落为下载整段音频后切片。
func sliceSpeakerBaselineClip(ctx context.Context, ffmpegPath, encoder, audioKey string, startMs, endMs int64) ([]byte, string, error) {
	if !speakerBaselineDirectReadBlocked(audioKey) {
		if rawURL, ok := speakerBaselineSignedURL(strings.TrimSpace(audioKey)); ok {
			data, err := runSpeakerBaselineFFmpeg(ctx, ffmpegPath, encoder, rawURL, startMs, endMs)
			if err == nil {
				return data, "直读原音频地址", nil
			}
			if ctx.Err() != nil {
				return nil, "", fmt.Errorf("%w: %v", ErrSpeakerBaselineTimeout, ctx.Err())
			}
			blockSpeakerBaselineDirectRead(audioKey)
			logger.SysErrorf("【基准片段】原音频 %s 直读失败：接下来 %v 改为下载整段后切片（%s）",
				audioKey, speakerBaselineDirectReadBackoff, sanitizeSpeakerBaselineError(err))
		}
	}

	inputPath, cleanupInput, err := materializeSpeakerBaselineInput(audioKey)
	if err != nil {
		return nil, "", err
	}
	defer cleanupInput()

	data, err := runSpeakerBaselineFFmpeg(ctx, ffmpegPath, encoder, inputPath, startMs, endMs)
	if err != nil {
		if ctx.Err() != nil {
			return nil, "", fmt.Errorf("%w: %v", ErrSpeakerBaselineTimeout, ctx.Err())
		}
		return nil, "", err
	}
	return data, "缓存或下载整段", nil
}

// speakerBaselineDirectReadBlocked 判断该文件的直读是否仍在退避期内。
func speakerBaselineDirectReadBlocked(audioKey string) bool {
	speakerBaselineDirectReadBlockMu.Lock()
	defer speakerBaselineDirectReadBlockMu.Unlock()
	until, ok := speakerBaselineDirectReadBlockedIds[audioKey]
	if !ok {
		return false
	}
	if time.Now().After(until) {
		delete(speakerBaselineDirectReadBlockedIds, audioKey)
		return false
	}
	return true
}

// blockSpeakerBaselineDirectRead 记录该文件直读失败，退避期内直接走下载整段。
func blockSpeakerBaselineDirectRead(audioKey string) {
	speakerBaselineDirectReadBlockMu.Lock()
	defer speakerBaselineDirectReadBlockMu.Unlock()
	speakerBaselineDirectReadBlockedIds[audioKey] = time.Now().Add(speakerBaselineDirectReadBackoff)
}

// speakerBaselineURLInError 匹配 ffmpeg 报错里可能出现的地址，含签名参数，不能原样进日志。
var speakerBaselineURLInError = regexp.MustCompile("(?:https?|oss)://[^\\s\"']+")

// sanitizeSpeakerBaselineError 去掉错误文本中的地址，避免签名地址随日志外泄。
func sanitizeSpeakerBaselineError(err error) string {
	if err == nil {
		return ""
	}
	message := strings.Join(strings.Fields(speakerBaselineURLInError.ReplaceAllString(err.Error(), "<已隐藏的音频地址>")), " ")
	if runes := []rune(message); len(runes) > speakerBaselineErrorMaxRunes {
		message = string(runes[:speakerBaselineErrorMaxRunes]) + "…"
	}
	return message
}

// runSpeakerBaselineFFmpeg 执行一次切片并读回产物；超时统一转成 ErrSpeakerBaselineTimeout。
func runSpeakerBaselineFFmpeg(ctx context.Context, ffmpegPath, encoder, input string, startMs, endMs int64) ([]byte, error) {
	return runSpeakerBaselineFFmpegWithSilenceFloor(
		ctx, ffmpegPath, encoder, input, startMs, endMs, speakerBaselineSilentVolumeDB)
}

// runSpeakerBaselineFFmpegWithSilenceFloor 同 [runSpeakerBaselineFFmpeg]，但允许
// 调用方指定「多安静算没说话」的音量阈值。
//
// 为什么需要区分：录音切片是**用户框选**的区间，宁可放过（框到大段静音只是
// 向量差一点）也不能误杀（把真实说话判成静音，用户得重新去转写里选）；
// 手动录制是**对着提示念一句话**的强约束场景，底噪混进来几乎一定是用户没念，
// 该用更严的门槛。
func runSpeakerBaselineFFmpegWithSilenceFloor(ctx context.Context, ffmpegPath, encoder, input string, startMs, endMs int64, silentVolumeDB float64) ([]byte, error) {
	// **先用 silencedetect 找出真实语音边界**，再按边界切。
	//
	// 为什么不能只靠 silenceremove：那个只能去掉「语音之间的静音」，
	// 对**末尾一大段静音**几乎无效。实测一条框选 11.76s 的基准：
	//   语音在前 ~3.5s + 零星几段，7.9s 之后全是静音
	//   silenceremove 后仍有 7.13s（含 5s 静音）
	// 而 silencedetect 能给出精确时间点（7.9s 起连续静音），据此裁剪才干净。
	//
	// 末段尤其容易出问题：SpeakerSegmentEndMs 对末段回退到「录音总时长」，
	// 而那句话可能只说了 2 秒 —— 不裁剪就会切出一大段静音。
	//
	// 已经算过边界的调用方（手动录制会先算一次做时长校验）应改用
	// [runSpeakerBaselineFFmpegOnRange]，别在这里再跑一遍：silencedetect 是
	// 一次完整的解码 + 分析，对同步请求来说是白烧的几百毫秒。
	if s, e, ok := detectSpeechBounds(ctx, ffmpegPath, input, startMs, endMs); ok {
		startMs, endMs = s, e
	}
	return runSpeakerBaselineFFmpegOnRange(ctx, ffmpegPath, encoder, input, startMs, endMs, silentVolumeDB)
}

// runSpeakerBaselineFFmpegOnRange 在**已确定的** [startMs,endMs) 上提纯 + 编码。
//
// 与 [runSpeakerBaselineFFmpegWithSilenceFloor] 的差异：不跑 silencedetect，
// 直接按调用方给的区间切。调用方必须自己保证区间已经是「语音起止」
// （通常来自 [detectSpeechBounds]），否则会切进静音 —— 而这次的静音检测
// 只发生在提纯产物的音量校验上，只能拦住**整条**都安静的样本。
func runSpeakerBaselineFFmpegOnRange(ctx context.Context, ffmpegPath, encoder, input string, startMs, endMs int64, silentVolumeDB float64) ([]byte, error) {
	workDir, err := os.MkdirTemp("", "speaker-baseline-*")
	if err != nil {
		return nil, fmt.Errorf("创建基准片段临时目录失败: %w", err)
	}
	defer os.RemoveAll(workDir)

	outputPath := filepath.Join(workDir, "clip."+speakerBaselineClipFormat)
	args := []string{
		"-y",
		"-ss", strconv.FormatFloat(float64(startMs)/1000, 'f', 3, 64),
		"-t", strconv.FormatFloat(float64(endMs-startMs)/1000, 'f', 3, 64),
	}
	args = append(args,
		"-i", input,
		"-vn", "-ac", "1", "-ar", "16000",
		// **VAD 提纯**：去掉首尾与中间的静音段。
		//
		// 为什么必须做：交互上用户是在转写里「框选一段时间」当基准，
		// 很容易框到大量静音（实测一条 11.76s 的基准里 48% 是静音）。
		// 静音会让 campplus 算出的向量被污染 —— 用这条基准去认同一个人，
		// 相似度只有 0.47（提纯后 0.51，同设备同场景可达 0.7+）。
		//
		// 官方（sherpa-onnx / 3D-Speaker）不做这步，是因为它们的注册接口
		// 假设调用方给的就是「一段干净语音」。我们的交互前提不同，必须自己提。
		//
		// 参数说明：
		//   stop_periods=-1  去掉所有静音段（不只是首尾）
		//   stop_duration=0.3  连续静音超过 0.3s 才算切点（避免切碎语音）
		//   stop_threshold=-35dB  低于 -35dB 视为静音（真实手机录音的实测值）
		"-af", "silenceremove=stop_periods=-1:stop_duration=0.3:stop_threshold=-35dB",
		"-c:a", encoder,
		outputPath,
	)
	if err := speakerBaselineRunner.Run(ctx, ffmpegPath, args...); err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("%w: %v", ErrSpeakerBaselineTimeout, ctx.Err())
		}
		return nil, fmt.Errorf("截取基准片段失败: %w", err)
	}

	data, err := os.ReadFile(outputPath)
	if err != nil {
		return nil, fmt.Errorf("读取基准片段失败: %w", err)
	}
	if len(data) == 0 {
		return nil, errors.New("读取基准片段失败：切片输出为空")
	}
	// 提纯后必须仍有足够语音，否则这条基准就是垃圾：
	// 用静音算出的向量认不出任何人，还会在声纹库里占一个样本位。
	//
	// **为什么用音量而不是时长**：纯静音编码出的音频大小与语音几乎一样，
	// 按码率估算完全区分不出来。
	// 实测 mean_volume：纯静音 -91dB，真实语音 -28.6dB，差 60dB 以上。
	//
	// 只在「看起来是真实音频产物」时检查：单测的 ffmpeg stub 只写几个
	// 占位字节，对它跑 volumedetect 会失败并误判成静音 —— 那是在惩罚测试替身。
	if looksLikeRealClip(data) {
		meanDB, ok := probeMeanVolumeDB(ctx, ffmpegPath, outputPath)
		if ok && meanDB < silentVolumeDB {
			return nil, ErrSpeakerBaselineSilentClip
		}
	}
	return data, nil
}

// measureSpeechMs 统计 [0,durationMs) 内「非静音」的总时长（毫秒）。
//
// 与 [detectSpeechBounds] 共用同一套 silencedetect 判据（-35dB / 0.3s），
// 但取的是**所有语音段之和**而不是首尾区间 —— 前者回答「这段里到底说了多久」，
// 后者回答「该从哪里切到哪」。手动录制要拒的是「只说了几个字、其余全是底噪」，
// 那类音频的首尾跨度可能也有几秒，只有总时长占比能识别。
//
// 检测失败返回 ok=false，调用方应放行（不因统计失败阻断业务）。
func measureSpeechMs(ctx context.Context, ffmpegPath, input string, durationMs int64) (int64, bool) {
	if durationMs <= 0 {
		return 0, false
	}
	args := []string{
		"-hide_banner",
		"-t", strconv.FormatFloat(float64(durationMs)/1000, 'f', 3, 64),
		"-i", input,
		"-af", "silencedetect=noise=-35dB:d=0.3",
		"-f", "null", "-",
	}
	out, err := speakerBaselineProbe(ctx, ffmpegPath, args...)
	if err != nil {
		return 0, false
	}

	// 累加每段静音的长度。
	//
	// **必须逐步 clamp 到 [0, totalSec]**，不能直接累加原始时间戳：
	// silencedetect 报的是相对**输入流**的绝对时间，而 -t 限制的是输出时长，
	// 两者在部分容器（以及带 -ss 的组合）上会不一致。实测踩到过
	// `silence_end: 20.0` 配 10 秒音频 —— 直接累加会把静音算成 20 秒，
	// speechMs 被削到 0，一段完全正常的录音被判成「只说了几个字」。
	var (
		silenceSec  float64
		pendingFrom = -1.0
		sawAny      bool
	)
	totalSec := float64(durationMs) / 1000
	// 任何越界值都夹到 [0, totalSec]。
	clampSec := func(v float64) float64 {
		if v < 0 {
			return 0
		}
		if v > totalSec {
			return totalSec
		}
		return v
	}
	for _, line := range strings.Split(string(out), "\n") {
		if v, ok := parseSilenceValue(line, "silence_start:"); ok {
			// 连续两个 silence_start（没有对应的 end）时以最新的为准：
			// 留着旧的会把中间那段重复计入或漏计。
			pendingFrom = clampSec(v)
			sawAny = true
			continue
		}
		if v, ok := parseSilenceValue(line, "silence_end:"); ok {
			if pendingFrom >= 0 {
				end := clampSec(v)
				if end > pendingFrom {
					silenceSec += end - pendingFrom
				}
			}
			pendingFrom = -1
			sawAny = true
		}
	}
	if !sawAny {
		// 一段静音都没有 → 整段都是「非静音」（可能是语音，也可能是连续底噪：
		// 那种情况交给音量门槛判）。
		return durationMs, true
	}
	// 结尾没闭合的静音：一直静到音频末尾。
	if pendingFrom >= 0 && pendingFrom < totalSec {
		silenceSec += totalSec - pendingFrom
	}
	if silenceSec > totalSec {
		silenceSec = totalSec
	}
	speechMs := int64((totalSec - silenceSec) * 1000)
	if speechMs < 0 {
		speechMs = 0
	}
	if speechMs > durationMs {
		speechMs = durationMs
	}
	return speechMs, true
}

// materializeSpeakerBaselineInput 优先用本地磁盘路径（避免整段音频读进内存），否则落临时文件。
func materializeSpeakerBaselineInput(audioKey string) (string, func(), error) {
	key := strings.TrimSpace(audioKey)
	if key == "" {
		return "", func() {}, ErrSpeakerBaselineAudioMissing
	}
	if diskPath, ok := recordingArtifactDiskPath(key); ok {
		if info, statErr := os.Stat(diskPath); statErr == nil && !info.IsDir() {
			return diskPath, func() {}, nil
		}
	}
	path, err := loadSpeakerBaselineSource(key)
	if err != nil {
		return "", func() {}, err
	}
	return path, func() {}, nil
}

// loadSpeakerBaselineSource 复用本地缓存的源音频，未命中或过期才下载一次。
func loadSpeakerBaselineSource(audioKey string) (string, error) {
	cachePath := speakerBaselineCachedSourcePath(audioKey)
	if info, err := os.Stat(cachePath); err == nil && time.Since(info.ModTime()) < speakerBaselineSourceCacheTTL {
		_ = os.Chtimes(cachePath, time.Now(), time.Now())
		return cachePath, nil
	}
	data, err := speakerBaselineLoadFile(audioKey)
	if err != nil {
		// 对象不存在是「数据问题」，不能当成「存储抖动」——前者重试无用，
		// 且调用方（BindTranscriptSpeaker）要据此返回「原音频不可用」而不是
		// 「稍后重试」。判据用 Exists 而不是匹配错误串（各后端措辞不同）。
		if !speakerBaselineExistsFile(audioKey) {
			return "", fmt.Errorf("%w: %v", ErrSpeakerBaselineAudioMissing, err)
		}
		return "", fmt.Errorf("%w: %v", ErrSpeakerBaselineStorageUnavailable, err)
	}
	if len(data) == 0 {
		// Load 成功但内容是空的：说明存储层「读到了对象却给不出数据」，
		// 更像存储侧异常而非「对象不存在」（后者 Load 会报错）。
		// 保持 StorageUnavailable 语义，让 worker 继续重试。
		return "", ErrSpeakerBaselineStorageUnavailable
	}
	if err := os.MkdirAll(speakerBaselineSourceCacheDir, 0o700); err != nil {
		return "", fmt.Errorf("创建原音频缓存目录失败: %w", err)
	}
	if err := os.WriteFile(cachePath, data, 0o600); err != nil {
		return "", fmt.Errorf("写入原音频缓存失败: %w", err)
	}
	evictSpeakerBaselineSourceCache()
	return cachePath, nil
}

// speakerBaselineCachedSourcePath 按存储 key 生成缓存文件名；key 本身含路径分隔符，用摘要压平。
func speakerBaselineCachedSourcePath(audioKey string) string {
	sum := sha1.Sum([]byte(strings.TrimSpace(audioKey)))
	return filepath.Join(speakerBaselineSourceCacheDir, hex.EncodeToString(sum[:])+".source")
}

// evictSpeakerBaselineSourceCache 超过容量上限时按最久未用淘汰。
func evictSpeakerBaselineSourceCache() {
	entries, err := os.ReadDir(speakerBaselineSourceCacheDir)
	if err != nil {
		return
	}
	type cachedSource struct {
		path string
		size int64
		used time.Time
	}
	sources := make([]cachedSource, 0, len(entries))
	var total int64
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || info.IsDir() {
			continue
		}
		sources = append(sources, cachedSource{filepath.Join(speakerBaselineSourceCacheDir, entry.Name()), info.Size(), info.ModTime()})
		total += info.Size()
	}
	if total <= speakerBaselineSourceCacheSize {
		return
	}
	sort.Slice(sources, func(i, j int) bool { return sources[i].used.Before(sources[j].used) })
	for _, source := range sources {
		if total <= speakerBaselineSourceCacheSize {
			return
		}
		if os.Remove(source.path) == nil {
			total -= source.size
		}
	}
}

// lockRecordingFileForBind 用行锁把同一录音的绑定串行化，避免并发重复提交插出两条基准。
// SQLite 无 FOR UPDATE 语法，单写事务本身已串行，跳过即可。
func lockRecordingFileForBind(tx *gorm.DB, eid, fileID int64) error {
	query := tx
	if tx.Dialector.Name() != "sqlite" {
		query = query.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	return query.Select("id").Where("id = ? AND eid = ?", fileID, eid).First(&model.File{}).Error
}

// detectSpeechBounds 用 silencedetect 找出 [startMs,endMs) 内真实语音的起止。
//
// 返回相对**整段原音频**的毫秒区间。失败 / 全是静音时 ok=false（调用方用原区间）。
//
// 判据：
//   - 静音阈值 -35dB、最短静音 0.3s（与提纯参数一致，实测适配手机录音）
//   - 取「第一段语音起点」到「最后一段语音终点」
//   - 中间的短静音保留（人说话本来就有停顿，切碎反而伤声纹）
//
// 为什么取首尾而不是拼接所有语音段：campplus 对连续语音的建模更自然，
// 而拼接会引入人工断点（相位跳变），反而可能污染向量。
func detectSpeechBounds(ctx context.Context, ffmpegPath, input string, startMs, endMs int64) (int64, int64, bool) {
	if endMs <= startMs {
		return 0, 0, false
	}
	args := []string{
		"-hide_banner",
		"-ss", strconv.FormatFloat(float64(startMs)/1000, 'f', 3, 64),
		"-t", strconv.FormatFloat(float64(endMs-startMs)/1000, 'f', 3, 64),
		"-i", input,
		"-af", "silencedetect=noise=-35dB:d=0.3",
		"-f", "null", "-",
	}
	out, err := speakerBaselineProbe(ctx, ffmpegPath, args...)
	if err != nil {
		return 0, 0, false
	}

	// 解析 silence_start / silence_end（相对切片起点，单位秒）
	var (
		firstSpeechStart = -1.0
		lastSpeechEnd    = -1.0
		lastSilenceStart = -1.0
		cur              = 0.0 // 已扫到的位置（秒）
	)
	for _, line := range strings.Split(string(out), "\n") {
		if v, ok := parseSilenceValue(line, "silence_start:"); ok {
			if firstSpeechStart < 0 && v > 0 {
				// 第一段静音之前的都算语音
				firstSpeechStart = cur
			}
			lastSilenceStart = v
		} else if v, ok := parseSilenceValue(line, "silence_end:"); ok {
			cur = v
			lastSpeechEnd = v
		}
	}
	clipDur := float64(endMs-startMs) / 1000

	// 没有任何静音 → 整段都是语音
	if firstSpeechStart < 0 && lastSpeechEnd < 0 {
		return startMs, endMs, false
	}
	if firstSpeechStart < 0 {
		firstSpeechStart = 0
	}
	// 结尾静音：最后一段 silence_start 之后没有 silence_end（或到片段结束）
	if lastSilenceStart >= 0 && lastSilenceStart >= lastSpeechEnd {
		lastSpeechEnd = lastSilenceStart
	}
	if lastSpeechEnd <= 0 || lastSpeechEnd > clipDur {
		lastSpeechEnd = clipDur
	}
	if lastSpeechEnd <= firstSpeechStart {
		return 0, 0, false
	}
	// 留 0.2s 余量，避免切掉语音首尾的弱音（起音/尾音被削会让声纹变差）
	const pad = 0.2
	firstSpeechStart = math.Max(0, firstSpeechStart-pad)
	lastSpeechEnd = math.Min(clipDur, lastSpeechEnd+pad)

	newStart := startMs + int64(firstSpeechStart*1000)
	newEnd := startMs + int64(lastSpeechEnd*1000)
	if newEnd-newStart < SpeakerBaselineMinDurationMs {
		// 裁完太短：说明这段基本没语音，交给调用方判定
		return newStart, newStart + SpeakerBaselineMinDurationMs, true
	}
	return newStart, newEnd, true
}

// parseSilenceValue 从 `[Parsed_silencedetect_0 @ ...] silence_start: 7.9` 取值。
func parseSilenceValue(line, prefix string) (float64, bool) {
	i := strings.Index(line, prefix)
	if i < 0 {
		return 0, false
	}
	rest := strings.TrimSpace(line[i+len(prefix):])
	// 可能带 `| silence_duration: ...` 后缀
	if j := strings.IndexAny(rest, " |"); j >= 0 {
		rest = rest[:j]
	}
	v, err := strconv.ParseFloat(rest, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

// speakerBaselineSilentVolumeDB 判定「这条基准基本没说话」的音量阈值。
//
// 实测：纯静音 -91dB，真实手机录音 -28.6dB。取 -45dB 留足余量 ——
// 低于它的片段即使有声音也只是极弱的底噪，算出的向量毫无区分度。
const speakerBaselineSilentVolumeDB = -45.0

// probeMeanVolumeDB 用 ffmpeg volumedetect 测平均音量（dB）。
//
// 失败返回 ok=false（调用方跳过检查，宁可放过也不误杀）。
func probeMeanVolumeDB(ctx context.Context, ffmpegPath, input string) (float64, bool) {
	cmd := exec.CommandContext(ctx, ffmpegPath, "-hide_banner", "-i", input,
		"-af", "volumedetect", "-f", "null", "-")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return 0, false
	}
	// 输出形如：`[Parsed_volumedetect_0 @ ...] mean_volume: -28.6 dB`
	m := meanVolumeRE.FindSubmatch(out)
	if m == nil {
		return 0, false
	}
	v, perr := strconv.ParseFloat(string(m[1]), 64)
	if perr != nil {
		return 0, false
	}
	return v, true
}

var meanVolumeRE = regexp.MustCompile(`mean_volume:\s*(-?[0-9.]+)\s*dB`)

// looksLikeRealClip 粗判是否是真实音频产物（而不是测试替身的几个占位字节）。
//
// 目的只是把「真实产物」与「测试替身」区分开，不追求严格解析。
//
// **必须同时识别 flac**：切片格式从 mp3 改成 flac 后，如果这里只认 mp3，
// 静音检测会被静默跳过 —— 等于把「拒绝纯静音基准」那道防线拆掉，
// 而且不报错、测试也不会红。这是格式切换最容易踩的坑。
func looksLikeRealClip(data []byte) bool {
	if len(data) < 4 {
		return false
	}
	// mp3：ID3 头 或 帧同步 0xFFEx
	if string(data[:3]) == "ID3" {
		return true
	}
	if data[0] == 0xFF && data[1]&0xE0 == 0xE0 {
		return true
	}
	// flac：'fLaC' 魔数
	if len(data) >= 4 && string(data[:4]) == "fLaC" {
		return true
	}
	return false
}

// buildSpeakerBaselineStorageKey 生成切片存储 key。
func buildSpeakerBaselineStorageKey(eid, fileID int64) string {
	var buf [8]byte
	_, _ = rand.Read(buf[:])
	// 产物名带上切片逻辑版本与实例名：storage_key 就是产地凭据，换机器/换算法一眼可辨
	return fmt.Sprintf("recordings/speaker_baselines/%d/%d/v%d-%s-%s.%s",
		eid, fileID, speakerBaselineSliceVersion, speakerBaselineInstanceTag(), hex.EncodeToString(buf[:]), speakerBaselineClipFormat)
}

// resolveRecordingAudioKey 取录音原音频的存储 key（upload_files.key）与 upload_file_id。
func resolveRecordingAudioKey(file *model.File) (int64, string) {
	if file == nil || file.UploadFileID <= 0 {
		return 0, ""
	}
	uploadFile, err := model.GetUploadFileByID(file.UploadFileID)
	if err != nil || uploadFile == nil {
		return 0, ""
	}
	return uploadFile.ID, strings.TrimSpace(uploadFile.Key)
}

func encodeHashID(id int64) string {
	if id <= 0 {
		return ""
	}
	hashID, err := hashids.Encode(id)
	if err != nil {
		return ""
	}
	return hashID
}
