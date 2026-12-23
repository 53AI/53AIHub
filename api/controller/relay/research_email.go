package relay

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/53AI/53AIHub/config"
	"github.com/53AI/53AIHub/model"
	"github.com/53AI/53AIHub/service/emailaccount"
	hubtools "github.com/53AI/53AIHub/service/tools"
	"github.com/gin-gonic/gin"
)

// emailServiceAPI 是 emailaccount.Service 的最小接口，便于测试注入。
type emailServiceAPI interface {
	ListAccounts(ctx context.Context, userID int64) ([]model.UserEmailAccount, error)
	GetAccount(ctx context.Context, userID, id int64) (*model.UserEmailAccount, error)
	Send(ctx context.Context, acc *model.UserEmailAccount, to, subject, body string) error
	ListRecentMessages(ctx context.Context, acc *model.UserEmailAccount, keyword string, limit int) ([]*emailaccount.EmailMessage, error)
	ShouldConfirmRecipient(ctx context.Context, userID int64, to string) bool
	CreatePendingSend(ctx context.Context, userID, accountID int64, to, subject, body string) (string, error)
}

var emailServiceFactory = defaultEmailServiceFactory

func defaultEmailServiceFactory() emailServiceAPI { return emailaccount.NewService() }

// newRelayEmailHandler 把 email 工具接到请求级 userID 的个人邮箱配置。
func newRelayEmailHandler(c *gin.Context) hubtools.EmailHandler {
	return func(ctx context.Context, action hubtools.EmailAction) (*hubtools.ToolResult, error) {
		userID := config.GetUserId(c)
		if userID <= 0 {
			return nil, fmt.Errorf("email tool is unavailable outside an authenticated session")
		}
		return executeEmailAction(ctx, emailServiceFactory(), userID, action)
	}
}

type emailQueryPayload struct {
	Accounts []emailAccountItem `json:"accounts"`
}
type emailAccountItem struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Email    string `json:"email"`
	Default  bool   `json:"is_default"`
	CanSend  bool   `json:"send_enabled"`
	CanRead  bool   `json:"receive_enabled"`
}

type emailListPayload struct {
	Count    int                  `json:"count"`
	Messages []*emailaccount.EmailMessage `json:"messages"`
}

func executeEmailAction(ctx context.Context, svc emailServiceAPI, userID int64, action hubtools.EmailAction) (*hubtools.ToolResult, error) {
	accounts, err := svc.ListAccounts(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list email accounts: %w", err)
	}
	if len(accounts) == 0 {
		return nil, fmt.Errorf("no email account configured; add one in 通用设置 → 邮箱接入")
	}

	switch action.Action {
	case "query":
		items := make([]emailAccountItem, 0, len(accounts))
		for _, a := range accounts {
			items = append(items, emailAccountItem{
				ID: a.ID, Name: a.Name, Email: a.EmailAddress,
				Default: a.IsDefault, CanSend: a.SendEnabled, CanRead: a.ReceiveEnabled,
			})
		}
		return marshalEmailToolResult(emailQueryPayload{Accounts: items}, map[string]interface{}{"action": "query", "count": len(items)})

	case "send":
		acc, err := pickSendAccount(ctx, svc, userID, accounts)
		if err != nil {
			return nil, err
		}
		// 对外陌生收件人：落待确认记录，先不真正发送。
		if svc.ShouldConfirmRecipient(ctx, userID, action.To) {
			pendingID, err := svc.CreatePendingSend(ctx, userID, acc.ID, action.To, action.Subject, action.Body)
			if err != nil {
				return nil, fmt.Errorf("create pending send: %w", err)
			}
			return marshalEmailToolResult(map[string]interface{}{
				"sent": false, "awaiting_confirmation": true, "pending_id": pendingID,
				"to": action.To, "subject": action.Subject,
				"message": "该收件人首次发信，需用户在「通用设置 → 邮箱接入 → 待确认发信」中确认后才会发送。",
			}, map[string]interface{}{"action": "send", "sent": false, "awaiting_confirmation": true})
		}
		if err := svc.Send(ctx, acc, action.To, action.Subject, action.Body); err != nil {
			return nil, fmt.Errorf("send email: %w", err)
		}
		return marshalEmailToolResult(map[string]interface{}{
			"sent": true, "to": action.To, "subject": action.Subject, "from": acc.EmailAddress,
		}, map[string]interface{}{"action": "send", "sent": true})

	case "search", "read":
		acc, err := pickReadAccount(ctx, svc, userID, accounts)
		if err != nil {
			return nil, err
		}
		keyword := ""
		if action.Action == "search" {
			keyword = strings.TrimSpace(action.Query)
		}
		msgs, err := svc.ListRecentMessages(ctx, acc, keyword, action.Limit)
		if err != nil {
			return nil, fmt.Errorf("read email: %w", err)
		}
		return marshalEmailToolResult(emailListPayload{Count: len(msgs), Messages: msgs},
			map[string]interface{}{"action": action.Action, "count": len(msgs)})
	}
	return nil, fmt.Errorf("unsupported email action: %s", action.Action)
}

func pickSendAccount(ctx context.Context, svc emailServiceAPI, userID int64, accounts []model.UserEmailAccount) (*model.UserEmailAccount, error) {
	for _, a := range accounts {
		if a.IsDefault && a.SendEnabled {
			return svc.GetAccount(ctx, userID, a.ID)
		}
	}
	for _, a := range accounts {
		if a.SendEnabled {
			return svc.GetAccount(ctx, userID, a.ID)
		}
	}
	return nil, fmt.Errorf("no email account has sending enabled")
}

func pickReadAccount(ctx context.Context, svc emailServiceAPI, userID int64, accounts []model.UserEmailAccount) (*model.UserEmailAccount, error) {
	for _, a := range accounts {
		if a.IsDefault && a.ReceiveEnabled {
			return svc.GetAccount(ctx, userID, a.ID)
		}
	}
	for _, a := range accounts {
		if a.ReceiveEnabled {
			return svc.GetAccount(ctx, userID, a.ID)
		}
	}
	return nil, fmt.Errorf("no email account has receiving enabled")
}

func marshalEmailToolResult(payload interface{}, meta map[string]interface{}) (*hubtools.ToolResult, error) {
	out, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal email result: %w", err)
	}
	return &hubtools.ToolResult{Output: string(out), ExitCode: 0, Meta: meta}, nil
}
