package controller

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/53AI/53AIHub/common/session"
	"github.com/53AI/53AIHub/model"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func setupUserScopeAuthorizationTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	gin.SetMode(gin.TestMode)

	originalDB := model.DB
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "user_scope_authorization.db")), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite db: %v", err)
	}
	if err := db.AutoMigrate(
		&model.User{},
		&model.Agent{},
		&model.Conversation{},
		&model.Message{},
		&model.Group{},
		&model.SubscriptionSetting{},
		&model.SystemLog{},
	); err != nil {
		t.Fatalf("auto migrate: %v", err)
	}
	model.DB = db
	t.Cleanup(func() { model.DB = originalDB })
	return db
}

func seedUserScopeAuthorizationUser(t *testing.T, db *gorm.DB, eid, role int64) *model.User {
	t.Helper()
	user := &model.User{
		Eid:         eid,
		Username:    fmt.Sprintf("scope-user-%d-%d-%d", eid, role, time.Now().UnixNano()),
		Nickname:    "scope test user",
		Role:        role,
		GroupId:     777,
		ExpiredTime: 0,
		Status:      model.UserStatusJoined,
	}
	if err := db.Create(user).Error; err != nil {
		t.Fatalf("create user: %v", err)
	}
	return user
}

func userScopeAuthorizationContext(method, path string, params gin.Params, eid, callerID, callerRole int64) (*httptest.ResponseRecorder, *gin.Context) {
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(method, path, nil)
	ctx.Params = params
	ctx.Set(session.ENV_EID, eid)
	ctx.Set(session.SESSION_USER_ID, callerID)
	ctx.Set(session.SESSION_USER_ROLE, callerRole)
	return recorder, ctx
}

func seedUserScopeAuthorizationAgent(t *testing.T, db *gorm.DB, eid int64) int64 {
	t.Helper()
	agent := &model.Agent{
		AgentID:      300,
		Eid:          eid,
		Name:         "scope-test-agent",
		Logo:         "logo",
		Description:  "scope test agent",
		Model:        "test-model",
		Prompt:       "prompt",
		Configs:      "{}",
		Tools:        "[]",
		UseCases:     "[]",
		CustomConfig: "{}",
		Settings:     "{}",
	}
	if err := db.Create(agent).Error; err != nil {
		t.Fatalf("create agent: %v", err)
	}
	return agent.AgentID
}

func seedUserScopeAuthorizationConversation(t *testing.T, db *gorm.DB, eid, userID, agentID int64) *model.Conversation {
	t.Helper()
	conversation := &model.Conversation{
		Eid:     eid,
		UserID:  userID,
		AgentID: agentID,
		Title:   "private conversation title",
		Status:  model.ConversationStatusActive,
		Model:   "test-model",
	}
	if err := db.Create(conversation).Error; err != nil {
		t.Fatalf("create conversation: %v", err)
	}
	return conversation
}

func seedUserScopeAuthorizationMessage(t *testing.T, db *gorm.DB, eid, userID, agentID, conversationID int64) {
	t.Helper()
	message := &model.Message{
		Eid:            eid,
		UserID:         userID,
		AgentID:        agentID,
		ConversationID: conversationID,
		Message:        "private question content",
		Answer:         "private answer content",
	}
	if err := db.Create(message).Error; err != nil {
		t.Fatalf("create message: %v", err)
	}
}

func TestGetUserConversationsEnforcesOwnershipAndTenant(t *testing.T) {
	tests := []struct {
		name          string
		callerRole    int64
		callerIsOwner bool
		sameTenant    bool
		wantStatus    int
		wantSecret    bool
	}{
		{name: "common user cannot read peer", callerRole: model.RoleCommonUser, sameTenant: true, wantStatus: http.StatusForbidden},
		{name: "owner can read own conversations", callerRole: model.RoleCommonUser, callerIsOwner: true, sameTenant: true, wantStatus: http.StatusOK, wantSecret: true},
		{name: "admin can read same tenant", callerRole: model.RoleAdminUser, sameTenant: true, wantStatus: http.StatusOK, wantSecret: true},
		{name: "admin cannot read another tenant", callerRole: model.RoleAdminUser, sameTenant: false, wantStatus: http.StatusForbidden},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := setupUserScopeAuthorizationTestDB(t)
			eid := int64(200 + i)
			caller := seedUserScopeAuthorizationUser(t, db, eid, tt.callerRole)
			target := caller
			if !tt.callerIsOwner {
				targetEID := eid
				if !tt.sameTenant {
					targetEID++
				}
				target = seedUserScopeAuthorizationUser(t, db, targetEID, model.RoleCommonUser)
			}
			agentID := seedUserScopeAuthorizationAgent(t, db, eid)
			seedUserScopeAuthorizationConversation(t, db, target.Eid, target.UserID, agentID)

			recorder, ctx := userScopeAuthorizationContext(
				http.MethodGet,
				fmt.Sprintf("/api/users/%d/conversations?limit=10", target.UserID),
				gin.Params{{Key: "user_id", Value: fmt.Sprint(target.UserID)}},
				eid,
				caller.UserID,
				tt.callerRole,
			)
			GetUserConversations(ctx)

			if recorder.Code != tt.wantStatus {
				t.Fatalf("status=%d body=%s, want %d", recorder.Code, recorder.Body.String(), tt.wantStatus)
			}
			if strings.Contains(recorder.Body.String(), "private conversation title") != tt.wantSecret {
				t.Fatalf("conversation disclosure mismatch: body=%s", recorder.Body.String())
			}
		})
	}
}

func TestGetUserMessagesEnforcesOwnershipAndTenant(t *testing.T) {
	tests := []struct {
		name          string
		callerRole    int64
		callerIsOwner bool
		sameTenant    bool
		wantStatus    int
		wantSecret    bool
	}{
		{name: "common user cannot read peer", callerRole: model.RoleCommonUser, sameTenant: true, wantStatus: http.StatusForbidden},
		{name: "owner can read own messages", callerRole: model.RoleCommonUser, callerIsOwner: true, sameTenant: true, wantStatus: http.StatusOK, wantSecret: true},
		{name: "admin can read same tenant", callerRole: model.RoleAdminUser, sameTenant: true, wantStatus: http.StatusOK, wantSecret: true},
		{name: "admin cannot read another tenant", callerRole: model.RoleAdminUser, sameTenant: false, wantStatus: http.StatusForbidden},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := setupUserScopeAuthorizationTestDB(t)
			eid := int64(300 + i)
			caller := seedUserScopeAuthorizationUser(t, db, eid, tt.callerRole)
			target := caller
			if !tt.callerIsOwner {
				targetEID := eid
				if !tt.sameTenant {
					targetEID++
				}
				target = seedUserScopeAuthorizationUser(t, db, targetEID, model.RoleCommonUser)
			}
			agentID := seedUserScopeAuthorizationAgent(t, db, eid)
			conversation := seedUserScopeAuthorizationConversation(t, db, target.Eid, target.UserID, agentID)
			seedUserScopeAuthorizationMessage(t, db, target.Eid, target.UserID, agentID, conversation.ConversationID)

			recorder, ctx := userScopeAuthorizationContext(
				http.MethodGet,
				fmt.Sprintf("/api/users/%d/agents/%d/messages", target.UserID, agentID),
				gin.Params{
					{Key: "user_id", Value: fmt.Sprint(target.UserID)},
					{Key: "agent_id", Value: fmt.Sprint(agentID)},
				},
				eid,
				caller.UserID,
				tt.callerRole,
			)
			GetUserMessages(ctx)

			if recorder.Code != tt.wantStatus {
				t.Fatalf("status=%d body=%s, want %d", recorder.Code, recorder.Body.String(), tt.wantStatus)
			}
			leaked := strings.Contains(recorder.Body.String(), "private question content") ||
				strings.Contains(recorder.Body.String(), "private answer content")
			if leaked != tt.wantSecret {
				t.Fatalf("message disclosure mismatch: body=%s", recorder.Body.String())
			}
		})
	}
}

func TestSetUserAsAdminRejectsCommonUser(t *testing.T) {
	db := setupUserScopeAuthorizationTestDB(t)
	const eid int64 = 400
	caller := seedUserScopeAuthorizationUser(t, db, eid, model.RoleCommonUser)

	recorder, ctx := userScopeAuthorizationContext(
		http.MethodPut,
		"/api/users/batch/admin",
		nil,
		eid,
		caller.UserID,
		model.RoleCommonUser,
	)
	ctx.Request = httptest.NewRequest(
		http.MethodPut,
		"/api/users/batch/admin",
		strings.NewReader(fmt.Sprintf(`{"user_ids":[%d]}`, caller.UserID)),
	)
	ctx.Request.Header.Set("Content-Type", "application/json")
	SetUserAsAdmin(ctx)

	if recorder.Code != http.StatusForbidden {
		t.Fatalf("common user promoting itself to admin: status=%d body=%s, want 403", recorder.Code, recorder.Body.String())
	}
	var got model.User
	if err := db.Where("user_id = ?", caller.UserID).First(&got).Error; err != nil {
		t.Fatalf("reload caller: %v", err)
	}
	if got.Role != model.RoleCommonUser {
		t.Fatalf("common user role changed to %d, want %d", got.Role, model.RoleCommonUser)
	}
}

func TestSetUserAsAdminDoesNotDowngradeCreator(t *testing.T) {
	db := setupUserScopeAuthorizationTestDB(t)
	const eid int64 = 401
	admin := seedUserScopeAuthorizationUser(t, db, eid, model.RoleAdminUser)
	creator := seedUserScopeAuthorizationUser(t, db, eid, model.RoleCreatorUser)

	recorder, ctx := userScopeAuthorizationContext(
		http.MethodPut,
		"/api/users/batch/admin",
		nil,
		eid,
		admin.UserID,
		model.RoleAdminUser,
	)
	ctx.Request = httptest.NewRequest(
		http.MethodPut,
		"/api/users/batch/admin",
		strings.NewReader(fmt.Sprintf(`{"user_ids":[%d]}`, creator.UserID)),
	)
	ctx.Request.Header.Set("Content-Type", "application/json")
	SetUserAsAdmin(ctx)

	if recorder.Code != http.StatusOK {
		t.Fatalf("admin promotion request status=%d body=%s, want 200", recorder.Code, recorder.Body.String())
	}
	var got model.User
	if err := db.Where("user_id = ?", creator.UserID).First(&got).Error; err != nil {
		t.Fatalf("reload creator: %v", err)
	}
	if got.Role != model.RoleCreatorUser {
		t.Fatalf("creator role changed to %d, want %d", got.Role, model.RoleCreatorUser)
	}
}

func TestSetUserToDefaultSubscriptionRejectsCrossTenantAdmin(t *testing.T) {
	db := setupUserScopeAuthorizationTestDB(t)
	target := seedUserScopeAuthorizationUser(t, db, 402, model.RoleCommonUser)
	target.GroupId = 777
	target.ExpiredTime = 0
	if err := db.Save(target).Error; err != nil {
		t.Fatalf("save target user: %v", err)
	}

	recorder, ctx := userScopeAuthorizationContext(
		http.MethodPut,
		fmt.Sprintf("/api/users/%d/default_subscription", target.UserID),
		gin.Params{{Key: "id", Value: fmt.Sprint(target.UserID)}},
		403,
		999,
		model.RoleAdminUser,
	)
	SetUserToDefaultSubscription(ctx)

	if recorder.Code != http.StatusForbidden {
		t.Fatalf("admin changing another tenant user's subscription: status=%d body=%s, want 403", recorder.Code, recorder.Body.String())
	}
	var got model.User
	if err := db.Where("user_id = ?", target.UserID).First(&got).Error; err != nil {
		t.Fatalf("reload target user: %v", err)
	}
	if got.GroupId != 777 || got.ExpiredTime != 0 {
		t.Fatalf("cross-tenant subscription changed: group_id=%d expired_time=%d", got.GroupId, got.ExpiredTime)
	}
}

func TestUpdateUserMobileRejectsOtherUser(t *testing.T) {
	db := setupUserScopeAuthorizationTestDB(t)
	const eid int64 = 404
	caller := seedUserScopeAuthorizationUser(t, db, eid, model.RoleCommonUser)
	target := seedUserScopeAuthorizationUser(t, db, eid, model.RoleCommonUser)

	recorder, ctx := userScopeAuthorizationContext(
		http.MethodPatch,
		fmt.Sprintf("/api/users/%d/mobile", target.UserID),
		gin.Params{{Key: "id", Value: fmt.Sprint(target.UserID)}},
		eid,
		caller.UserID,
		model.RoleCommonUser,
	)
	UpdateUserMobile(ctx)

	if recorder.Code != http.StatusForbidden {
		t.Fatalf("common user changing another user's mobile: status=%d body=%s, want 403", recorder.Code, recorder.Body.String())
	}
}

func TestUpdateUserEmailRejectsOtherUser(t *testing.T) {
	db := setupUserScopeAuthorizationTestDB(t)
	const eid int64 = 405
	caller := seedUserScopeAuthorizationUser(t, db, eid, model.RoleCommonUser)
	target := seedUserScopeAuthorizationUser(t, db, eid, model.RoleCommonUser)

	recorder, ctx := userScopeAuthorizationContext(
		http.MethodPatch,
		fmt.Sprintf("/api/users/%d/email", target.UserID),
		gin.Params{{Key: "id", Value: fmt.Sprint(target.UserID)}},
		eid,
		caller.UserID,
		model.RoleCommonUser,
	)
	UpdateUserEmail(ctx)

	if recorder.Code != http.StatusForbidden {
		t.Fatalf("common user changing another user's email: status=%d body=%s, want 403", recorder.Code, recorder.Body.String())
	}
}
