package research

import (
	"context"
	"fmt"
	"strings"

	"github.com/53AI/53AIHub/common/logger"
)

// AssembleResearchResultWithDegradation 在逐条筛除无效事实后组装报告：
// 只丢弃单条明显不合格的事实（缺证据/必填字段/枚举非法），不补造事实或来源；
// 剩余仍有有效事实时以 partial 落库，全部无效则返回错误（不伪造部分报告）。
func AssembleResearchResultWithDegradation(ctx context.Context, candidate ResearchCandidateResult, window ResearchWindow) (*ResearchResult, error) {
	kept := make([]ResearchFactCandidate, 0, len(candidate.Facts))
	dropped := 0
	for i, fact := range candidate.Facts {
		if reason := invalidFactReason(fact); reason != "" {
			dropped++
			logger.Warnf(ctx, "【研究结果】剔除无效事实 facts[%d]：%s", i, reason)
			continue
		}
		kept = append(kept, fact)
	}
	if len(kept) == 0 && len(candidate.Facts) > 0 {
		return nil, fmt.Errorf("all %d facts are invalid, refusing to fabricate a partial report", len(candidate.Facts))
	}
	if dropped > 0 {
		candidate.Facts = kept
		candidate.RunStatus = "partial"
		candidate.Limitations = append(candidate.Limitations, fmt.Sprintf("已剔除 %d 条缺少证据或字段无效的事实", dropped))
	}
	return AssembleResearchResult(ctx, candidate, window)
}

// invalidFactReason 返回单条事实不应进入报告的原因，空串表示合格。
// 只覆盖单条事实自身的确定性缺陷；跨事实约束（重复 event_key/source_id）仍由
// AssembleResearchResult 统一校验，避免规则漂移。
func invalidFactReason(fact ResearchFactCandidate) string {
	if len(fact.Evidence) == 0 {
		return "缺少证据来源"
	}
	if len(fact.EntityNames) == 0 || strings.TrimSpace(fact.EntityNames[0]) == "" {
		return "缺少主体实体"
	}
	if strings.TrimSpace(fact.FactSummary) == "" || strings.TrimSpace(fact.ImpactAnalysis) == "" || strings.TrimSpace(fact.RecommendedAction) == "" {
		return "缺少事实摘要、影响分析或建议行动"
	}
	switch fact.Importance {
	case "high", "medium", "low":
	default:
		return "importance 枚举非法"
	}
	switch fact.FactStatus {
	case "verified", "corroborated", "inferred", "unverified":
	default:
		return "fact_status 枚举非法"
	}
	return ""
}
