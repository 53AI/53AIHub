package emailaccount

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/53AI/53AIHub/model"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

var ErrPendingSendNotFound = errors.New("pending email send not found")

const pendingSendExpiry = 7 * 24 * time.Hour

func (s *Service) IsKnownRecipient(ctx context.Context, userID int64, addr string) bool {
	addr = model.NormalizeEmailAddress(addr)
	if addr == "" {
		return false
	}
	var count int64
	model.DB.WithContext(ctx).Model(&model.UserEmailContact{}).
		Where("user_id = ? AND email = ?", userID, addr).Count(&count)
	return count > 0
}

func (s *Service) MarkKnownRecipient(ctx context.Context, userID int64, addr string) error {
	return s.AddContact(ctx, userID, addr)
}

// ListContacts 列出当前用户的联系人（按邮箱升序）。
func (s *Service) ListContacts(ctx context.Context, userID int64) ([]model.UserEmailContact, error) {
	var items []model.UserEmailContact
	if err := model.DB.WithContext(ctx).
		Where("user_id = ?", userID).Order("email ASC").Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

// AddContact 手动新增联系人（大小写不敏感，幂等）。
func (s *Service) AddContact(ctx context.Context, userID int64, addr string) error {
	addr = model.NormalizeEmailAddress(addr)
	if addr == "" {
		return nil
	}
	contact := model.UserEmailContact{UserID: userID, Email: addr, CreatedAt: time.Now().UnixMilli()}
	return model.DB.WithContext(ctx).
		Where("user_id = ? AND email = ?", userID, addr).
		FirstOrCreate(&contact).Error
}

// RemoveContact 删除当前用户的一条联系人；越权删除返回错误。
func (s *Service) RemoveContact(ctx context.Context, userID, contactID int64) error {
	result := model.DB.WithContext(ctx).
		Where("user_id = ? AND id = ?", userID, contactID).
		Delete(&model.UserEmailContact{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrPendingSendNotFound
	}
	return nil
}

func (s *Service) CreatePendingSend(ctx context.Context, userID, accountID int64, to, subject, body string) (string, error) {
	pendingID := "pes-" + uuid.NewString()
	rec := &model.PendingEmailSend{
		PendingID: pendingID, UserID: userID, AccountID: accountID,
		To: to, Subject: subject, Body: model.LongText(body),
		Status: "pending", ExpiresAt: time.Now().Add(pendingSendExpiry).UnixMilli(),
	}
	if err := model.DB.WithContext(ctx).Create(rec).Error; err != nil {
		return "", fmt.Errorf("create pending send: %w", err)
	}
	return pendingID, nil
}

func (s *Service) GetPendingSend(ctx context.Context, userID int64, pendingID string) (*model.PendingEmailSend, error) {
	var rec model.PendingEmailSend
	if err := model.DB.WithContext(ctx).
		Where("user_id = ? AND pending_id = ? AND status = ?", userID, pendingID, "pending").
		First(&rec).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrPendingSendNotFound
		}
		return nil, err
	}
	return &rec, nil
}

func (s *Service) ListPendingSends(ctx context.Context, userID int64) ([]model.PendingEmailSend, error) {
	now := time.Now().UnixMilli()
	model.DB.WithContext(ctx).Model(&model.PendingEmailSend{}).
		Where("status = ? AND expires_at < ?", "pending", now).
		Update("status", "archived")
	var items []model.PendingEmailSend
	if err := model.DB.WithContext(ctx).
		Where("user_id = ? AND status = ?", userID, "pending").
		Order("id DESC").Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

// ResolvePendingSend 确认/忽略一条待发记录；confirmed 时记为已知联系人。
func (s *Service) ResolvePendingSend(ctx context.Context, userID int64, pendingID, decision string) error {
	rec, err := s.GetPendingSend(ctx, userID, pendingID)
	if err != nil {
		return err
	}
	status := "ignored"
	if decision == "confirmed" {
		status = "confirmed"
	}
	if err := model.DB.WithContext(ctx).Model(&model.PendingEmailSend{}).
		Where("user_id = ? AND pending_id = ? AND status = ?", userID, pendingID, "pending").
		Update("status", status).Error; err != nil {
		return err
	}
	if status == "confirmed" {
		return s.MarkKnownRecipient(ctx, userID, rec.To)
	}
	return nil
}

// ShouldConfirmRecipient 陌生收件人需要二次确认。
func (s *Service) ShouldConfirmRecipient(ctx context.Context, userID int64, to string) bool {
	return !s.IsKnownRecipient(ctx, userID, to)
}

