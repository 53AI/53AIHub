package controller

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/53AI/53AIHub/config"
	"github.com/53AI/53AIHub/model"
	"github.com/53AI/53AIHub/service/emailaccount"
	"github.com/gin-gonic/gin"
)

// EmailAccountResponse 永不回传授权码与服务器凭据。
type EmailAccountResponse struct {
	ID            int64  `json:"id"`
	Name          string `json:"name"`
	EmailAddress  string `json:"email_address"`
	Provider      string `json:"provider"`
	FromName      string `json:"from_name"`
	IsDefault     bool   `json:"is_default"`
	SendEnabled   bool   `json:"send_enabled"`
	ReceiveEnabled bool  `json:"receive_enabled"`
	HasAuthCode   bool   `json:"has_auth_code"`
}

type emailAccountRequest struct {
	Name          string `json:"name" binding:"required"`
	EmailAddress  string `json:"email_address" binding:"required"`
	Provider      string `json:"provider"`
	FromName      string `json:"from_name"`
	SmtpHost      string `json:"smtp_host" binding:"required"`
	SmtpPort      int    `json:"smtp_port" binding:"required"`
	SmtpUser      string `json:"smtp_user" binding:"required"`
	SmtpUseTLS    bool   `json:"smtp_use_tls"`
	ImapHost      string `json:"imap_host"`
	ImapPort      int    `json:"imap_port"`
	ImapUser      string `json:"imap_user"`
	ImapUseTLS    bool   `json:"imap_use_tls"`
	AuthCode      string `json:"auth_code"`
	IsDefault     bool   `json:"is_default"`
	SendEnabled   bool   `json:"send_enabled"`
	ReceiveEnabled bool  `json:"receive_enabled"`
}

// authCodeRequired 表示授权码是否必填：创建必填；更新留空表示沿用原值。
func (r emailAccountRequest) authCodeRequired(creating bool) bool {
	return creating && strings.TrimSpace(r.AuthCode) == ""
}

func emailAccountToResponse(acc *model.UserEmailAccount) *EmailAccountResponse {
	return &EmailAccountResponse{
		ID: acc.ID, Name: acc.Name, EmailAddress: acc.EmailAddress, Provider: acc.Provider,
		FromName: acc.FromName, IsDefault: acc.IsDefault,
		SendEnabled: acc.SendEnabled, ReceiveEnabled: acc.ReceiveEnabled,
		HasAuthCode: strings.TrimSpace(acc.AuthCode) != "",
	}
}

func parseEmailAccountID(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(strings.TrimSpace(c.Param("id")), 10, 64)
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return 0, false
	}
	return id, true
}

func ListEmailAccounts(c *gin.Context) {
	userID := config.GetUserId(c)
	accounts, err := emailaccount.NewService().ListAccounts(c.Request.Context(), userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
		return
	}
	items := make([]*EmailAccountResponse, 0, len(accounts))
	for i := range accounts {
		items = append(items, emailAccountToResponse(&accounts[i]))
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(items))
}

func CreateEmailAccount(c *gin.Context) {
	var req emailAccountRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}
	if req.authCodeRequired(true) {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(fmt.Errorf("auth_code is required")))
		return
	}
	acc := &model.UserEmailAccount{
		UserID: config.GetUserId(c), Eid: config.GetEID(c),
		Name: strings.TrimSpace(req.Name), EmailAddress: strings.TrimSpace(req.EmailAddress),
		Provider: req.Provider, FromName: req.FromName,
		SmtpHost: req.SmtpHost, SmtpPort: req.SmtpPort, SmtpUser: req.SmtpUser, SmtpUseTLS: req.SmtpUseTLS,
		ImapHost: req.ImapHost, ImapPort: req.ImapPort, ImapUser: req.ImapUser, ImapUseTLS: req.ImapUseTLS,
		AuthCode: req.AuthCode, IsDefault: req.IsDefault,
		SendEnabled: req.SendEnabled, ReceiveEnabled: req.ReceiveEnabled,
	}
	if err := emailaccount.NewService().CreateAccount(c.Request.Context(), acc); err != nil {
		c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(emailAccountToResponse(acc)))
}

func UpdateEmailAccount(c *gin.Context) {
	accountID, ok := parseEmailAccountID(c)
	if !ok {
		return
	}
	var req emailAccountRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}
	userID := config.GetUserId(c)
	acc := &model.UserEmailAccount{
		ID: accountID,
		Name: strings.TrimSpace(req.Name), EmailAddress: strings.TrimSpace(req.EmailAddress),
		Provider: req.Provider, FromName: req.FromName,
		SmtpHost: req.SmtpHost, SmtpPort: req.SmtpPort, SmtpUser: req.SmtpUser, SmtpUseTLS: req.SmtpUseTLS,
		ImapHost: req.ImapHost, ImapPort: req.ImapPort, ImapUser: req.ImapUser, ImapUseTLS: req.ImapUseTLS,
		AuthCode: req.AuthCode, IsDefault: req.IsDefault,
		SendEnabled: req.SendEnabled, ReceiveEnabled: req.ReceiveEnabled,
	}
	if err := emailaccount.NewService().UpdateAccount(c.Request.Context(), userID, acc); err != nil {
		c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
		return
	}
	acc.UserID = userID
	c.JSON(http.StatusOK, model.Success.ToResponse(emailAccountToResponse(acc)))
}

func DeleteEmailAccount(c *gin.Context) {
	accountID, ok := parseEmailAccountID(c)
	if !ok {
		return
	}
	if err := emailaccount.NewService().DeleteAccount(c.Request.Context(), config.GetUserId(c), accountID); err != nil {
		c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(true))
}

func TestEmailAccountConnection(c *gin.Context) {
	accountID, ok := parseEmailAccountID(c)
	if !ok {
		return
	}
	acc, err := emailaccount.NewService().GetAccount(c.Request.Context(), config.GetUserId(c), accountID)
	if err != nil {
		c.JSON(http.StatusNotFound, model.DBError.ToResponse(err))
		return
	}
	if err := emailaccount.NewService().TestConnection(c.Request.Context(), acc); err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(true))
}
