package controller

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/53AI/53AIHub/config"
	"github.com/53AI/53AIHub/model"
	"github.com/53AI/53AIHub/service/emailaccount"
	"github.com/gin-gonic/gin"
)

// ListPendingEmailSends 列出当前用户待确认的对外发信。
func ListPendingEmailSends(c *gin.Context) {
	items, err := emailaccount.NewService().ListPendingSends(c.Request.Context(), config.GetUserId(c))
	if err != nil {
		c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(items))
}

// ResolvePendingEmailSend 确认或忽略一条待确认发信；确认时真正发出邮件。
func ResolvePendingEmailSend(c *gin.Context) {
	pendingID := strings.TrimSpace(c.Param("pending_id"))
	decision := strings.TrimSpace(c.PostForm("decision"))
	if decision == "" {
		decision = strings.TrimSpace(c.Query("decision"))
	}
	if pendingID == "" || (decision != "confirmed" && decision != "ignored") {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(errors.New("pending_id and decision(confirmed|ignored) are required")))
		return
	}
	ctx := c.Request.Context()
	svc := emailaccount.NewService()
	userID := config.GetUserId(c)
	pending, err := svc.GetPendingSend(ctx, userID, pendingID)
	if err != nil {
		if errors.Is(err, emailaccount.ErrPendingSendNotFound) {
			c.JSON(http.StatusNotFound, model.ParamError.ToResponse(err))
		} else {
			c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
		}
		return
	}
	// 先真正发送（确认时），成功后再落状态，避免"标记已确认但没发出"。
	if decision == "confirmed" {
		acc, err := svc.GetAccount(ctx, userID, pending.AccountID)
		if err != nil {
			c.JSON(http.StatusNotFound, model.DBError.ToResponse(err))
			return
		}
		if err := svc.Send(ctx, acc, pending.To, pending.Subject, string(pending.Body)); err != nil {
			c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
			return
		}
	}
	if err := svc.ResolvePendingSend(ctx, userID, pendingID, decision); err != nil {
		c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(true))
}

// ListEmailContacts 列出当前用户的联系人。
func ListEmailContacts(c *gin.Context) {
	items, err := emailaccount.NewService().ListContacts(c.Request.Context(), config.GetUserId(c))
	if err != nil {
		c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(items))
}

// AddEmailContact 新增一个联系人。
func AddEmailContact(c *gin.Context) {
	var req struct {
		Email string `json:"email" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}
	if err := emailaccount.NewService().AddContact(c.Request.Context(), config.GetUserId(c), req.Email); err != nil {
		c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(true))
}

// RemoveEmailContact 删除当前用户的一条联系人。
func RemoveEmailContact(c *gin.Context) {
	id, err := strconv.ParseInt(strings.TrimSpace(c.Param("id")), 10, 64)
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(errors.New("invalid contact id")))
		return
	}
	if err := emailaccount.NewService().RemoveContact(c.Request.Context(), config.GetUserId(c), id); err != nil {
		c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(true))
}
