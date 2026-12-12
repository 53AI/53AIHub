package router

import (
	"github.com/53AI/53AIHub/controller"
	"github.com/53AI/53AIHub/middleware"
	"github.com/53AI/53AIHub/model"
	"github.com/gin-gonic/gin"
)

func registerUserRoutes(apiRouter *gin.RouterGroup) {
	userRoute := apiRouter.Group("/users")
	userRoute.GET("/me", middleware.UserTokenAuth(model.RoleCommonUser), controller.GetCurrentUser)
	userRoute.PUT("/password", middleware.UserTokenAuth(model.RoleCommonUser), controller.UpdateUserPassword)
	userRoute.PATCH("/:id/mobile", middleware.UserTokenAuth(model.RoleCommonUser), controller.UpdateUserMobile)
	userRoute.PATCH("/:id/email", middleware.UserTokenAuth(model.RoleCommonUser), controller.UpdateUserEmail)
	userRoute.PUT("/me", middleware.UserTokenAuth(model.RoleCommonUser), controller.UpdateCurrentUser)
	userRoute.POST("/system_log", middleware.UserTokenAuth(model.RoleCommonUser), controller.CreateSystemLogs)
	userRoute.PUT("/:id/default_subscription", middleware.UserTokenAuth(model.RoleCommonUser), controller.SetUserToDefaultSubscription)

	// Self-service routes and user-owned conversation data remain available to common users.
	userRoute.Use(middleware.UserTokenAuth(model.RoleCommonUser))
	{
		userRoute.GET("/:user_id/agents/:agent_id/messages", controller.GetUserMessages)
		userRoute.GET("/:user_id/conversations", controller.GetUserConversations)
	}

	// User, internal-user and organization management is restricted to enterprise administrators.
	adminUserRoute := apiRouter.Group("/users")
	adminUserRoute.Use(middleware.UserTokenAuth(model.RoleAdminUser))
	{
		adminUserRoute.POST("", controller.EnterpriseAddUser)
		adminUserRoute.GET("", controller.EnterpriseUsers)
		adminUserRoute.DELETE("/:id", controller.DeleteEnterpriseUser)
		adminUserRoute.PUT("/:id", controller.UpdateEnterpriseUser)
		adminUserRoute.PUT("/batch/admin", controller.SetUserAsAdmin)
		adminUserRoute.DELETE("/batch/admin", controller.UnsetUserAsAdmin)
		adminUserRoute.POST("/internal/batch", controller.BatchAddInternalUsers)
		adminUserRoute.PUT("/register/to/internal", controller.RegisterUserToInternal)
		adminUserRoute.GET("/internal", controller.GetInternalUsers)
		adminUserRoute.PATCH("/:id/status", controller.UpdateUserStatus)
		adminUserRoute.PUT("/internal/:id", controller.UpdateInternalUser)
		adminUserRoute.GET("/admin", controller.EnterpriseUsers)
		adminUserRoute.GET("/organization", controller.GetOrganizationUserList)
	}
}
