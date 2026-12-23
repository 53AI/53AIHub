package research

import (
	"context"
	"fmt"
	"strings"

	relaycontroller "github.com/53AI/53AIHub/controller/relay"
)

// buildRepairPrompt 构造自足的修复提示词：内嵌原始候选交付与精确校验路径，
// 不再依赖对话历史，明确禁止补造事实或来源。
func buildRepairPrompt(validationErr error, payload string) string {
	message := ""
	if validationErr != nil {
		message = validationErr.Error()
	}
	return strings.Join([]string{
		"上一份研究候选交付未通过结构校验。任选一种方式回复：",
		"- 直接给出面向用户的中文 Markdown 研报正文（不要 JSON、不要代码围栏）；",
		"- 或按原 JSON 结构修复。",
		"两种方式都不要编造：不新增、不删除、不推断任何事实或来源，保留原有内容。",
		"校验路径：" + message,
		"原始候选交付（JSON）：",
		payload,
	}, "\n")
}

// classifyRepairOutput 判定修复调用的输出协议：空交付、提示词回显属于生成侧失败，
// 不能再包装成普通结果校验错误，避免首因被次级错误掩盖。
func classifyRepairOutput(content string) string {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return "repair_no_json"
	}
	lower := strings.ToLower(trimmed)
	if strings.Contains(lower, "you must output exactly the json object") ||
		strings.HasPrefix(trimmed, "<system>") {
		return "repair_prompt_echo"
	}
	return ""
}

// mergeRepairFailureMessage 同时保留首因与修复阶段错误，使失败根因一眼可见。
func mergeRepairFailureMessage(primary, repair error) error {
	if primary == nil {
		return repair
	}
	if repair == nil {
		return primary
	}
	return fmt.Errorf("首因：%v；修复阶段：%v", primary, repair)
}

// researchAssembleRepairFunc 执行一次定向修复，返回修复后的候选与交付。
type researchAssembleRepairFunc func(validationErr error) (ResearchCandidateResult, relaycontroller.ResearchDelivery, researchArtifact, error)

// assembleResearchResultWithRepair 组装研究结果；校验失败且属于可修复的结构错误时，
// 调用定向修复并重新组装。修复成功后必须清掉首因错误，否则会把已修复的结果误判为失败。
func assembleResearchResultWithRepair(ctx context.Context, candidate ResearchCandidateResult, window ResearchWindow, repair researchAssembleRepairFunc) (*ResearchResult, ResearchCandidateResult, relaycontroller.ResearchDelivery, researchArtifact, bool, error) {
	parsed, err := AssembleResearchResultWithDegradation(ctx, candidate, window)
	if err == nil {
		return parsed, candidate, relaycontroller.ResearchDelivery{}, researchArtifact{}, false, nil
	}
	primaryErr := err
	if repair == nil || classifyResearchValidationFailure(err) != "result_structure_invalid" {
		return nil, candidate, relaycontroller.ResearchDelivery{}, researchArtifact{}, false, err
	}
	repairedCandidate, repairedDelivery, repairedArtifact, repairErr := repair(primaryErr)
	if repairErr != nil {
		return nil, candidate, relaycontroller.ResearchDelivery{}, researchArtifact{}, true, mergeRepairFailureMessage(primaryErr, repairErr)
	}
	repairedParsed, repairErr := AssembleResearchResultWithDegradation(ctx, repairedCandidate, window)
	if repairErr != nil {
		return nil, candidate, relaycontroller.ResearchDelivery{}, researchArtifact{}, true, mergeRepairFailureMessage(primaryErr, repairErr)
	}
	return repairedParsed, repairedCandidate, repairedDelivery, repairedArtifact, true, nil
}
