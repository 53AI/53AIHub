package router

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	jwtutil "github.com/53AI/53AIHub/common/utils/jwt"
	"github.com/53AI/53AIHub/model"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func setupUserRouteAuthorizationTest(t *testing.T) (string, string) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	originalDB := model.DB
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "user_routes_authz.db")), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite db: %v", err)
	}
	if err := db.AutoMigrate(&model.User{}, &model.Agent{}, &model.Conversation{}, &model.Message{}); err != nil {
		t.Fatalf("auto migrate user data: %v", err)
	}
	model.DB = db
	t.Cleanup(func() { model.DB = originalDB })

	t.Setenv("JWT_SECRET", strings.Repeat("user-route-test-secret-", 3))

	createUser := func(userID, eid, role int64, username string) string {
		t.Helper()
		token, err := jwtutil.UserGenerateJWT(userID, eid)
		if err != nil {
			t.Fatalf("generate token for %s: %v", username, err)
		}
		user := &model.User{
			UserID:      userID,
			Eid:         eid,
			Username:    username,
			Nickname:    username,
			Role:        role,
			Status:      model.UserStatusJoined,
			AccessToken: token,
		}
		if err := db.Create(user).Error; err != nil {
			t.Fatalf("create user %s: %v", username, err)
		}
		return token
	}

	commonToken := createUser(9001, 900, model.RoleCommonUser, "common-route-user")
	adminToken := createUser(9002, 900, model.RoleAdminUser, "admin-route-user")
	return commonToken, adminToken
}

func TestUserManagementRoutesRequireAdmin(t *testing.T) {
	commonToken, _ := setupUserRouteAuthorizationTest(t)

	engine := gin.New()
	registerUserRoutes(engine.Group("/api"))

	routes := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/users"},
		{http.MethodPost, "/api/users"},
		{http.MethodGet, "/api/users/admin"},
		{http.MethodPost, "/api/users/internal/batch"},
		{http.MethodPut, "/api/users/register/to/internal"},
		{http.MethodPut, "/api/users/internal/9001"},
		{http.MethodGet, "/api/users/organization"},
		{http.MethodPut, "/api/users/9001"},
		{http.MethodDelete, "/api/users/9001"},
		{http.MethodPatch, "/api/users/9001/status"},
		{http.MethodPut, "/api/users/batch/admin"},
		{http.MethodDelete, "/api/users/batch/admin"},
	}

	for _, route := range routes {
		t.Run(fmt.Sprintf("%s %s", route.method, route.path), func(t *testing.T) {
			request := httptest.NewRequest(route.method, route.path, nil)
			request.Header.Set("Authorization", "Bearer "+commonToken)
			recorder := httptest.NewRecorder()

			engine.ServeHTTP(recorder, request)

			if recorder.Code != http.StatusUnauthorized {
				t.Fatalf("common user accessed admin route %s %s: status=%d body=%s, want 401",
					route.method, route.path, recorder.Code, recorder.Body.String())
			}
		})
	}

	// Internal 0.5.8 allows internal members (not regular common users) to read the directory.
	request := httptest.NewRequest(http.MethodGet, "/api/users/internal", nil)
	request.Header.Set("Authorization", "Bearer "+commonToken)
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("regular common user GET /api/users/internal: status=%d body=%s, want 403",
			recorder.Code, recorder.Body.String())
	}
}

func TestEnterpriseAdminCanReachUserManagementRoutes(t *testing.T) {
	_, adminToken := setupUserRouteAuthorizationTest(t)

	engine := gin.New()
	registerUserRoutes(engine.Group("/api"))

	for _, path := range []string{"/api/users", "/api/users/admin"} {
		request := httptest.NewRequest(http.MethodGet, path, nil)
		request.Header.Set("Authorization", "Bearer "+adminToken)
		recorder := httptest.NewRecorder()

		engine.ServeHTTP(recorder, request)

		if recorder.Code != http.StatusOK {
			t.Fatalf("enterprise admin could not access %s: status=%d body=%s, want 200",
				path, recorder.Code, recorder.Body.String())
		}
	}
}

func TestCommonUserCanReadOwnConversationAndMessages(t *testing.T) {
	commonToken, _ := setupUserRouteAuthorizationTest(t)
	db := model.DB

	agent := &model.Agent{
		AgentID:      300,
		Eid:          900,
		Name:         "route-authz-agent",
		Logo:         "logo",
		Description:  "route authz test agent",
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
	conversation := &model.Conversation{
		Eid:     900,
		UserID:  9001,
		AgentID: agent.AgentID,
		Title:   "own route conversation",
		Status:  model.ConversationStatusActive,
		Model:   "test-model",
	}
	if err := db.Create(conversation).Error; err != nil {
		t.Fatalf("create conversation: %v", err)
	}
	message := &model.Message{
		Eid:            900,
		UserID:         9001,
		AgentID:        agent.AgentID,
		ConversationID: conversation.ConversationID,
		Message:        "own route message",
		Answer:         "own route answer",
	}
	if err := db.Create(message).Error; err != nil {
		t.Fatalf("create message: %v", err)
	}

	engine := gin.New()
	registerUserRoutes(engine.Group("/api"))

	for _, route := range []struct {
		path   string
		secret string
	}{
		{path: "/api/users/9001/conversations?limit=10", secret: "own route conversation"},
		{path: "/api/users/9001/agents/300/messages", secret: "own route message"},
	} {
		request := httptest.NewRequest(http.MethodGet, route.path, nil)
		request.Header.Set("Authorization", "Bearer "+commonToken)
		recorder := httptest.NewRecorder()

		engine.ServeHTTP(recorder, request)

		if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), route.secret) {
			t.Fatalf("common user could not read own route %s: status=%d body=%s",
				route.path, recorder.Code, recorder.Body.String())
		}
	}
}
