package actionsystem

import "strings"

// 沟通准备 Playbook 用交付物的业务类型路由，不新增 ActionType，也不从标题关键词猜测。
// LLM 在 ActionOpportunity 阶段决定业务交付类型，计划与验收仍由用户确认。
const (
	DeliverablePartnershipConversation = "partnership_conversation_brief"
	DeliverableSalesConversation       = "sales_conversation_brief"
	DeliverableCandidateInterview      = "candidate_interview_brief"
)

type communicationPlaybook struct {
	Research string
	Topics   string
	Dialogue string
	Outcome  string
}

func communicationPlaybookFor(op ActionOpportunity) (communicationPlaybook, bool) {
	if op.Type != OpportunityDocument && op.Type != OpportunityDeepResearch {
		return communicationPlaybook{}, false
	}
	for _, deliverable := range op.Deliverables {
		// 只对 LLM 首选的、可交付的 Word 沟通准备成果应用 Playbook。
		// 不能用后续候选或业务关键词覆盖用户实际要的 PPT / Excel。
		title := strings.TrimSpace(deliverable.Title)
		if !deliverableSupported(title) {
			continue
		}
		// 用与主交付物相同的格式决策，避免 format 指定 xlsx 却套 Word 模板。
		if resolveDeliverableFormat(deliverable) != FormatDOCX {
			return communicationPlaybook{}, false
		}
		switch strings.TrimSpace(deliverable.Type) {
		case DeliverablePartnershipConversation:
			return communicationPlaybook{
				Research: "对方人物、公司、项目现状及已知合作背景；核对关键战略变化与未验证线索",
				Topics:   "提炼体现对其公司与项目理解的专业话题，评估双方资源互补、价值交换及切入机会",
				Dialogue: "围绕双方目标、核心利益、决策方、合作约束与资源投入设计递进追问",
				Outcome:  "澄清合作意愿和互补价值，明确可验证的合作路径、试点条件与后续约定",
			}, true
		case DeliverableSalesConversation:
			return communicationPlaybook{
				Research: "客户公司、对接人、项目需求（客户需求）及历史会议承诺；核对业务痛点、已有方案和决策链",
				Topics:   "提炼体现对客户业务与项目理解的专业话题，准备针对痛点的价值假设和可核查案例",
				Dialogue: "围绕采购动机、业务损失、评价标准、关键决策人、竞争替代和成交障碍设计递进追问",
				Outcome:  "识别高质量成交的真实条件、尚未解决的分歧、下一次采购决策的推进路径",
			}, true
		case DeliverableCandidateInterview:
			return communicationPlaybook{
				Research: "候选人履历、过往任职公司、岗位要求和有证据的业务成绩；区分团队结果与本人贡献",
				Topics:   "提炼体现对候选人经历及业务领域理解的话题，围绕岗位关联经验和可核实业绩展开",
				Dialogue: "围绕本人贡献、关键决策、困难与复盘、职业诉求、岗位适配和双方期待设计递进追问",
				Outcome:  "形成结构化的岗位能力验证与双向匹配材料；录用决策保留给授权人员，不推断敏感个人属性",
			}, true
		}
		return communicationPlaybook{}, false
	}
	return communicationPlaybook{}, false
}

func applyCommunicationPlaybook(op ActionOpportunity, plan *ActionPlan) {
	playbook, ok := communicationPlaybookFor(op)
	if !ok {
		return
	}
	plan.ExecutionSteps = []ExecutionStep{
		{Order: 1, Title: "研究沟通对象与任务背景", Description: playbook.Research + "；优先用已授权的关系记忆、会议和知识资料，公开资料仅在研究能力已授权可用时获取；保留来源与日期，缺失项明确待核实"},
		{Order: 2, Title: "设计能体现专业理解的交流话题", Description: playbook.Topics + "；每个重要话题解释依据、价值与希望验证的问题，拒绝通用套话"},
		{Order: 3, Title: "规划有目标的深度对话", Description: playbook.Dialogue + "；明确如何开场、追问、处理不同回应及收束，不替用户实际面谈、承诺或做决定"},
		{Order: 4, Title: "交付报告与随身沟通指引", Description: "将研究事实、判断假设、话题依据、深聊路径和" + playbook.Outcome + "写入同一份 Word；文档最后用明确分页形成 A4 单页沟通导航，包含目标、开场切入点、关键提问、观察信号、离场前确认事项和现场记录留白"},
	}
	plan.AcceptanceCriteria = []AcceptanceCriterion{
		{Order: 1, Description: "对象与项目研究贴合本次明确的沟通目标，重要事实附来源，历史推断与尚缺资料标明待核实；不得编造个人背景或项目需求。"},
		{Order: 2, Description: "交流话题与追问必须源于具体对象、真实业务障碍和已知关系，而不是通用行业模板；说明其专业依据和验证目的。"},
		{Order: 3, Description: "深聊方案给出可用于实际沟通的开场、递进追问、常见分歧应对与下一步收束方式；不越过用户授权进行实际沟通、决策或对外承诺。"},
		{Order: 4, Description: "只交付一份可打开的 Word 文件；在最后单独分页排版 A4 一页纸沟通指引，内容必须足够精炼以便现场打印使用，覆盖目标、关键话题、核心追问、观察与下一步记录。"},
	}
	plan.Risks = []Risk{{Order: 1, Description: "外部人物或项目资料不完整且可能过期。", Mitigation: "核对来源与时间，区分公开事实、历史记忆、假设和会中待验证问题，不虚构资料。"}}
	plan.EstimatedEffort = "中高"
}
