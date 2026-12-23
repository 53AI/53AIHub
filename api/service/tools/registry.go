package tools

import (
	"fmt"

	"github.com/53AI/53AIHub/config"
)

// ToolDefinition represents the schema for an LLM tool
type ToolDefinition struct {
	Type     string   `json:"type"`
	Function Function `json:"function"`
}

type Function struct {
	Name        string      `json:"name"`
	Description string      `json:"description,omitempty"`
	Parameters  interface{} `json:"parameters,omitempty"`
}

var registry = map[string]ToolDefinition{
	"email": {
		Type: "function",
		Function: Function{
			Name:        "email",
			Description: "Manage the user's personal email: list accounts, send, search or read messages. All actions use the user's own bound email accounts.",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"action": map[string]interface{}{
						"type":        "string",
						"description": "Action: query(list accounts), send, search(by keyword), read(recent messages)",
						"enum":        []string{"query", "send", "search", "read"},
					},
					"to":      map[string]interface{}{"type": "string", "description": "Recipient (send only)"},
					"subject": map[string]interface{}{"type": "string", "description": "Subject (send only)"},
					"body":    map[string]interface{}{"type": "string", "description": "Body text (send only)"},
					"query":   map[string]interface{}{"type": "string", "description": "Search keyword (search only)"},
					"limit":   map[string]interface{}{"type": "integer", "description": "Max messages to return (read/search), default 10"},
				},
				"required": []string{"action"},
			},
		},
	},
	"web-search": {
		Type: "function",
		Function: Function{
			Name:        "web-search",
			Description: "Search the web for information",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"query": map[string]interface{}{
						"type":        "string",
						"description": "The search query",
					},
				},
				"required": []string{"query"},
			},
		},
	},
	"outbound_webhook": {
		Type: "function",
		Function: Function{
			Name:        "outbound_webhook",
			Description: "Call one of the user's configured outbound webhook tools with arguments. Use tool_name plus the args object defined by that tool's parameter schema.",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"tool_name": map[string]interface{}{
						"type":        "string",
						"description": "Name of the configured outbound webhook tool to call",
					},
					"args": map[string]interface{}{
						"type":                 "object",
						"description":          "Arguments matching the selected tool's parameter schema",
						"additionalProperties": true,
					},
				},
				"required": []string{"tool_name"},
			},
		},
	},
	"web_fetch": {
		Type: "function",
		Function: Function{
			Name:        "web_fetch",
			Description: "Fetch a URL and return extracted text content. Supports HTML/text/JSON with SSRF protection.",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"url": map[string]interface{}{
						"type":        "string",
						"description": "HTTP or HTTPS URL to fetch",
					},
					"extractMode": map[string]interface{}{
						"type":        "string",
						"enum":        []string{"markdown", "text"},
						"description": "Extraction mode. Default: markdown",
					},
					"maxChars": map[string]interface{}{
						"type":        "integer",
						"description": "Maximum characters in response. Default: 60000",
					},
				},
				"required": []string{"url"},
			},
		},
	},
	"code-interpreter": {
		Type: "function",
		Function: Function{
			Name:        "code-interpreter",
			Description: "Execute code in a workspace-backed sandboxed environment. Prefer writing files for larger scripts or generated artifacts. Supports Node.js, Python, and Bash scripts.",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"language": map[string]interface{}{
						"type":        "string",
						"enum":        []string{"nodejs", "python", "bash"},
						"description": "Programming language to use",
					},
					"code": map[string]interface{}{
						"type":        "string",
						"description": "The code to execute",
					},
				},
				"required": []string{"language", "code"},
			},
		},
	},
	"run_shell": {
		Type: "function",
		Function: Function{
			Name:        "run_shell",
			Description: "Run a shell command in a workspace-backed sandbox. Prefer this for command-line tasks or invoking scripts already present in the workspace.",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"command": map[string]interface{}{
						"type":        "string",
						"description": "Shell command to execute",
					},
					"timeout": map[string]interface{}{
						"type":        "integer",
						"description": "Timeout in seconds (optional, default 30)",
					},
					"cwd": map[string]interface{}{
						"type":        "string",
						"description": "Working directory relative to workspace (optional)",
					},
				},
				"required": []string{"command"},
			},
		},
	},
	"read_file": {
		Type: "function",
		Function: Function{
			Name:        "read_file",
			Description: "Read a text file from the workspace. Supports line-based pagination via offset/limit or tail_lines.",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"path": map[string]interface{}{
						"type":        "string",
						"description": "Relative file path to read",
					},
					"max_bytes": map[string]interface{}{
						"type":        "integer",
						"description": "Optional maximum bytes to read",
					},
					"offset": map[string]interface{}{
						"type":        "integer",
						"description": "Start line number (0-indexed). Optional.",
					},
					"byte_offset": map[string]interface{}{
						"type":        "integer",
						"description": "Continuation byte offset returned for an oversized single line. Optional.",
					},
					"limit": map[string]interface{}{
						"type":        "integer",
						"description": "Maximum number of lines to return from offset. Optional.",
					},
					"tail_lines": map[string]interface{}{
						"type":        "integer",
						"description": "Return only the last N lines. Optional. If provided, it takes precedence over offset/limit.",
					},
					"cwd": map[string]interface{}{
						"type":        "string",
						"description": "Working directory relative to workspace (optional)",
					},
				},
				"required": []string{"path"},
			},
		},
	},
	"write_file": {
		Type: "function",
		Function: Function{
			Name:        "write_file",
			Description: "Write text content to a file in the workspace. Keep each content payload at or below 6000 characters. For larger content, write the first chunk normally, then append later chunks with append=true.",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"path": map[string]interface{}{
						"type":        "string",
						"description": "Relative file path to write",
					},
					"content": map[string]interface{}{
						"type":        "string",
						"description": "Text content to write, at most 6000 characters per call; split larger content into append chunks",
					},
					"append": map[string]interface{}{
						"type":        "boolean",
						"description": "Append instead of overwrite (optional)",
					},
					"create_if_missing": map[string]interface{}{
						"type":        "boolean",
						"description": "Whether to create file if not exists. Default true.",
					},
					"cwd": map[string]interface{}{
						"type":        "string",
						"description": "Working directory relative to workspace (optional)",
					},
				},
				"required": []string{"path", "content"},
			},
		},
	},
	"prepare_input_file": {
		Type: "function",
		Function: Function{
			Name:        "prepare_input_file",
			Description: "Prepare an input file in the workspace for scripts or shell commands. Keep each content payload at or below 6000 characters. For larger content, write the first chunk normally, then append later chunks with append=true.",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"path": map[string]interface{}{
						"type":        "string",
						"description": "Relative file path to write",
					},
					"content": map[string]interface{}{
						"type":        "string",
						"description": "Text content to write, at most 6000 characters per call; split larger content into append chunks",
					},
					"append": map[string]interface{}{
						"type":        "boolean",
						"description": "Append instead of overwrite (optional)",
					},
					"create_if_missing": map[string]interface{}{
						"type":        "boolean",
						"description": "Whether to create file if not exists. Default true.",
					},
					"cwd": map[string]interface{}{
						"type":        "string",
						"description": "Working directory relative to workspace (optional)",
					},
				},
				"required": []string{"path", "content"},
			},
		},
	},
	"list_files": {
		Type: "function",
		Function: Function{
			Name:        "list_files",
			Description: "List files and directories in the workspace.",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"path": map[string]interface{}{
						"type":        "string",
						"description": "Relative path to list (optional, default current directory)",
					},
					"recursive": map[string]interface{}{
						"type":        "boolean",
						"description": "Whether to list recursively",
					},
					"max_entries": map[string]interface{}{
						"type":        "integer",
						"description": "Maximum number of entries (optional, default 200)",
					},
					"cwd": map[string]interface{}{
						"type":        "string",
						"description": "Working directory relative to workspace (optional)",
					},
				},
			},
		},
	},
	"edit": {
		Type: "function",
		Function: Function{
			Name:        "edit",
			Description: "Edit a file by replacing exact text matches in the workspace, without rewriting the entire file manually.",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"path": map[string]interface{}{
						"type":        "string",
						"description": "Relative file path to edit",
					},
					"old_string": map[string]interface{}{
						"type":        "string",
						"description": "Exact text to find",
					},
					"new_string": map[string]interface{}{
						"type":        "string",
						"description": "Replacement text",
					},
					"replace_all": map[string]interface{}{
						"type":        "boolean",
						"description": "Replace all matches (default false)",
					},
					"cwd": map[string]interface{}{
						"type":        "string",
						"description": "Working directory relative to workspace (optional)",
					},
				},
				"required": []string{"path", "old_string", "new_string"},
			},
		},
	},
	"save_memory": {
		Type: "function",
		Function: Function{
			Name:        "save_memory",
			Description: "保存一条记忆到数据库中。当用户明确要求记住某信息（如'记住'、'记录'、'保存'、'请记住'）时调用此工具。支持保存偏好、事实知识或工具使用教训。",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"content": map[string]interface{}{
						"type":        "string",
						"description": "需要记住的记忆内容，用中文描述",
					},
					"type": map[string]interface{}{
						"type":        "string",
						"enum":        []string{"preference", "fact", "tool_lesson"},
						"description": "记忆类型：preference=用户偏好/习惯, fact=事实/知识/画像, tool_lesson=工具使用教训",
					},
					"scope": map[string]interface{}{
						"type":        "string",
						"enum":        []string{"agent", "user"},
						"description": "保存范围：agent=助手对该用户的记忆(默认，仅当前助手可见), user=用户全局记忆(跨所有助手可见)",
					},
					"topic": map[string]interface{}{
						"type":        "string",
						"description": "当 type=tool_lesson 时指定关联的工具名称（如 web_search、memory_search）",
					},
				},
				"required": []string{"content", "type"},
			},
		},
	},
	"memory_search": {
		Type: "function",
		Function: Function{
			Name:        "memory_search",
			Description: "搜索用户或助手的记忆。只读操作，不会修改任何数据。当需要回顾用户信息、历史偏好、项目知识或工具教训时调用此工具。query 越长越精确则召回越准。",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"query": map[string]interface{}{
						"type":        "string",
						"description": "搜索关键词，越精确召回越准。例如搜索用户技术栈可传'技术栈 开发语言'",
					},
					"memory_type": map[string]interface{}{
						"type":        "string",
						"enum":        []string{"user", "agent", "tool_lesson", "all"},
						"description": "搜索范围：user=用户全局记忆(画像/知识/偏好), agent=助手对用户的记忆, tool_lesson=工具使用教训, all=全部范围(默认)",
					},
					"max_results": map[string]interface{}{
						"type":        "integer",
						"description": "最大返回条数(1-10)，默认5",
					},
				},
				"required": []string{"query"},
			},
		},
	},
	"search_discussion_history": {
		Type: "function",
		Function: Function{
			Name:        "search_discussion_history",
			Description: "跨会话检索当前老板在其他探讨会话中的历史讨论、决策结论与原始发言记录（只读）。当用户追问以前如何决定、探讨过什么或要求对比不同探讨中的经营问题时调用。",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"query": map[string]interface{}{
						"type":        "string",
						"description": "检索关键词，如客户名、项目名、报价、决策问题等",
					},
					"limit": map[string]interface{}{
						"type":        "integer",
						"description": "返回最多结果条数(1-15)，默认 5",
					},
					"time_range": map[string]interface{}{
						"type":        "string",
						"description": "可选时间范围，如 7d (7天内), 30d (30天内), all (全部)，默认 all",
					},
					"conversation_ids": map[string]interface{}{
						"type":        "array",
						"items":       map[string]interface{}{"type": "string"},
						"description": "可选限定检索的特定历史会话ID列表",
					},
				},
				"required": []string{"query"},
			},
		},
	},
	"query_boss_cognitions": {
		Type: "function",
		Function: Function{
			Name:        "query_boss_cognitions",
			Description: "查询当前老板已注册的经营认知（原则/价值排序/判断标准/偏好/边界/前提/触发条件），用于回答「老板依据什么原则做判断」这类问题（只读）。认知自带确认状态、来源、层级与适用边界，需按状态与边界正确使用。",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"query": map[string]interface{}{
						"type":        "string",
						"description": "检索关键词，如「现金流」「降价」「授权」等经营主题词",
					},
					"layer": map[string]interface{}{
						"type":        "string",
						"enum":        []string{"core", "situational"},
						"description": "可选：core=核心认知（跨业务通用），situational=情境/领域认知（有适用边界）",
					},
					"cognition_type": map[string]interface{}{
						"type":        "string",
						"enum":        []string{"principle", "priority", "criterion", "preference", "boundary", "assumption", "trigger"},
						"description": "可选：认知类别（原则/价值排序/判断标准/偏好/边界/前提/触发条件）",
					},
					"limit": map[string]interface{}{
						"type":        "integer",
						"description": "返回最多条数(1-10)，默认 5",
					},
				},
				"required": []string{"query"},
			},
		},
	},
	"query_business_memory": {
		Type: "function",
		Function: Function{
			Name:        "query_business_memory",
			Description: "查询当前老板已沉淀的经营记忆：人员/企业/事项/风险/承诺/决策等实体档案、可追溯事实与会议原子记忆（只读）。用于回答「某某客户/某人相关的事实和变化是什么」这类问题。",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"query": map[string]interface{}{
						"type":        "string",
						"description": "检索关键词，如客户名、人名、项目名、风险主题等",
					},
					"entity_type": map[string]interface{}{
						"type":        "string",
						"enum":        []string{"person", "matter", "risk", "commitment", "decision"},
						"description": "可选实体类型过滤：person=人物/人员（企业作为人物属性记录）、matter=事项、risk=风险、commitment=承诺、decision=决策",
					},
					"limit": map[string]interface{}{
						"type":        "integer",
						"description": "返回最多条数(1-10)，默认 5",
					},
				},
				"required": []string{"query"},
			},
		},
	},
	"search_knowledge_base": {
		Type: "function",
		Function: Function{
			Name:        "search_knowledge_base",
			Description: "检索当前授权范围内的企业知识库文档片段（支持混合向量+词法检索与标准号变体匹配）。单次可传入 1-4 个不同角度的检索查询以提升召回率，返回带 [Source:x-y] 编号的证据片段。",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"queries": map[string]interface{}{
						"type":        "array",
						"items":       map[string]interface{}{"type": "string"},
						"description": "1-4 条精准检索查询词（如标准号、实体名、关键条款短语）",
					},
					"query": map[string]interface{}{
						"type":        "string",
						"description": "单条检索查询词（当只查一个关键词时可用，与 queries 二选一）",
					},
					"top_k": map[string]interface{}{
						"type":        "integer",
						"description": "返回最大片段数（1-15，默认 8）",
					},
					"library_hint": map[string]interface{}{
						"type":        "string",
						"description": "可选知识库名称提示（仅作授权范围内收敛，不突破授权范围）",
					},
					"file_ids": map[string]interface{}{
						"type":        "array",
						"items":       map[string]interface{}{"type": "string"},
						"description": "可选：将检索精准限定在已定位的文档 file_id 列表内（来自 list_knowledge_files，最多 50 篇，严格校验授权范围）",
					},
				},
			},
		},
	},
	"read_document_section": {
		Type: "function",
		Function: Function{
			Name:        "read_document_section",
			Description: "精读已检索到文档的相邻切片或按关键词定位原文段落。当检索片段被截断、表格跨切片或需要核对条款上下文时调用。",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"source_id": map[string]interface{}{
						"type":        "string",
						"description": "先前检索结果返回的引用编号（如 1-2 或 [Source:1-2]），推荐优先使用",
					},
					"file_id": map[string]interface{}{
						"type":        "string",
						"description": "可选文档 ID（来自 list_knowledge_files）",
					},
					"window": map[string]interface{}{
						"type":        "integer",
						"description": "前后扩展读取的相邻切片数量（1-4，默认 2）",
					},
					"keyword": map[string]interface{}{
						"type":        "string",
						"description": "可选：在目标文档内按关键词定位最相关段落",
					},
				},
			},
		},
	},
	"search_wiki": {
		Type: "function",
		Function: Function{
			Name:        "search_wiki",
			Description: "检索当前授权范围内的企业 Wiki 动态知识页面，返回带 [Source:x-y] 编号的页面内容。",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"query": map[string]interface{}{
						"type":        "string",
						"description": "Wiki 检索关键词或问题",
					},
					"top_k": map[string]interface{}{
						"type":        "integer",
						"description": "返回最大页面数（1-15，默认 6）",
					},
				},
				"required": []string{"query"},
			},
		},
	},
	"list_knowledge_files": {
		Type: "function",
		Function: Function{
			Name:        "list_knowledge_files",
			Description: "列出当前授权知识库或已选文件夹下的文档清单（返回 file_id、相对目录路径、文件名与日期）。keyword 可留空以直接浏览已选文件夹内的全部文档，支持按时间或文件名排序与分页，适合跨文档按时间线汇总前先盘点文件。",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"keyword": map[string]interface{}{
						"type":        "string",
						"description": "可选：按路径、文件名或主题词过滤；留空则返回当前已选文件夹/范围下的全部可访问文档",
					},
					"limit": map[string]interface{}{
						"type":        "integer",
						"description": "返回最大文档数（1-50，默认 30）",
					},
					"order_by": map[string]interface{}{
						"type":        "string",
						"enum":        []string{"time_desc", "time_asc", "name_asc", "name_desc"},
						"description": "排序方式：time_desc（默认，按时间倒序）、time_asc（按时间正序）、name_asc（按路径名升序）、name_desc（按路径名降序）",
					},
					"offset": map[string]interface{}{
						"type":        "integer",
						"description": "分页偏移量（从 0 开始，默认 0）",
					},
				},
			},
		},
	},
	"batch_extract_documents": {
		Type: "function",
		Function: Function{
			Name:        "batch_extract_documents",
			Description: "对多篇指定文档（最多 50 篇）执行并发 Map-Reduce 专题抽取，逐篇核对是否包含目标主题并返回带 [Source:x-y] 引用编号、路径与日期的结构化摘要。适合先用 list_knowledge_files 筛选出多份候选文档（如多期会议纪要、多份报告/合同）后，一次性按时间线全量抽取，避免逐篇精读耗尽轮次或漏召回。",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"file_ids": map[string]interface{}{
						"type":        "array",
						"items":       map[string]interface{}{"type": "string"},
						"description": "待抽取的文档 file_id 列表（来自 list_knowledge_files，最多 50 篇）",
					},
					"extraction_goal": map[string]interface{}{
						"type":        "string",
						"description": "明确的专题抽取目标（如“提取与电梯相关的质量问题、整改措施、责任人及会议日期”）",
					},
					"keyword": map[string]interface{}{
						"type":        "string",
						"description": "可选：用于单文档内优先定位相关切片的关键词（如“电梯”）",
					},
					"order_by": map[string]interface{}{
						"type":        "string",
						"enum":        []string{"time_asc", "time_desc"},
						"description": "结果排序方式：time_asc（默认，按时间正序）或 time_desc（按时间倒序）",
					},
				},
				"required": []string{"file_ids", "extraction_goal"},
			},
		},
	},
}

// GetToolDefinition returns the full tool definition for a given tool name
func GetToolDefinition(name string) (*ToolDefinition, error) {
	if tool, ok := registry[name]; ok {
		if name == "edit" {
			tool = editToolDefinitionForFlags(tool)
		}
		return &tool, nil
	}
	return nil, fmt.Errorf("tool not found: %s", name)
}

func editToolDefinitionForFlags(tool ToolDefinition) ToolDefinition {
	if !config.AGENT_SUCCESS_RATE_ENHANCEMENTS_ENABLED || !config.AGENT_EDIT_V2_ENABLED || !config.AGENT_EDIT_BATCH_ENABLED {
		return tool
	}
	parameters, ok := tool.Function.Parameters.(map[string]interface{})
	if !ok {
		return tool
	}
	parameters = cloneToolSchema(parameters)
	properties, _ := parameters["properties"].(map[string]interface{})
	properties["edits"] = map[string]interface{}{
		"type":        "array",
		"description": "Atomic edit operations. Each item requires old_string and new_string.",
		"items": map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"old_string":  map[string]interface{}{"type": "string"},
				"new_string":  map[string]interface{}{"type": "string"},
				"replace_all": map[string]interface{}{"type": "boolean"},
			},
			"required": []string{"old_string", "new_string"},
		},
	}
	parameters["required"] = []string{"path"}
	tool.Function.Parameters = parameters
	return tool
}

func cloneToolSchema(value map[string]interface{}) map[string]interface{} {
	cloned := make(map[string]interface{}, len(value))
	for key, item := range value {
		switch typed := item.(type) {
		case map[string]interface{}:
			cloned[key] = cloneToolSchema(typed)
		case []string:
			cloned[key] = append([]string(nil), typed...)
		default:
			cloned[key] = item
		}
	}
	return cloned
}

// ListTools returns all available tools
func ListTools() []string {
	keys := make([]string, 0, len(registry))
	for k := range registry {
		keys = append(keys, k)
	}
	return keys
}
