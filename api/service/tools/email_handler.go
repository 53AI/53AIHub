package tools

import (
	"context"
	"fmt"
	"strings"
)

// EmailAction 是 email 工具解析后的动作参数（action 分派 query/send/search/read）。
type EmailAction struct {
	Action  string
	To      string
	Subject string
	Body    string
	Query   string
	Limit   int
}

// EmailHandler 由 Relay 层注入，携带请求级 userID/邮箱配置上下文。
type EmailHandler func(ctx context.Context, action EmailAction) (*ToolResult, error)

func WithEmailHandler(ctx context.Context, handler EmailHandler) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, EmailHandlerKey, handler)
}

func parseEmailAction(args map[string]interface{}) (EmailAction, error) {
	action, _ := args["action"].(string)
	action = strings.TrimSpace(strings.ToLower(action))
	switch action {
	case "query", "send", "search", "read":
	default:
		if action == "" {
			return EmailAction{}, fmt.Errorf("missing action argument")
		}
		return EmailAction{}, fmt.Errorf("unsupported email action: %s", action)
	}
	a := EmailAction{Action: action}
	a.To, _ = args["to"].(string)
	a.Subject, _ = args["subject"].(string)
	a.Body, _ = args["body"].(string)
	a.Query, _ = args["query"].(string)
	if v, ok := args["limit"].(float64); ok && v > 0 {
		a.Limit = int(v)
	}
	if a.Limit <= 0 {
		a.Limit = 10
	}
	if action == "send" {
		if strings.TrimSpace(a.To) == "" {
			return EmailAction{}, fmt.Errorf("missing to argument for send")
		}
		if strings.TrimSpace(a.Subject) == "" {
			return EmailAction{}, fmt.Errorf("missing subject argument for send")
		}
		if strings.TrimSpace(a.Body) == "" {
			return EmailAction{}, fmt.Errorf("missing body argument for send")
		}
	}
	return a, nil
}

func executeEmail(ctx context.Context, args map[string]interface{}) (*ToolResult, error) {
	action, err := parseEmailAction(args)
	if err != nil {
		return nil, err
	}
	handler, ok := ctx.Value(EmailHandlerKey).(EmailHandler)
	if !ok || handler == nil {
		return nil, fmt.Errorf("email handler is not configured for this agent execution")
	}
	return handler(ctx, action)
}
