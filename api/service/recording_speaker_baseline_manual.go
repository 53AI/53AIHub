package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/53AI/53AIHub/common"
	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/model"
	"gorm.io/gorm"
)

// 手动录制的声音基准。
//
// ## 为什么不走「录音 → 切片」那条链路
//
// 常规基准是从**已有录音**里框选区间切出来的，依赖 file_id / start_ms /
// end_ms 三个字段定位原音频。手动录制没有原音频、没有转写、也不该在用户的
// 录音列表里多出一条「刚才那句跟读」的垃圾文件。
//
// 所以这里直接在服务端把上传的音频提纯、编码、落对象存储，然后写一行
// file_id = 0 / start_ms = 0 的基准记录（**不新增表字段**）。三处读取路径
// 按「file_id <= 0 = 手动录制」放行：
//   - ListSpeakerBaselines：不查来源录音，也不做录音库权限过滤（人员本身在
//     企业内，且这条音频没有出处可越权）；
//   - OpenSpeakerBaselineAudio / OpenSpeakerBaselinePCM：跳过来源录音权限，
//     PCM 天然走「直接转切片」分支（start/end 为 0）；
//   - DeleteSpeakerBaseline：同样跳过。
const (
	// 单条手动样本的时长上限（毫秒）。端侧录制页卡 15 秒自动停，这里留余量
	// 挡住直接打接口的异常长音（长音频会让 campplus 推理变慢，且对向量没有
	// 额外收益）。
	speakerBaselineManualMaxDurationMs int64 = 20000
	// 跟读文案快照的长度上限（字符），防止端侧把整段长文塞进 transcript_text。
	speakerBaselineManualTextMaxRunes = 200

	// 手动录制的「多安静算没说话」门限（dB）。
	//
	// **刻意比录音切片链路的 -45dB 更严**。实测（真机 ffmpeg）：
	//   - 纯数字静音：-91dB          → 两条链路都拒 ✅
	//   - 室内底噪：  -69.8dB        → 两条链路都拒 ✅
	//   - 较强底噪：  -43.8 ~ -37.8dB → 全局 -45 会**放行**（漏检），-38 能拒 ✅
	//     （这段底噪同时被 silencedetect(-35dB) 判为「有人说话」，两道防线一起裂口）
	//
	// 为什么手动录制可以用更严的门槛：这里是「对着提示念一句话」的强约束场景，
	// 近讲语音实测 -20~-30dB，信噪比很高；而录音切片是用户框选的区间，宁可放过
	// 也不能误杀（把真实说话判成静音，用户得重新去转写里选片段）。
	speakerBaselineManualSilentVolumeDB = -38.0

	// 手动录制的语音时长占比下限。
	//
	// 光看音量挡不住一种情况：用户按下开始后只说了两三个字就发呆，其余时间
	// 是中低音量底噪 —— 音量过了门限，但这段音频对声纹毫无价值（campplus 对
	// 长音频更稳，喂 90% 噪声只会稀释向量）。
	//
	// 取 35%：正常念完那句 36 字文案约 8~10 秒，其中停顿占比实测 20~30%，
	// 留足余量不误杀；而「只说了几个字」的占比通常低于 20%。
	speakerBaselineManualMinSpeechRatio = 0.35

	// 每人最多保留的手动录制样本条数（只统计未软删的）。
	//
	// 端侧做「先删再录」已经能挡住同机重复，但挡不住多设备各录一次、也挡不住
	// 直接打接口。而每条手动样本都会进端侧声纹库（`maxSamples=8`，满了淘汰
	// 最旧的），堆几条几乎同源的向量只会把那 8 个位置占满、把真实录音里来的
	// 样本挤出去。
	//
	// 只**拒绝新建**，不做任何自动删除：删哪条是用户的决定，接口贸然替他删
	// 等于数据丢失（且删除不可逆）。
	speakerBaselineManualMaxPerContact = 3
)

// 时长探测注入点：单测不依赖真实 ffprobe / ffmpeg。
var (
	speakerBaselineManualProbeDuration = common.ProbeDurationMs
	speakerBaselineManualProbePath     = resolveFFprobeToolchainPath
)

var (
	// ErrSpeakerBaselineManualAudioInvalid 上传的音频缺文件 / 空文件 / 读不出时长。
	ErrSpeakerBaselineManualAudioInvalid = errors.New("录音文件不完整，请重新录制")
	// ErrSpeakerBaselineManualTooLong 录音超过上限（端侧本应自己卡住，这是兜底）。
	ErrSpeakerBaselineManualTooLong = errors.New("这段录音太长了，请控制在 20 秒以内")
	// ErrSpeakerBaselineManualTooShort 提纯后剩余语音不足 1 秒（几乎没开口）。
	ErrSpeakerBaselineManualTooShort = errors.New("这段录音太短，请按提示念完整个句子")
	// ErrSpeakerBaselineManualTooFewWords 语音时长够，但**占整段的比例**太低。
	//
	// 与「太短」分开是为了提示能对症：时长够了却占比低，说明用户开了口、
	// 但大部分时间在发呆/环境噪声，让他「念完整句」比让他「录长一点」更准确。
	ErrSpeakerBaselineManualTooFewWords = errors.New("听到的说话内容太少，请跟着提示连续念完这一句")
	// ErrSpeakerBaselineManualNotOwner 想删的是别人录的样本。
	//
	// 单独一个错误而不是复用「无权操作」：用户看得见这条（人员归他），
	// 只是不能删 —— 必须说清「这是谁录的」，否则他会以为功能坏了。
	ErrSpeakerBaselineManualNotOwner = errors.New("这条声音样本不是你录制的，不能删除")
	// ErrSpeakerBaselineManualQuotaExceeded 该人员的手动样本已达上限。
	ErrSpeakerBaselineManualQuotaExceeded = errors.New("这个人手动录制的样本已满，请先在「关联声音」里删掉一条再录")
)

// CreateManualSpeakerBaselineInput 手动录制一条声音基准。
type CreateManualSpeakerBaselineInput struct {
	Eid       int64
	UserID    int64
	ContactID int64
	// AudioBytes 上传的原始音频字节（端侧封好的 wav；这里不信任格式，一律过 ffmpeg）。
	AudioBytes []byte
	// TranscriptText 用户当时跟着念的文案，作为台词快照存下来（与转写链路同义）。
	TranscriptText string
}

// CreateManualSpeakerBaseline 把一段手动录制的音频存成该人员的声音基准。
//
// 与绑定链路的差异：那条是「先落待切片行，Worker 异步切」；这条音频只有
// 几十 KB、且用户就停在这一页等结果，**同步做完**更合理 —— 少一次任务状态、
// 少一类「列表里看不到刚录的那条」的困惑。
//
// 处理步骤：
//  1. 落临时文件，读时长（超过上限直接拒）；
//  2. 用 silencedetect 找语音起止，去掉**前后**的空白（不说话的那几秒）；
//  3. 再用切片链路同一个 ffmpeg 参数提纯 + 编码成 mp3（含静音拒绝）；
//  4. 存对象存储 → 写基准记录（file_id = 0）。
func CreateManualSpeakerBaseline(ctx context.Context, in CreateManualSpeakerBaselineInput) (*SpeakerBaselineItem, error) {
	if in.ContactID <= 0 {
		return nil, ErrRecordingContactNotFound
	}
	if len(in.AudioBytes) == 0 {
		return nil, ErrSpeakerBaselineManualAudioInvalid
	}

	// 归属校验：不能替别人的人员录样本（同 eid 但不同 owner）。
	if err := ensureManualContactOwned(ctx, in.Eid, in.UserID, in.ContactID); err != nil {
		return nil, err
	}
	var contact model.RecordingMemoryEntity
	if err := model.DB.WithContext(ctx).
		Where("id = ? AND eid = ? AND owner_id = ? AND is_deleted = ? AND entity_type = 'person'",
			in.ContactID, in.Eid, in.UserID, false).
		First(&contact).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrRecordingContactNotFound
		}
		return nil, err
	}

	// 配额检查放在 ffmpeg 之前：超限是用户操作问题，不该白烧几次转码才告诉他。
	if err := ensureManualBaselineQuota(ctx, in.Eid, in.ContactID); err != nil {
		return nil, err
	}

	ffmpegPath, err := speakerBaselineFFmpegPath()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrFFmpegNotAvailable, err)
	}
	encoder, err := encoderForRecordingTargetFormat(speakerBaselineClipFormat)
	if err != nil {
		return nil, err
	}

	workDir, err := os.MkdirTemp("", "speaker-baseline-manual-*")
	if err != nil {
		return nil, fmt.Errorf("创建手动样本临时目录失败: %w", err)
	}
	defer os.RemoveAll(workDir)

	// 扩展名跟着上传内容走，让 ffmpeg 的探测少猜一次（wav 是端侧唯一产物，
	// 但接口对外，不排除有人直接传 m4a/webm）。
	inputPath := filepath.Join(workDir, "manual"+manualAudioExt(in.AudioBytes))
	if werr := os.WriteFile(inputPath, in.AudioBytes, 0o600); werr != nil {
		return nil, fmt.Errorf("写入手动样本临时文件失败: %w", werr)
	}

	// ffprobe 缺失会让 ProbeDurationMs 返回 0，若不先分辨，用户会看到
	// 「录音文件不完整，请重新录制」并反复重录一个其实没问题的音频。
	if _, perr := speakerBaselineManualProbePath(); perr != nil {
		return nil, fmt.Errorf("%w: ffprobe 不可用（%v）", ErrFFmpegNotAvailable, perr)
	}
	durationMs := speakerBaselineManualProbeDuration(ctx, inputPath)
	if durationMs <= 0 {
		return nil, ErrSpeakerBaselineManualAudioInvalid
	}
	if durationMs > speakerBaselineManualMaxDurationMs {
		return nil, ErrSpeakerBaselineManualTooLong
	}

	// 去掉前后空白：端侧从「按下录音」到「开口」之间、以及念完之后到「按结束」
	// 之间都有真实静音，切片的 silencedetect 对整段音频同样适用。
	//
	// **ok=false 有两种含义，不能一律当失败**：一是「整段都是语音」（用户
	// 一口气念完、中间没有停顿，是很常见的情形），二是检测本身失败。前者
	// 完全正常，按「太短」拒绝会让用户莫名其妙被拦下来。所以 ok=false 时
	// 保留原始区间，交给下面的时长校验兜底。
	startMs, endMs, ok := detectSpeechBounds(ctx, ffmpegPath, inputPath, 0, durationMs)
	if !ok || endMs <= startMs {
		startMs, endMs = 0, durationMs
	}
	if endMs-startMs < SpeakerBaselineMinDurationMs {
		return nil, ErrSpeakerBaselineManualTooShort
	}

	// 「说了多久」与「多响」是两件事，必须都看：
	//   - 音量门限（下面的切片链路）挡「一声不吭」；
	//   - 占比挡「只说了几个字就开始发呆」—— 音量能过，但样本是噪声稀释的。
	// 检测失败（ok=false）一律放行：宁可收下一条边界样本，也不能让用户
	// 因为一次 ffmpeg 抖动而重录。
	if speechMs, ok := measureSpeechMs(ctx, ffmpegPath, inputPath, durationMs); ok {
		ratio := float64(speechMs) / float64(durationMs)
		if ratio < speakerBaselineManualMinSpeechRatio {
			logger.Infof(ctx,
				"【基准片段】手动样本语音占比不足：%d/%d 毫秒（%.0f%% < %.0f%%）",
				speechMs, durationMs, ratio*100, speakerBaselineManualMinSpeechRatio*100)
			return nil, ErrSpeakerBaselineManualTooFewWords
		}
	}

	// 复用切片链路的 ffmpeg 调用：同样的 silenceremove 参数，保证「手动录的
	// 样本」与「从录音里选的样本」是同一种产物。
	//
	// 传的是**上面已经算好的**语音边界，所以走 OnRange 版本 —— 别再让底层
	// 重跑一次 silencedetect（那是一次完整解码 + 分析，同步请求里白烧几百毫秒）。
	clip, err := cutManualSpeakerBaselineClip(ctx, ffmpegPath, encoder, inputPath, startMs, endMs)
	if err != nil {
		return nil, err
	}

	baseline := &model.RecordingSpeakerBaseline{
		Eid:            in.Eid,
		UserID:         in.UserID,
		FileID:         0,
		UploadFileID:   0,
		ContactID:      in.ContactID,
		SpeakerLabel:   "",
		StartMs:        0,
		EndMs:          endMs - startMs,
		DurationMs:     endMs - startMs,
		TranscriptText: model.LongText(trimManualBaselineText(in.TranscriptText)),
		StorageKey:     clip.StorageKey,
		MimeType:       clip.MimeType,
		SizeBytes:      clip.SizeBytes,
	}
	if err := model.DB.WithContext(ctx).Create(baseline).Error; err != nil {
		// 记录写不进去，刚上传的音频就是孤儿：立刻清掉，别在对象存储里攒垃圾。
		if derr := speakerBaselineDeleteFile(clip.StorageKey); derr != nil {
			logger.Warnf(ctx, "【基准片段】清理手动样本孤儿文件失败: %s err=%v", clip.StorageKey, derr)
		}
		return nil, err
	}

	logger.Infof(ctx, "【基准片段】用户%d（企业%d）手动录制人员%d的声音样本：完成（%d 毫秒，%d 字节）",
		in.UserID, in.Eid, in.ContactID, baseline.DurationMs, clip.SizeBytes)

	item := toSpeakerBaselineItem(baseline, nil, strings.TrimSpace(contact.CanonicalName), in.UserID)
	return &item, nil
}

// ensureManualContactOwned 校验该人员实体属于当前用户。
//
// ## 为什么必须有这一步
//
// 常规音频基准的权限是**跟着来源录音走**的（file_id → library → 用户权限）。
// 手动样本没有来源录音（file_id = 0），那条链路整段被跳过 —— 若不补一道归属
// 校验，同企业的任何用户都能列出、播放、甚至删除别人人员的声音样本。
//
// 归属判据与 [RecordingMemoryEntityService.findActiveEntity] 完全一致：
// `eid + owner_id + 未删除 + 未合并 + 是 person`。人员被合并/删除后，
// 它的声音样本一并视为不可访问（否则删除人员后样本仍是活的孤儿）。
func ensureManualContactOwned(ctx context.Context, eid, userID, contactID int64) error {
	if contactID <= 0 {
		return ErrRecordingContactNotFound
	}
	var count int64
	err := model.DB.WithContext(ctx).Model(&model.RecordingMemoryEntity{}).
		Where("id = ? AND eid = ? AND owner_id = ? AND is_deleted = ? AND merged_into_id = ? AND entity_type = 'person'",
			contactID, eid, userID, false, 0).
		Count(&count).Error
	if err != nil {
		return err
	}
	if count == 0 {
		return ErrRecordingContactNotFound
	}
	return nil
}

// manualContactOwnerID 取该人员实体的归属用户（不含任何权限判断）。
//
// 用途：已知一条手动样本的 contact 时，判断它归谁 —— 用于删除前的
// 「不是自己录的不能删」提示。人员不存在返回 0。
func manualContactOwnerID(ctx context.Context, eid, contactID int64) int64 {
	var entity model.RecordingMemoryEntity
	err := model.DB.WithContext(ctx).
		Select("owner_id").
		Where("id = ? AND eid = ? AND entity_type = 'person'", contactID, eid).
		First(&entity).Error
	if err != nil {
		return 0
	}
	return entity.OwnerID
}

// ensureManualBaselineQuota 校验该人员的手动样本还没到上限。
//
// 只统计 `file_id <= 0`（手动录制）且未软删的行；从录音转写里设的基准
// 不受这个配额约束 —— 那些本来就是「不同会议各留一条」，越多越好。
//
// 并发下可能有两个请求同时通过检查（都读到 2 条），最终落成 4 条。**不为此
// 加锁**：代价是多出一条几乎同源的向量（端侧 8 条上限会自然淘汰），而加锁
// 要么锁住整条转码链路（把同步请求变成串行），要么再引入一套租约机制 ——
// 为一条软性上限不值。
func ensureManualBaselineQuota(ctx context.Context, eid, contactID int64) error {
	var count int64
	err := model.DB.WithContext(ctx).Model(&model.RecordingSpeakerBaseline{}).
		Where("eid = ? AND contact_id = ? AND file_id <= 0 AND is_deleted = ?", eid, contactID, false).
		Count(&count).Error
	if err != nil {
		return err
	}
	if count >= speakerBaselineManualMaxPerContact {
		logger.Infof(ctx, "【基准片段】人员%d的手动样本已达上限（%d 条），拒绝新建", contactID, count)
		return ErrSpeakerBaselineManualQuotaExceeded
	}
	return nil
}

// cutManualSpeakerBaselineClip 把 [startMs,endMs) 提纯并落对象存储，返回产物信息。
//
// 与 cutSpeakerBaselineClip 的差异只在「输入」：那条从对象存储取原音频（可能
// 直读远程地址 / 走缓存），这条输入就是刚上传的本地临时文件，不需要任何
// 远端读取与缓存逻辑。
func cutManualSpeakerBaselineClip(ctx context.Context, ffmpegPath, encoder, inputPath string, startMs, endMs int64) (*speakerBaselineClip, error) {
	started := time.Now()
	// 用**手动录制专用**的静音门限：比录音切片链路严，挡掉 -45~-38dB 的底噪。
	// 区间是调用方用 detectSpeechBounds 算好的语音起止，故不重跑检测。
	data, err := runSpeakerBaselineFFmpegOnRange(
		ctx, ffmpegPath, encoder, inputPath, startMs, endMs,
		speakerBaselineManualSilentVolumeDB)
	if err != nil {
		return nil, err
	}
	key := buildManualSpeakerBaselineStorageKey()
	if serr := speakerBaselineSaveFile(key, data); serr != nil {
		return nil, fmt.Errorf("%w: 保存手动样本失败: %v", ErrSpeakerBaselineStorageUnavailable, serr)
	}
	logger.Infof(ctx, "【基准片段】手动样本 %d~%d 毫秒：编码完成（耗时 %d 毫秒，产物 %d 字节）",
		startMs, endMs, time.Since(started).Milliseconds(), len(data))
	return &speakerBaselineClip{
		StorageKey: key,
		MimeType:   speakerBaselineClipMime,
		SizeBytes:  int64(len(data)),
	}, nil
}

// buildManualSpeakerBaselineStorageKey 手动样本的存储 key（不属于任何录音，
// 所以路径里没有 file_id 段；用时间戳保证唯一，实例名保留产地信息）。
func buildManualSpeakerBaselineStorageKey() string {
	var buf [8]byte
	_, _ = rand.Read(buf[:])
	return fmt.Sprintf("recordings/speaker_baselines/manual/v%d-%s-%d-%s.%s",
		speakerBaselineSliceVersion, speakerBaselineInstanceTag(),
		time.Now().UTC().UnixMilli(), hex.EncodeToString(buf[:]), speakerBaselineClipFormat)
}

// trimManualBaselineText 归一化跟读文案快照。
func trimManualBaselineText(text string) string {
	trimmed := strings.Join(strings.Fields(text), " ")
	if runes := []rune(trimmed); len(runes) > speakerBaselineManualTextMaxRunes {
		return string(runes[:speakerBaselineManualTextMaxRunes])
	}
	return trimmed
}

// manualAudioExt 按魔数猜扩展名，只影响 ffmpeg 的探测效率，猜错也不会失败。
func manualAudioExt(data []byte) string {
	switch {
	case len(data) >= 4 && string(data[:4]) == "RIFF":
		return ".wav"
	case len(data) >= 3 && string(data[:3]) == "ID3":
		return ".mp3"
	case len(data) >= 4 && string(data[:4]) == "fLaC":
		return ".flac"
	case len(data) >= 8 && string(data[4:8]) == "ftyp":
		return ".m4a"
	default:
		return ".bin"
	}
}
