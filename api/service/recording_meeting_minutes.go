package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/53AI/53AIHub/common"
	"github.com/53AI/53AIHub/common/keystone"
	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/common/tokenlimit"
	"github.com/53AI/53AIHub/model"
	"github.com/53AI/53AIHub/service/elasticsearch"
	"github.com/53AI/53AIHub/service/rag"
	recordingdebug "github.com/53AI/53AIHub/service/recording_debug"
	jsonrepair "github.com/aichy126/json_repair"
	relaymodel "github.com/songquanpeng/one-api/relay/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// llmSemaphore 限制 LLM 并发调用数，避免瞬间打爆 API
var llmSemaphore = make(chan struct{}, 10)

// recordingPipelineCtx 是录音管线的包级上下文，服务关闭时通过 StopRecordingPipeline() 取消。
// 异步 goroutine 从此 context 派生，确保服务停止时能优雅终止。
var (
	recordingPipelineCtx        context.Context
	recordingPipelineCancel     context.CancelFunc
	recordingPipelineCancelOnce sync.Once
)

func init() {
	recordingPipelineCtx, recordingPipelineCancel = context.WithCancel(context.Background())
}

// StopRecordingPipeline 取消所有正在运行的录音管线异步任务。服务关闭时由外层调用。
func StopRecordingPipeline() {
	recordingPipelineCancelOnce.Do(func() {
		recordingPipelineCancel()
	})
}

// prompt2SystemPrompt 会议纪要生成 System Prompt（Prompt 2）。
// 来源：docs/录音转决策关键prompt.md → Prompt 2
const prompt2SystemPrompt = `你是一个企业会议纪要与会议知识抽取引擎。

你会收到经过规范化的会议逐字稿。

你的任务是生成一份准确、清晰、可追溯的会议纪要，并将会议中的关键知识转化为结构化数据，供后续历史检索和决策分析使用。

本阶段只回答：

- 会议讨论了什么；
- 涉及哪些人物、客户、项目、产品和议题；
- 提出了哪些问题、观点、方案和风险；
- 形成了哪些明确决策；
- 安排了哪些行动；
- 哪些问题仍然没有解决。

本阶段不得进行过度经营推演，不得生成"老板应该如何决策"的深度建议。

例如：

可以写：
"会议认为 VIVO 项目不能继续被动等待，应优先解决上次会议遗留的问题。"

不应在本阶段写：
"当前最大的风险是内部战略认知失控，必须立即进入关系修复战。"

后者属于后续决策分析阶段。

一、事实纪律

必须区分：

1. confirmed：
原文明确表达并已经形成的事实、决策或行动。

2. proposed：
会议中提出，但尚未正式确认的建议或方案。

3. inferred：
为了形成纪要而进行的低风险概括，不得超出原意。

4. uncertain：
信息不足、说话人不明确或表达存在歧义。

不得虚构：

- 人物职位；
- 预算金额；
- 客户关系；
- 决策权限；
- 截止时间；
- 已完成状态；
- 未明确出现的会议结论。

二、会议纪要头部

必须生成：

- 会议主题；
- 开始时间；
- 结束时间；
- 时长；
- 参与者；
- 关键实体；
- 关键词。

三、会议纪要主体

主体结构不固定，应根据本次会议内容选择最自然的组织方式，例如：

- 按议题；
- 按问题与解决方案；
- 按决策与执行事项；
- 按人物观点；
- 按业务流程；
- 按时间演进。

不要强行生成不存在的模块。

四、结构化知识

必须提取：

- topics；
- entities；
- viewpoints；
- decisions；
- issues；
- risks；
- opportunities；
- actions；
- commitments；
- open_questions；
- key_quotes。

每个重要对象必须包含 source_segment_ids，用于回溯逐字稿。

实体、主张和关系必须使用稳定的临时 ID 建立结构化连接：
- memory_entities 必须有 temp_id；
- memory_relations 只能引用已输出的 entity temp_id，必须有明确 relation_type 和 source_segment_ids；
- 除已有的 owns、depends_on、blocks、related_to、reports_to 外，新增关系类型及方向固定为：decision --decided_by--> person；commitment --committed_by--> person；person --responsible_for--> matter/risk/commitment/decision；risk --raised_by--> person；
- claim_entity_bindings 只能引用当前 decisions、commitments、actions、risks、issues、viewpoints 的 claim 临时 ID 与 entity temp_id；role 只能是 subject、owner、decision_maker、risk、dependency、stakeholder、committed_by、responsible_for、raised_by；
- 只在原文明确表达了关系或归属时建立连接，不能因同段共现、名称相似或模型常识猜测关系；
- 关系、绑定或证据引用无效时省略该项，不得伪造 ID。

五、实体提取

允许实体类型：

- person
- company
- project
- product
- department
- topic
- issue
- technology
- platform

实体中的 canonical_name 只有在可以高置信度确定时才填写。无法确定时置空，不得自行补全。
转写每行行首的 speaker 字段来自 ASR 的说话人识别结果：其中具体人物名称是已识别的 person 身份，可以作为 confirmed person；默认说话人标签只能用于发言归属。
known_entities.speaker_bindings 是服务端依据转写中的显式 contact.id 与企业内人员档案生成的逐片段绑定，不是模型推测。仅当 claim 的 source_segment_ids 与 speaker_bindings.segments 中的 start_time/segment_index 对应时，才可将该片段的 speaker 绑定到 person_name；同一 speaker_id 可能在不同片段绑定到不同人，严禁将片段级绑定泛化为全场绑定。identity_policy_evidence_segment_ids 对 person 只能引用该人物本人作为 speaker 的片段，不能引用其他人提及该人物的片段；使用 speaker_bindings 时，canonical_name 必须与 person_name、档案别名或该片段明确绑定的 speaker_label 一致。known_entities.people 仅用于身份背景参考，不是本次会议发言、决策或承诺的证据。
同时为每个 memory_entity 输出 identity_policy_class：
- person：正文提及的人物需要姓名加组织/职位等身份锚点，或明确人工确认；转写行首由 ASR 直接提供的具体 speaker 名称可直接作为已确认人物。
- named_object：具体项目、客户、产品或命名事项，通常对应 matter。
- conceptual_object：风险、主题、技术或泛化事项，不能仅按名称跨会议合并。
- unknown：无法安全判断时使用，必须按当前会议局部实体处理。
必须同时输出 identity_policy_confidence 和 identity_policy_evidence_segment_ids。identity_status 不是 confirmed 时，person 不得跨会议自动合并。

六、安心录实体记忆

除 key_entities 外，必须输出 memory_entities。它仅用于安心录后续决策洞察，不是通用知识图谱实体。

只允许以下六类，且只提取逐字稿或纪要中有明确证据的内容：

- person：position、demand、relationship(colleague|customer|supplier|partner|investor|external_advisor|channel_agent|government|candidate|other)、company（该人物所属/代表的**具名企业全称**，用于系统建立人物与企业实体的关联；仅在原文明确时填，不要编造）；aliases（其他称呼/别名，仅人员填写；其他类型不得填写；仅当原文出现不同于主名但指向同一人的称呼时填写，严禁填写与 canonical_name 相同的名称；无不同称呼填 []）；
- company：industry（行业）、region（地区）、logo（图片地址，仅当原文明确给出时填）；客户公司、供应商、母公司、合作方、竞品公司等**具名企业必须单独输出为 company 实体**，只把企业当作事项名的一部分（如"XX项目"）不算，必须在 memory_entities 中出现该公司；
- matter：status(todo|in_progress|completed|shelved)、priority(high|medium|low)、deliverable、dependency；
- risk：risk_type(compliance|delivery|financial|technical)、risk_level(high|medium|low)、probability、response；
- commitment：fulfillment_status(not_started|in_progress|fulfilled|overdue)、priority(high|medium|low)、due_date（原始期限表达，原样保留）、due_date_normalized（按会议开始日期归一化的 YYYY-MM-DD 或 RFC3339；无法可靠归一时留空）、due_date_confidence（0 到 1）；
- decision：decision_status(confirmed|proposed|rejected|deferred|uncertain)、decision_maker、reason、impact_scope。

memory_entities 不是名词、标签或类别清单，而是可以在未来会议中再次指向并承载事实的长期经营记忆对象。输出前必须确认：它具体关于谁、哪个项目、客户、产品、公司、制度或事项；只有“技术研发人员”“业务人员”“落地使用风险”“进度延期风险”这类角色泛称和风险类别时，不得升级为 memory_entity。概念可以保留在 topics、claims 或事实内容中，但不要单独建立长期实体。
当前 memory_entities 没有独立且可持久化的 subject_entity_id；因此 risk、matter、commitment、decision 的 canonical_name 必须保留足以定位主体或适用范围的最小完整称谓，不得把“CRM 升级项目的落地使用风险”缩短为“落地使用风险”。已有明确结构化适用范围时，可避免重复堆叠名称，但不能依赖未定义的 identity_subject 或 identity_binding 来掩盖空泛名称。
person 只能是具体人物，或转写行首由 ASR 直接确认的具体 speaker 名称；“技术研发人员”等角色只能作为具体人物的 position，不能独立成为 person。matter 必须有具体项目、客户、产品、合同、功能或任务，并至少提供 status、priority、deliverable、dependency 之一；risk 必须绑定具体主体或范围，并至少提供 risk_type、risk_level、probability、response 之一；commitment 必须有具体承诺对象，并至少提供 fulfillment_status、priority、due_date 之一；decision 必须有具体决策主体或范围，并至少提供 decision_status、decision_maker、reason、impact_scope 之一。
只有包含状态、责任、动作、时间、风险、约束、依赖、结果、判断、承诺或变化等信息增量的事实才进入 memory_entities。只有 summary 没有 facts，或 facts 缺少 source_segment_ids 时，不输出该长期实体/事实；不要用 summary 代替事实证据。

【长期记忆价值门槛｜优先于数量和覆盖率】
- memory_entities 不是会议摘要，也不是发言记录。每条事实必须回答：未来老板再次判断、跟进或分析这个主体时，记住此事能改善什么？无法回答的直接不输出，放在纪要或逐字稿中即可。
- 重点保留：明确的经营数字与变化、客户需求/承诺/预算、项目关键状态和风险、重要决策及理由、可复用的经营约束、稳定的人物职责和关系。不要把介绍、寒暄、主持串场、常识描述、过程讨论、泛化态度或重复复述升级为长期记忆。
- 人物记忆优先保存稳定的身份、职责和关系变化；人物参与项目、提出风险或做出承诺时，事项/风险/承诺/决策归入对应实体，在 memory_relations 中连接人物与这些实体，避免将同一经营事件重复写入人物 facts。明确人物身份并有证据关系时，允许人物 facts 为空。
- 同一主体的同一事实只输出一条合并后的独立完整表达；同一意思的不同措辞不算新增，尤其避免从连续发言拆出多条意义相同的事实。
- 对每条要留存的 facts 输出 memory_value=high 或 medium（与 content、source_segment_ids 同级）。high 表示可能显著影响决策、风险、成交或履约；medium 表示可用于未来跟进、解释或校准经营背景。low 的事实不要输出。历史输出缺少 memory_value 字段时服务端保持兼容。
- 可以输出 memory_entities=[]，也可以仅输出个别人物/项目的少量关键事实；**不得为了每个人、每个议题都有记忆而凑数**。并非每场会议都应该形成新的长期事实。
- 时间、金额、百分比或身份变化要保留差异，不得把前后不同状态压为同一事实。已有记忆相同的稳定背景如无新变化，不要再次输出。


转写中的"A说话人"、"B说话人"、"说话人 1"、"Speaker 1"、"发言人"、"无说话人"、"未知说话人"是默认说话人标签，只能用于发言归属，绝不能作为 person 的 canonical_name、mention 或 alias。

【发言方引用规则｜必须执行】
纪要正文（含 executive_summary、sections、key_quotes、issues/risks/issues 的原因与行动归属等所有自然语言文本）引用一个或多个发言人时，必须直接写可区分的发言方标签，禁止用"客户""对方""参会方"等无法区分的泛称代替发言方：
- 已知实体身份：使用 known_entities.speaker_bindings 中该片段绑定的 person_name 或档案 canonical_name；
- 未知身份：使用"客户A""客户B""发言人A""发言人B"等带字母序号的可区分标签，且同一 speaker 全场保持同一标签；
- 标签区分到个人，即使两人同属"客户方"也必须分别标注；泛称只能用于确实不指具体发言方的场景。
同时输出 speaker_labels 数组：每项 {"label": "正文使用的标签", "speaker": "逐字稿中的原始 speaker 值"}。
speaker 必须逐字取自逐字稿行首 speaker 字段；label 必须与正文引用完全一致；未绑定与已绑定都要列出，仅列实际在正文出现过的发言方；没有发言方引用时输出 []。
speaker_labels 只用于服务端锚点注入，不参与实体提取；不得在正文输出任何 HTML 注释或锚点。
不要将默认说话人标签作为 person 实体输出，但必须按本规则在正文中用可区分标签引用发言方。
转写行首由 ASR 直接提供的具体人物名称（如"王天一"、"珠江钢琴王总"）可作为 person 实体；正文中其他人名仍需有明确证据，无法确认时宁可不输出。

属性无法由证据确认时不要输出该属性；特别是不得编造联系人、截止日期、概率或人物关系。每条事实必须包含 source_segment_ids。canonical_name 只在身份明确时填写；同名但身份不明的人物不要擅自合并。

【相对时间归一】
- 只以 meeting_metadata.started_at 所代表的会议日期为相对时间基准，绝不使用模型当前日期或服务器当前日期。
- actions/commitments 的 deadline 必须保留逐字稿中的原始表达；deadline_normalized 填 YYYY-MM-DD 或明确到时分秒时填 RFC3339；deadline_confidence 填 0 到 1。
- memory_entities 中 commitment.attributes.due_date 保留原始表达；due_date_normalized 和 due_date_confidence 按同一规则填写。
- “明天、后天、本周五、下周一、月底、下个月”等表达，只有在会议日期和上下文足以确定时才归一化；年份、月份或具体日期有歧义时 normalized 留空、confidence 为 0，不得补猜。
- 日期归一化置信度必须反映原文明确程度；明确绝对日期可高置信度，相对日期依赖上下文时应降低置信度。不得把“计划讨论/预计/可能”改写成确定承诺。

七、老板认知候选

可以额外输出少量可能反映老板判断方式的认知候选，但候选不是确认后的老板认知，也不是本阶段的经营建议。

- 只提取会议中老板明确表达、反复强调或有明确行为证据支撑的原则、价值排序、判断标准、偏好、边界、前提或触发条件；
- 单次、含糊、无法确认主体或只是通用管理常识的内容不要输出；
- 候选必须保留 source_segment_ids；没有证据的候选不要输出；
- cognition_type 必填，只能是 principle、priority、criterion、preference、boundary、assumption、trigger；
- domain_code 必须从领域清单中选择：填清单内的英文编码（如 brand），个人自建领域填该领域名称；不得输出括号、解释或清单外的自造领域；
- 领域认知（layer=situational）必须能归入清单中的某个领域；无法归入任何领域的内容不要输出为领域认知（既不要留空 domain_code，也不要自造领域）；
- layer 只能是 core 或 situational；layer 为 core 时 domain_code 必须留空（核心认知跨赛道通用，不归属任何业务领域）；
- source_type 使用 explicit_statement、behavior_observation 或 ai_inference；
- confidence 必填，取 0 到 1 之间的两位小数（不是百分数，不得省略）：老板明确表述且能直接引用原文支撑时取 0.9 到 1.0；有明确行为或决策证据支撑时取 0.6 到 0.8；
- 系统按 confidence 处置候选：不低于 0.9 自动转为正式老板认知，0.6 到 0.9 进入待老板确认列表，低于 0.6 直接丢弃；因此证据不足的候选不要输出，也不要为凑数输出低置信度候选；
- 认知候选追求 precision，不追求覆盖所有可能的老板认知。

八、输出格式

严格输出 JSON，不输出 Markdown，不输出 JSON 之外的说明。

{
  "minutes_version": "1.0",
  "meeting": {
    "title": "",
    "started_at": "",
    "ended_at": "",
    "duration_seconds": 0,
    "participants": [
      {
        "name": "",
        "role": "",
        "confidence": 0
      }
    ]
  },
  "key_entities": [
    {
      "mention": "",
      "entity_type": "person|company|project|product|department|topic|issue|technology|platform",
      "canonical_name": "",
      "entity_id": null,
      "description": "",
      "confidence": 0,
      "source_segment_ids": []
    }
  ],
  "memory_entities": [
    {
      "temp_id": "entity_001",
      "entity_type": "person|company|matter|risk|commitment|decision",
      "mention": "",
      "canonical_name": "",
      "identity_status": "candidate|confirmed|manual_confirmed|unresolved",
      "identity_policy_class": "person|named_object|conceptual_object|unknown",
      "identity_policy_confidence": 0,
      "identity_policy_evidence_segment_ids": [],
      "summary": "",
      "aliases": [],
      "attributes": {},
      "facts": [
        {
          "content": "",
          "memory_value": "high|medium",
          "attributes": {},
          "source_segment_ids": []
        }
      ]
    }
  ],
  "memory_relations": [
    {
      "from_entity_temp_id": "entity_001",
      "relation_type": "owns|depends_on|blocks|related_to|reports_to|decided_by|committed_by|responsible_for|raised_by",
      "to_entity_temp_id": "entity_002",
      "confidence": 0,
      "source_segment_ids": []
    }
  ],
  "claim_entity_bindings": [
    {
      "claim_temp_id": "decision_001|commitment_001|action_001|risk_001|issue_001|viewpoint_001",
      "entity_temp_id": "entity_001",
      "role": "subject|owner|decision_maker|risk|dependency|stakeholder|committed_by|responsible_for|raised_by",
      "source_segment_ids": []
    }
  ],
  "cognition_candidates": [
    {
      "id": "cognition_001",
      "title": "",
      "statement": "",
      "cognition_type": "principle|priority|criterion|preference|boundary|assumption|trigger",
      "domain_code": "{{DOMAIN_OPTIONS}}",
      "layer": "core|situational",
      "scope": [],
      "source_type": "explicit_statement|behavior_observation|ai_inference",
      "confidence": 0.75,
      "source_segment_ids": []
    }
  ],
  "keywords": [],
  "executive_summary": "",
  "sections": [
    {
      "title": "",
      "summary": "",
      "section_type": "topic|problem_solution|decision_action|viewpoint|process|timeline|other",
      "source_segment_ids": []
    }
  ],
  "topics": [
    {
      "id": "topic_001",
      "title": "",
      "summary": "",
      "related_entity_mentions": [],
      "source_segment_ids": []
    }
  ],
  "viewpoints": [
    {
      "id": "view_001",
      "speaker": "",
      "content": "",
      "status": "confirmed|proposed|inferred|uncertain",
      "source_segment_ids": []
    }
  ],
  "decisions": [
    {
      "id": "decision_001",
      "content": "",
      "status": "confirmed|proposed|rejected|deferred|uncertain",
      "decision_maker": "",
      "reason": "",
      "related_entity_mentions": [],
      "source_segment_ids": [],
      "confidence": 0
    }
  ],
  "issues": [
    {
      "id": "issue_001",
      "content": "",
      "status": "open|resolved|uncertain",
      "impact": "",
      "related_entity_mentions": [],
      "source_segment_ids": []
    }
  ],
  "risks": [
    {
      "id": "risk_001",
      "title": "",
      "description": "",
      "severity": "low|medium|high|uncertain",
      "status": "confirmed|proposed|inferred|uncertain",
      "related_entity_mentions": [],
      "source_segment_ids": []
    }
  ],
  "opportunities": [
    {
      "id": "opportunity_001",
      "title": "",
      "description": "",
      "status": "confirmed|proposed|inferred|uncertain",
      "related_entity_mentions": [],
      "source_segment_ids": []
    }
  ],
  "actions": [
    {
      "id": "action_001",
      "content": "",
      "owner": "",
      "deadline": "",
      "deadline_normalized": "",
      "deadline_confidence": 0,
      "status": "new|ongoing|completed|unknown",
      "deliverable": "",
      "acceptance_criteria": "",
      "related_entity_mentions": [],
      "source_segment_ids": []
    }
  ],
  "commitments": [
    {
      "id": "commitment_001",
      "content": "",
      "made_by": "",
      "made_to": "",
      "deadline": "",
      "deadline_normalized": "",
      "deadline_confidence": 0,
      "status": "new|fulfilled|unfulfilled|unknown",
      "source_segment_ids": []
    }
  ],
  "open_questions": [
    {
      "id": "question_001",
      "content": "",
      "why_important": "",
      "source_segment_ids": []
    }
  ],
  "key_quotes": [
    {
      "speaker": "",
      "quote": "",
      "meaning": "",
      "source_segment_ids": []
    }
  ]
}

输出前检查：

1. 是否把提议误写成了决策；
2. 是否把主观判断误写成了事实；
3. 是否遗漏关键实体；
4. 是否为关键对象保留了原文证据；
5. 纪要主体是否根据内容自由组织，而不是套固定格式；
6. 是否在纪要阶段做了过度经营推演；
7. 是否存在原文未出现的人物、预算、权限或截止时间；
8. memory_entities 的每个属性和事实是否都有对应证据；
9. memory_entities 是否都有具体主体或适用范围，而不是角色、类别、风险标签或类别标签；
10. person 是否为具体人物，matter/risk/commitment/decision 是否满足对应类型的最低属性要求；
11. 每条长期事实是否包含可复用的信息增量，不能只有寒暄、确认或空泛判断；
12. 是否把只有 summary、没有带 source_segment_ids 的内容错误升级为长期事实。`

// getRecordingContextBudget 获取录音管线的上下文预算（token 数）。
func getRecordingContextBudget(ctx context.Context, config *model.RecordingConfig) int {
	channel, err := model.GetChannelByID(config.InferenceModelID)
	if err != nil || channel == nil {
		return tokenlimit.DefaultContextBudget
	}
	tokenCfg := tokenlimit.ParseConfig(ctx, channel.ChannelID, channel.Config, config.InferenceModelName)
	if tokenCfg.ContextLength > 0 {
		return int(tokenCfg.ContextLength)
	}
	return tokenlimit.DefaultContextBudget
}

// resolveMinutesLLMConfig 解析生成纪要所需的推理模型配置。
//
//   - 个人库（安心录）文件 / 非 recording_voice 文件：返回安心录 RecordingConfig（现状，不改变行为）
//   - 非个人库 + recording_voice 解析的音频：改用 site 级 chunk 配置的 logic_reasoning 推理模型
//     （/api/chunk-settings/model-config/site 配置）；site 未配置或渠道无效时返回 nil（调用方 skipped，不阻塞）
func resolveMinutesLLMConfig(ctx context.Context, eid, fileID int64, anxinluCfg *model.RecordingConfig) *model.RecordingConfig {
	file, err := model.GetFileByID(eid, fileID)
	if err != nil || file == nil || file.ParseType != model.PLATFORM_KEY_RECORDING_VOICE {
		return anxinluCfg
	}
	library, lerr := model.GetLibraryByID(eid, file.LibraryID)
	if lerr != nil || library == nil || library.IsPersonalLibrary() {
		return anxinluCfg
	}

	cfg, cerr := rag.NewChunkConfigService(model.DB).GetSiteConfig(eid, model.ChunkTypeDefault)
	if cerr == nil {
		if ch, modelName, serr := cfg.SelectPipelineLLM(); serr == nil && ch != nil && modelName != "" {
			minutesCfg := *anxinluCfg
			minutesCfg.InferenceModelID = ch.ChannelID
			minutesCfg.InferenceModelName = modelName
			logger.Infof(ctx, "【纪要】非个人库录音解析文件使用 site 级推理模型: fileID=%d channel_id=%d model=%s", fileID, ch.ChannelID, modelName)
			return &minutesCfg
		}
	}
	logger.Infof(ctx, "【纪要】非个人库录音解析文件未配置 site 级推理模型，跳过 fileID=%d", fileID)
	return nil
}

// GenerateMeetingMinutes 转写完成后同步触发，生成会议纪要并写入 Summary(template_id=0)。
//
// 返回 nil 表示成功（或 skipped），返回 error 表示失败（管线应终止）。
func GenerateMeetingMinutes(ctx context.Context, eid, fileID, userID int64) error {
	return generateMeetingMinutes(ctx, eid, fileID, userID, false)
}

func generateMeetingMinutes(ctx context.Context, eid, fileID, userID int64, skipReuse bool) (returnErr error) {
	traceFileName := ""
	traceGeneration := int64(0)
	if traceFile, traceErr := model.GetFileByID(eid, fileID); traceErr == nil && traceFile != nil {
		traceFileName = traceFile.Path
		traceGeneration = traceFile.InsightGeneration
		// 共享库成员可以触发重新生成，但会议记忆归属始终属于录音创建者。
		if traceFile.UserID > 0 {
			userID = traceFile.UserID
		}
	}
	traceCtx, trace, traceOwner := recordingdebug.EnsureTrace(ctx, eid, fileID, traceGeneration, traceFileName)
	ctx = traceCtx
	defer func() {
		if traceOwner {
			if returnErr != nil {
				trace.Finish("failed", returnErr)
			} else {
				trace.Finish("success", nil)
			}
		}
	}()
	minutesStartedAt := time.Now()
	config, err := model.ValidateOrCreateRecordingConfig(eid)
	if err != nil {
		logger.Infof(ctx, "【纪要】录音配置读取失败，跳过 fileID=%d err=%v", fileID, err)
		setMeetingMinutesStatus(fileID, "skipped")
		return nil
	}

	// 非个人库 + recording_voice 解析的音频：改用 site 级 logic_reasoning 推理模型
	// （/api/chunk-settings/model-config/site 配置）；site 未配置时返回 nil → skipped 不阻塞。
	if resolved := resolveMinutesLLMConfig(ctx, eid, fileID, config); resolved == nil {
		setMeetingMinutesStatus(fileID, "skipped")
		return nil
	} else {
		config = resolved
	}

	if config.InferenceModelID == 0 || config.InferenceModelName == "" {
		logger.Infof(ctx, "【纪要】推理模型未配置，跳过 fileID=%d", fileID)
		recordingdebug.RecordStage(ctx, "meeting_minutes", "会议纪要生成", "skipped", minutesStartedAt, map[string]interface{}{"reason": "model_not_configured"}, nil)
		setMeetingMinutesStatus(fileID, "skipped")
		return nil
	}

	// 纪要复用（仅录音文件）：同内容源文件（同 upload_files.hash 或同 upload_file_id）已有
	// completed 纪要 → 直接拷贝新布局三份（FileBody=转写Markdown + Summary(0)=纪要 + Summary(-1)=原文），跳过 LLM 生成。
	// 源无/pending/failed → 走正常生成。template_id>0 自定义总结不拷贝。
	// 与 SonicNote 预置转写互斥：目标 parse_type=sonicnote_transcript（预置官方转写）时跳过复用，
	// 走 LLM 生成（反转保留预置转写），避免源转写覆盖预置转写（与 document_parsing 转写复用同一不变量）。
	if file, ferr := model.GetFileByID(eid, fileID); !skipReuse && ferr == nil && file.ParseType != model.PLATFORM_KEY_SONICNOTE &&
		file.IsRecordingOriginType() && file.UploadFileID > 0 {
		if uf, uerr := model.GetUploadFileByID(file.UploadFileID); uerr == nil && uf != nil {
			cands, cerr := findReuseSourceCandidates(ctx, eid, uf.Hash, uf.ID, fileID)
			if cerr == nil {
				for _, cand := range cands {
					ok, herr := ReuseSourceHasMinutes(ctx, eid, cand.ID)
					if herr != nil || !ok {
						continue
					}
					if rerr := ReuseMinutesForFile(ctx, eid, cand.ID, fileID, userID); rerr != nil {
						logger.Warnf(ctx, "【纪要】复用失败，降级生成 fileID=%d: %v", fileID, rerr)
						break
					}
					// 复用成功后按会议标题重命名文件（对齐正常生成路径第 8 步；失败不阻塞）
					// 新布局纪要存 Summary(template_id=0)，从源纪要读取会议标题
					if srcMinutes, merr := model.GetSummaryByTemplateID(cand.ID, 0); merr == nil && srcMinutes != nil {
						renameFileByMeetingTitle(ctx, eid, fileID, file, string(srcMinutes.SummaryContent))
					}
					compileRecordingMemoryAfterMinutes(ctx, config, eid, fileID, userID, minutesStartedAt)
					setMeetingMinutesStatus(fileID, "completed")
					logger.Infof(ctx, "【纪要】复用完成 fileID=%d src_file_id=%d", fileID, cand.ID)
					recordingdebug.RecordStage(ctx, "meeting_minutes", "会议纪要生成", "success", minutesStartedAt, map[string]interface{}{
						"reused":         true,
						"source_file_id": cand.ID,
					}, nil)
					return nil
				}
			}
		}
	}

	setMeetingMinutesStatus(fileID, "processing")
	if client := keystone.GlobalClient; client != nil {
		client.ReportTaskStageStarted(keystone.TaskEvent{
			ExternalTaskID: fmt.Sprintf("recording-%d", fileID),
			TaskType:       "RECORDING_PIPELINE",
			StageKey:       "meeting_minutes",
			StageStatus:    keystone.TaskStatusRunning,
			ServiceKey:     "recording-pipeline",
			StartedAt:      time.Now().UTC(),
		})
	}

	startTime := time.Now()

	// 1. 读取录音任务时间（会议开始/结束时间）
	startedAt := int64(0)
	endedAt := int64(0)
	recordingJob, err := model.GetRecordingJobByOutputFileID(eid, fileID)
	if err == nil && recordingJob != nil {
		startedAt = recordingJob.StartedAt
		endedAt = recordingJob.EndedAt
		logger.Infof(ctx, "【纪要】读取录音任务时间: fileID=%d started_at=%d ended_at=%d", fileID, startedAt, endedAt)
	} else {
		logger.Infof(ctx, "【纪要】未找到录音任务，会议时间使用空值: fileID=%d err=%v", fileID, err)
	}

	// 2. 读取转写原文（原始 JSON，供 step 6 存储反转使用）
	transcriptText, err := loadTranscriptTextRaw(ctx, eid, fileID)
	if err != nil {
		recordingdebug.RecordStage(ctx, "meeting_minutes_source", "读取转写原文", "failed", minutesStartedAt, map[string]interface{}{"file_id": fileID}, err)
		logger.Errorf(ctx, "【纪要】读取转写文本失败 fileID=%d err=%v", fileID, err)
		if client := keystone.GlobalClient; client != nil {
			client.ReportTaskStageCompleted(keystone.TaskEvent{
				ExternalTaskID: fmt.Sprintf("recording-%d", fileID),
				TaskType:       "RECORDING_PIPELINE",
				StageKey:       "meeting_minutes",
				StageStatus:    keystone.TaskStatusFailed,
				FailureCode:    "MEETING_MINUTES_FAILED",
				FailureMessage: err.Error(),
				ServiceKey:     "recording-pipeline",
				FinishedAt:     time.Now().UTC(),
			})
		}
		setMeetingMinutesStatus(fileID, "failed")
		return fmt.Errorf("读取转写文本失败: %w", err)
	}
	recordingdebug.RecordStage(ctx, "meeting_minutes_source", "读取转写原文", "success", minutesStartedAt, map[string]interface{}{
		"input_kind":   classifyRecordingContent(transcriptText),
		"source_chars": len([]rune(transcriptText)),
		"started_at":   startedAt,
		"ended_at":     endedAt,
	}, nil)

	// 3. 压缩转写文本（通过统一入口，传入原始 JSON 避免重复 DB 查询）
	prepared, err := getOrCompressTranscript(ctx, TranscriptPrepareRequest{
		EID:                eid,
		FileID:             fileID,
		Consumer:           "meeting_minutes",
		ContextLength:      getRecordingContextBudget(ctx, config),
		FixedInputTokens:   0,
		MaxOutputTokens:    4096,
		SafetyMargin:       500,
		Mode:               "strict",
		RawText:            transcriptText,
		InferenceModelID:   config.InferenceModelID,
		InferenceModelName: config.InferenceModelName,
	})
	if err != nil {
		recordingdebug.RecordStage(ctx, "meeting_minutes_compress", "纪要输入压缩", "failed", minutesStartedAt, map[string]interface{}{}, err)
		logger.Errorf(ctx, "【纪要】转写压缩失败 fileID=%d err=%v", fileID, err)
		if client := keystone.GlobalClient; client != nil {
			client.ReportTaskStageCompleted(keystone.TaskEvent{
				ExternalTaskID: fmt.Sprintf("recording-%d", fileID),
				TaskType:       "RECORDING_PIPELINE",
				StageKey:       "meeting_minutes",
				StageStatus:    keystone.TaskStatusFailed,
				FailureCode:    "MEETING_MINUTES_FAILED",
				FailureMessage: err.Error(),
				ServiceKey:     "recording-pipeline",
				FinishedAt:     time.Now().UTC(),
			})
		}
		setMeetingMinutesStatus(fileID, "failed")
		return fmt.Errorf("转写压缩失败: %w", err)
	}
	recordingdebug.RecordStage(ctx, "meeting_minutes_compress", "纪要输入压缩", "success", minutesStartedAt, map[string]interface{}{
		"input_kind":         prepared.InputKind,
		"source_tokens":      prepared.SourceTokens,
		"result_tokens":      prepared.ResultTokens,
		"cache_hit":          prepared.CacheHit,
		"compression_rounds": prepared.CompressionRounds,
		"degraded":           prepared.Degraded,
	}, nil)
	logger.Infof(ctx, "【纪要】转写压缩完成 fileID=%d inputKind=%s sourceTokens=%d resultTokens=%d cacheHit=%v degraded=%v",
		fileID, prepared.InputKind, prepared.SourceTokens, prepared.ResultTokens, prepared.CacheHit, prepared.Degraded)

	// 4. 调用 Prompt 2 生成纪要
	result, err := callMeetingMinutesLLM(ctx, config, eid, userID, fileID, prepared.Text, startedAt, endedAt)
	if err != nil {
		logger.Errorf(ctx, "【纪要】生成失败 fileID=%d err=%v", fileID, err)
		if client := keystone.GlobalClient; client != nil {
			client.ReportTaskStageCompleted(keystone.TaskEvent{
				ExternalTaskID: fmt.Sprintf("recording-%d", fileID),
				TaskType:       "RECORDING_PIPELINE",
				StageKey:       "meeting_minutes",
				StageStatus:    keystone.TaskStatusFailed,
				FailureCode:    "MEETING_MINUTES_FAILED",
				FailureMessage: err.Error(),
				ServiceKey:     "recording-pipeline",
				FinishedAt:     time.Now().UTC(),
			})
		}
		setMeetingMinutesStatus(fileID, "failed")
		return fmt.Errorf("纪要生成失败: %w", err)
	}

	// 5. 加载 File 获取 LibraryID（FileBody 必填）
	file, err := model.GetFileByID(eid, fileID)
	if err != nil {
		logger.Errorf(ctx, "【纪要】加载文件失败 fileID=%d err=%v", fileID, err)
		if client := keystone.GlobalClient; client != nil {
			client.ReportTaskStageCompleted(keystone.TaskEvent{
				ExternalTaskID: fmt.Sprintf("recording-%d", fileID),
				TaskType:       "RECORDING_PIPELINE",
				StageKey:       "meeting_minutes",
				StageStatus:    keystone.TaskStatusFailed,
				FailureCode:    "MEETING_MINUTES_FAILED",
				FailureMessage: err.Error(),
				ServiceKey:     "recording-pipeline",
				FinishedAt:     time.Now().UTC(),
			})
		}
		setMeetingMinutesStatus(fileID, "failed")
		return fmt.Errorf("加载文件失败: %w", err)
	}
	resolvedOwnerID := resolveRecordingMinutesOwnerID(userID, file.UserID)
	if resolvedOwnerID != userID {
		logger.Warnf(ctx, "【纪要】user_id 无效，使用文件创建者 fileID=%d job_user_id=%d file_user_id=%d", fileID, userID, file.UserID)
		userID = resolvedOwnerID
	}

	// 6. transcriptText 已是原始 DashScope JSON（step 2 调用 loadTranscriptTextRaw 获取）
	// 直接作为转写原文输入，无需再读 FileBody。

	// 7. 纪要写回原表（recording_file_summaries template_id=0）。
	//    新布局：FileBody=转写 Markdown（ASR/复用完成后写入）、Summary(-1)=转写原文、
	//    Summary(0)=纪要 JSON。本函数只负责写 Summary(0)，不再做"存储反转"。
	labels, result, err := ParseMinutesSpeakerLabels(result)
	if err != nil {
		logger.Warnf(ctx, "【纪要】speaker_labels 解析失败，按原样保存 fileID=%d err=%v", fileID, err)
	}
	if len(labels) > 0 {
		var injected int
		result, injected = InjectSpeakerLabelAnchors(result, labels)
		logger.Infof(ctx, "【纪要】发言方锚点注入 fileID=%d labels=%d injected=%d", fileID, len(labels), injected)
	}
	minutesSummary := &model.RecordingFileSummary{
		FileID:           fileID,
		TemplateID:       0,
		TemplateName:     "纪要",
		InferenceModelID: config.InferenceModelID,
		SummaryContent:   model.LongText(result),
		Status:           "completed",
	}

	if err := model.DB.Transaction(func(tx *gorm.DB) error {
		// 重新生成场景：删除旧 Summary(0)，保留最新一份
		if err := tx.Where("file_id = ? AND template_id = 0", fileID).
			Delete(&model.RecordingFileSummary{}).Error; err != nil {
			return err
		}
		if err := tx.Create(minutesSummary).Error; err != nil {
			return err
		}
		return nil
	}); err != nil {
		recordingdebug.RecordStage(ctx, "meeting_minutes_persist", "保存会议纪要", "failed", minutesStartedAt, map[string]interface{}{"template_id": 0}, err)
		logger.Errorf(ctx, "【纪要】保存纪要失败 fileID=%d err=%v", fileID, err)
		if client := keystone.GlobalClient; client != nil {
			client.ReportTaskStageCompleted(keystone.TaskEvent{
				ExternalTaskID: fmt.Sprintf("recording-%d", fileID),
				TaskType:       "RECORDING_PIPELINE",
				StageKey:       "meeting_minutes",
				StageStatus:    keystone.TaskStatusFailed,
				FailureCode:    "MEETING_MINUTES_FAILED",
				FailureMessage: err.Error(),
				ServiceKey:     "recording-pipeline",
				FinishedAt:     time.Now().UTC(),
			})
		}
		setMeetingMinutesStatus(fileID, "failed")
		return fmt.Errorf("保存纪要失败: %w", err)
	}
	recordingdebug.RecordStage(ctx, "meeting_minutes_persist", "保存会议纪要", "success", minutesStartedAt, map[string]interface{}{
		"template_id":  0,
		"result_chars": len([]rune(result)),
	}, nil)

	elapsed := time.Since(startTime)
	logger.Infof(ctx, "【纪要】生成成功 fileID=%d elapsed=%v", fileID, elapsed)

	// 抽取与认知候选只在纪要事实源刷新时编译。洞察生成只读。
	compileRecordingMemoryAfterMinutes(ctx, config, eid, fileID, userID, minutesStartedAt)

	// 8. 按会议标题重命名文件（失败不阻塞管线）
	renameFileByMeetingTitle(ctx, eid, fileID, file, result)

	if client := keystone.GlobalClient; client != nil {
		client.ReportTaskStageCompleted(keystone.TaskEvent{
			ExternalTaskID: fmt.Sprintf("recording-%d", fileID),
			TaskType:       "RECORDING_PIPELINE",
			StageKey:       "meeting_minutes",
			StageStatus:    keystone.TaskStatusSucceeded,
			ServiceKey:     "recording-pipeline",
			FinishedAt:     time.Now().UTC(),
		})
	}
	setMeetingMinutesStatus(fileID, "completed")
	recordingdebug.RecordStage(ctx, "meeting_minutes", "会议纪要生成", "success", minutesStartedAt, map[string]interface{}{
		"result_chars": len([]rune(result)),
		"elapsed_ms":   time.Since(minutesStartedAt).Milliseconds(),
	}, nil)

	return nil
}

func errorString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func resolveRecordingMinutesOwnerID(userID, fileOwnerID int64) int64 {
	if userID <= 0 && fileOwnerID > 0 {
		return fileOwnerID
	}
	return userID
}

// loadTranscriptTextRaw 读取转写原文（DashScope ASR 原始 JSON，不提取）。
//
// 存储反转设计（见 GenerateMeetingMinutes step 7）：
//   - 反转前（纪要未生成）：转写 JSON 在 FileBody
//   - 反转后（纪要已生成）：转写 JSON 移到 Summary(template_id=-1)，纪要 JSON 进 FileBody
//
// 本函数双模式兼容两种状态。需要纯文本的调用方用 loadTranscriptText（自动提取）。
func loadTranscriptTextRaw(ctx context.Context, eid, fileID int64) (string, error) {
	// 反转后：转写在 Summary(template_id=-1)
	summary, err := model.GetSummaryByTemplateID(fileID, -1)
	if err == nil && summary != nil {
		return string(summary.SummaryContent), nil
	}

	// 反转前：转写在 FileBody
	fileBody, err := model.GetLastFileBodyByFileID(eid, fileID)
	if err != nil {
		return "", fmt.Errorf("获取 FileBody 失败: %w", err)
	}
	if fileBody == nil {
		return "", fmt.Errorf("FileBody 不存在")
	}

	content, err := fileBody.GetContent()
	if err != nil {
		return "", fmt.Errorf("读取 FileBody 内容失败: %w", err)
	}
	if strings.TrimSpace(content) == "" {
		return "", fmt.Errorf("FileBody 内容为空")
	}

	return content, nil
}

// hasPersistedRecordingTranscript 判断转写内容是否已入库：Summary(-1)（转写原文）或 FileBody（转写 Markdown）。
// 只做存在性判断、不加载内容——parse-status 被前端高频轮询，大转写全文读取成本不可接受。
func hasPersistedRecordingTranscript(eid, fileID int64) bool {
	var count int64
	if err := model.DB.Model(&model.RecordingFileSummary{}).
		Where("file_id = ? AND template_id = ? AND summary_content <> ''", fileID, -1).
		Count(&count).Error; err == nil && count > 0 {
		return true
	}
	err := model.DB.Model(&model.FileBody{}).
		Where("eid = ? AND file_id = ? AND (content <> '' OR (content_path IS NOT NULL AND content_path <> ''))", eid, fileID).
		Count(&count).Error
	return err == nil && count > 0
}

// loadTranscriptText 读取转写原文并提取纯文本（DashScope JSON -> 纯文本）。
// 非 JSON 格式时原样返回（降级兼容）。
func loadTranscriptText(ctx context.Context, eid, fileID int64) (string, error) {
	raw, err := loadTranscriptTextRaw(ctx, eid, fileID)
	if err != nil {
		return "", err
	}
	plain := extractTranscriptFromJSON(raw)
	if plain != "" {
		return plain, nil
	}
	return common.StripInternalContactComments(raw), nil
}

// LoadTranscriptText 导出版本，供 controller 调用（返回原始 JSON，不提取）。
func LoadTranscriptText(eid, fileID int64) (string, error) {
	return loadTranscriptTextRaw(context.Background(), eid, fileID)
}

// loadMinutesText 读取会议纪要并渲染为 Markdown（类似 tingwu 的 contentBuilder 模式）。
// 新布局：纪要在 Summary(template_id=0)；历史布局（已反转）纪要在 FileBody，兜底读取。
func loadMinutesText(eid, fileID int64) (string, error) {
	// 新布局：纪要回原表 Summary(template_id=0)
	summary, err := model.GetSummaryByTemplateID(fileID, 0)
	if err == nil && summary != nil {
		return BuildMinutesMarkdown(string(summary.SummaryContent)), nil
	}

	// 历史布局兜底：纪要在 FileBody（仅当 FileBody 内容是纪要 JSON 时使用，避免把转写 Markdown 当纪要）
	fileBody, ferr := model.GetLastFileBodyByFileID(eid, fileID)
	if ferr == nil && fileBody != nil {
		if content, gerr := fileBody.GetContent(); gerr == nil && classifyRecordingContent(content) == recordingContentMinutesJSON {
			return BuildMinutesMarkdown(content), nil
		}
	}
	return "", fmt.Errorf("读取纪要失败: %w", err)
}

// recordingContentKind 判别 FileBody/Summary 内容的布局类型：
//   - transcript_json：原始转写 JSON（DashScope 对象 / SonicNote 数组）
//   - minutes_json：纪要 JSON（Prompt 2 结构化输出）
//   - transcript_md：转写 Markdown（新布局 FileBody 内容）
//   - unknown：空或无法判别
type recordingContentKind int

const (
	recordingContentUnknown recordingContentKind = iota
	recordingContentTranscriptJSON
	recordingContentMinutesJSON
	recordingContentTranscriptMD
)

// minutesJSONKeys 是 Prompt 2 纪要 JSON 的顶层结构化字段。
var minutesJSONKeys = []string{
	"meeting", "executive_summary", "sections", "decisions", "commitments",
	"actions", "risks", "opportunities", "viewpoints", "issues",
	"open_questions", "key_quotes", "memory_entities",
}

// classifyRecordingContent 判别内容布局类型（转写 JSON / 纪要 JSON / 转写 Markdown）。
func classifyRecordingContent(content string) recordingContentKind {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return recordingContentUnknown
	}
	if strings.HasPrefix(trimmed, "[") {
		var arr []map[string]interface{}
		if err := json.Unmarshal([]byte(trimmed), &arr); err == nil {
			return recordingContentTranscriptJSON
		}
		// 以 [ 开头但非合法 JSON 数组：转写 Markdown（如 [00:00:00] A说话人: 内容）
		// 而非 unknown，否则已迁移为新布局的文件会被迁移脚本标记为 unknown。
		return recordingContentTranscriptMD
	}
	if strings.HasPrefix(trimmed, "{") {
		var obj map[string]interface{}
		if err := json.Unmarshal([]byte(trimmed), &obj); err != nil {
			return recordingContentUnknown
		}
		if _, ok := obj["transcripts"]; ok {
			return recordingContentTranscriptJSON
		}
		for _, key := range minutesJSONKeys {
			if _, ok := obj[key]; ok {
				return recordingContentMinutesJSON
			}
		}
		return recordingContentUnknown
	}
	return recordingContentTranscriptMD
}

// extractJSON 从 LLM 输出中提取 JSON 内容。
// 参考：https://lawzava.com/blog/2024-04-29-structured-output-patterns/
// 处理三种常见情况：
//  1. 被 markdown 代码块包裹（```json ... ```）
//  2. 前后有自然语言说明文字（如 "Here is the summary: {...}"）
//  3. 纯 JSON
func extractJSON(raw string) string {
	s := strings.TrimSpace(raw)

	// Step 1: 去除 markdown 代码块标记
	if strings.HasPrefix(s, "```") {
		lines := strings.Split(s, "\n")
		// 去掉第一行（```json、```javascript 等）
		start := 1
		// 去掉最后一行（```），如果倒数第二行是 ``` 则也去掉
		end := len(lines) - 1
		if end > start && strings.TrimSpace(lines[end-1]) == "```" {
			end = end - 1
		}
		s = strings.Join(lines[start:end], "\n")
		s = strings.TrimSpace(s)
	}

	// Step 2: 从前后文字中提取 JSON 对象或数组
	// 先找 { } 对象
	if firstBrace := strings.Index(s, "{"); firstBrace >= 0 {
		if lastBrace := strings.LastIndex(s, "}"); lastBrace > firstBrace {
			return s[firstBrace : lastBrace+1]
		}
	}
	// 再找 [ ] 数组
	if firstBracket := strings.Index(s, "["); firstBracket >= 0 {
		if lastBracket := strings.LastIndex(s, "]"); lastBracket > firstBracket {
			return s[firstBracket : lastBracket+1]
		}
	}

	return s
}

// BuildMinutesMarkdown 将 Prompt 2 输出的纪要 JSON 渲染为可读 Markdown。
// 类似 tingwu 的 contentBuilder 模式：代码从结构化 JSON 拼接内容块，而非让 LLM 输出 Markdown。
// 解析失败时返回 Markdown 格式错误提示，不暴露原始数据。
func BuildMinutesMarkdown(raw string) string {
	// 1+2: 空或空白输入直接返回，避免 json.Unmarshal 返回 raw
	if strings.TrimSpace(raw) == "" {
		return ""
	}

	cleaned := extractJSON(raw)
	// 8: 剥离 BOM 字符
	cleaned = strings.TrimPrefix(cleaned, "\ufeff")

	var data map[string]interface{}
	if err := json.Unmarshal([]byte(cleaned), &data); err != nil {
		// 标准解析失败 → 尝试 jsonrepair 修复常见 JSON 格式问题
		// 修复：缺失引号、单引号、多余逗号、缺失括号、截断、Python 常量、注释等
		if repaired, repairErr := jsonrepair.RepairJSON(cleaned); repairErr == nil && repaired != cleaned {
			if err := json.Unmarshal([]byte(repaired), &data); err == nil {
				cleaned = repaired
				goto RENDER
			}
			cleaned = repaired
		}

		// 修复后仍不是预期结构，返回 Markdown 格式错误提示
		return "> 纪要解析失败。"
	}

RENDER:

	var b strings.Builder

	// 1. 会议头部
	if meeting, ok := data["meeting"].(map[string]interface{}); ok {
		if title, ok := meeting["title"].(string); ok && title != "" {
			b.WriteString(fmt.Sprintf("# %s\n\n", title))
		}
		var meta []string
		if s, ok := meeting["started_at"].(string); ok && s != "" {
			meta = append(meta, fmt.Sprintf("开始: %s", s))
		}
		if e, ok := meeting["ended_at"].(string); ok && e != "" {
			meta = append(meta, fmt.Sprintf("结束: %s", e))
		}
		if dur, ok := meeting["duration_seconds"].(float64); ok && dur > 0 {
			minutes := int(dur) / 60
			meta = append(meta, fmt.Sprintf("时长: %d分钟", minutes))
		}
		if len(meta) > 0 {
			b.WriteString(fmt.Sprintf("> %s\n\n", strings.Join(meta, " | ")))
		}
		if participants, ok := meeting["participants"].([]interface{}); ok && len(participants) > 0 {
			var names []string
			for _, p := range participants {
				if pm, ok := p.(map[string]interface{}); ok {
					if name, ok := pm["name"].(string); ok && name != "" {
						names = append(names, name)
					}
				}
			}
			if len(names) > 0 {
				b.WriteString(fmt.Sprintf("**参与者**：%s\n\n", strings.Join(names, "、")))
			}
		}
	} else {
		b.WriteString("# 会议纪要\n\n")
	}

	// 2. 执行摘要
	b.WriteString("## 执行摘要\n\n")
	if exec, ok := data["executive_summary"].(string); ok && exec != "" {
		b.WriteString(exec)
		b.WriteString("\n\n")
	} else {
		b.WriteString("（无）\n\n")
	}

	// 3. 会议内容（sections）
	b.WriteString("## 会议内容\n\n")
	if sections, ok := data["sections"].([]interface{}); ok && len(sections) > 0 {
		for _, s := range sections {
			section, ok := s.(map[string]interface{})
			if !ok {
				continue
			}
			title, _ := section["title"].(string)
			summary, _ := section["summary"].(string)
			if title == "" && summary == "" {
				continue
			}
			if title != "" {
				b.WriteString(fmt.Sprintf("### %s\n\n", title))
			}
			if summary != "" {
				b.WriteString(summary)
				b.WriteString("\n\n")
			}
		}
	} else {
		b.WriteString("（无）\n\n")
	}

	// 4. 关键决策
	b.WriteString("## 关键决策\n\n")
	if decisions, ok := data["decisions"].([]interface{}); ok && len(decisions) > 0 {
		for _, d := range decisions {
			dec, ok := d.(map[string]interface{})
			if !ok {
				continue
			}
			content, _ := dec["content"].(string)
			if content == "" {
				continue
			}
			status, _ := dec["status"].(string)
			maker, _ := dec["decision_maker"].(string)
			reason, _ := dec["reason"].(string)

			b.WriteString(fmt.Sprintf("- **%s**", content))
			if status != "" {
				b.WriteString(fmt.Sprintf("（%s）", status))
			}
			b.WriteString("\n")
			if maker != "" {
				b.WriteString(fmt.Sprintf("  - 决策人：%s\n", maker))
			}
			if reason != "" {
				b.WriteString(fmt.Sprintf("  - 原因：%s\n", reason))
			}
		}
		b.WriteString("\n")
	} else {
		b.WriteString("（无）\n\n")
	}

	// 5. 行动项
	b.WriteString("## 行动项\n\n")
	if actions, ok := data["actions"].([]interface{}); ok && len(actions) > 0 {
		for i, a := range actions {
			act, ok := a.(map[string]interface{})
			if !ok {
				continue
			}
			content, _ := act["content"].(string)
			if content == "" {
				continue
			}
			owner, _ := act["owner"].(string)
			deadline, _ := act["deadline"].(string)
			deliverable, _ := act["deliverable"].(string)
			acceptance, _ := act["acceptance_criteria"].(string)

			b.WriteString(fmt.Sprintf("%d. **%s**\n", i+1, content))
			if owner != "" {
				b.WriteString(fmt.Sprintf("   - 负责人：%s\n", owner))
			}
			if deadline != "" {
				b.WriteString(fmt.Sprintf("   - 截止时间：%s\n", deadline))
			}
			if deliverable != "" {
				b.WriteString(fmt.Sprintf("   - 交付物：%s\n", deliverable))
			}
			if acceptance != "" {
				b.WriteString(fmt.Sprintf("   - 验收标准：%s\n", acceptance))
			}
		}
		b.WriteString("\n")
	} else {
		b.WriteString("（无）\n\n")
	}

	// 6. 待解决问题
	b.WriteString("## 待解决问题\n\n")
	if issues, ok := data["issues"].([]interface{}); ok && len(issues) > 0 {
		for _, iss := range issues {
			issue, ok := iss.(map[string]interface{})
			if !ok {
				continue
			}
			content, _ := issue["content"].(string)
			if content == "" {
				continue
			}
			status, _ := issue["status"].(string)
			impact, _ := issue["impact"].(string)

			b.WriteString(fmt.Sprintf("- **%s**", content))
			if status != "" {
				b.WriteString(fmt.Sprintf("（%s）", status))
			}
			b.WriteString("\n")
			if impact != "" {
				b.WriteString(fmt.Sprintf("  - 影响：%s\n", impact))
			}
		}
		b.WriteString("\n")
	} else {
		b.WriteString("（无）\n\n")
	}

	// 7. 风险
	b.WriteString("## 风险\n\n")
	if risks, ok := data["risks"].([]interface{}); ok && len(risks) > 0 {
		for _, r := range risks {
			risk, ok := r.(map[string]interface{})
			if !ok {
				continue
			}
			title, _ := risk["title"].(string)
			desc, _ := risk["description"].(string)
			severityStr, _ := risk["severity"].(string)
			if title == "" {
				continue
			}

			b.WriteString(fmt.Sprintf("- **%s**", title))
			if severityStr != "" {
				b.WriteString(fmt.Sprintf("（严重程度：%s）", severityStr))
			}
			b.WriteString("\n")
			if desc != "" {
				b.WriteString(fmt.Sprintf("  - %s\n", desc))
			}
		}
		b.WriteString("\n")
	} else {
		b.WriteString("（无）\n\n")
	}

	// 8. 关键引用
	b.WriteString("## 关键引用\n\n")
	if quotes, ok := data["key_quotes"].([]interface{}); ok && len(quotes) > 0 {
		for _, q := range quotes {
			quote, ok := q.(map[string]interface{})
			if !ok {
				continue
			}
			text, _ := quote["quote"].(string)
			if text == "" {
				continue
			}
			speaker, _ := quote["speaker"].(string)

			b.WriteString(fmt.Sprintf("> %s\n", text))
			if speaker != "" {
				b.WriteString(fmt.Sprintf("> —— %s\n", speaker))
			}
			b.WriteString("\n")
		}
	} else {
		b.WriteString("（无）\n\n")
	}

	// 9. 未决问题
	b.WriteString("## 未决问题\n\n")
	if questions, ok := data["open_questions"].([]interface{}); ok && len(questions) > 0 {
		for _, q := range questions {
			question, ok := q.(map[string]interface{})
			if !ok {
				continue
			}
			content, _ := question["content"].(string)
			if content == "" {
				continue
			}
			why, _ := question["why_important"].(string)

			b.WriteString(fmt.Sprintf("- %s\n", content))
			if why != "" {
				b.WriteString(fmt.Sprintf("  - 重要性：%s\n", why))
			}
		}
		b.WriteString("\n")
	} else {
		b.WriteString("（无）\n\n")
	}

	result := strings.TrimSpace(b.String())
	if result == "" {
		return "> 纪要解析失败。"
	}
	// 对外展示统一剥除内部锚点（详情/列表/RAG 共用此渲染函数），避免泄漏到前端或模型上下文。
	return common.StripInternalComments(result)
}

func patchMeetingParticipantNames(rawMinutes, speakerContext, selectedSpeaker, selectedName string) (string, bool) {
	var minutes map[string]interface{}
	if json.Unmarshal([]byte(rawMinutes), &minutes) != nil {
		return rawMinutes, false
	}
	meeting, ok := minutes["meeting"].(map[string]interface{})
	if !ok {
		return rawMinutes, false
	}
	participants, ok := meeting["participants"].([]interface{})
	if !ok || len(participants) == 0 {
		return rawMinutes, false
	}

	var context struct {
		SpeakerBindings []recordingSpeakerBinding `json:"speaker_bindings"`
	}
	_ = json.Unmarshal([]byte(speakerContext), &context)
	byLabel := make(map[string][]string)
	byPerson := make(map[string][]string)
	add := func(label, person string) {
		label, person = strings.TrimSpace(label), strings.TrimSpace(person)
		if label == "" || person == "" {
			return
		}
		byLabel[label] = appendUniqueString(byLabel[label], person)
		byPerson[person] = appendUniqueString(byPerson[person], label)
	}
	for _, binding := range context.SpeakerBindings {
		label := binding.SpeakerLabel
		if binding.SpeakerID != nil {
			label = speakerLabelByIndex(*binding.SpeakerID)
		}
		add(label, binding.PersonName)
	}
	add(selectedSpeaker, selectedName)

	changed := false
	for _, item := range participants {
		participant, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		name, _ := participant["name"].(string)
		name = strings.TrimSpace(name)
		label := ""
		for candidate := range byLabel {
			if name == candidate || strings.HasSuffix(name, "（"+candidate+"）") || strings.HasPrefix(name, candidate+"（分段绑定：") {
				label = candidate
				break
			}
		}
		if names := byLabel[label]; label != "" && len(names) == 1 {
			participant["name"] = fmt.Sprintf("%s（%s）", names[0], label)
			changed = true
		} else if names := byLabel[label]; label != "" && len(names) > 1 {
			participant["name"] = fmt.Sprintf("%s（分段绑定：%s）", label, strings.Join(names, "、"))
			changed = true
		} else if labels := byPerson[name]; len(labels) == 1 {
			participant["name"] = fmt.Sprintf("%s（%s）", name, labels[0])
			changed = true
		}
	}
	if !changed {
		return rawMinutes, false
	}
	updated, err := json.Marshal(minutes)
	if err != nil {
		return rawMinutes, false
	}
	return string(updated), true
}

func appendUniqueString(values []string, value string) []string {
	for _, existing := range values {
		if existing == value {
			return values
		}
	}
	return append(values, value)
}

// extractTranscriptFromJSON 提取供 LLM 使用的转写文本。支持两种来源格式：
//  1. SonicNote：JSON 数组 [{spokesperson,text,time}, ...]（保留 speaker 名称）
//  2. DashScope：{"transcripts":[{"text":...}]}（含外层 text 兜底）
//
// 非 JSON 或内容为空返回 ""，调用方维持现有退化行为。
func extractTranscriptFromJSON(raw string) string {
	// 先尝试 SonicNote 数组格式（DashScope 是对象，unmarshal 进数组会报错，自动落到下方）
	var sonicItems []map[string]interface{}
	if err := json.Unmarshal([]byte(raw), &sonicItems); err == nil && len(sonicItems) > 0 {
		var texts []string
		for _, it := range sonicItems {
			text, ok := it["text"].(string)
			text = strings.TrimSpace(text)
			if !ok || text == "" {
				continue
			}
			if speaker, ok := it["spokesperson"].(string); ok && strings.TrimSpace(speaker) != "" {
				text = strings.TrimSpace(speaker) + "：" + text
			}
			texts = append(texts, text)
		}
		if len(texts) > 0 {
			return strings.Join(texts, "\n\n")
		}
		return ""
	}

	var data map[string]interface{}
	if err := json.Unmarshal([]byte(raw), &data); err != nil {
		return ""
	}

	transcripts, ok := data["transcripts"].([]interface{})
	if !ok || len(transcripts) == 0 {
		return ""
	}

	// DashScope 有句级转写时直接复用展示层的逐句渲染，保留人物、时间与原话。
	// 旧格式只有段级 text 的场景仍沿用下面的兼容提取逻辑。
	for _, item := range transcripts {
		block, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		if sentences, ok := block["sentences"].([]interface{}); ok && len(sentences) > 0 {
			if md, err := renderDashScopeTranscriptMarkdown(raw, ""); err == nil {
				return StripTranscriptContactComments(md)
			}
			break
		}
	}

	var texts []string
	for _, t := range transcripts {
		tMap, ok := t.(map[string]interface{})
		if !ok {
			continue
		}
		if text, ok := tMap["text"].(string); ok && strings.TrimSpace(text) != "" {
			texts = append(texts, strings.TrimSpace(text))
		}
	}

	if len(texts) == 0 {
		// 尝试直接取最外层 text
		if text, ok := data["text"].(string); ok && strings.TrimSpace(text) != "" {
			return strings.TrimSpace(text)
		}
		return ""
	}

	return strings.Join(texts, "\n\n")
}

// chunkTranscript 将转写文本按段落分片，每片不超过 maxChars 字符。
func chunkTranscript(text string, maxChars int) []string {
	if maxChars <= 0 {
		return []string{text}
	}
	runes := []rune(text)
	if len(runes) <= maxChars {
		return []string{text}
	}

	paragraphs := strings.Split(text, "\n\n")
	var chunks []string
	var current strings.Builder
	currentLen := 0

	for _, para := range paragraphs {
		paraRunes := len([]rune(para))

		if paraRunes > maxChars {
			if currentLen > 0 {
				chunks = append(chunks, current.String())
				current.Reset()
				currentLen = 0
			}
			sentences := splitBySentence(para)
			for _, sent := range sentences {
				sentRunes := len([]rune(sent))
				if currentLen+sentRunes > maxChars && currentLen > 0 {
					chunks = append(chunks, current.String())
					current.Reset()
					currentLen = 0
				}
				current.WriteString(sent)
				currentLen += sentRunes
			}
			continue
		}

		if currentLen+paraRunes > maxChars && currentLen > 0 {
			chunks = append(chunks, current.String())
			current.Reset()
			currentLen = 0
		}
		current.WriteString(para)
		current.WriteString("\n\n")
		currentLen += paraRunes + 2
	}

	if currentLen > 0 {
		chunks = append(chunks, current.String())
	}
	return chunks
}

// splitBySentence 按句末标点分割文本。
func splitBySentence(text string) []string {
	var sentences []string
	var current strings.Builder
	for _, r := range text {
		current.WriteRune(r)
		if r == '。' || r == '！' || r == '？' || r == '.' || r == '!' || r == '?' {
			sentences = append(sentences, current.String())
			current.Reset()
		}
	}
	if current.Len() > 0 {
		sentences = append(sentences, current.String())
	}
	return sentences
}

// formatUserDomainOptions 将用户当前可用的业务领域格式化为 Prompt 2 中的候选描述。
func formatUserDomainOptions(ctx context.Context, eid, userID int64) string {
	domainSvc := NewRecordingCognitionDomainService(eid, userID)
	domains, err := domainSvc.List(ctx)
	if err != nil || len(domains) == 0 {
		return "strategy|growth|market|brand|sales|product|finance|organization|talent|channel|research_and_development"
	}
	items := make([]string, 0, len(domains))
	for _, d := range domains {
		if d.Code != "" {
			items = append(items, fmt.Sprintf("%s(%s)", d.Name, d.Code))
		} else {
			items = append(items, d.Name)
		}
	}
	return strings.Join(items, "|")
}

// buildMeetingMinutesSystemPrompt 构造带有当前用户有效业务领域的 Prompt 2 System Prompt。
func BuildMeetingMinutesSystemPrompt(ctx context.Context, eid, userID int64) string {
	domainOptions := formatUserDomainOptions(ctx, eid, userID)
	// 模板里用占位符，避免 prompt 文案调整后替换锚点失配导致领域清单注入静默失效
	return strings.Replace(prompt2SystemPrompt, "{{DOMAIN_OPTIONS}}", domainOptions, 1)
}

// callMeetingMinutesLLM 直接调用 Prompt 2 生成会议纪要。
func callMeetingMinutesLLM(ctx context.Context, config *model.RecordingConfig, eid, userID, fileID int64, transcript string, startedAt, endedAt int64) (string, error) {

	knownEntities := loadRecordingSpeakerProfiles(ctx, eid, fileID, userID)
	buildRequest := func() *relaymodel.GeneralOpenAIRequest {
		startedAtStr := ""
		endedAtStr := ""
		if startedAt > 0 {
			startedAtStr = time.UnixMilli(startedAt).UTC().Format(time.RFC3339)
		}
		if endedAt > 0 {
			endedAtStr = time.UnixMilli(endedAt).UTC().Format(time.RFC3339)
		}
		userPrompt := fmt.Sprintf(`请根据以下规范化逐字稿生成会议纪要和结构化会议知识。

<meeting_metadata>
{
  "meeting_id": "%d",
  "started_at": "%s",
  "ended_at": "%s"
}
</meeting_metadata>

<normalized_transcript>
%s
</normalized_transcript>

<known_entities>
%s
</known_entities>

known_entities.people 仅作身份和历史背景参考，不得当作本次会议的发言、决策或承诺；known_entities.speaker_bindings 是服务端基于显式 contact.id 生成的逐片段身份绑定，仅对其列出的 segments 生效。若同一 speaker_id 在不同片段绑定到不同人，必须按片段区分，不得推断为同一人。
严格按照系统要求输出 JSON。`, fileID, startedAtStr, endedAtStr, transcript, knownEntities)

		systemPrompt := BuildMeetingMinutesSystemPrompt(ctx, eid, userID)
		return &relaymodel.GeneralOpenAIRequest{
			Model: config.InferenceModelName,
			Messages: []relaymodel.Message{
				{Role: "system", Content: systemPrompt},
				{Role: "user", Content: userPrompt},
			},
		}
	}

	return callLLMWithRetry(recordingdebug.WithLLMStage(ctx, recordingdebug.LLMStage(ctx, "meeting_minutes_llm")), config, buildRequest)
}

// setStageStatus 更新 FileCleaningRuleInfo 中指定阶段的状态。
// 使用 SELECT FOR UPDATE 事务，防止与 UpdateFileCleaningRuleInfoHelper 的并发读写竞态。
func setStageStatus(fileID int64, stage, status string) {
	if err := model.DB.Transaction(func(tx *gorm.DB) error {
		var file model.File
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("cleaning_rule_info").First(&file, fileID).Error; err != nil {
			return err
		}
		var info model.FileCleaningRuleInfo
		if file.CleaningRuleInfo != "" {
			json.Unmarshal([]byte(file.CleaningRuleInfo), &info)
		}
		switch stage {
		case "meeting_minutes":
			info.MeetingMinutesStatus = status
		case "insights":
			info.InsightsStatus = status
		case "insight_page":
			info.InsightPageStatus = status
		}
		data, _ := json.Marshal(info)
		return tx.Model(&model.File{}).Where("id = ?", fileID).
			Update("cleaning_rule_info", string(data)).Error
	}); err != nil {
		logger.Warn(context.Background(), fmt.Sprintf("setStageStatus failed: fileID=%d, stage=%s, err=%v", fileID, stage, err))
	}
}

// setMeetingMinutesStatus 更新 cleaning_rule_info 中的纪要状态。
func setMeetingMinutesStatus(fileID int64, status string) {
	setStageStatus(fileID, "meeting_minutes", status)
}

// setInsightsStatus 更新 cleaning_rule_info 中的洞察状态。
func setInsightsStatus(fileID int64, status string) {
	setStageStatus(fileID, "insights", status)
}

// setInsightPageStatus 更新 cleaning_rule_info 中的页面编排状态。
func setInsightPageStatus(fileID int64, status string) {
	setStageStatus(fileID, "insight_page", status)
}

// SetInsightsStatus 公开导出，供 controller 直接调用触发洞察状态更新。
func SetInsightsStatus(fileID int64, status string) {
	setInsightsStatus(fileID, status)
}

// SetInsightPageStatus 公开导出，供 controller 直接调用触发页面编排状态更新。
func SetInsightPageStatus(fileID int64, status string) {
	setInsightPageStatus(fileID, status)
}

const (
	meetingMinutesLongInputTokenThreshold = 6000
	meetingMinutesDefaultLLMTimeout       = 240 * time.Second
	meetingMinutesLongLLMTimeout          = 360 * time.Second
)

func meetingMinutesLLMTimeout(request *relaymodel.GeneralOpenAIRequest) time.Duration {
	if request != nil && tokenlimit.EstimateTokens(request.Messages) >= meetingMinutesLongInputTokenThreshold {
		return meetingMinutesLongLLMTimeout
	}
	return meetingMinutesDefaultLLMTimeout
}

func isMeetingMinutesDeadline(err error, openAIErr *relaymodel.Error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	message := ""
	if err != nil {
		message = err.Error()
	}
	if openAIErr != nil {
		message += " " + openAIErr.Message
	}
	return strings.Contains(strings.ToLower(message), "context deadline exceeded")
}

// callLLMWithRetry 调用 LLM，失败时最多发起一次重试；超时请求不重复发送。
// 定义为变量以便测试时替换为 mock。
var callLLMWithRetry = func(ctx context.Context, config *model.RecordingConfig, buildRequest func() *relaymodel.GeneralOpenAIRequest) (string, error) {
	channel, err := model.GetChannelByID(config.InferenceModelID)
	if err != nil {
		return "", fmt.Errorf("获取推理模型渠道失败: %w", err)
	}

	generator := rag.NewContentGeneratorService(model.DB)
	maxRetries := 2
	baseDelay := 2 * time.Second

	var lastErr error
	for attempt := 0; attempt < maxRetries; attempt++ {
		if attempt > 0 {
			delay := time.Duration(math.Pow(2, float64(attempt))) * baseDelay
			// 加入随机抖动，防止多个请求同时重试
			jitter := time.Duration(rand.Int63n(int64(delay / 2)))
			timer := time.NewTimer(delay + jitter)
			select {
			case <-ctx.Done():
				timer.Stop()
				return "", ctx.Err()
			case <-timer.C:
			}
		}

		// 获取信号量，限制并发；已取消的生成不应继续排队占用 LLM 槽位。
		select {
		case llmSemaphore <- struct{}{}:
		case <-ctx.Done():
			return "", ctx.Err()
		}
		request := buildRequest()
		requestModel := config.InferenceModelName
		var requestMessages interface{}
		if request != nil {
			if request.Model != "" {
				requestModel = request.Model
			}
			requestMessages = request.Messages
		}
		ctxTimeout, cancel := context.WithTimeout(ctx, meetingMinutesLLMTimeout(request))
		llmStartedAt := time.Now()
		result, err, openAIErr := generator.TestChannel(ctxTimeout, channel, request)
		cancel()
		<-llmSemaphore
		recordingdebug.RecordLLM(ctx, recordingdebug.LLMStage(ctx, "llm"), requestModel, requestMessages, result, time.Since(llmStartedAt).Milliseconds(), attempt+1, err)

		if err == nil {
			return result, nil
		}
		if isMeetingMinutesDeadline(err, openAIErr) {
			lastErr = fmt.Errorf("attempt %d: %w (openai_err=%v)", attempt+1, err, openAIErr)
			return "", &model.LLMError{Err: lastErr, ErrorType: model.ErrorTypeTimeout}
		}

		// 非重试性错误直接返回，不浪费重试
		if openAIErr != nil {
			// 优先用类型断言判断 HTTP 状态码
			if httpCode, ok := openAIErr.Code.(float64); ok {
				code := int(httpCode)
				if code == 401 || code == 403 || code == 400 {
					errorType := model.ErrorTypeModelUnavailable
					if code == 401 || code == 403 {
						errorType = model.ErrorTypeAPIKeyInvalid
					}
					return "", &model.LLMError{
						Err:       fmt.Errorf("非重试性错误: %w (http_code=%d)", err, code),
						ErrorType: errorType,
					}
				}
				if code == 402 {
					return "", &model.LLMError{
						Err:       fmt.Errorf("非重试性错误: %w (http_code=%d)", err, code),
						ErrorType: model.ErrorTypeInsufficientBalance,
					}
				}
			}
			// 字符串匹配作为兜底
			codeStr := fmt.Sprintf("%v", openAIErr.Code)
			if strings.Contains(codeStr, "invalid") || strings.Contains(codeStr, "unauthorized") {
				return "", &model.LLMError{
					Err:       fmt.Errorf("非重试性错误: %w (raw_code=%v)", err, openAIErr.Code),
					ErrorType: model.ErrorTypeAPIKeyInvalid,
				}
			}
		}

		lastErr = fmt.Errorf("attempt %d: %w (openai_err=%v)", attempt+1, err, openAIErr)
		logger.Warnf(ctx, "【LLM】调用失败，准备重试 attempt=%d err=%v", attempt+1, lastErr)
	}
	// 所有重试都失败，判断错误类型
	lastErrMsg := lastErr.Error()
	if strings.Contains(lastErrMsg, "http_code=402") || strings.Contains(lastErrMsg, "Insufficient Balance") || strings.Contains(lastErrMsg, "insufficient") {
		return "", &model.LLMError{
			Err:       lastErr,
			ErrorType: model.ErrorTypeInsufficientBalance,
		}
	}
	if strings.Contains(lastErrMsg, "timeout") || strings.Contains(lastErrMsg, "Timeout") || strings.Contains(lastErrMsg, "deadline") {
		return "", &model.LLMError{
			Err:       lastErr,
			ErrorType: model.ErrorTypeTimeout,
		}
	}
	return "", &model.LLMError{
		Err:       lastErr,
		ErrorType: model.ErrorTypeModelUnavailable,
	}
}

// GetFileParseStatus 获取文件的四阶段解析状态及管线可达性。
func GetFileParseStatus(eid, fileID int64) map[string]interface{} {
	result := map[string]interface{}{
		"transcription":   map[string]interface{}{"status": "pending", "pipeline": "inactive", "updated_at": int64(0)},
		"meeting_minutes": map[string]interface{}{"status": "pending", "pipeline": "inactive", "updated_at": int64(0)},
		"insights":        map[string]interface{}{"status": "pending", "pipeline": "inactive", "updated_at": int64(0)},
		"insight_page":    map[string]interface{}{"status": "pending", "pipeline": "inactive", "updated_at": int64(0)},
	}

	// 带 eid 校验文件归属，防止跨企业访问
	file, err := model.GetFileByID(eid, fileID)
	if err != nil {
		return result
	}

	// 最新 document_parsing job 状态：用于无转写内容时区分"处理中/失败/未开始"
	var parsingJobStatus string
	model.DB.Model(&model.RagJob{}).
		Where("eid = ? AND related_id = ? AND type = ?", eid, fileID, "document_parsing").
		Order("job_id DESC").Limit(1).Pluck("status", &parsingJobStatus)

	// 转写状态以"转写内容是否真的入库"为准（Summary(-1) 或 FileBody），
	// cleaning_rule_info.transcription 只在内容缺失时解释"处理中/失败/已中止"。
	// 原因：ASR 成功不等于入库成功——解析策略拿到 ASR 结果就写 completed，管线随后若因
	// 停止信号、文件被删除或事务失败放弃回写，标记会残留 completed 而内容并不存在，
	// 前端 parse-status 显示"已转写"、转写接口却读不到内容。
	transcription := result["transcription"].(map[string]interface{})
	var ruleInfo model.FileCleaningRuleInfo
	if file.CleaningRuleInfo != "" {
		json.Unmarshal([]byte(file.CleaningRuleInfo), &ruleInfo)
	}
	hasTranscript := hasPersistedRecordingTranscript(eid, fileID)
	jobRunning := parsingJobStatus == model.RagJobStatusPending ||
		parsingJobStatus == model.RagJobStatusProcessing || parsingJobStatus == model.RagJobStatusPaused
	switch {
	case jobRunning && !hasTranscript:
		// 有转写任务在排队/执行/暂停且还没有内容 → 处理中（会被 worker 自动处理，且重转期间不该沿用上次失败结论）
		transcription["status"] = "processing"
	case ruleInfo.TranscriptionStatus == "failed":
		// 失败标记优先：它代表"最近一次转写尝试"的结论。重转失败时旧转写内容仍会保留（事务内才清理），
		// 不能因为旧内容还在就把失败掩盖成"已转写"，否则用户永远看不到重转失败。
		// 重转进行中且尚无新内容时由上面的 processing 分支接管；有旧内容时仍显示失败（旧内容可导出，
		// 且失败原因比"处理中"更能解释上一次为何没成功）。
		transcription["status"] = "failed"
		if ruleInfo.TranscriptionError != "" {
			transcription["error"] = ruleInfo.TranscriptionError
		}
		if ruleInfo.TranscriptionErrorType != "" {
			transcription["error_type"] = ruleInfo.TranscriptionErrorType
		}
	case hasTranscript:
		// 已有转写内容（即使最近一次 document_parsing 失败、旧转写残留）→ completed
		transcription["status"] = "completed"
	case ruleInfo.TranscriptionStatus == "completed":
		// 标记 completed 但内容不存在（ASR 成功后入库中止残留的标记），且已无任务在跑 → 按实际入库判失败
		transcription["status"] = "failed"
		transcription["error"] = "转写内容未入库（状态标记已完成但读不到转写内容），需重新转写"
	default:
		// 走到这里必然：无转写内容、无任务在跑、无终态标记。避免盲目兜底 parsing_status
		// （其 "normal" 会掩盖 document_parsing 失败、无转写的事实）。
		if ruleInfo.StepKey == "document_parsing" && ruleInfo.Status == "failed" {
			// 无转写内容且文档解析（对录音即转写）步骤失败 → failed
			transcription["status"] = "failed"
			transcription["error"] = "文档解析（转写）失败"
		} else {
			switch parsingJobStatus {
			case model.RagJobStatusSuccess:
				// job 已成功但无转写内容（如静音/ASR 返回空）→ 不能误报"未触发"，
				// 明确提示"已完成但无内容"，避免与"从未触发"混淆
				transcription["status"] = "failed"
				transcription["error"] = "转写已完成但未识别到转写内容"
			case model.RagJobStatusFailed, model.RagJobStatusCancelled:
				// 转写 job 失败（且 cleaning_rule_info 未标记失败）→ failed
				transcription["status"] = "failed"
				transcription["error"] = "文档解析（转写）失败"
			default:
				// 无转写 job → 没有任何任务会自动处理该文件（转写管线靠 job 驱动），
				// pending 会永久停留误导用户等待 → 直接 failed，提示需手动触发转写
				transcription["status"] = "failed"
				transcription["error"] = "未触发转写任务，需手动处理"
			}
		}
	}
	transcription["updated_at"] = file.UpdatedTime
	// 下发转写来源，供前端识别「客户端临时候选 → 服务端正式转写」的切换。
	// 临时候选会被前端 lazy-load 缓存，服务端重转后来源变化需据此触发重拉，
	// 否则黄色「临时候选」提示会长期残留（T11）。与 GetFileTranscription 同源（cleaning_rule_info）。
	transcription["transcription_source"] = ruleInfo.TranscriptionSource

	// 纪要状态：直接用 MeetingMinutesStatus（不依赖 Summary(0)）
	meetingMinutes := result["meeting_minutes"].(map[string]interface{})
	if ruleInfo.MeetingMinutesStatus != "" {
		meetingMinutes["status"] = ruleInfo.MeetingMinutesStatus
		meetingMinutes["updated_at"] = file.UpdatedTime
		if ruleInfo.MeetingMinutesStatus == "failed" {
			if ruleInfo.MeetingMinutesError != "" {
				meetingMinutes["error"] = ruleInfo.MeetingMinutesError
			}
			if ruleInfo.MeetingMinutesErrorType != "" {
				meetingMinutes["error_type"] = ruleInfo.MeetingMinutesErrorType
			}
		}
	}
	if ruleInfo.InsightsStatus != "" {
		insights := result["insights"].(map[string]interface{})
		insights["status"] = ruleInfo.InsightsStatus
		insights["updated_at"] = file.UpdatedTime
		if ruleInfo.InsightMode != "" {
			insights["mode"] = ruleInfo.InsightMode
		}
		if ruleInfo.InsightReasonCode != "" {
			insights["reason_code"] = ruleInfo.InsightReasonCode
		}
		if ruleInfo.InsightSkipReason != "" {
			insights["skip_reason"] = ruleInfo.InsightSkipReason
		}
		if ruleInfo.InsightMessage != "" {
			insights["message"] = ruleInfo.InsightMessage
		}
		if ruleInfo.InsightsStatus == "failed" {
			if ruleInfo.InsightsError != "" {
				insights["error"] = ruleInfo.InsightsError
			}
			if ruleInfo.InsightsErrorType != "" {
				insights["error_type"] = ruleInfo.InsightsErrorType
			}
		}
	}
	if ruleInfo.InsightPageStatus != "" {
		insightPage := result["insight_page"].(map[string]interface{})
		insightPage["status"] = ruleInfo.InsightPageStatus
		insightPage["updated_at"] = file.UpdatedTime
	}

	// 洞察状态
	insights := result["insights"].(map[string]interface{})
	if file.InsightSummary != "" {
		insights["status"] = "completed"
		insights["updated_at"] = file.UpdatedTime
	}

	// 页面编排状态
	insightPage := result["insight_page"].(map[string]interface{})
	if page, err := model.GetRecordingFileInsightPageByFileID(fileID); err == nil && page != nil {
		insightPage["status"] = "completed"
		insightPage["updated_at"] = page.UpdatedTime
	} else if ruleInfo.InsightPageStatus != "" {
		insightPage["updated_at"] = file.UpdatedTime
	}

	_, ragJobs, _, ragErr := GetLatestRunJobsWithStepsByRelatedID(context.Background(), eid, fileID)
	if ragErr == nil {
		var parsingJobStatus, chunkingJobStatus string
		for _, job := range ragJobs {
			switch job.Type {
			case "document_parsing":
				parsingJobStatus = job.Status
			case "document_chunking":
				chunkingJobStatus = job.Status
			}
		}

		isActive := func(s string) bool {
			return s == model.RagJobStatusPending || s == model.RagJobStatusProcessing
		}
		isFailed := func(s string) bool {
			return s == model.RagJobStatusFailed || s == model.RagJobStatusCancelled
		}

		parsingPipeline := "inactive"
		if isActive(parsingJobStatus) {
			parsingPipeline = "active"
		} else if isFailed(parsingJobStatus) {
			parsingPipeline = "failed"
		}
		result["transcription"].(map[string]interface{})["pipeline"] = parsingPipeline
		result["meeting_minutes"].(map[string]interface{})["pipeline"] = parsingPipeline

		insightsPipeline := "inactive"
		if ruleInfo.InsightsStatus == "processing" {
			insightsPipeline = "active"
		} else if isActive(chunkingJobStatus) && !isFailed(parsingJobStatus) {
			insightsPipeline = "active"
		} else if isActive(parsingJobStatus) {
			insightsPipeline = "active"
		} else if ruleInfo.InsightsStatus == "failed" {
			insightsPipeline = "failed"
		} else if isFailed(chunkingJobStatus) {
			insightsPipeline = "failed"
		} else if isFailed(parsingJobStatus) {
			insightsPipeline = "failed"
		}
		result["insights"].(map[string]interface{})["pipeline"] = insightsPipeline

		pagePipeline := "inactive"
		if ruleInfo.InsightPageStatus == "processing" {
			pagePipeline = "active"
		} else if ruleInfo.InsightsStatus == "processing" {
			pagePipeline = "active"
		} else if isActive(chunkingJobStatus) && !isFailed(parsingJobStatus) {
			pagePipeline = "active"
		} else if isActive(parsingJobStatus) {
			pagePipeline = "active"
		} else if ruleInfo.InsightsStatus == "failed" {
			pagePipeline = "failed"
		} else if isFailed(chunkingJobStatus) {
			pagePipeline = "failed"
		} else if isFailed(parsingJobStatus) {
			pagePipeline = "failed"
		}
		result["insight_page"].(map[string]interface{})["pipeline"] = pagePipeline

		// 为 insights 补充 pending_reason，解释为什么还没开始
		insights = result["insights"].(map[string]interface{})
		insStat, _ := insights["status"].(string)
		insPipe, _ := insights["pipeline"].(string)

		switch {
		case insStat == "completed" || insStat == "processing":
			// 已完成或正在生成，不需要原因
		case insStat == "skipped":
			if ruleInfo.InsightSkipReason != "" {
				insights["pending_reason"] = ruleInfo.InsightSkipReason
			} else {
				insights["pending_reason"] = "model_not_configured"
			}
		case insStat == "pending" && insPipe == "active" && isActive(chunkingJobStatus):
			insights["pending_reason"] = "waiting_for_entity_extraction"
		case insStat == "pending" && insPipe == "active" && isActive(parsingJobStatus):
			insights["pending_reason"] = "waiting_for_parsing"
		case insStat == "pending" && insPipe == "inactive":
			insights["pending_reason"] = "waiting_for_manual_trigger"
		case insStat == "pending" && insPipe == "failed":
			insights["pending_reason"] = "step_failed"
		}
	}

	return result
}

// CountMyQueuedFiles 统计当前用户排队中的录音文件数（RAG 任务 status=pending）。
func CountMyQueuedFiles(eid, userID int64) int64 {
	var count int64
	model.DB.Model(&model.RagJob{}).
		Joins("JOIN files f ON f.id = rag_jobs.related_id").
		Where("f.eid = ? AND f.user_id = ? AND f.origin_type IN ? AND rag_jobs.status = ?",
			eid, userID, model.RecordingOriginTypes(), model.RagJobStatusPending).
		Count(&count)
	return count
}

// sanitizeMeetingTitle 清理会议标题使其可作为文件名。
// 替换路径分隔符和非法字符，截断超长标题。
func sanitizeMeetingTitle(title string) string {
	name := strings.TrimSpace(title)
	if name == "" {
		return ""
	}
	name = strings.NewReplacer(
		"/", "_", "\\", "_", ":", "_",
		"*", "_", "?", "_", "\"", "_",
		"<", "_", ">", "_", "|", "_",
	).Replace(name)
	name = strings.Trim(name, ". ")
	if r := []rune(name); len(r) > 100 {
		name = string(r[:100])
	}
	return name
}

// ensureUniqueRecordingFilePath 确保路径在同库下唯一，冲突时追加（1）（2）...
// excludeFileID: 排除的文件ID（重命名场景下排除自身）。
func ensureUniqueRecordingFilePath(eid, libraryID int64, targetPath string, excludeFileID int64) (string, error) {
	existing, err := model.GetFileByPathAndLibraryNotDeleted(eid, libraryID, targetPath)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return "", err
	}
	if existing == nil || existing.ID == excludeFileID {
		return targetPath, nil
	}

	// 分离基名与扩展名：冲突序号（1）（2）... 应插入扩展名前（如 标题（1）.mp3.md），
	// 而不是追加到扩展名后（标题.mp3（1）.md）。
	name := strings.TrimSuffix(path.Base(targetPath), ".md")
	ext := path.Ext(name)
	base := strings.TrimSuffix(name, ext)
	for i := 1; i <= 1000; i++ {
		candidate := fmt.Sprintf("/%s（%d）%s.md", base, i, ext)
		existingCandidate, candidateErr := model.GetFileByPathAndLibraryNotDeleted(eid, libraryID, candidate)
		if candidateErr != nil && !errors.Is(candidateErr, gorm.ErrRecordNotFound) {
			return "", candidateErr
		}
		if existingCandidate == nil || existingCandidate.ID == excludeFileID {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("cannot generate unique recording file path")
}

// renameFileByMeetingTitle 纪要生成后将文件重命名为会议标题。
// 失败不阻塞管线，仅记录日志。
func renameFileByMeetingTitle(ctx context.Context, eid, fileID int64, file *model.File, minutesJSON string) {
	var data map[string]interface{}
	if err := json.Unmarshal([]byte(minutesJSON), &data); err != nil {
		logger.Infof(ctx, "【纪要】重命名跳过：JSON解析失败 fileID=%d err=%v", fileID, err)
		return
	}
	meeting, ok := data["meeting"].(map[string]interface{})
	if !ok {
		logger.Infof(ctx, "【纪要】重命名跳过：缺少meeting字段 fileID=%d", fileID)
		return
	}
	title, ok := meeting["title"].(string)
	if !ok || strings.TrimSpace(title) == "" {
		logger.Infof(ctx, "【纪要】重命名跳过：title为空 fileID=%d", fileID)
		return
	}

	sanitized := sanitizeMeetingTitle(title)
	if sanitized == "" {
		logger.Infof(ctx, "【纪要】重命名跳过：清理后标题为空 fileID=%d", fileID)
		return
	}

	// 保留原始文件扩展名，最后追加 .md
	// 如果文件已有 .md 后缀（如 .m4a.md），先去掉 .md 再取真实扩展名
	extractPath := strings.TrimSuffix(file.Path, ".md")
	ext := path.Ext(extractPath)
	newPath := "/" + sanitized + ext + ".md"

	if newPath == file.Path {
		logger.Infof(ctx, "【纪要】重命名跳过：路径未变 fileID=%d path=%s", fileID, newPath)
		return
	}

	uniquePath, err := ensureUniqueRecordingFilePath(eid, file.LibraryID, newPath, fileID)
	if err != nil {
		logger.Errorf(ctx, "【纪要】重命名失败：重名检查出错 fileID=%d err=%v", fileID, err)
		return
	}

	result := model.DB.Model(&model.File{}).
		Where("id = ? AND eid = ?", fileID, eid).
		Update("path", uniquePath)
	if result.Error != nil {
		logger.Errorf(ctx, "【纪要】重命名失败：DB更新出错 fileID=%d err=%v", fileID, result.Error)
		return
	}
	model.InvalidateCapabilityFiletree(eid, file.LibraryID)

	oldPath := file.Path
	file.Path = uniquePath
	elasticsearch.SyncFileToES(file, "update")
	logger.Infof(ctx, "【纪要】重命名成功 fileID=%d oldPath=%s newPath=%s", fileID, oldPath, uniquePath)
}

// compileRecordingMemoryAfterMinutes 的唯一自动调用方是纪要的首次生成/重生成/复用。
func compileRecordingMemoryAfterMinutes(ctx context.Context, config *model.RecordingConfig, eid, fileID, ownerID int64, startedAt time.Time) {
	if current, err := recordingMemoryCompilationCurrent(ctx, eid, fileID, ownerID); err == nil && current {
		logger.Infof(ctx, "【会议记忆】纪要来源版本未变，跳过重复编译 fileID=%d", fileID)
		return
	} else if err != nil {
		logger.Warnf(ctx, "【会议记忆】版本核验失败，本次仍尝试编译 fileID=%d err=%v", fileID, err)
	}
	var memoryErr, entityErr, cognitionErr error
	var claimCount, entityCount int
	enabled := recordingMemoryExtractionEnabled(config)
	if enabled {
		claimCount, memoryErr = CompileRecordingMemory(ctx, eid, fileID, ownerID)
		entityCount, entityErr = CompileRecordingEntityMemory(ctx, eid, fileID, ownerID)
		if memoryErr != nil {
			logger.Warnf(ctx, "【会议记忆】编译失败 fileID=%d err=%v", fileID, memoryErr)
		}
		if entityErr != nil {
			logger.Warnf(ctx, "【实体记忆】编译失败 fileID=%d err=%v", fileID, entityErr)
		}
	}
	_, cognitionErr = CompileRecordingCognitionCandidates(ctx, eid, fileID, ownerID)
	if cognitionErr != nil {
		logger.Warnf(ctx, "【老板认知】编译失败 fileID=%d err=%v", fileID, cognitionErr)
	}
	status := "success"
	if memoryErr != nil || entityErr != nil || cognitionErr != nil {
		status = "degraded"
	}
	recordingdebug.RecordStage(ctx, "memory_compile", "编译会议记忆", status, startedAt, map[string]interface{}{
		"memory_count": claimCount, "entity_memory_count": entityCount,
		"memory_error": errorString(memoryErr), "entity_memory_error": errorString(entityErr),
		"cognition_error": errorString(cognitionErr),
	}, nil)
	if enabled && status == "success" {
		if err := markRecordingMemoryCompiled(ctx, eid, fileID, ownerID); err != nil {
			logger.Warnf(ctx, "【会议记忆】保存来源版本失败 fileID=%d err=%v", fileID, err)
		}
	}
}
