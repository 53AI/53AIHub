package emailaccount

import (
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net/mail"
	"sort"
	"strings"

	"github.com/53AI/53AIHub/model"
	"github.com/emersion/go-imap"
	"github.com/emersion/go-imap/client"
	"github.com/jordan-wright/email"
	"golang.org/x/net/html"
)

// EmailMessage 是工具层/监听层看到的一条邮件（已解析，不含附件二进制）。
type EmailMessage struct {
	UID        uint32   `json:"uid"`
	MessageID  string   `json:"message_id"`
	From       []string `json:"from"`
	To         []string `json:"to"`
	Subject    string   `json:"subject"`
	Text       string   `json:"text"`
	Date       string   `json:"date"`
	Seen       bool     `json:"seen"`
	AutoReport bool     `json:"auto_report"` // X-53AIHub-Auto-Report:1，系统自发通知，入站须硬拦截
	TaskID     string   `json:"task_id"`     // X-53AIHub-Task-ID
}

// parseEmailMessage 用 jordan-wright/email 的 MIME 解析器解析原始 RFC5322 邮件。
// Message-Id/Date 不在其结构化字段里，从 Headers 取。
func parseEmailMessage(raw []byte) (*EmailMessage, error) {
	e, err := email.NewEmailFromReader(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	from := []string{}
	if e.From != "" {
		from = append(from, normalizeSenderAddress(e.From))
	}
	text := string(e.Text)
	if strings.TrimSpace(text) == "" && len(e.HTML) > 0 {
		text = htmlToText(string(e.HTML))
	}
	return &EmailMessage{
		MessageID:  strings.Trim(e.Headers.Get("Message-Id"), "<>"),
		From:       from,
		To:         e.To,
		Subject:    e.Subject,
		Text:       text,
		Date:       e.Headers.Get("Date"),
		AutoReport: strings.TrimSpace(e.Headers.Get("X-53AIHub-Auto-Report")) == "1",
		TaskID:     strings.TrimSpace(e.Headers.Get("X-53AIHub-Task-ID")),
	}, nil
}

// htmlToText HTML-only 回信（如 QQ 网页回信）没有 text/plain 部件时转出可见文本，
// 否则引用正文里的 [R-report_id] 与追问内容都会丢失。
func htmlToText(raw string) string {
	doc, err := html.Parse(strings.NewReader(raw))
	if err != nil {
		return ""
	}
	var b strings.Builder
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		switch n.Type {
		case html.TextNode:
			b.WriteString(n.Data)
		case html.ElementNode:
			switch n.Data {
			case "style", "script", "head":
				return
			case "br", "p", "div", "li", "tr", "blockquote":
				b.WriteString("\n")
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return strings.TrimSpace(b.String())
}

// normalizeSenderAddress 从可能带显示名的 From 头提取纯邮箱地址。
// 归属校验按纯邮箱比对，显示名（如 "3775416476" <3775416476@qq.com>）会导致误判。
func normalizeSenderAddress(from string) string {
	addr, err := mail.ParseAddress(strings.TrimSpace(from))
	if err == nil && addr.Address != "" {
		return addr.Address
	}
	return strings.TrimSpace(from)
}

// parseFetchedMessages 把 IMAP 取回的 (uid→raw) 解析为邮件列表，按 UID 升序；解析失败跳过。
func parseFetchedMessages(uids []uint32, bodies map[uint32][]byte) []*EmailMessage {
	sorted := append([]uint32(nil), uids...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	out := make([]*EmailMessage, 0, len(sorted))
	for _, uid := range sorted {
		raw, ok := bodies[uid]
		if !ok {
			continue
		}
		msg, err := parseEmailMessage(raw)
		if err != nil {
			continue
		}
		msg.UID = uid
		out = append(out, msg)
	}
	return out
}

func buildSearchCriteria(keyword string) *imap.SearchCriteria {
	c := new(imap.SearchCriteria)
	if keyword != "" {
		c.Text = append(c.Text, keyword)
	}
	return c
}

// connectInbox 连 IMAP、登录并选中 INBOX，调用方负责 Logout。
func connectInbox(ctx context.Context, acc *model.UserEmailAccount) (*client.Client, error) {
	if !acc.ReceiveEnabled {
		return nil, fmt.Errorf("email account %d has receiving disabled", acc.ID)
	}
	authCode, err := OpenAuthCode(acc.AuthCode)
	if err != nil {
		return nil, fmt.Errorf("decrypt auth code: %w", err)
	}
	addr := fmt.Sprintf("%s:%d", acc.ImapHost, acc.ImapPort)
	var c *client.Client
	if acc.ImapUseTLS {
		c, err = client.DialTLS(addr, &tls.Config{ServerName: acc.ImapHost})
	} else {
		c, err = client.Dial(addr)
	}
	if err != nil {
		return nil, fmt.Errorf("dial imap: %w", err)
	}
	user := acc.ImapUser
	if user == "" {
		user = acc.SmtpUser
	}
	if err := c.Login(user, authCode); err != nil {
		_ = c.Logout()
		return nil, fmt.Errorf("imap login: %w", err)
	}
	if _, err := c.Select("INBOX", true); err != nil {
		_ = c.Logout()
		return nil, fmt.Errorf("select inbox: %w", err)
	}
	return c, nil
}

// ListNewUIDs 只做 UID SEARCH，返回 UID > sinceUID 的新 UID（升序），不 FETCH 正文。
func (s *Service) ListNewUIDs(ctx context.Context, acc *model.UserEmailAccount, sinceUID uint32) ([]uint32, error) {
	c, err := connectInbox(ctx, acc)
	if err != nil {
		return nil, err
	}
	defer func() { _ = c.Logout() }()
	criteria := new(imap.SearchCriteria)
	uidSet := new(imap.SeqSet)
	uidSet.AddRange(sinceUID+1, 0) // 0 表示上界无穷（go-imap SeqSet 约定）
	criteria.Uid = uidSet
	uids, err := c.UidSearch(criteria)
	if err != nil {
		return nil, fmt.Errorf("imap search: %w", err)
	}
	sort.Slice(uids, func(i, j int) bool { return uids[i] < uids[j] })
	return uids, nil
}

// FetchByUIDs 按给定 UID 列表 FETCH 正文并解析，返回按 UID 升序排列的邮件。
func (s *Service) FetchByUIDs(ctx context.Context, acc *model.UserEmailAccount, uids []uint32) ([]*EmailMessage, error) {
	if len(uids) == 0 {
		return []*EmailMessage{}, nil
	}
	c, err := connectInbox(ctx, acc)
	if err != nil {
		return nil, err
	}
	defer func() { _ = c.Logout() }()
	seq := new(imap.SeqSet)
	seq.AddNum(uids...)
	bodySec := &imap.BodySectionName{}
	ch := make(chan *imap.Message, len(uids))
	if err := c.UidFetch(seq, []imap.FetchItem{imap.FetchUid, bodySec.FetchItem()}, ch); err != nil {
		return nil, fmt.Errorf("imap fetch: %w", err)
	}
	bodies := make(map[uint32][]byte, len(uids))
	for msg := range ch {
		part := msg.GetBody(bodySec)
		if part == nil {
			continue
		}
		raw, err := io.ReadAll(part)
		if err != nil {
			continue
		}
		bodies[msg.Uid] = raw
	}
	return parseFetchedMessages(uids, bodies), nil
}

// ListRecentMessages 连 IMAP、搜全部邮件、取最近 limit 封的原始正文并解析。
func (s *Service) ListRecentMessages(ctx context.Context, acc *model.UserEmailAccount, keyword string, limit int) ([]*EmailMessage, error) {
	if !acc.ReceiveEnabled {
		return nil, fmt.Errorf("email account %d has receiving disabled", acc.ID)
	}
	authCode, err := OpenAuthCode(acc.AuthCode)
	if err != nil {
		return nil, fmt.Errorf("decrypt auth code: %w", err)
	}
	addr := fmt.Sprintf("%s:%d", acc.ImapHost, acc.ImapPort)
	var c *client.Client
	if acc.ImapUseTLS {
		c, err = client.DialTLS(addr, &tls.Config{ServerName: acc.ImapHost})
	} else {
		c, err = client.Dial(addr)
	}
	if err != nil {
		return nil, fmt.Errorf("dial imap: %w", err)
	}
	defer func() { _ = c.Logout() }()

	user := acc.ImapUser
	if user == "" {
		user = acc.SmtpUser
	}
	if err := c.Login(user, authCode); err != nil {
		return nil, fmt.Errorf("imap login: %w", err)
	}
	if _, err := c.Select("INBOX", true); err != nil {
		return nil, fmt.Errorf("select inbox: %w", err)
	}
	uids, err := c.UidSearch(buildSearchCriteria(keyword))
	if err != nil {
		return nil, fmt.Errorf("imap search: %w", err)
	}
	if len(uids) == 0 {
		return []*EmailMessage{}, nil
	}
	// 取最近 limit 封（按 UID 升序的尾部）。
	sort.Slice(uids, func(i, j int) bool { return uids[i] < uids[j] })
	if limit > 0 && len(uids) > limit {
		uids = uids[len(uids)-limit:]
	}
	seq := new(imap.SeqSet)
	seq.AddNum(uids...)
	bodySec := &imap.BodySectionName{}
	ch := make(chan *imap.Message, len(uids))
	if err := c.UidFetch(seq, []imap.FetchItem{imap.FetchUid, bodySec.FetchItem()}, ch); err != nil {
		return nil, fmt.Errorf("imap fetch: %w", err)
	}
	bodies := make(map[uint32][]byte, len(uids))
	for msg := range ch {
		part := msg.GetBody(bodySec)
		if part == nil {
			continue
		}
		raw, err := io.ReadAll(part)
		if err != nil {
			continue
		}
		bodies[msg.Uid] = raw
	}
	return parseFetchedMessages(uids, bodies), nil
}
