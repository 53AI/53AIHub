package research

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/53AI/53AIHub/model"
)

// maxResearchChainDepth 防套娃熔断阈值：事件链超过 2 层即拒绝再触发。
const maxResearchChainDepth = 2

// inboundDedupKey 幂等优先级：Event-ID > Message-ID > DeliveryID。
func inboundDedupKey(ev InboundEvent) string {
	if id := strings.TrimSpace(ev.EventID); id != "" {
		return "research:inbound:event:" + id
	}
	if id := strings.TrimSpace(ev.MessageID); id != "" {
		return "research:inbound:msgid:" + id
	}
	return webhookDedupKey(ev.DeliveryID)
}

// isAutoReportEvent 识别系统自发通知（L1 指纹硬拦截）。系统出向邮件确定性 Message-Id 以 @53aihub.auto 结尾，
// 即便客户端回信剥离了自定义 X-53AIHub-* 头，凭 Message-Id 也能认出。
func isAutoReportEvent(ev InboundEvent) bool {
	return ev.AutoReport || strings.EqualFold(strings.TrimSpace(ev.Source), "auto-report") ||
		strings.HasSuffix(strings.ToLower(strings.Trim(strings.TrimSpace(ev.MessageID), "<>")), "@53aihub.auto")
}

// extractMatchKeywords 从主题/正文抽取用于名称+说明 contains 匹配的关键词。
// 中文无空格分词困难，采用「连续汉字串的 2 字滑窗 bigram」+「ASCII 整词」混合，
// 例如「请分析竞品动态」→ 分析/析竞/竞品/品动/动态，任一命中即算匹配。
func extractMatchKeywords(text string) []string {
	lower := strings.ToLower(text)
	seen := make(map[string]bool)
	out := make([]string, 0)

	var cjkRun []rune
	flushCJK := func() {
		runes := cjkRun
		cjkRun = nil
		for i := 0; i+1 < len(runes); i++ {
			bigram := string(runes[i : i+2])
			if !seen[bigram] {
				seen[bigram] = true
				out = append(out, bigram)
			}
		}
		// 单字汉字串（长度 1）无 bigram，忽略，避免噪声。
	}

	var asciiRun []rune
	flushASCII := func() {
		word := strings.TrimSpace(string(asciiRun))
		asciiRun = nil
		if len(word) >= 2 && !seen[word] {
			seen[word] = true
			out = append(out, word)
		}
	}

	for _, r := range lower {
		switch {
		case unicode.Is(unicode.Han, r):
			flushASCII()
			cjkRun = append(cjkRun, r)
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			flushCJK()
			asciiRun = append(asciiRun, r)
		default:
			flushCJK()
			flushASCII()
		}
	}
	flushCJK()
	flushASCII()
	return out
}

// matchResearchTaskByKeywords 在候选任务中按「名称+说明 contains 关键词」匹配，
// 首个命中即接管（First-Match Wins）；调用方保证候选按 id 升序传入。
func matchResearchTaskByKeywords(tasks []model.ResearchTaskRecord, keywords []string) *model.ResearchTaskRecord {
	if len(keywords) == 0 {
		return nil
	}
	for i := range tasks {
		haystack := strings.ToLower(tasks[i].Name + " " + string(tasks[i].Description))
		for _, kw := range keywords {
			if strings.Contains(haystack, kw) {
				return &tasks[i]
			}
		}
	}
	return nil
}

// triggerConfigBinding 读取触发配置里的绑定标识（邮箱账号 ID / Webhook 端点键）。
func triggerConfigBinding(raw model.LongText, key string) string {
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &m); err != nil || m == nil {
		return ""
	}
	var v string
	if b, ok := m[key]; ok {
		if json.Unmarshal(b, &v) == nil {
			return v
		}
		var n json.Number
		if json.Unmarshal(b, &n) == nil {
			return n.String()
		}
	}
	return ""
}

// inboundCandidateTasks 加载同企业、同触发源且未结束的候选任务，按 id 升序。
// paused 也要包含：once 任务首次执行后自动转 paused，用户回信追问仍需命中该任务。
var inboundCandidateTasks = func(ctx context.Context, eid int64, source string) ([]model.ResearchTaskRecord, error) {
	var tasks []model.ResearchTaskRecord
	err := model.DB.WithContext(ctx).
		Where("eid = ? AND trigger_source = ? AND status IN ?", eid, source,
			[]string{model.ResearchTaskStatusActive, model.ResearchTaskStatusPaused, model.ResearchTaskStatusArchived}).
		Order("id ASC").Find(&tasks).Error
	return tasks, err
}

// resolveInboundTask 无 [R-id] 时的 First-Match 解析：先按绑定标识筛候选，再按关键词首个命中。
// bindingKey 为空时不按绑定过滤（Webhook 公开端点场景由 token 验签兜底）。
func resolveInboundTask(ctx context.Context, eid int64, source, bindingKey, text string) (*model.ResearchTaskRecord, error) {
	tasks, err := inboundCandidateTasks(ctx, eid, source)
	if err != nil {
		return nil, err
	}
	if bindingKey != "" {
		filtered := tasks[:0]
		for _, task := range tasks {
			if triggerBindingMatches(task.TriggerConfig, "account_id", bindingKey) ||
				triggerBindingMatches(task.TriggerConfig, "webhook_key", bindingKey) {
				filtered = append(filtered, task)
			}
		}
		tasks = filtered
	}
	// 保持 id 升序（filtered 复用底层数组，顺序未变）。
	sort.SliceStable(tasks, func(i, j int) bool { return tasks[i].ID < tasks[j].ID })
	return matchResearchTaskByKeywords(tasks, extractMatchKeywords(text)), nil
}

// triggerBindingMatches 比较绑定标识：直接字符串相等，或两边都能解析成同一账号 ID（Hashids 与 legacy 数字互通）。
func triggerBindingMatches(raw model.LongText, key, bindingKey string) bool {
	value := triggerConfigBinding(raw, key)
	if value == "" || bindingKey == "" {
		return false
	}
	if value == bindingKey {
		return true
	}
	return triggerConfigBindingID(value) == triggerConfigBindingID(bindingKey) && triggerConfigBindingID(value) > 0
}

func triggerConfigBindingID(raw string) int64 {
	if id := parseResearchAccountID(json.RawMessage(strconv.Quote(raw))); id > 0 {
		return id
	}
	return 0
}

// ===== 入向 Webhook 1:1 精确绑定（TK-0138，替代 Webhook 场景的 First-Match） =====

// inboundWebhookLookup 按 hook_key 精确查找 Hook（seam 便于测试）。
var inboundWebhookLookup = func(ctx context.Context, hookKey string) (*model.ResearchInboundWebhook, error) {
	var hook model.ResearchInboundWebhook
	if err := model.DB.WithContext(ctx).Where("hook_key = ?", hookKey).First(&hook).Error; err != nil {
		return nil, err
	}
	return &hook, nil
}

// resolveInboundWebhookTask 按 hook_key 精确定位唯一绑定任务；空闲 Hook 返回 BoundTaskID 空串。
func resolveInboundWebhookTask(ctx context.Context, hookKey string) (*model.ResearchInboundWebhook, error) {
	return inboundWebhookLookup(ctx, strings.TrimSpace(hookKey))
}

// newInboundHookKey / newInboundHookToken 生成随机端点标识与 Token。
func newInboundHookKey() string   { return "whk_in_" + randomHex(8) }
func newInboundHookToken() string { return "tok_live_" + randomHex(12) }

func randomHex(nBytes int) string {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		// 极端情况退化为时间戳，保证唯一性即可。
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(b)
}
