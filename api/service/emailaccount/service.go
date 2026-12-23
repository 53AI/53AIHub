package emailaccount

import (
	"context"
	"fmt"
	"net"
	"net/smtp"
	"strings"
	"time"

	"github.com/53AI/53AIHub/common"
	"github.com/53AI/53AIHub/model"
	"github.com/jordan-wright/email"
)

// seams for tests; production uses the real SMTP dialer and common.SendEmail.
var (
	sendEmailFn = func(e *email.Email, auth smtp.Auth, isSsl bool, host string, port int) error {
		return common.SendEmail(e, auth, isSsl, host, port)
	}
	dialTimeoutFn = func(network, address string, timeout time.Duration) (net.Conn, error) {
		return net.DialTimeout(network, address, timeout)
	}
)

type Service struct{}

func NewService() *Service { return &Service{} }

func (s *Service) CreateAccount(ctx context.Context, acc *model.UserEmailAccount) error {
	plain := acc.AuthCode
	sealed, err := SealAuthCode(plain)
	if err != nil {
		return fmt.Errorf("seal auth code: %w", err)
	}
	acc.AuthCode = sealed
	return model.DB.WithContext(ctx).Create(acc).Error
}

func (s *Service) ListAccounts(ctx context.Context, userID int64) ([]model.UserEmailAccount, error) {
	var accounts []model.UserEmailAccount
	if err := model.DB.WithContext(ctx).
		Where("user_id = ?", userID).
		Order("is_default DESC, id ASC").
		Find(&accounts).Error; err != nil {
		return nil, err
	}
	return accounts, nil
}

func (s *Service) GetAccount(ctx context.Context, userID int64, accountID int64) (*model.UserEmailAccount, error) {
	var acc model.UserEmailAccount
	if err := model.DB.WithContext(ctx).
		Where("id = ? AND user_id = ?", accountID, userID).
		First(&acc).Error; err != nil {
		return nil, err
	}
	return &acc, nil
}

func (s *Service) UpdateAccount(ctx context.Context, userID int64, acc *model.UserEmailAccount) error {
	var existing model.UserEmailAccount
	if err := model.DB.WithContext(ctx).
		Where("id = ? AND user_id = ?", acc.ID, userID).
		First(&existing).Error; err != nil {
		return err
	}
	acc.UserID = userID
	acc.Eid = existing.Eid
	updates := map[string]interface{}{
		"name": acc.Name, "email_address": acc.EmailAddress, "provider": acc.Provider,
		"from_name": acc.FromName, "smtp_host": acc.SmtpHost, "smtp_port": acc.SmtpPort,
		"smtp_user": acc.SmtpUser, "smtp_use_tls": acc.SmtpUseTLS,
		"imap_host": acc.ImapHost, "imap_port": acc.ImapPort, "imap_user": acc.ImapUser,
		"imap_use_tls": acc.ImapUseTLS,
		"is_default": acc.IsDefault, "send_enabled": acc.SendEnabled,
		"receive_enabled": acc.ReceiveEnabled,
	}
	// 编辑态授权码留空时沿用原加密串；仅传非空值才重新加密覆盖。
	if strings.TrimSpace(acc.AuthCode) != "" {
		sealed, err := SealAuthCode(acc.AuthCode)
		if err != nil {
			return fmt.Errorf("seal auth code: %w", err)
		}
		acc.AuthCode = sealed
		updates["auth_code"] = sealed
	} else {
		acc.AuthCode = existing.AuthCode
	}
	return model.DB.WithContext(ctx).Model(&model.UserEmailAccount{}).
		Where("id = ? AND user_id = ?", acc.ID, userID).
		Updates(updates).Error
}

func (s *Service) DeleteAccount(ctx context.Context, userID int64, accountID int64) error {
	return model.DB.WithContext(ctx).
		Where("id = ? AND user_id = ?", accountID, userID).
		Delete(&model.UserEmailAccount{}).Error
}

func (s *Service) Send(ctx context.Context, acc *model.UserEmailAccount, to, subject, body string) error {
	return s.SendWithHeaders(ctx, acc, to, subject, body, nil)
}

// SendWithHeaders 发送邮件并附带自定义头（研究通知的防套娃指纹头/确定性 Message-Id）。
func (s *Service) SendWithHeaders(ctx context.Context, acc *model.UserEmailAccount, to, subject, body string, headers map[string]string) error {
	if !acc.SendEnabled {
		return fmt.Errorf("email account %d has sending disabled", acc.ID)
	}
	authCode, err := OpenAuthCode(acc.AuthCode)
	if err != nil {
		return fmt.Errorf("decrypt auth code: %w", err)
	}
	e := email.NewEmail()
	e.From = fmt.Sprintf("%s <%s>", acc.FromName, acc.EmailAddress)
	e.To = []string{to}
	e.Subject = subject
	e.Text = []byte(body)
	for k, v := range headers {
		e.Headers.Set(k, v)
	}
	auth := smtp.PlainAuth("", acc.SmtpUser, authCode, acc.SmtpHost)
	return sendEmailFn(e, auth, acc.SmtpUseTLS, acc.SmtpHost, acc.SmtpPort)
}

func (s *Service) TestConnection(ctx context.Context, acc *model.UserEmailAccount) error {
	targets := []string{
		fmt.Sprintf("%s:%d", acc.SmtpHost, acc.SmtpPort),
		fmt.Sprintf("%s:%d", acc.ImapHost, acc.ImapPort),
	}
	for _, target := range targets {
		conn, err := dialTimeoutFn("tcp", target, 5*time.Second)
		if err != nil {
			return fmt.Errorf("dial %s: %w", target, err)
		}
		_ = conn.Close()
	}
	return nil
}
