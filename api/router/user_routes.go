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
	// Internal members can read the company directory; management operations remain admin-only.
	userRoute.GET("/internal", middleware.InternalUserDirectoryAuth(), controller.GetInternalUsers)

	// Common users may read only their own conversation data; the handlers enforce ownership.
	userRoute.Use(middleware.UserTokenAuth(model.RoleCommonUser))
	{
		userRoute.GET("/:user_id/agents/:agent_id/messages", controller.GetUserMessages)
		userRoute.GET("/:user_id/conversations", controller.GetUserConversations)
	}

	// Enterprise user and organization management is restricted to enterprise admins.
	adminUserRoute := apiRouter.Group("/users")
	adminUserRoute.Use(middleware.UserTokenAuth(model.RoleAdminUser))
	{
		adminUserRoute.POST("", controller.EnterpriseAddUser)
		adminUserRoute.GET("", controller.EnterpriseUsers)
		adminUserRoute.POST("/internal/batch", controller.BatchAddInternalUsers)
		adminUserRoute.PUT("/register/to/internal", controller.RegisterUserToInternal)
		adminUserRoute.PUT("/internal/:id", controller.UpdateInternalUser)
		adminUserRoute.GET("/admin", controller.EnterpriseUsers)
		adminUserRoute.GET("/organization", controller.GetOrganizationUserList)
		adminUserRoute.PUT("/:id", controller.UpdateEnterpriseUser)
		adminUserRoute.DELETE("/:id", controller.DeleteEnterpriseUser)
		adminUserRoute.PATCH("/:id/status", controller.UpdateUserStatus)
		adminUserRoute.PUT("/batch/admin", controller.SetUserAsAdmin)
		adminUserRoute.DELETE("/batch/admin", controller.UnsetUserAsAdmin)
	}
}
