package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/53AI/53AIHub/config"
	"github.com/53AI/53AIHub/service/sandboxruntime"
)

// OutboundRequestScriptInput 请求前脚本输入。Secrets 只经 sandbox stdin JSON 传给脚本，不写日志、不回显接口。
type OutboundRequestScriptInput struct {
	Eid        int64
	UserID     int64
	SessionID  string
	Language   string
	Script     string
	URL        string
	Method     string
	Headers    map[string]string
	Body       json.RawMessage
	Secrets    map[string]string
	TimeoutSec int64
}

// OutboundRequestScriptResult 请求前脚本输出。Headers 全量替换原请求头；Body 为空时沿用原请求体。
type OutboundRequestScriptResult struct {
	Headers map[string]string
	Body    json.RawMessage
}

// NormalizeRequestScriptLanguage 归一化脚本语言别名，未知值按 python 处理。
func NormalizeRequestScriptLanguage(lang string) string {
	switch strings.ToLower(strings.TrimSpace(lang)) {
	case "python", "py":
		return "python"
	case "bash", "sh", "shell":
		return "bash"
	case "node", "nodejs", "js", "javascript":
		return "nodejs"
	default:
		return "python"
	}
}

// RunOutboundRequestScript 在 sandbox 内执行请求前脚本，按脚本输出改写出站请求头/请求体。
// 协议：stdin JSON = {"url","method","headers":{},"body":<原始JSON>,"secrets":{}}；
// stdout JSON = {"headers":{...},"body":<可选>}。任何失败都直接返回 error（fail-closed，禁止降级直发）。
func RunOutboundRequestScript(ctx context.Context, in OutboundRequestScriptInput) (*OutboundRequestScriptResult, error) {
	if !config.IsSandboxRuntimeProviderEnabled() {
		return nil, fmt.Errorf("request script requires an enabled sandbox runtime")
	}
	rt, err := getSandboxRuntime()
	if err != nil {
		return nil, fmt.Errorf("request script sandbox unavailable: %w", err)
	}

	lang := NormalizeRequestScriptLanguage(in.Language)
	spec := sandboxruntime.SessionSpec{
		Eid: in.Eid, UserID: in.UserID, AgentRunID: in.SessionID,
		Scope: sandboxruntime.ScopeSingleSkillRun, Metadata: map[string]string{},
	}
	session, err := rt.Acquire(ctx, spec)
	if err != nil {
		return nil, fmt.Errorf("request script sandbox acquire failed: %w", err)
	}

	payload, err := json.Marshal(struct {
		URL     string            `json:"url"`
		Method  string            `json:"method"`
		Headers map[string]string `json:"headers"`
		Body    json.RawMessage   `json:"body"`
		Secrets map[string]string `json:"secrets"`
	}{URL: in.URL, Method: in.Method, Headers: in.Headers, Body: in.Body, Secrets: in.Secrets})
	if err != nil {
		return nil, fmt.Errorf("encode request script input failed: %w", err)
	}

	ext := map[string]string{"python": "py", "bash": "sh", "nodejs": "js"}[lang]
	prefix := filepath.ToSlash(filepath.Join("tmp", fmt.Sprintf("outbound-script-%d", time.Now().UnixNano())))
	scriptPath, inputPath := prefix+"."+ext, prefix+".json"
	err = rt.WriteFiles(ctx, session, []sandboxruntime.FileObject{
		{Path: scriptPath, Data: []byte(in.Script)},
		{Path: inputPath, Data: payload},
	})
	if err != nil {
		return nil, fmt.Errorf("write request script files failed: %w", err)
	}

	timeout := int(in.TimeoutSec)
	if timeout <= 0 {
		timeout = config.SandboxRuntimeTimeoutSeconds
	}
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()

	// 三种语言统一：脚本从 stdin 读输入 JSON，stdout 必须只输出最终 JSON。
	interpreter := map[string]string{"python": "python", "bash": "bash", "nodejs": "node"}[lang]
	command := fmt.Sprintf("%s %s < %s", interpreter, scriptPath, inputPath)
	res, err := rt.RunCommand(runCtx, session, sandboxruntime.CommandRequest{
		Command: command, Cwd: config.SandboxRuntimeContainerWorkdir, TimeoutSeconds: timeout,
	}, nil)
	if err != nil {
		return nil, fmt.Errorf("request script execution failed: %w", err)
	}
	if res.ExitCode != 0 {
		// 不回显 stdout/stderr：脚本可能把密钥打印到其中。
		return nil, fmt.Errorf("request script exited with code %d", res.ExitCode)
	}

	var out struct {
		Headers map[string]string `json:"headers"`
		Body    json.RawMessage   `json:"body"`
	}
	if err := json.Unmarshal([]byte(res.Stdout), &out); err != nil {
		return nil, fmt.Errorf("request script output is not valid JSON: %w", err)
	}
	return &OutboundRequestScriptResult{Headers: out.Headers, Body: out.Body}, nil
}
