package controller

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/53AI/53AIHub/model"
	"github.com/gin-gonic/gin"
)

func TestUpdateEnterpriseUserRejectsCrossTenantUser(t *testing.T) {
	db := setupUserScopeAuthorizationTestDB(t)
	target := seedUserScopeAuthorizationUser(t, db, 502, model.RoleCommonUser)
	originalNickname := target.Nickname

	recorder, ctx := userScopeAuthorizationContext(
		http.MethodPut,
		fmt.Sprintf("/api/users/%d", target.UserID),
		gin.Params{{Key: "id", Value: fmt.Sprint(target.UserID)}},
		501,
		900,
		model.RoleAdminUser,
	)
	ctx.Request = httptest.NewRequest(
		http.MethodPut,
		fmt.Sprintf("/api/users/%d", target.UserID),
		strings.NewReader(`{"nickname":"changed by foreign tenant","avatar":"https://example.invalid/avatar.png"}`),
	)
	ctx.Request.Header.Set("Content-Type", "application/json")
	UpdateEnterpriseUser(ctx)

	// Internal 0.5.8 scopes the user lookup by eid, so a foreign-tenant user is 404 (not found) rather than 403.
	if recorder.Code != http.StatusForbidden && recorder.Code != http.StatusNotFound {
		t.Fatalf("admin updating another tenant's user: status=%d body=%s, want 403 or 404", recorder.Code, recorder.Body.String())
	}
	var got model.User
	if err := db.Where("user_id = ?", target.UserID).First(&got).Error; err != nil {
		t.Fatalf("reload target user: %v", err)
	}
	if got.Nickname != originalNickname {
		t.Fatalf("cross-tenant user was modified: nickname=%q, want %q", got.Nickname, originalNickname)
	}
}

func TestDeleteEnterpriseUserRejectsCrossTenantUser(t *testing.T) {
	db := setupUserScopeAuthorizationTestDB(t)
	target := seedUserScopeAuthorizationUser(t, db, 504, model.RoleCommonUser)

	recorder, ctx := userScopeAuthorizationContext(
		http.MethodDelete,
		fmt.Sprintf("/api/users/%d", target.UserID),
		gin.Params{{Key: "id", Value: fmt.Sprint(target.UserID)}},
		503,
		901,
		model.RoleAdminUser,
	)
	DeleteEnterpriseUser(ctx)

	if recorder.Code != http.StatusForbidden {
		t.Fatalf("admin deleting another tenant's user: status=%d body=%s, want 403", recorder.Code, recorder.Body.String())
	}
	var got model.User
	if err := db.Where("user_id = ?", target.UserID).First(&got).Error; err != nil {
		t.Fatalf("cross-tenant user was deleted: %v", err)
	}
}
