package router

import (
	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/common/wsmanager"
	"github.com/53AI/53AIHub/controller"
	"github.com/53AI/53AIHub/controller/relay"
	"github.com/53AI/53AIHub/middleware"
	"github.com/53AI/53AIHub/model"
	"github.com/gin-gonic/gin"
)

func SetApiRouter(router *gin.Engine) {
	apiRouter := router.Group("/api")
	// apiRouter.Use(middleware.CORS())
	apiRouter.Use(middleware.Logger())
	apiRouter.Use(middleware.SlowAPILogger())

	maybeUseSaasEnv(apiRouter)

	// 添加Hashids中间件，统一处理ID编解码
	apiRouter.Use(middleware.HashidsDecoder())  // 路由参数解码
	apiRouter.Use(middleware.RequestDecoder())  // 请求体解码
	apiRouter.Use(middleware.ResponseEncoder()) // 响应数据编码

	// 初始化 RAG 控制器
	ragQAController := controller.NewRAGQAController()

	// 添加版本API路由
	versionRoute := apiRouter.Group("/version")
	{
		versionRoute.GET("", controller.GetVersion)
	}

	// 添加企业信息相关接口
	enterpriseInfoRoute := apiRouter.Group("/enterprise-info")
	enterpriseInfoRoute.Use(middleware.UserTokenAuth(model.RoleAdminUser))
	{
		enterpriseInfoRoute.GET("", controller.GetEnterpriseInfo)
		enterpriseInfoRoute.PUT("", controller.UpdateEnterpriseInfo)
	}

	// 添加公共企业信息相关接口
	publicEnterpriseInfoRoute := apiRouter.Group("/public/enterprise-info")
	{
		publicEnterpriseInfoRoute.GET("", controller.GetPublicEnterpriseInfo)
	}

	envConfigRoute := apiRouter.Group("/env-config")
	{
		envConfigRoute.GET("", controller.GetEnvConfig)
	}

	enterpriseRoute := apiRouter.Group("/enterprises")
	{
		enterpriseRoute.GET("/is_saas", controller.GetIsSaas)
		enterpriseRoute.GET("/homepage", middleware.UserTokenAuth(model.RoleCommonUser), controller.GetHomePage)

		enterpriseRoute.GET("/current", controller.GetCurrentEnterprise)
		enterpriseRoute.PUT("/current", middleware.UserTokenAuth(model.RoleAdminUser), controller.UpdateCurrentEnterprise)

		enterpriseRoute.GET("/:id", middleware.UserTokenAuth(model.RoleAdminUser), controller.GetEnterprise)
		enterpriseRoute.PUT("/:id", middleware.UserTokenAuth(model.RoleAdminUser), controller.UpdateEnterprise)
		enterpriseRoute.PATCH("/:id", middleware.UserTokenAuth(model.RoleAdminUser), controller.UpdateEnterpriseAttribute)
		enterpriseRoute.DELETE("/:id", middleware.UserTokenAuth(model.RoleAdminUser), controller.DeleteEnterprise)
		enterpriseRoute.POST("", middleware.UserTokenAuth(model.RoleAdminUser), controller.CreateEnterprise)
		enterpriseRoute.GET("/banner", middleware.UserTokenAuth(model.RoleAdminUser), controller.GetEnterpriseBanner)
		enterpriseRoute.PUT("/banner", middleware.UserTokenAuth(model.RoleAdminUser), controller.UpdateEnterpriseBanner)
		enterpriseRoute.GET("/template_type", middleware.UserTokenAuth(model.RoleAdminUser), controller.GetEnterpriseTemplateType)
		enterpriseRoute.PUT("/template_type", middleware.UserTokenAuth(model.RoleAdminUser), controller.UpdateEnterpriseTemplateType)

		// 添加获取企业功能限制的路由
		enterpriseRoute.GET("/features", controller.GetEnterpriseFeatureLimits)
	}

	enterpriseConfigRoute := apiRouter.Group("/enterprise-configs")
	{
		enterpriseConfigRoute.GET("", middleware.UserTokenAuth(model.RoleAdminUser), controller.GetEnterpriseConfigTypes)
		enterpriseConfigRoute.GET("/:type", middleware.UserTokenAuth(model.RoleAdminUser), controller.GetEnterpriseConfig)
		enterpriseConfigRoute.GET("/:type/enabled", controller.IsEnterpriseConfigEnabled)
		enterpriseConfigRoute.POST("/:type", middleware.UserTokenAuth(model.RoleAdminUser), controller.SaveEnterpriseConfig)
		enterpriseConfigRoute.PUT("/:type/toggle", middleware.UserTokenAuth(model.RoleAdminUser), controller.ToggleEnterpriseConfig)
	}

	commonRoute := apiRouter.Group("")
	{
		commonRoute.POST("/register", controller.PasswordRegister)
		commonRoute.POST("/init", controller.InitInstallation)
		commonRoute.POST("/login", controller.Login)
		commonRoute.POST("/logout", middleware.UserTokenAuth(model.RoleGuestUser), controller.Logout)
		commonRoute.POST("/sms_login", controller.SmsLogin)
		commonRoute.POST("/app_login", controller.AppLogin)
		commonRoute.POST("/app_logout", middleware.UserTokenAuth(model.RoleGuestUser), controller.AppLogout)
		commonRoute.POST("/check_account", controller.CheckAccountExists)
		commonRoute.POST("/upload", middleware.UserTokenAuth(model.RoleGuestUser), controller.Upload)
		commonRoute.GET("/upload/check", middleware.UserTokenAuth(model.RoleGuestUser), controller.CheckUploadHash)
		commonRoute.GET("/is_init", controller.IsInit)
		commonRoute.GET("/preview/*key", controller.PreviewFile)
		commonRoute.GET("/response_codes", controller.GetAllResponseCodes)
		commonRoute.POST("/reset_password", controller.ResetPassword)
		commonRoute.POST("/auth/sso_login", controller.ApiSSOSSOLogin) // 原有SSO登录接口迁移到非SAAS

		// 将新增的公共接口移动到 commonRoute 组内
		commonRoute.GET("/system/redis-stats", controller.GetRedisPoolStatus)
		commonRoute.GET("/health", controller.HealthCheck)
		commonRoute.GET("/files/:file_id/preview", middleware.FilePreviewAuth(), controller.PreviewRawFileContent)
		commonRoute.GET("/files/:file_id/preview/*filename", middleware.FilePreviewAuth(), controller.PreviewRawFileContent)
		commonRoute.GET("/file-version/:file_body_id", middleware.FilePreviewAuth(), controller.GetFileBodyContent)
		commonRoute.GET("/file-version/:file_body_id/*filename", middleware.FilePreviewAuth(), controller.GetFileBodyContent)
	}

	// 文件预览临时令牌：供 iframe / kkfileview / 下载等无法携带请求头的场景使用
	filePreviewTokenRoute := apiRouter.Group("/files")
	filePreviewTokenRoute.Use(middleware.UserTokenAuth(model.RoleGuestUser))
	{
		filePreviewTokenRoute.POST("/:file_id/preview-token", controller.CreateFilePreviewToken)
	}

	agentH5Route := apiRouter.Group("/agents/h5")
	{
		agentH5Route.POST("/login", controller.AgentH5Login)
		agentH5Route.POST("/info", controller.GetAgentH5Info)
		agentH5Route.DELETE("/token", middleware.UserTokenAuth(model.RoleCommonUser), controller.AgentH5Logout)
		agentH5Route.POST("/fixed-token", middleware.UserTokenAuth(model.RoleAdminUser), controller.CreateAgentH5FixedToken)
		agentH5Route.GET("/fixed-token", middleware.UserTokenAuth(model.RoleAdminUser), controller.GetAgentH5FixedTokenList)
	}

	// Agent OpenAPI 管理端路由
	agentOpenAPIManageRoute := apiRouter.Group("/agents")
	agentOpenAPIManageRoute.Use(middleware.UserTokenAuth(model.RoleAdminUser))
	{
		agentAPIKeyRoute := agentOpenAPIManageRoute.Group("/api/keys")
		{
			agentAPIKeyRoute.POST("", controller.CreateAgentAPIKey)
			agentAPIKeyRoute.GET("", controller.ListAgentAPIKey)
			agentAPIKeyRoute.POST("/:id/rotate", controller.RotateAgentAPIKey)
			agentAPIKeyRoute.DELETE("/:id", controller.RevokeAgentAPIKey)
		}

		agentOpenAPIDocsRoute := agentOpenAPIManageRoute.Group("/openapi")
		{
			agentOpenAPIDocsRoute.GET("/docs-template", controller.GetAgentOpenAPIDocsTemplate)
		}
	}

	// Agent OpenAPI 路由（使用 API Key 认证）
	// 挂在 router 直接（无 /api 前缀），符合 Spec §4.1
	openAPIRoute := router.Group("/openapi/v1")
	openAPIRoute.Use(middleware.CORS())
	openAPIRoute.Use(middleware.Logger())
	openAPIRoute.Use(middleware.HashidsDecoder())
	openAPIRoute.Use(middleware.RequestDecoder())
	openAPIRoute.Use(middleware.ResponseEncoder())
	openAPIRoute.Use(middleware.AgentAPIAuth())
	openAPIRoute.Use(middleware.AgentAPIRateLimit())
	{
		openAPIRoute.POST("/chat/completions", relay.HandleAgentAPIChatCompletions)
		openAPIRoute.POST("/chat/completions/:run_id/cancel", controller.CancelOpenAPIChatCompletion)
		openAPIRoute.GET("/conversations", controller.GetOpenAPIConversations)
		openAPIRoute.POST("/conversations", controller.CreateOpenAPIConversation)
		openAPIRoute.GET("/conversations/:id", controller.GetOpenAPIConversationDetail)
		openAPIRoute.DELETE("/conversations/:id", controller.DeleteOpenAPIConversation)
		openAPIRoute.PATCH("/conversations/:id", controller.UpdateOpenAPIConversation)
		openAPIRoute.POST("/files", controller.UploadOpenAPIFile)
		openAPIRoute.GET("/files/:id", controller.GetOpenAPIFileInfo)
		openAPIRoute.GET("/agent", controller.GetOpenAPIAgentInfo)
		openAPIRoute.GET("/agent/skills", controller.GetOpenAPIAgentSkills)
		openAPIRoute.POST("/messages/:id/rating", controller.RateOpenAPIMessage)
	}

	// Agent API 健康检查（无需认证）
	router.GET("/openapi/v1/health", middleware.CORS(), controller.AgentAPIHealth)

	mySpaceRoute := apiRouter.Group("/my-space")
	mySpaceRoute.Use(middleware.UserTokenAuth(model.RoleCommonUser))
	{
		mySpaceRoute.GET("/context", controller.GetMySpaceContext)
		mySpaceRoute.GET("/ai-generated", controller.GetMySpaceAIGenerated)
		mySpaceRoute.GET("/uploads", controller.GetMySpaceUploads)
		mySpaceRoute.GET("/favorites", controller.GetMySpaceFavorites)
		mySpaceRoute.POST("/favorites/check", controller.CheckFavorites)
		mySpaceRoute.GET("/recently", controller.GetMySpaceRecently)
		mySpaceRoute.GET("/recordings", controller.GetMySpaceRecordings)
		mySpaceRoute.POST("/recordings/folders", controller.CreateMySpaceRecordingFolder)
		mySpaceRoute.POST("/recordings/import", controller.CreateMySpaceRecordingImportBatch)
	}

	// 录音健康检查接口（无需登录）
	apiRouter.GET("/recordings/ffmpeg-health", controller.GetFFmpegHealth)
	apiRouter.GET("/recordings/system-status", controller.GetRecordingSystemStatus)

	// 录音业务接口（需要登录）
	recordingRoute := apiRouter.Group("/recordings")
	recordingRoute.Use(middleware.UserTokenAuth(model.RoleCommonUser))
	{
		recordingRoute.GET("/config", controller.GetRecordingConfigForUser)
		recordingRoute.GET("/insight-perspectives", controller.GetInsightPerspectives)
		recordingRoute.GET("/scenes", controller.GetScenes)
		recordingRoute.GET("/scene-modes", controller.GetSceneModes)
		recordingRoute.GET("/memories/overview", controller.GetRecordingMemoryOverview)
		recordingRoute.GET("/memories/entities", controller.ListRecordingMemoryEntities)
		recordingRoute.GET("/memories/self", controller.GetRecordingSelfIdentity)
		recordingRoute.PUT("/memories/self", controller.SetRecordingSelfIdentity)
		recordingRoute.POST("/memories/entities", controller.CreateRecordingMemoryEntity)
		recordingRoute.GET("/memories/schema", controller.GetRecordingMemoryEntitySchema)
		recordingRoute.POST("/memories/entity-merges", controller.MergeRecordingMemoryEntities)
		recordingRoute.GET("/memories/entities/:entity_id", controller.GetRecordingMemoryEntity)
		recordingRoute.GET("/memories/entities/:entity_id/current-view", controller.GetRecordingCurrentView)
		recordingRoute.GET("/memories/entities/:entity_id/timeline", controller.GetRecordingMemoryTimeline)
		recordingRoute.PATCH("/memories/entities/:entity_id", controller.UpdateRecordingMemoryEntity)
		recordingRoute.DELETE("/memories/entities/:entity_id", controller.DeleteRecordingMemoryEntity)
		recordingRoute.POST("/memories/entities/:entity_id/facts", controller.CreateRecordingMemoryFact)
		recordingRoute.GET("/cognitions/overview", controller.GetRecordingCognitionOverview)
		recordingRoute.GET("/cognitions/core-stats", controller.GetRecordingCognitionCoreStats)
		recordingRoute.GET("/cognition-domains", controller.ListRecordingCognitionDomains)
		recordingRoute.POST("/cognition-domains", controller.CreateRecordingCognitionDomain)
		recordingRoute.PUT("/cognition-domains/:domain_id", controller.UpdateRecordingCognitionDomain)
		recordingRoute.DELETE("/cognition-domains/:domain_id", controller.DeleteRecordingCognitionDomain)
		recordingRoute.POST("/cognition-domains/:domain_id/reset", controller.ResetRecordingCognitionDomain)
		recordingRoute.GET("/cognitions", controller.ListRecordingCognitions)
		recordingRoute.POST("/cognitions", controller.CreateRecordingCognition)
		recordingRoute.POST("/cognitions/import", controller.ImportRecordingCognitions)
		recordingRoute.GET("/cognitions/:cognition_id", controller.GetRecordingCognition)
		recordingRoute.PATCH("/cognitions/:cognition_id", controller.UpdateRecordingCognition)
		recordingRoute.DELETE("/cognitions/:cognition_id", controller.ExpireRecordingCognition)
		recordingRoute.GET("/cognition-candidates", controller.ListRecordingCognitionCandidatesGlobal)
		recordingRoute.POST("/cognition-candidates/:candidate_id/:action", controller.ReviewRecordingCognitionCandidateGlobal)
		recordingRoute.PATCH("/cognition-candidates/:candidate_id", controller.UpdateRecordingCognitionCandidate)
		recordingRoute.POST("", controller.CreateRecordingJob)
		recordingRoute.GET("/active", controller.GetActiveRecordingJob)
		recordingRoute.GET("/:job_id", controller.GetRecordingJob)
		recordingRoute.PATCH("/:job_id/state", controller.UpdateRecordingJobState)
		recordingRoute.POST("/:job_id/heartbeat", controller.HeartbeatRecordingJob)
		recordingRoute.POST("/:job_id/segments", controller.UploadRecordingSegment)
		recordingRoute.GET("/:job_id/segments", controller.GetRecordingSegmentManifest)
		recordingRoute.GET("/:job_id/segments/missing", controller.GetRecordingMissingSegments)
		recordingRoute.POST("/:job_id/finalize", controller.FinalizeRecordingJob)
		recordingRoute.GET("/templates", controller.GetAvailableTemplates)
		recordingRoute.POST("/files/:file_id/templates", controller.UserAddFileTemplate)
		recordingRoute.GET("/files/:file_id/templates", controller.UserGetFileTemplates)
		recordingRoute.GET("/files/:file_id/parse-status", controller.GetFileParseStatus)
		recordingRoute.POST("/files/:file_id/retranscribe", controller.RetranscribeRecordingFile)
		recordingRoute.PATCH("/files/:file_id/insight-perspective", controller.UpdateFileInsightPerspective)
		recordingRoute.POST("/files/:file_id/pipeline", controller.RunRecordingPipeline)
		recordingRoute.GET("/files/:file_id/insight-page", controller.GetFileInsightPage)
		recordingRoute.GET("/files/:file_id/insight-context", controller.GetFileInsightBackground)
		recordingRoute.POST("/files/:file_id/memory-promotions", controller.PromoteFileInsightExternalConstraints)
		recordingRoute.GET("/files/:file_id/cognition-candidates", controller.ListRecordingCognitionCandidates)
		recordingRoute.GET("/files/:file_id/decision-context", controller.GetRecordingDecisionContext)
		recordingRoute.GET("/files/:file_id/memory-v2-evaluation", controller.GetRecordingMemoryV2Evaluation)
		recordingRoute.POST("/files/:file_id/cognition-candidates/:candidate_id/confirm", controller.ReviewRecordingCognitionCandidate)
		recordingRoute.POST("/files/:file_id/cognition-candidates/:candidate_id/conflict", controller.ReviewRecordingCognitionCandidate)
		recordingRoute.POST("/files/:file_id/cognition-candidates/:candidate_id/reject", controller.ReviewRecordingCognitionCandidate)
		recordingRoute.POST("/files/:file_id/cognition-candidates/:candidate_id/ignore", controller.ReviewRecordingCognitionCandidate)
		recordingRoute.POST("/files/:file_id/insight-context/chat", controller.ChatFileInsightWorkshop)
		recordingRoute.POST("/files/:file_id/insights/regenerate", controller.RegenerateInsights)
		recordingRoute.POST("/files/:file_id/action-opportunities/detect", controller.DetectActionOpportunities)
		recordingRoute.POST("/files/:file_id/action-opportunities/preview", controller.PreviewActionOpportunities)
		recordingRoute.GET("/action-opportunities", controller.ListActionOpportunities)
		recordingRoute.GET("/action-opportunities/:opportunity_id", controller.GetActionOpportunity)
		recordingRoute.POST("/action-opportunities/:opportunity_id/plans", controller.CreateActionPlan)
		recordingRoute.GET("/action-plans", controller.ListActionPlans)
		recordingRoute.GET("/action-plans/:plan_id", controller.GetActionPlan)
		recordingRoute.PATCH("/action-plans/:plan_id", controller.UpdateActionPlan)
		recordingRoute.POST("/action-plans/:plan_id/confirm", controller.ConfirmActionPlan)
		recordingRoute.GET("/action-results", controller.ListActionResultAssets)
		recordingRoute.GET("/action-results/:result_asset_id", controller.GetActionResultAsset)
		recordingRoute.GET("/action-runs/:run_id", controller.GetActionRun)
		recordingRoute.GET("/action-runs/:run_id/replay", controller.GetActionRunReplay)
		recordingRoute.GET("/action-runs/:run_id/subscribe", controller.SubscribeActionRun)
		recordingRoute.POST("/action-runs/:run_id/cancel", controller.CancelActionRun)
		recordingRoute.POST("/action-runs/:run_id/retry", controller.RetryActionRun)
		recordingRoute.POST("/action-runs/:run_id/accept", controller.AcceptActionRun)
		recordingRoute.POST("/action-runs/:run_id/refine", controller.RefineActionRun)
		recordingRoute.GET("/action-runs/:run_id/artifacts/:artifact_id/download", controller.DownloadActionArtifact)
		recordingRoute.GET("/action-runs/:run_id/artifacts/:artifact_id/preview", controller.PreviewActionArtifact)
		recordingRoute.POST("/files/:file_id/entities/extract", controller.ReExtractEntities)
		recordingRoute.GET("/files/:file_id/transcription", controller.GetFileTranscription)
		// 上传后自动认人：按转写段号取该段 16k 单声道 PCM，供端侧算声纹向量。
		recordingRoute.GET("/files/:file_id/transcription/segments/:segment_index/audio", controller.GetTranscriptSegmentAudio)
		recordingRoute.GET("/files/:file_id/transcription/export", controller.ExportTranscript)
		recordingRoute.POST("/files/:file_id/transcription/bind-speaker", controller.BindTranscriptSpeaker)
		recordingRoute.GET("/speaker-baselines", controller.ListSpeakerBaselines)
		recordingRoute.POST("/speaker-baselines", controller.CreateSpeakerBaseline)
		recordingRoute.GET("/speaker-baselines/:baseline_id/audio", controller.PlaySpeakerBaselineAudio)
		recordingRoute.DELETE("/speaker-baselines/:baseline_id", controller.DeleteSpeakerBaseline)
		// 声纹库增量同步。刻意用**不含 :baseline_id 的扁平路径**：gin 的
		// radix 树不允许同一位置既有静态段又有参数段（/speaker-baselines/registry
		// 与 /speaker-baselines/:baseline_id/audio 会在注册时 panic）。
		recordingRoute.GET("/speaker-baseline-registry", controller.ListSpeakerBaselineRegistry)
		recordingRoute.POST("/files/:file_id/share", controller.CreateRecordingShareHandler)
		recordingRoute.PUT("/files/:file_id/group", controller.MoveRecordingFileToGroup)
		recordingRoute.GET("/my-queued-count", controller.GetMyQueuedCount)
		recordingRoute.POST("/files/:file_id/summarize", controller.UserFileSummarize)
		recordingRoute.GET("/files/:file_id/summaries", controller.UserGetFileSummaries)
		recordingRoute.GET("/summaries/:summary_id", controller.UserGetFileSummaryDetail)
		recordingRoute.DELETE("/summaries/:summary_id", controller.UserDeleteFileSummary)
		recordingRoute.GET("/devices", controller.GetRecordingDevices)
		recordingRoute.POST("/devices", controller.CreateRecordingDevice)
		recordingRoute.PUT("/devices", controller.PutRecordingDevice)
		recordingRoute.PUT("/devices/:device_id", controller.UpdateRecordingDeviceByID)
		recordingRoute.PUT("/devices/:device_id/active", controller.SetActiveRecordingDevice)
		recordingRoute.DELETE("/devices/:device_id", controller.DeleteRecordingDeviceByID)
		recordingRoute.GET("/devices/:device_type/status", controller.GetRecordingDeviceStatus)
		recordingRoute.GET("/devices/:device_type/recordings", controller.GetRecordingDeviceRecordings)
		recordingRoute.POST("/sync", controller.SyncRecording)
		recordingRoute.POST("/sync-sonicnote", controller.SyncSonicNote)
		recordingRoute.GET("/sync-status", controller.GetRecordingSyncStatus)
	}

	// Action System 主 API。录音前缀保留给旧客户端，跨会话/成果入口统一使用 /actions。
	actionRoute := apiRouter.Group("/actions")
	actionRoute.Use(middleware.UserTokenAuth(model.RoleCommonUser))
	{
		// Unified business-item APIs, one stable opportunity_id for proposal/action/result.
		actionRoute.GET("/items", controller.ListActionItems)
		actionRoute.GET("/items/:item_id", controller.GetActionItem)
		actionRoute.POST("/opportunities/detect", controller.DetectActionOpportunitiesFromSource)
		actionRoute.GET("/opportunities", controller.ListActionOpportunities)
		actionRoute.GET("/opportunities/:opportunity_id", controller.GetActionOpportunity)
		actionRoute.PATCH("/opportunities/:opportunity_id", controller.PatchActionOpportunity)
		actionRoute.DELETE("/opportunities/:opportunity_id", controller.DeleteActionOpportunity)
		actionRoute.POST("/opportunities/:opportunity_id/plans", controller.CreateActionPlan)
		actionRoute.GET("/plans", controller.ListActionPlans)
		actionRoute.GET("/plans/:plan_id", controller.GetActionPlan)
		actionRoute.PATCH("/plans/:plan_id/state", controller.UpdateActionPlanState)
		actionRoute.DELETE("/plans/:plan_id", controller.DeleteActionPlan)
		actionRoute.PATCH("/plans/:plan_id", controller.UpdateActionPlan)
		actionRoute.POST("/plans/:plan_id/confirm", controller.ConfirmActionPlan)
		actionRoute.GET("/results", controller.ListActionResultAssets)
		actionRoute.GET("/results/categories", controller.ListActionResultAssetCategories)
		actionRoute.GET("/results/:result_asset_id", controller.GetActionResultAsset)
		actionRoute.DELETE("/results/:result_asset_id", controller.DeleteActionResultAsset)
		actionRoute.GET("/board", controller.ListActionWorkspace)
		actionRoute.GET("/:action_id", controller.GetAction)
	}

	// 录音管理接口（管理员权限）— 独立前缀避免与用户路由冲突
	recordingAdmin := apiRouter.Group("/admin/recordings")
	recordingAdmin.Use(middleware.UserTokenAuth(model.RoleAdminUser))
	{
		recordingAdmin.GET("/config", controller.GetRecordingConfig)
		recordingAdmin.PUT("/config", controller.UpdateRecordingConfig)
		recordingAdmin.GET("/stats", controller.GetRecordingStats)
		recordingAdmin.GET("", controller.ListAllRecordings)
		recordingAdmin.GET("/templates", controller.ListSummaryTemplates)
		recordingAdmin.POST("/templates", controller.CreateSummaryTemplate)
		recordingAdmin.PUT("/templates/:template_id", controller.UpdateSummaryTemplate)
		recordingAdmin.DELETE("/templates/:template_id", controller.DeleteSummaryTemplate)
		recordingAdmin.POST("/files/:file_id/summarize", controller.AdminCreateFileSummary)
		recordingAdmin.GET("/files/:file_id/summaries", controller.AdminListFileSummaries)
		recordingAdmin.DELETE("/summaries/:summary_id", controller.AdminDeleteFileSummary)
		recordingAdmin.GET("/parsing-count", controller.GetParsingCount)
		recordingAdmin.GET("/queue-depth", controller.GetQueueDepth)
	}

	// 用户级分组接口（普通用户，可扩展至多种 group_type）
	userGroupRoute := apiRouter.Group("/user/groups")
	userGroupRoute.Use(middleware.UserTokenAuth(model.RoleCommonUser))
	{
		userGroupRoute.GET("type/:group_type", controller.ListUserGroups)
		userGroupRoute.POST("type/:group_type", controller.BatchSubmitUserGroups)
		userGroupRoute.GET("/:group_id", controller.GetUserGroup)
		userGroupRoute.POST("", controller.CreateUserGroup)
		userGroupRoute.PUT("/:group_id", controller.UpdateUserGroup)
		userGroupRoute.DELETE("/:group_id", controller.DeleteUserGroup)
	}

	emailRoute := apiRouter.Group("/email")
	{
		emailRoute.POST("/send_verification", controller.SendVerificationEmail)
		emailRoute.POST("/send_test", middleware.UserTokenAuth(model.RoleAdminUser), controller.SendTestEmail)
	}

	smsRoute := apiRouter.Group("/sms")
	{
		smsRoute.POST("/sendcode", controller.SendSMSCode)
		smsRoute.GET("/verify", controller.VerifySMSCode)
		smsRoute.GET("/status", controller.GetSMSStatus)
		smsRoute.GET("/captcha", controller.GetCaptcha)
		smsRoute.GET("/security", middleware.UserTokenAuth(model.RoleAdminUser), controller.GetSMSSecurityStatus)
		smsRoute.GET("/analytics", middleware.UserTokenAuth(model.RoleAdminUser), controller.GetSMSAnalytics)
	}

	apiRouter.GET("/captcha", controller.GetCaptcha)

	registerUserRoutes(apiRouter)

	groupRoute := apiRouter.Group("/groups")
	groupRoute.GET("type/current/:group_type", controller.GetGroups)
	groupRoute.POST("/prompt", middleware.UserTokenAuth(model.RoleCommonUser), controller.CreateGroup)
	groupRoute.GET("type/:group_type", middleware.UserTokenAuth(model.RoleCommonUser), controller.GetGroups)
	groupRoute.Use(middleware.UserTokenAuth(model.RoleAdminUser))
	{
		groupRoute.POST("", controller.CreateGroup)
		groupRoute.GET("/:id", controller.GetGroup)
		groupRoute.PUT("/:id", controller.UpdateGroup)
		groupRoute.DELETE("/:id", controller.DeleteGroup)
		groupRoute.POST("type/:group_type", controller.BatchSubmitGroups)
		groupRoute.POST("/:id/agents", controller.AddAgentsToGroup)
		groupRoute.DELETE("/:id/agents", controller.RemoveAgentsFromGroup)
		groupRoute.GET("/:id/agents", controller.GetGroupAgents)
		groupRoute.POST("/:id/resources", controller.AddResourcesToGroup)
		groupRoute.DELETE("/:id/resources", controller.RemoveResourcesFromGroup)
		groupRoute.GET("/:id/resources", controller.GetGroupResources)
		groupRoute.DELETE("/:id/users", controller.RemoveUsersFromGroup)
		groupRoute.GET("/:id/users", controller.GetGroupUsers)
		groupRoute.POST("/:id/users/batch", controller.BatchAddUsersToGroup)
	}

	// 技能库探索列表 - 无需登录，但已登录时返回绑定状态
	apiRouter.GET("/skill-library/explore", middleware.OptionalUserTokenAuth(), controller.GetSkillExploreList)

	skillLibraryRoute := apiRouter.Group("/skill-library")
	skillLibraryRoute.Use(middleware.UserTokenAuth(model.RoleCommonUser))
	{
		skillLibraryRoute.GET("/:id", controller.GetSkillDetail)
		skillLibraryRoute.GET("/:id/env-vars", controller.GetMySkillEnvVars)
		skillLibraryRoute.POST("/:id/env-vars", controller.CreateMySkillEnvVar)
		skillLibraryRoute.PUT("/:id/env-vars/:env_var_id", controller.UpdateMySkillEnvVar)
		skillLibraryRoute.DELETE("/:id/env-vars/:env_var_id", controller.DeleteMySkillEnvVar)
		skillLibraryRoute.PUT("/:id/env-vars/batch", controller.BatchUpdateMySkillEnvVars)
		skillLibraryRoute.GET("/:id/skill-md", controller.GetSkillMD)
		skillLibraryRoute.GET("/:id/download", controller.DownloadSkillZip)
	}

	agentSkillRoute := apiRouter.Group("/agent")
	agentSkillRoute.Use(middleware.UserTokenAuth(model.RoleCommonUser))
	{
		agentSkillRoute.GET("/:agent_id/skills", controller.ListAgentSkills)
		agentSkillRoute.POST("/:agent_id/skills", controller.AddAgentSkill)
		agentSkillRoute.DELETE("/:agent_id/skills/:binding_id", controller.DeleteAgentSkill)
	}

	adminSkillLibraryRoute := apiRouter.Group("/admin/skill-library")
	adminSkillLibraryRoute.Use(middleware.UserTokenAuth(model.RoleAdminUser))
	{
		adminSkillLibraryRoute.POST("/import", controller.AdminImportSkillLibrary)
		adminSkillLibraryRoute.POST("/import/force", controller.AdminForceImportSkillLibrary)
		adminSkillLibraryRoute.GET("/import/jobs/:id", controller.AdminGetSkillLibraryImportJob)
		adminSkillLibraryRoute.POST("/reload", controller.AdminReloadSkillManager)
		adminSkillLibraryRoute.GET("/list", controller.AdminListSkillLibraries)
		adminSkillLibraryRoute.GET("/:id", controller.AdminGetSkillLibrary)
		adminSkillLibraryRoute.GET("/:id/access", controller.AdminCheckSkillLibraryAccess)
		adminSkillLibraryRoute.PUT("/:id", controller.AdminUpdateSkillLibrary)
		adminSkillLibraryRoute.PATCH("/:id/status", controller.AdminUpdateSkillLibraryStatus)
		adminSkillLibraryRoute.POST("/:id/publish", controller.AdminPublishSkillLibrary)
		adminSkillLibraryRoute.DELETE("/:id", controller.AdminDeleteSkillLibrary)
		adminSkillLibraryRoute.POST("/:id/ai-generate", controller.AdminGenerateSkillLibraryContent)
		adminSkillLibraryRoute.GET("/:id/files", controller.GetSkillFileTree)
		adminSkillLibraryRoute.PUT("/:id/files", controller.UpdateSkillFiles)
		adminSkillLibraryRoute.GET("/:id/files/*path", controller.GetSkillFileContent)
		adminSkillLibraryRoute.GET("/:id/files-preview/*path", controller.PreviewSkillFile)
		adminSkillLibraryRoute.GET("/:id/env-vars", controller.AdminListSkillEnvVars)
		adminSkillLibraryRoute.POST("/:id/env-vars", controller.AdminCreateSkillEnvVar)
		adminSkillLibraryRoute.PUT("/:id/env-vars/:env_var_id", controller.AdminUpdateSkillEnvVar)
		adminSkillLibraryRoute.DELETE("/:id/env-vars/:env_var_id", controller.AdminDeleteSkillEnvVar)
		adminSkillLibraryRoute.PUT("/:id/env-vars/batch", controller.AdminBatchUpdateSkillEnvVars)
	}

	adminAgentSkillRoute := apiRouter.Group("/admin/agent")
	adminAgentSkillRoute.Use(middleware.UserTokenAuth(model.RoleAdminUser))
	{
		adminAgentSkillRoute.GET("/:agent_id/skills/builtin", controller.ListAgentBuiltinSkills)
		adminAgentSkillRoute.POST("/:agent_id/skills/builtin", controller.AddAgentBuiltinSkill)
		adminAgentSkillRoute.DELETE("/:agent_id/skills/builtin/:binding_id", controller.DeleteAgentBuiltinSkill)
	}

	aiLinkRoute := apiRouter.Group("/ai_links")
	aiLinkRoute.GET("/current", controller.GetCurrentSiteAILinks)
	aiLinkRoute.GET("/default", controller.GetDefaultAILinks)
	aiLinkRoute.GET("/:id", middleware.UserTokenAuth(model.RoleCommonUser), controller.GetAILink)
	aiLinkRoute.Use(middleware.UserTokenAuth(model.RoleAdminUser))
	{
		aiLinkRoute.POST("", controller.CreateAILink)
		aiLinkRoute.GET("", controller.GetAILinks)
		aiLinkRoute.PUT("/:id", controller.UpdateAILink)
		aiLinkRoute.DELETE("/:id", controller.DeleteAILink)
		aiLinkRoute.POST("/batch/sort", controller.BatchSortAILinks)
	}

	settingRoute := apiRouter.Group("/settings")
	{
		settingRoute.POST("", middleware.UserTokenAuth(model.RoleGuestUser), controller.CreateSetting)
		settingRoute.GET("/:id", middleware.UserTokenAuth(model.RoleGuestUser), controller.GetSetting)
		settingRoute.PUT("/:id", middleware.UserTokenAuth(model.RoleGuestUser), controller.UpdateSetting)
		settingRoute.DELETE("/:id", middleware.UserTokenAuth(model.RoleGuestUser), controller.DeleteSetting)
		settingRoute.GET("", middleware.UserTokenAuth(model.RoleAdminUser), controller.GetSettings)
		settingRoute.GET("/group/:group_name", controller.GetSettingsByGroup)
		settingRoute.GET("/key/:key", middleware.RequireSettingKeyAuth(), controller.GetSettingByKey)                                // 白名单 key（password_security_policy）免登录，其余需登录
		settingRoute.GET("/key/public/:key", controller.GetPublicSettingByKey)                                                       // 免登录读取企业公开设置（白名单：password_security_policy）
		settingRoute.POST("/default_links", middleware.UserTokenAuth(model.RoleGuestUser), controller.BatchUpdateDefaultPromptLinks) // 批量更新默认提示词链接
		settingRoute.GET("/default_links", middleware.UserTokenAuth(model.RoleGuestUser), controller.GetDefaultPromptLinks)          // 获取默认提示词链接
		settingRoute.GET("/by-key", middleware.UserTokenAuth(model.RoleGuestUser), controller.GetSettingsByKey)                      // 获取默认提示词链接
	}

	platformSettingRoute := apiRouter.Group("/platform-settings")
	// platformSettingRoute.Use(middleware.UserTokenAuth(model.RoleAdminUser))
	{
		platformSettingRoute.POST("", middleware.UserTokenAuth(model.RoleAdminUser), controller.CreatePlatformSetting)
		platformSettingRoute.GET("", middleware.UserTokenAuth(model.RoleCommonUser), controller.GetPlatformSettings)
		platformSettingRoute.GET("/default-metas", middleware.UserTokenAuth(model.RoleCommonUser), controller.GetDefaultPlatformSettings)
		platformSettingRoute.GET("/:id", middleware.UserTokenAuth(model.RoleCommonUser), controller.GetPlatformSetting)
		platformSettingRoute.PUT("/:id", middleware.UserTokenAuth(model.RoleAdminUser), controller.UpdatePlatformSetting)
		platformSettingRoute.DELETE("/:id", middleware.UserTokenAuth(model.RoleAdminUser), controller.DeletePlatformSetting)
		platformSettingRoute.POST("/:id/test-bochaai-search", middleware.UserTokenAuth(model.RoleAdminUser), controller.TestBochaAISearch) // 添加测试博查AI搜索功能接口
		platformSettingRoute.POST("/:id/toggle", middleware.UserTokenAuth(model.RoleAdminUser), controller.TogglePlatformSettingStatus)    // 添加切换状态接口
		platformSettingRoute.GET("/health", middleware.UserTokenAuth(model.RoleAdminUser), controller.GetPlatformSettingsHealth)           // 企业解析器健康检查
	}

	// WPS状态检查接口（所有登录用户可访问）
	platformSettingPublicRoute := apiRouter.Group("/platform-settings")
	platformSettingPublicRoute.GET("/wps/status", middleware.UserTokenAuth(model.RoleCommonUser), controller.CheckWPSIntegrationStatus)

	channelGroup := apiRouter.Group("/channels")
	channelGroup.GET("", middleware.UserTokenAuth(model.RoleGuestUser), controller.GetChannels)
	channelGroup.GET("/public", middleware.UserTokenAuth(model.RoleGuestUser), controller.GetChannelsForFrontend) // 为前端提供安全的通道信息，不含敏感信息
	channelGroup.Use(middleware.UserTokenAuth(model.RoleAdminUser))
	{
		channelGroup.POST("", controller.CreateChannel)
		channelGroup.GET("/:channel_id", controller.GetChannel)
		channelGroup.PUT("/:channel_id", controller.UpdateChannel)
		channelGroup.DELETE("/:channel_id", controller.DeleteChannel)
		channelGroup.GET("/test/:channel_id", controller.TestChannel)
		channelGroup.POST("/test/voice/:channel_id", controller.TestVoiceChannel)
		channelGroup.GET("/models", controller.ListAllModels)
		channelGroup.GET("/km/models", controller.GetKmModels)
	}

	agentGroup := apiRouter.Group("/agents")
	agentGroup.GET("/available", controller.GetAvailableAgents)
	agentGroup.Use(middleware.UserTokenAuth(model.RoleGuestUser))
	{
		agentGroup.GET("/current", controller.GetCurrentAgents)
		agentGroup.POST("", controller.CreateAgent)
		agentGroup.GET("", controller.GetAgents)
		agentGroup.GET("/group", controller.GetAgentsByGroup)
		agentGroup.GET("/:agent_id", controller.GetAgent)
		agentGroup.PUT("/:agent_id", controller.UpdateAgent)
		agentGroup.POST("/:agent_id/reset-secret", controller.ResetEnterpriseAgentSecret)
		agentGroup.DELETE("/:agent_id", controller.DeleteAgent)
		agentGroup.GET("/:agent_id/messages", controller.GetMessagesByUserAndAgent)
		agentGroup.PATCH("/:agent_id/status", controller.UpdateAgentStatus)
		agentGroup.GET("/internal_users", controller.GetInternalUserAgents)
		agentGroup.GET("/:agent_id/conversations", controller.GetAgentConversations)
		agentGroup.GET("/:agent_id/models", controller.GetAgentModels)
		agentGroup.POST("/:agent_id/models", controller.CreateAgentModel)
		agentGroup.PUT("/:agent_id/models/:model_id", controller.UpdateAgentModel)
		agentGroup.DELETE("/:agent_id/models/:model_id", controller.DeleteAgentModel)
		agentGroup.POST("/models/batch", controller.BatchCreateAgentModels)
	}

	personalAgentGroup := apiRouter.Group("/my/agents")
	personalAgentGroup.Use(middleware.UserTokenAuth(model.RoleCommonUser))
	{
		personalAgentGroup.GET("", controller.GetAgents)
		personalAgentGroup.POST("", controller.CreatePersonalAgent)
		personalAgentGroup.GET("/:agent_id", controller.GetAgent)
		personalAgentGroup.PUT("/:agent_id", controller.UpdateAgent)
		personalAgentGroup.DELETE("/:agent_id", controller.DeleteAgent)
		personalAgentGroup.POST("/:agent_id/reset-secret", controller.ResetPersonalAgentSecret)

		// Agent 记忆（MEMORY.md）
		personalAgentGroup.GET("/:agent_id/memory-list", controller.GetAgentMemoryList)
		personalAgentGroup.GET("/:agent_id/memory", controller.GetAgentMemory)
		personalAgentGroup.PUT("/:agent_id/memory", controller.UpdateAgentMemory)
		personalAgentGroup.POST("/:agent_id/memory/compress", controller.CompressAgentMemory)
		personalAgentGroup.POST("/:agent_id/memory/items", controller.AppendAgentMemoryItem)
		personalAgentGroup.DELETE("/:agent_id/memory/items/:index", controller.DeleteAgentMemoryItem)

		// Agent 工具教训（TOOLS.md）
		personalAgentGroup.GET("/:agent_id/tool-lessons", controller.GetAgentToolLessons)
		personalAgentGroup.PUT("/:agent_id/tool-lessons", controller.UpdateAgentToolLessons)
		personalAgentGroup.POST("/:agent_id/tool-lessons/append", controller.AppendAgentToolLesson)
		personalAgentGroup.DELETE("/:agent_id/tool-lessons/:index", controller.DeleteAgentToolLessonItem)
	}

	// 用户快捷 Agent 列表
	agentShortcutGroup := apiRouter.Group("/my/agent-shortcuts")
	agentShortcutGroup.Use(middleware.UserTokenAuth(model.RoleCommonUser))
	{
		agentShortcutGroup.POST("", controller.CreateUserAgentShortcut)
		agentShortcutGroup.GET("", controller.GetUserAgentShortcuts)
		agentShortcutGroup.GET("/ids", controller.GetUserAgentShortcutIDs)
		agentShortcutGroup.DELETE("/:agent_id", controller.DeleteUserAgentShortcut)
		agentShortcutGroup.PATCH("/:agent_id/pin", controller.UpdateUserAgentShortcutPin)
	}

	// 用户全局记忆
	myMemoryGroup := apiRouter.Group("/my/memory")
	myMemoryGroup.Use(middleware.UserTokenAuth(model.RoleCommonUser))
	{
		myMemoryGroup.GET("", controller.GetMyMemory)
		myMemoryGroup.PUT("", controller.UpdateMyMemory)
		myMemoryGroup.POST("/merge", controller.MergeMyMemory)
		myMemoryGroup.POST("/import", controller.ImportMyMemory)
		myMemoryGroup.DELETE("/smart-memory/:index", controller.DeleteSmartMemoryItem)
		myMemoryGroup.DELETE("/custom-memory/:index", controller.DeleteCustomMemoryItem)
	}

	// 资源范围（通用，不绑定具体资源类型）
	resourceScopeGroup := apiRouter.Group("/resource-scopes")
	resourceScopeGroup.Use(middleware.UserTokenAuth(model.RoleCommonUser))
	logger.SysDebugf("resource-scopes group registered with required_role=%d", model.RoleCommonUser)
	{
		resourceScopeGroup.GET("", controller.GetResourceScopes)
		resourceScopeGroup.PUT("", controller.ReplaceResourceScopes)
		resourceScopeGroup.GET("/check", controller.CheckResourceScopeAccess)
	}
	conversationGroup := apiRouter.Group("/conversations")
	conversationGroup.Use(middleware.UserTokenAuth(model.RoleGuestUser))
	{
		conversationGroup.POST("", controller.CreateConversation)
		conversationGroup.GET("", controller.GetConversations)
		conversationGroup.GET("/:conversation_id", controller.GetConversation)
		conversationGroup.GET("/:conversation_id/latest-run", controller.GetLatestConversationRun)
		conversationGroup.GET("/:conversation_id/agent-runs", controller.GetConversationAgentRuns)
		conversationGroup.PUT("/:conversation_id", controller.UpdateConversation)
		conversationGroup.DELETE("/:conversation_id", controller.DeleteConversation)
		//conversationGroup.POST("/:conversation_id/messages", controller.CreateMessage)
		conversationGroup.GET("/:conversation_id/messages", controller.GetMessagesByConversation)
	}

	agentRunGroup := apiRouter.Group("/agent-runs")
	agentRunGroup.Use(middleware.UserTokenAuth(model.RoleGuestUser))
	{
		agentRunGroup.GET("/:run_id", controller.GetAgentRun)
		agentRunGroup.GET("/:run_id/events", controller.GetAgentRunEvents)
		agentRunGroup.GET("/:run_id/replay", controller.GetAgentRunReplay)
		agentRunGroup.GET("/:run_id/subscribe", controller.SubscribeAgentRunEvents)
		agentRunGroup.POST("/:run_id/cancel", controller.CancelAgentRun)
	}

	// 二号总裁持续研究任务
	researchGroup := apiRouter.Group("/research")
	researchGroup.Use(middleware.UserTokenAuth(model.RoleCommonUser))
	{
		researchGroup.GET("/tasks", controller.ListResearchTasks)
		researchGroup.POST("/tasks", controller.CreateResearchTask)
		researchGroup.GET("/tasks/:task_key", controller.GetResearchTask)
		researchGroup.PATCH("/tasks/:task_key", controller.UpdateResearchTask)
		researchGroup.POST("/tasks/:task_key/pause", controller.PauseResearchTask)
		researchGroup.POST("/tasks/:task_key/resume", controller.ResumeResearchTask)
		researchGroup.POST("/tasks/:task_key/complete", controller.CompleteResearchTask)
		researchGroup.POST("/tasks/:task_key/delete", controller.DeleteResearchTask)
		researchGroup.POST("/tasks/:task_key/archive", controller.ArchiveResearchTask)
		researchGroup.POST("/tasks/:task_key/run", controller.RunResearchTaskNow)
		researchGroup.GET("/tasks/:task_key/runs", controller.ListResearchTaskRuns)
		researchGroup.GET("/runs/:run_key", controller.GetResearchRun)
		researchGroup.GET("/reports/:report_key", controller.GetResearchReport)
		researchGroup.GET("/pending-actions", controller.ListPendingResearchActions)
		researchGroup.POST("/pending-actions/:action_id/confirm", controller.ConfirmResearchPendingAction)
		researchGroup.POST("/pending-actions/:action_id/ignore", controller.IgnoreResearchPendingAction)
		// 1:1 入向 Webhook 管理 + 出向工具（TK-0138）。
		researchGroup.GET("/inbound-webhooks", controller.ListInboundWebhooks)
		researchGroup.POST("/inbound-webhooks", controller.CreateInboundWebhook)
		researchGroup.POST("/inbound-webhooks/:id/bind", controller.BindInboundWebhook)
		researchGroup.POST("/inbound-webhooks/:id/reset-token", controller.ResetInboundHookToken)
		researchGroup.DELETE("/inbound-webhooks/:id", controller.DeleteInboundWebhook)
		researchGroup.GET("/outbound-tools", controller.ListOutboundTools)
		researchGroup.POST("/outbound-tools", controller.CreateOutboundTool)
		researchGroup.DELETE("/outbound-tools/:id", controller.DeleteOutboundTool)
		researchGroup.POST("/outbound-tools/:id/test", controller.TestOutboundTool)
	}

	// Personal email accounts (user-scoped, not enterprise-scoped).
	emailAccountsGroup := apiRouter.Group("/email-accounts")
	emailAccountsGroup.Use(middleware.UserTokenAuth(model.RoleCommonUser))
	{
		emailAccountsGroup.GET("", controller.ListEmailAccounts)
		emailAccountsGroup.POST("", controller.CreateEmailAccount)
		emailAccountsGroup.PUT("/:id", controller.UpdateEmailAccount)
		emailAccountsGroup.DELETE("/:id", controller.DeleteEmailAccount)
		emailAccountsGroup.POST("/:id/test", controller.TestEmailAccountConnection)
		emailAccountsGroup.GET("/pending-sends", controller.ListPendingEmailSends)
		emailAccountsGroup.POST("/pending-sends/:pending_id/resolve", controller.ResolvePendingEmailSend)
		emailAccountsGroup.GET("/contacts", controller.ListEmailContacts)
		emailAccountsGroup.POST("/contacts", controller.AddEmailContact)
		emailAccountsGroup.DELETE("/contacts/:id", controller.RemoveEmailContact)
	}

	// Messages routes
	messagesGroup := apiRouter.Group("/messages")
	messagesGroup.Use(middleware.UserTokenAuth(model.RoleGuestUser))
	{
		messagesGroup.GET("/:id", controller.GetMessageByID)
		messagesGroup.GET("/list", controller.GetMessagesList)
		messagesGroup.GET("/:id/files", controller.GetMessageAIUploadFiles)
		messagesGroup.DELETE("/:id", controller.DeleteMessageByID)
	}

	// AI upload files download route
	uploadFilesRoute := apiRouter.Group("/upload-files")
	uploadFilesRoute.Use(middleware.UserTokenAuth(model.RoleGuestUser))
	{
		uploadFilesRoute.GET("/:id/download", controller.DownloadAIUploadFile)
	}
	// Signed AI upload file download (no login required, token verified in handler)
	apiRouter.GET("/upload-files/:id/download/:filename", controller.DownloadAIUploadFile)

	// Message stats routes
	messageStatsGroup := apiRouter.Group("/message_stats")
	messageStatsGroup.Use(middleware.UserTokenAuth(model.RoleGuestUser))
	{
		messageStatsGroup.GET("/sum", controller.GetMessageStatsSum)
	}

	knowledgeMapStatsGroup := apiRouter.Group("/knowledge_map_stats")
	knowledgeMapStatsGroup.Use(middleware.UserTokenAuth(model.RoleGuestUser))
	{
		knowledgeMapStatsGroup.GET("/sum", controller.GetKnowledgeMapStatsSum)
	}

	subscription := apiRouter.Group("/subscriptions")
	{
		subscription.GET("/settings", controller.GetSubscriptionList)
		subscription.
			POST("/batch", middleware.UserTokenAuth(model.RoleAdminUser), controller.BatchSubscriptionOperation)
	}

	providerRouter := apiRouter.Group("/providers")
	providerRouter.Use(middleware.UserTokenAuth(model.RoleAdminUser))
	{
		providerRouter.POST("", controller.CreateProvider)
		providerRouter.GET("", controller.GetProviders)
		providerRouter.PUT("/:id", controller.UpdateProvider)
		providerRouter.DELETE("/:id", controller.DeleteProvider)
	}

	callbackRouter := apiRouter.Group("/callback")
	{
		callbackRouter.GET("/cozecn/auth/:eid", controller.CozeCallBack)
		callbackRouter.GET("/cozecom/auth/:eid", controller.CozeCallBack)
	}

	cozeRouter := apiRouter.Group("/coze")
	cozeRouter.Use(middleware.UserTokenAuth(model.RoleAdminUser))
	{
		cozeRouter.GET("/workspaces", controller.GetCozeAllWorkspaces)
		cozeRouter.GET("/workspaces/:workspace_id/bots", controller.GetCozeAllBots)
	}

	tencentRouter := apiRouter.Group("/tencent")
	tencentRouter.Use(middleware.UserTokenAuth(model.RoleAdminUser))
	{
		tencentRouter.GET("/apps", controller.GetTencentAllApps)
		tencentRouter.GET("/apps/:app_id", controller.GetTencentAppDetail)
	}

	AppBuilderRouter := apiRouter.Group("/appbuilder")
	AppBuilderRouter.Use(middleware.UserTokenAuth(model.RoleAdminUser))
	{
		AppBuilderRouter.GET("/bots", controller.GetAppBuilderAllBots)
	}

	ai53Router := apiRouter.Group("/53ai")
	ai53Router.Use(middleware.UserTokenAuth(model.RoleAdminUser))
	{
		ai53Router.GET("/bots", controller.Get53AIAllBots)
		ai53Router.GET("/workflows", controller.Get53AIAllWorkflows)
		ai53Router.GET("/parameters/:botId", controller.Get53AIAppParameters)
	}

	openclawWSRouter := apiRouter.Group("/v1/openclaw/ws")
	{
		openclawWSRouter.GET("/connect", wsmanager.HandleOpenClawWS)
	}

	openclawPluginRouter := apiRouter.Group("/v1/openclaw")
	{
		openclawPluginRouter.POST("/artifacts", controller.UploadOpenClawArtifact)
		openclawPluginRouter.GET("/skills/:skill_id/package", controller.DownloadOpenClawSkillPackage)
	}

	openclawRouter := apiRouter.Group("/openclaw/agents/:agent_id")
	openclawRouter.Use(middleware.UserTokenAuth(model.RoleCommonUser))
	{
		openclawRouter.GET("/conversations", controller.GetOpenClawConversations)
		openclawRouter.GET("/conversations/current", controller.GetOpenClawCurrentConversation)
		openclawRouter.GET("/conversations/:openclaw_session_id/messages", controller.GetOpenClawConversationMessages)
		openclawRouter.GET("/conversations/:openclaw_session_id/events", controller.GetOpenClawConversationEvents)
		openclawRouter.GET("/conversations/:openclaw_session_id/snapshot", controller.GetOpenClawConversationSnapshot)
		openclawRouter.POST("/conversations/:openclaw_session_id/control", controller.ControlOpenClawConversation)
		openclawRouter.GET("/status", controller.GetOpenClawStatus)
		openclawRouter.GET("/config", controller.GetOpenClawConfig)
		openclawRouter.GET("/skills", controller.GetOpenClawSkills)
		openclawRouter.POST("/skills/:skill_id/ensure", controller.EnsureOpenClawSkill)
		openclawRouter.GET("/artifacts/:artifact_id/preview", controller.PreviewOpenClawArtifact)
		openclawRouter.GET("/artifacts/:artifact_id/download", controller.DownloadOpenClawArtifact)
		openclawRouter.GET("/cron-tasks", controller.GetOpenClawCronTasks)
	}

	// bot-gateway 接入：
	// - Webhook（公开，HMAC 验签）：在引擎级注册，绕过 RequestDecoder 等改写 body 的中间件，
	//   确保 HMAC 签名基于 bot-gateway 推送的原始字节校验。
	// - 管理接口（admin）：挂 /api 组，复用 Hashids/ResponseEncoder/UserTokenAuth。
	router.POST("/api/bot-gateway/webhook", middleware.Logger(), controller.BotGatewayWebhook)
	router.POST("/api/research-inbound/webhook", middleware.Logger(), controller.ResearchInboundWebhook)
	// 1:1 专属入向 Webhook（公开端点，靠 X-Webhook-Token 精确鉴权 + 指纹头防回流）
	router.POST("/api/research/webhooks/in/:hook_key", middleware.Logger(), controller.ResearchInboundHookTrigger)

	// 前端错误上报（公开，可选 token）：在引擎级注册，绕过 RequestDecoder/ResponseEncoder，
	// 避免改写 body 与二次包装响应；有 token 解析用户，匿名/失效 token 照常接收。
	router.POST("/api/client-errors", middleware.Logger(), middleware.OptionalUserTokenAuth(), controller.ClientErrors)
	botGatewayManageRoute := apiRouter.Group("/bot-gateway")
	botGatewayManageRoute.Use(middleware.UserTokenAuth(model.RoleAdminUser))
	{
		botGatewayManageRoute.POST("/binds", controller.BotGatewayCreateBinding)
		botGatewayManageRoute.GET("/binds", controller.BotGatewayListBindings)
		botGatewayManageRoute.GET("/binds/:id/callback-url", controller.BotGatewayBindingCallbackURL)
		botGatewayManageRoute.DELETE("/binds/:id", controller.BotGatewayDeleteBinding)
		botGatewayManageRoute.PATCH("/binds/:id", controller.BotGatewayUpdateBinding)
		botGatewayManageRoute.GET("/bots", controller.BotGatewayListBots)
		botGatewayManageRoute.POST("/contacts/detail", controller.BotGatewayContactDetails)
		botGatewayManageRoute.GET("/bots/:bot_id/detail", controller.BotGatewayBotDetail)
		botGatewayManageRoute.GET("/bots/:bot_id/online", controller.BotGatewayBotOnline)
		botGatewayManageRoute.POST("/login/qrcode", controller.BotGatewayLoginQR)
		botGatewayManageRoute.GET("/login/regions", controller.BotGatewayLoginRegions)
		botGatewayManageRoute.POST("/login/poll", controller.BotGatewayLoginPoll)
		botGatewayManageRoute.POST("/login/verify", controller.BotGatewayLoginVerify)
		botGatewayManageRoute.POST("/login/logout", controller.BotGatewayLoginLogout)
	}

	apiV1Router := router.Group("/v1")
	apiV1Router.Use(middleware.CORS())
	apiV1Router.Use(middleware.Logger())
	apiV1Router.Use(middleware.HashidsDecoder()) // 路由参数解码
	apiV1Router.Use(middleware.RequestDecoder()) // 请求体解码
	apiV1Router.Use(middleware.RelayTokenAuth())
	{
		apiV1Router.POST("/chat/completions", relay.Relay)
		apiV1Router.POST("/workflow/run", relay.WorkflowRun)
		apiV1Router.POST("/rerank", controller.Rerank)
		apiV1Router.POST("/audio/transcriptions", relay.RelayAudio)
		apiV1Router.POST("/audio/translations", relay.RelayAudio)
		apiV1Router.POST("/audio/speech", relay.RelayAudio)
	}

	feedback := apiRouter.Group("/feedback")
	{
		feedback.GET("/config", middleware.UserTokenAuth(model.RoleGuestUser), controller.GetFeedbackConfig)
		feedback.POST("/config", middleware.UserTokenAuth(model.RoleAdminUser), controller.CreateFeedbackConfig)

		feedback.POST("", middleware.UserTokenAuth(model.RoleGuestUser), controller.CreateFeedback)
		feedback.GET("", middleware.UserTokenAuth(model.RoleGuestUser), controller.GetFeedbackByMessageAndUser)
		feedback.PUT("/:id", middleware.UserTokenAuth(model.RoleGuestUser), controller.UpdateFeedback)
		feedback.DELETE("/:id", middleware.UserTokenAuth(model.RoleGuestUser), controller.DeleteFeedback)
		feedback.GET("/stats", middleware.UserTokenAuth(model.RoleGuestUser), controller.GetFeedbackStats)
	}

	// 管理员反馈路由
	adminFeedback := apiRouter.Group("/admin/feedback")
	adminFeedback.Use(middleware.UserTokenAuth(model.RoleAdminUser))
	{
		adminFeedback.GET("", controller.GetFeedbackList)
		adminFeedback.GET("/stats", controller.GetFeedbackStats)
	}

	// 异步导出任务路由：问答数据(data) / 反馈数据(feedback)
	// 路由层 guest 门禁；两种类型均需管理员，校验在 CreateExportTask handler 内执行；:id/download 需放在 /:id 前。
	exportGroup := apiRouter.Group("/export/tasks")
	exportGroup.Use(middleware.UserTokenAuth(model.RoleGuestUser))
	{
		// 限流只针对创建任务（写操作）；GET 轮询任务状态约 2s/次，若挂全组会被 429 误伤
		exportGroup.POST("", middleware.ExportRateLimit(), controller.CreateExportTask)
		exportGroup.GET("", controller.ListExportTasks)
		exportGroup.GET("/:id/download", controller.DownloadExportTask)
		exportGroup.GET("/:id", controller.GetExportTask)
	}

	paySettingRouter := apiRouter.Group("/pay_settings")
	paySettingRouter.GET("/type/:type", controller.GetPaySettingByType)
	{
		paySettingRouter.GET("", middleware.UserTokenAuth(model.RoleGuestUser), controller.GetPaySettings)
		paySettingRouter.GET("/:id", middleware.UserTokenAuth(model.RoleGuestUser), controller.GetPaySetting)
		paySettingRouter.POST("", middleware.UserTokenAuth(model.RoleAdminUser), controller.CreatePaySetting)
		// paySettingRouter.PUT("/:id", controller.UpdatePaySetting)
		paySettingRouter.DELETE("/:id", middleware.UserTokenAuth(model.RoleAdminUser), controller.DeletePaySetting)
		paySettingRouter.PATCH("/:id/config", middleware.UserTokenAuth(model.RoleAdminUser), controller.UpdatePayConfig)
		paySettingRouter.PATCH("/:id/status", middleware.UserTokenAuth(model.RoleAdminUser), controller.UpdatePayStatus)
	}

	orderRouter := apiRouter.Group("/orders")
	{
		orderRouter.POST("", middleware.UserTokenAuth(model.RoleCommonUser), controller.CreateOrder)
		orderRouter.PUT("/:id/manual", middleware.UserTokenAuth(model.RoleAdminUser), controller.UpdateManualTransferOrder)
		orderRouter.GET("", middleware.UserTokenAuth(model.RoleCommonUser), controller.GetOrders)
		orderRouter.GET("/me", middleware.UserTokenAuth(model.RoleCommonUser), controller.GetOrders)
		orderRouter.GET("/:id", middleware.UserTokenAuth(model.RoleAdminUser), controller.GetOrder)
		orderRouter.PATCH("/:id/status", middleware.UserTokenAuth(model.RoleAdminUser), controller.UpdateOrderStatus) // Only manual transfers can be marked as paid
		orderRouter.DELETE("/:id", middleware.UserTokenAuth(model.RoleAdminUser), controller.DeleteOrder)             // Only manual transfers can be deleted, but paid ones cannot be deleted
		orderRouter.GET("/status/:order_id", middleware.UserTokenAuth(model.RoleCommonUser), controller.QueryOrderStatus)
		orderRouter.POST("/:id/confirm", middleware.UserTokenAuth(model.RoleCommonUser), controller.ConfirmManualPayment)
		orderRouter.GET("/user", middleware.UserTokenAuth(model.RoleAdminUser), controller.GetUserOrders)
		orderRouter.POST("/:id/close", middleware.UserTokenAuth(model.RoleCommonUser), controller.CloseOrder)
		orderRouter.GET("/trade/:order_id", middleware.UserTokenAuth(model.RoleAdminUser), controller.QueryTradeOrder)
		orderRouter.POST("/trade/:order_id/refund", middleware.UserTokenAuth(model.RoleAdminUser), controller.RefunTradeOrder)
	}

	paymentRouter := apiRouter.Group("/payment")
	{
		paymentRouter.GET("/available", controller.GetAvailablePayTypes)
		// Payment notification routes
		paymentRouter.POST("/wechat/notify/:id", controller.WechatPayNotify)
		paymentRouter.POST("/alipay/notify/:id", controller.AlipayNotify)
	}

	// 同步进度相关路由组
	syncProgressRouter := apiRouter.Group("/sync-progress")
	syncProgressRouter.Use(middleware.UserTokenAuth(model.RoleAdminUser))
	{
		syncProgressRouter.GET("/:from", controller.GetSyncProgress)           // 获取指定来源的同步进度
		syncProgressRouter.GET("/:from/all", controller.GetSyncProgressByFrom) // 获取指定来源的所有企业同步进度
		syncProgressRouter.GET("", controller.GetAllSyncProgress)              // 获取所有来源的所有同步进度
	}

	// Department routes
	departmentGroup := apiRouter.Group("/departments")
	departmentGroup.Use(middleware.UserTokenAuth(model.RoleCommonUser))
	{
		departmentGroup.POST("", controller.CreateDepartment)
		departmentGroup.GET("", controller.GetDepartments)
		departmentGroup.GET("/:did", controller.GetDepartment)
		departmentGroup.PUT("/:did", controller.UpdateDepartment)
		departmentGroup.DELETE("/:did", controller.DeleteDepartment)
		departmentGroup.GET("/children/:pdid", controller.GetChildDepartments)
		departmentGroup.GET("/tree", controller.GetDepartmentTree)
		departmentGroup.POST("/sync/:from", controller.SyncOrganization)
		departmentGroup.POST("/bind-member", controller.DepartmentBindMember)
		departmentGroup.DELETE("/bind-member", controller.DepartmentUnbindMember)
	}

	promptGroup := apiRouter.Group("/prompts")
	{
		promptGroup.GET("", controller.GetPrompts)
		promptGroup.GET("/admin", middleware.UserTokenAuth(model.RoleAdminUser), controller.GetPrompts)
		promptGroup.POST("/system", middleware.UserTokenAuth(model.RoleAdminUser), controller.CreatePrompt)
		promptGroup.POST("/personal", middleware.UserTokenAuth(model.RoleCommonUser), controller.CreatePrompt)
		promptGroup.GET("/:pid", controller.GetPrompt)
		promptGroup.PUT("/:pid", middleware.UserTokenAuth(model.RoleCommonUser), controller.UpdatePrompt)
		promptGroup.DELETE("/:pid", middleware.UserTokenAuth(model.RoleCommonUser), controller.DeletePrompt)
		promptGroup.PATCH("/:pid/like", middleware.UserTokenAuth(model.RoleCommonUser), controller.UpdatePromptLike)
		promptGroup.GET("/:pid/groups", middleware.UserTokenAuth(model.RoleCommonUser), controller.GetPromptGroups)
		promptGroup.PATCH("/:pid/status", middleware.UserTokenAuth(model.RoleCommonUser), controller.UpdatePromptStatus)
	}

	navigationRoute := apiRouter.Group("/navigations")
	navigationRoute.GET("", controller.GetNavigations)
	navigationRoute.GET("/icons", controller.GetNavigationIcons)
	navigationRoute.POST("/init", controller.InitSystemNavigation)
	navigationRoute.Use(middleware.UserTokenAuth(model.RoleAdminUser))
	{
		navigationRoute.GET("/:nav_id", controller.GetNavigation)
		navigationRoute.POST("", controller.CreateNavigation)
		navigationRoute.PUT("/:nav_id", controller.UpdateNavigation)
		navigationRoute.DELETE("/:nav_id", controller.DeleteNavigation)
		navigationRoute.PATCH("/:nav_id/status", controller.UpdateNavigationStatus)
		navigationRoute.POST("/sort", controller.SortNavigations)
		navigationRoute.POST("/:nav_id/content", controller.CreateNavigationContent)
		navigationRoute.GET("/:nav_id/content", controller.GetNavigationContent)
	}

	systemLogRouter := apiRouter.Group("/system_logs")
	apiRouter.GET("/system_logs/file_logs/ui", controller.GetFileLogsUI)
	apiRouter.GET("/system_logs/file_logs/search", middleware.FileLogViewerAuth(), controller.SearchFileLogs)
	apiRouter.POST("/system_logs/file_logs/archive", middleware.FileLogViewerAuth(), controller.ArchiveFileLogs)
	apiRouter.GET("/system_logs/slow_logs/ui", controller.GetSlowLogsUI)
	apiRouter.GET("/system_logs/slow_logs", middleware.FileLogViewerAuth(), controller.GetSlowLogs)
	apiRouter.POST("/system_logs/slow_logs/:id/resolve", middleware.FileLogViewerAuth(), controller.ResolveSlowLog)
	apiRouter.POST("/system_logs/slow_logs/:id/ignore", middleware.FileLogViewerAuth(), controller.IgnoreSlowLog)
	apiRouter.GET("/system_logs/vectorize/ui", controller.GetVectorizeUI)
	apiRouter.GET("/system_logs/vectorize/stats", controller.GetVectorizeStats)
	apiRouter.GET("/system_logs/wiki_generation/ui", controller.GetWikiGenerationUI)
	apiRouter.GET("/system_logs/wiki_generation/stats", middleware.FileLogViewerAuth(), controller.GetWikiGenerationStats)
	apiRouter.GET("/system_logs/wiki_generation/files", middleware.FileLogViewerAuth(), controller.GetWikiGenerationFiles)
	apiRouter.GET("/system_logs/wiki_generation/files/:file_id", middleware.FileLogViewerAuth(), controller.GetWikiGenerationFileTrace)
	apiRouter.GET("/system_logs/chat_debug/ui", controller.GetChatDebugUI)
	apiRouter.GET("/system_logs/chat_debug/traces", middleware.FileLogViewerAuth(), controller.GetChatDebugTraces)
	apiRouter.GET("/system_logs/chat_debug/traces/:request_id", middleware.FileLogViewerAuth(), controller.GetChatDebugTraceDetail)
	apiRouter.POST("/system_logs/chat_debug/traces/:request_id/share", middleware.FileLogViewerAuth(), controller.CreateChatDebugTraceShare)
	apiRouter.GET("/system_logs/chat_debug/shared", controller.GetChatDebugSharedTrace)
	apiRouter.GET("/system_logs/api_trace/ui", controller.GetAPITraceUI)
	apiRouter.GET("/system_logs/api_trace/debug_flags", middleware.FileLogViewerAuth(), controller.GetAPITraceDebugFlags)
	apiRouter.GET("/system_logs/recording_insight_debug/ui", controller.GetRecordingInsightDebugUI)
	apiRouter.GET("/system_logs/recording_insight_debug/traces", middleware.FileLogViewerAuth(), controller.GetRecordingInsightDebugTraces)
	apiRouter.GET("/system_logs/recording_insight_debug/traces/:request_id", middleware.FileLogViewerAuth(), controller.GetRecordingInsightDebugTraceDetail)
	systemLogRouter.Use(middleware.UserTokenAuth(model.RoleAdminUser))
	{
		systemLogRouter.GET("/modules", controller.GetModules)
		systemLogRouter.GET("/actions", controller.GetActions)
		systemLogRouter.GET("", controller.GetSystemLogs)
	}

	maxKB := apiRouter.Group("/maxkb")
	{
		maxKB.GET("/application/profile", middleware.UserTokenAuth(model.RoleAdminUser), controller.GetMaxKBApplicationProfile)
	}

	difyRouter := apiRouter.Group("/dify")
	difyRouter.Use(middleware.UserTokenAuth(model.RoleAdminUser))
	{
		difyRouter.GET("/info/:channelId", controller.GetDifyAppInfo)
		difyRouter.GET("/parameters/:channelId", controller.GetDifyAppParameters)
	}

	sharesAuth := apiRouter.Group("/shares")
	sharesAuth.Use(middleware.UserTokenAuth(model.RoleGuestUser))
	{
		sharesAuth.POST("", controller.CreateShare)
	}

	sharesPublic := apiRouter.Group("/shares")
	{
		sharesPublic.GET("/:share_id", controller.GetShare)
	}

	// 录音分享公开访问（无需登录）
	apiRouter.GET("/recordings/shared/:share_id", controller.GetSharedRecording)

	// 空间管理路由
	spaceRoute := apiRouter.Group("/spaces")
	spaceRoute.Use(middleware.UserTokenAuth(model.RoleCommonUser))
	{
		spaceRoute.POST("", controller.CreateSpace)
		spaceRoute.GET("", controller.GetSpaces)
		spaceRoute.GET("/:space_id", controller.GetSpace)
		spaceRoute.PUT("/:space_id", controller.UpdateSpace)
		spaceRoute.DELETE("/:space_id", controller.DeleteSpace)
		spaceRoute.POST("/sort", controller.BatchUpdateSpaceSort)
		// 空间图谱管线配置（开关 + 知识库范围）
		spaceRoute.GET("/:space_id/knowledge-graph", controller.GetSpaceKnowledgeGraphConfig)
		spaceRoute.PUT("/:space_id/knowledge-graph", controller.UpdateSpaceKnowledgeGraphConfig)
		spaceRoute.GET("/:space_id/wiki-knowledge-graph", controller.GetSpaceWikiKnowledgeGraphConfig)
		spaceRoute.PUT("/:space_id/wiki-knowledge-graph", controller.UpdateSpaceWikiKnowledgeGraphConfig)
	}
	graphProgressController := controller.NewGraphProgressController(model.DB)
	graphProgressRoute := spaceRoute.Group("/:space_id/graph")
	{
		graphProgressRoute.GET("/progress", graphProgressController.ListProgress)
		graphProgressRoute.GET("/progress/:file_id", graphProgressController.GetProgress)
	}
	spaceWikiController := controller.NewWikiSpaceController(model.DB)
	spaceWikiCategoryController := controller.NewWikiCategoryController(model.DB)
	spaceWikiRoute := spaceRoute.Group("/:space_id/wiki")
	{
		spaceWikiRoute.GET("/categories/style-presets", spaceWikiCategoryController.ListStylePresets)
		spaceWikiRoute.GET("/categories/target-types", spaceWikiCategoryController.ListWikiCategoryTargetTypes)
		spaceWikiRoute.POST("/category-drafts", spaceWikiCategoryController.GenerateDraft)
		spaceWikiRoute.GET("/categories", spaceWikiCategoryController.List)
		spaceWikiRoute.POST("/categories", spaceWikiCategoryController.Create)
		spaceWikiRoute.GET("/categories/:category_id", spaceWikiCategoryController.Get)
		spaceWikiRoute.PUT("/categories/:category_id", spaceWikiCategoryController.Update)
		spaceWikiRoute.DELETE("/categories/:category_id", spaceWikiCategoryController.Delete)
		spaceWikiRoute.GET("/pages", spaceWikiController.ListPages)
		spaceWikiRoute.GET("/pages/*slug", spaceWikiController.GetPage)
		spaceWikiRoute.GET("/index", spaceWikiController.GetIndex)
		spaceWikiRoute.GET("/graph", spaceWikiController.GetGraph)
		spaceWikiRoute.GET("/logs", spaceWikiController.ListLogs)
		spaceWikiRoute.GET("/health", spaceWikiController.GetHealth)
		spaceWikiRoute.GET("/stats", spaceWikiController.GetStats)
		spaceWikiRoute.GET("/progress", spaceWikiController.ListProgress)
		spaceWikiRoute.GET("/progress/:file_id", spaceWikiController.GetProgress)
	}

	// 通用权限管理路由
	permissionRoute := apiRouter.Group("/permissions")
	permissionRoute.Use(middleware.UserTokenAuth(model.RoleCommonUser))
	{
		permissionRoute.GET("", controller.GetPermissions)
		permissionRoute.GET("/detail", controller.GetDetailPermissions)
		permissionRoute.GET("/my", controller.GetMyPermissions)
		permissionRoute.POST("/my/batch", controller.GetMyPermissionsBatch)
		permissionRoute.POST("/:resource_type/:resource_id", controller.CreatePermissions)
		permissionRoute.PUT("/:permission_id", controller.UpdatePermission)
		permissionRoute.DELETE("/:permission_id", controller.DeletePermission)
	}

	// 知识库管理路由
	libraryRoute := apiRouter.Group("/libraries")
	libraryRoute.Use(middleware.UserTokenAuth(model.RoleCommonUser))
	{
		libraryRoute.POST("", controller.CreateLibrary)
		libraryRoute.GET("", controller.GetLibraries)
		libraryRoute.GET("/recently", controller.GetRecentlyLLibraries)
		libraryRoute.GET("/search", controller.SearchLibrariesByName) // 搜索全部知识库根据名字
		libraryRoute.GET("/:library_id", controller.GetLibrary)
		libraryRoute.GET("/:library_id/capabilities", controller.GetLibraryCapabilities)
		libraryRoute.PUT("/:library_id", controller.UpdateLibrary)
		libraryRoute.DELETE("/:library_id", controller.DeleteLibrary)
		libraryRoute.POST("/sort", controller.BatchUpdateLibrarySort)
		libraryRoute.PUT("/:library_id/pin", controller.UpdateLibraryPin) // 置顶/取消置顶（仅空间管理员）
		// 知识库查询历史管理
		libraryRoute.GET("/:library_id/queries", controller.GetLibraryQueries) // 获取知识库的查询历史

		// 知识库搜索接口
		libraryRoute.POST("/:library_id/search", controller.LibrarySearch) // 在指定知识库中进行搜索
	}

	// 容量管控路由
	storageRoute := apiRouter.Group("/storage")
	storageRoute.Use(middleware.UserTokenAuth(model.RoleCommonUser))
	{
		storageRoute.GET("/overview", controller.GetStorageOverview)
		storageRoute.GET("/libraries", controller.GetStorageLibraries)
		storageRoute.GET("/temp-files", controller.GetTempChatFiles)
		storageRoute.GET("/libraries/:library_id", controller.GetStorageLibrary)
		storageRoute.GET("/libraries/:library_id/trend", controller.GetStorageLibraryTrend)
		storageRoute.GET("/trend", controller.GetStorageTrend)
		storageRoute.GET("/rules", controller.GetStorageRules)
		storageRoute.POST("/rules", controller.CreateStorageRule)
		storageRoute.PUT("/rules/:id", controller.UpdateStorageRule)
		storageRoute.DELETE("/rules/:id", controller.DeleteStorageRule)
		storageRoute.POST("/snapshot", controller.CreateStorageSnapshot)
	}

	wikiController := controller.NewWikiPageController(model.DB)
	wikiRoute := libraryRoute.Group("/:library_id/wiki")
	{
		wikiRoute.GET("/pages", wikiController.ListPages)
		wikiRoute.GET("/versions/*slug", wikiController.ListVersionsOrGetVersion)
		wikiRoute.GET("/pages/*slug", wikiController.GetPage)
		wikiRoute.GET("/index", wikiController.GetIndex)
		wikiRoute.GET("/graph", wikiController.GetGraph)
		wikiRoute.GET("/logs", wikiController.ListLogs)
		wikiRoute.GET("/health", wikiController.GetHealth)
		wikiRoute.GET("/progress", wikiController.ListProgress)
		wikiRoute.GET("/progress/:file_id", wikiController.GetProgress)
		wikiRoute.POST("/rebuild", wikiController.Rebuild)
		wikiRoute.POST("/pages", wikiController.CreatePage)
		wikiRoute.PUT("/pages/*slug", wikiController.UpdatePage)
		wikiRoute.POST("/pages/rename", wikiController.RenamePage)
		wikiRoute.POST("/pages/move", wikiController.MovePage)
		wikiRoute.POST("/pages/archive", wikiController.ArchivePage)
		wikiRoute.DELETE("/pages/*slug", wikiController.DeletePage)
	}

	// 独立 Wiki 页面路由（无需知识库路径层级）
	wikiStandaloneCategoryRoute := apiRouter.Group("/wiki/categories")
	wikiStandaloneCategoryRoute.Use(middleware.UserTokenAuth(model.RoleCommonUser))
	{
		wikiStandaloneCategoryRoute.GET("", spaceWikiCategoryController.ListVisible)
	}
	wikiStandaloneRoute := apiRouter.Group("/wiki/pages")
	wikiStandaloneRoute.Use(middleware.UserTokenAuth(model.RoleCommonUser))
	{
		wikiStandaloneRoute.GET("", wikiController.ListPagesStandalone)   // ?library_id=xxx 可选
		wikiStandaloneRoute.POST("", wikiController.CreatePageStandalone) // library_id 在 body
		wikiStandaloneRoute.GET("/:page_id", wikiController.GetPageByID)
		wikiStandaloneRoute.GET("/:page_id/versions", wikiController.ListVersionsByID)
		wikiStandaloneRoute.GET("/:page_id/versions/:version_no", wikiController.GetVersionByID)
		wikiStandaloneRoute.POST("/:page_id/versions/:version_no/publish", wikiController.PublishVersion)
		wikiStandaloneRoute.POST("/:page_id/vectorize", wikiController.VectorizePage)
		wikiStandaloneRoute.PUT("/:page_id/versions/:version_no/version-tag", wikiController.UpdateVersionTag)
		wikiStandaloneRoute.PUT("/:page_id", wikiController.UpdatePageByID)
		wikiStandaloneRoute.POST("/:page_id/rename", wikiController.RenamePageByID)
		wikiStandaloneRoute.POST("/:page_id/move", wikiController.MovePageByID)
		wikiStandaloneRoute.POST("/:page_id/archive", wikiController.ArchivePageByID)
		wikiStandaloneRoute.DELETE("/:page_id", wikiController.DeletePageByID)
	}
	wikiQueueRoute := apiRouter.Group("/wiki/queue")
	wikiQueueRoute.Use(middleware.UserTokenAuth(model.RoleCommonUser))
	{
		wikiQueueRoute.GET("/status", controller.NewWikiQueueStatusController(model.DB).GetStatus)
		wikiRetryQueueController := controller.NewWikiRetryQueueController(model.DB)
		wikiQueueRoute.GET("/tasks", wikiRetryQueueController.ListTasks)
		wikiQueueRoute.POST("/retry", wikiRetryQueueController.RetryTasks)
		wikiDocumentQueueController := controller.NewWikiDocumentQueueController(model.DB)
		wikiQueueRoute.GET("/documents", wikiDocumentQueueController.ListDocuments)
		wikiQueueRoute.GET("/documents/count", wikiDocumentQueueController.CountDocuments)
		wikiQueueRoute.GET("/documents/:file_id/pages", wikiDocumentQueueController.ListPages)
	}
	vectorizationTaskRoute := apiRouter.Group("/wiki/vectorization-tasks")
	vectorizationTaskRoute.Use(middleware.UserTokenAuth(model.RoleCommonUser))
	{
		vectorizationTaskRoute.GET("/:task_id", wikiController.GetVectorizationTask)
	}

	// 数据清理相关接口
	cleanupRoute := apiRouter.Group("/cleanup")
	cleanupRoute.Use(middleware.UserTokenAuth(model.RoleCommonUser))
	{
		cleanupRoute.GET("/stats", controller.GetCleanupStats)
		cleanupRoute.POST("/orphaned", controller.CleanupOrphanedData)
		cleanupRoute.POST("/file/:file_id", controller.CleanupFileData)
		cleanupRoute.GET("/file/:file_id/stats", controller.GetFileDeletionStatsAPI)
		cleanupRoute.POST("/entity-vectors/repair", controller.RepairEntityVectorsByEID)
	}

	fileRoute := apiRouter.Group("/files")
	fileRoute.Use(middleware.UserTokenAuth(model.RoleCommonUser))
	{
		fileRoute.POST("", controller.CreateFile)
		fileRoute.GET("", controller.GetFileList)
		fileRoute.GET("/children", controller.GetFileChildrenList)
		fileRoute.GET("/all", controller.GetAllFileList)
		fileRoute.GET("/all/stats", controller.GetRagFileRunStats)
		fileRoute.GET("/status", controller.GetFileStatusSnapshots) // 轮询专用：库内文件状态轻量快照
		fileRoute.GET("/ids", controller.GetFileIDList)             // 跨页全选/批量：只回 id 清单
		fileRoute.GET("/corpus", controller.GetCorpusFileList)      // 语料视图：服务端筛选+分页
		fileRoute.GET("/:file_id", controller.GetFile)
		fileRoute.PUT("/:file_id/raw", controller.UpdateRawFileContent)
		fileRoute.GET("/:file_id/parent-exists", controller.ParentExists)
		fileRoute.GET("/recently", controller.GetRecentlyFileList)
		fileRoute.GET("/recently-updated", controller.GetRecentlyUpdatedFileList)
		fileRoute.POST("/sort", controller.BatchUpdateSort)
		fileRoute.PUT("/rename", controller.RenameFile)
		fileRoute.PUT("/:file_id/generated-content", controller.UpdateFileGeneratedContent)
		fileRoute.PUT("/:file_id/index-status", controller.UpdateFileIndexingStatus)
		fileRoute.DELETE("/:file_id", controller.DeleteFile)

		// 文件统计接口
		fileRoute.GET("/stats", controller.GetFileStats)
		fileRoute.GET("/libraries/:library_id/stats", controller.GetFileStats)

		// 文件名搜索接口 - 整合到搜索子路由组中
		searchFileRoute := fileRoute.Group("/search")
		{
			searchFileRoute.GET("/by-name", controller.FileNameSearch)
			searchFileRoute.POST("/by-name", controller.FileNameSearch)
			searchFileRoute.GET("/autocomplete", controller.FileNameAutoComplete)
		}

		// 回收站与恢复接口
		fileRoute.GET("/recycle-bin", controller.ListRecycleBin)
		fileRoute.POST("/:file_id/restore", controller.RestoreFile)
		// 恢复文件解析接口
		fileRoute.POST("/:file_id/recover-chunking", controller.RecoverFileChunking)

		// 管理员彻底删除接口
		fileRoute.DELETE("/:file_id/hard-delete", controller.HardDeleteFile)

		// 新的删除相关接口
		fileRoute.GET("/:file_id/deletion-preview", controller.GetFileDeletionPreview)
		fileRoute.DELETE("/:file_id/delete-async", controller.DeleteFileAsync)

		// 文件编辑锁接口
		fileRoute.POST(":file_id/edit-lock", controller.FileEditLock)

		// 生成问题和简介接口
		fileRoute.POST("/:file_id/generate-questions-and-summary", controller.GenerateQuestionsAndSummary)

		// 知识地图生成接口
		fileRoute.POST("/:file_id/generate-knowledge-map", controller.GenerateKnowledgeMap)
		fileRoute.POST("/:file_id/knowledge-map/record-query", controller.RecordKnowledgeMapQuery)

		// 实体关联接口
		fileRoute.GET("/:file_id/entities", controller.GetFileEntities)
		fileRoute.POST("/:file_id/entities", controller.AddEntityToFile)
		fileRoute.DELETE("/:file_id/entities", controller.RemoveEntityFromFile)

		// 图谱数据接口
		fileRoute.GET("/:file_id/graph", controller.GetFileGraph)

	}

	// 批量上传接口使用独立鉴权，支持普通登录态和 MCP 换发的短期委派 token。
	batchUploadController := controller.NewBatchUploadController()
	batchUploadRoute := apiRouter.Group("/files/upload/batch")
	batchUploadRoute.Use(middleware.BatchUploadAuth(model.RoleCommonUser))
	{
		// 初始化批量上传
		batchUploadRoute.POST("/init", batchUploadController.InitBatchUpload)

		// 文件上传
		batchUploadRoute.POST("/:batch_id/file", batchUploadController.UploadFile)

		// 进度查询（轮询）
		batchUploadRoute.GET("/:batch_id/progress", batchUploadController.GetProgress)

		// 取消上传
		batchUploadRoute.DELETE("/:batch_id", batchUploadController.CancelBatch)
	}

	fileBodyRoute := apiRouter.Group("/file-bodies")
	fileBodyRoute.Use(middleware.UserTokenAuth(model.RoleCommonUser))
	{
		fileBodyRoute.POST("", controller.CreateFileBody)
		fileBodyRoute.GET("/last/:file_id", controller.GetLastFileBody)
		fileBodyRoute.GET("/:file_id", controller.GetFileBodyList)
		fileBodyRoute.GET("/:file_id/chunking-status", controller.GetChunkingStatus)
		fileBodyRoute.GET("/:file_id/chunks", controller.GetFileChunksDetail)
		fileBodyRoute.POST("/:file_id/chunks/merge", controller.MergeFileChunks)
		fileBodyRoute.POST("/:file_id/chunks/:chunk_id/split", controller.SplitFileChunk)
		fileBodyRoute.POST("/:file_id/reconvert", controller.ReConvert)
		// 测试路由，用于测试 processEmbeddingForNewChunks 函数
		fileBodyRoute.POST("/test-embedding-process", controller.ProcessEmbeddingForNewChunksTest)
	}

	// 分块配置路由
	chunkConfigRoute := apiRouter.Group("/chunk-settings")
	chunkConfigRoute.Use(middleware.UserTokenAuth(model.RoleCommonUser))
	{
		chunkConfigRoute.GET("", controller.GetChunkSettings)
		chunkConfigRoute.GET("/default", controller.GetDefaultChunkingConfig)

		// 保留原有的完整配置接口
		chunkConfigRoute.GET("/channels", controller.GetAvailableChannels)
		chunkConfigRoute.POST("/validate-channels", controller.ValidateChannels)
		chunkConfigRoute.GET("/embedding-models", controller.GetEmbeddingModelsForConfig)
		chunkConfigRoute.POST("/validate-embedding-model", controller.ValidateEmbeddingModelForConfig)

		// 模型配置JSON专用接口
		modelConfigRoute := chunkConfigRoute.Group("/model-config")
		{
			// 站点级模型配置
			modelConfigRoute.GET("/site", controller.GetSiteModelConfig)
			modelConfigRoute.PUT("/site", controller.UpdateSiteModelConfig)

		}

		// 资料拆分配置JSON专用接口
		chunkingConfigRoute := chunkConfigRoute.Group("/chunking-config")
		{
			// 站点级资料拆分配置
			chunkingConfigRoute.GET("/site", controller.GetSiteChunkingConfig)
			chunkingConfigRoute.PUT("/site", controller.UpdateSiteChunkingConfig)

			// 知识库级资料拆分配置
			chunkingConfigRoute.GET("/library/:library_id", controller.GetLibraryChunkingConfig)
			chunkingConfigRoute.PUT("/library/:library_id", controller.UpdateLibraryChunkingConfig)

			// 文档级资料拆分配置
			chunkingConfigRoute.GET("/document/:file_id", controller.GetDocumentChunkingConfig)
			chunkingConfigRoute.PUT("/document/:file_id", controller.UpdateDocumentChunkingConfig)
		}

		// 文档扩展名映射信息接口
		chunkConfigRoute.GET("/document-extension-map", controller.GetDocumentExtensionMapping)
	}

	// 文档分块路由
	chunkRoute := apiRouter.Group("/chunks")
	chunkRoute.Use(middleware.UserTokenAuth(model.RoleCommonUser))
	{
		// 知识点分块管理
		chunkRoute.POST("/files/:file_id", controller.CreateFileChunks)
		chunkRoute.GET("/files/:file_id", controller.GetFileChunks)
		chunkRoute.POST("/files/:file_id/batch", controller.BatchUpdateSegments)
		chunkRoute.POST("/knowledge", controller.SaveKnowledgeChunk)
		chunkRoute.POST("/batch-get", controller.BatchGetChunks)
		chunkRoute.GET("/:id", controller.GetChunk)
		chunkRoute.PUT("/:id", controller.UpdateChunk)
		chunkRoute.DELETE("/:id", controller.DeleteChunk)
		chunkRoute.POST("/merge", controller.MergeChunks)
		chunkRoute.POST("/:id/split", controller.SplitChunk)
		chunkRoute.POST("/restore", controller.RestoreDocument)
		chunkRoute.POST("/sync", controller.SyncChunksToDocument)
		chunkRoute.POST("/status", controller.CheckDocumentStatus)

		// 检索块管理
		chunkRoute.GET("/knowledge/:knowledge_id/retrieval", controller.GetKnowledgeRetrievalChunks)
		chunkRoute.POST("/knowledge/:knowledge_id/retrieval", controller.CreateRetrievalChunk)
		chunkRoute.PUT("/retrieval/:retrieval_id", controller.UpdateRetrievalChunk)
		chunkRoute.DELETE("/retrieval/:retrieval_id", controller.DeleteRetrievalChunk)
		chunkRoute.POST("/retrieval/merge", controller.MergeRetrievalChunks)
		chunkRoute.POST("/retrieval/:retrieval_id/split", controller.SplitRetrievalChunk)

		// 关联关系统计
		chunkRoute.GET("/relations/stats/:file_id", controller.GetChunkRelationStats)

		// 分块启用/停用功能
		chunkRoute.POST("/:id/enable", controller.EnableChunk)
		chunkRoute.POST("/:id/disable", controller.DisableChunk)
		chunkRoute.POST("/batch/enable", controller.BatchEnableChunks)
		chunkRoute.POST("/batch/disable", controller.BatchDisableChunks)

		chunkRoute.POST("/reindex", controller.ReindexDocument)

		// 预览功能
		chunkRoute.POST("/preview", controller.PreviewChunking)
	}

	// 文档分块统计路由
	documentChunkStatsRoute := apiRouter.Group("/document-chunks")
	documentChunkStatsRoute.Use(middleware.UserTokenAuth(model.RoleCommonUser))
	{
		documentChunkStatsRoute.GET("/stats", controller.GetDocumentChunkStats)
		documentChunkStatsRoute.GET("/libraries/:library_id/stats", controller.GetDocumentChunkStats)
	}

	// 检索块统计路由
	retrievalChunkStatsRoute := apiRouter.Group("/retrieval-chunks")
	retrievalChunkStatsRoute.Use(middleware.UserTokenAuth(model.RoleCommonUser))
	{
		retrievalChunkStatsRoute.GET("/stats", controller.GetRetrievalChunkStats)
		retrievalChunkStatsRoute.GET("/libraries/:library_id/stats", controller.GetRetrievalChunkStats)
	}

	entitiesRoute := apiRouter.Group("/entities")
	entitiesRoute.Use(middleware.UserTokenAuth(model.RoleCommonUser))
	{
		entitiesRoute.GET("/types", controller.GetEntityTypes)
		entitiesRoute.GET("", controller.ListEntities)
		entitiesRoute.GET("/:id", controller.GetEntity)
		entitiesRoute.POST("", controller.CreateEntity)
		entitiesRoute.POST("/batch-link", controller.BatchLinkEntities)
		entitiesRoute.GET("/search-files", controller.SearchEntityFiles)
		entitiesRoute.PUT("/:id", controller.UpdateEntity)
		entitiesRoute.DELETE("/:id", controller.DeleteEntity)
	}

	// 图谱模板路由
	graphTemplateRoute := apiRouter.Group("/graph-templates")
	graphTemplateRoute.Use(middleware.UserTokenAuth(model.RoleCommonUser))
	{
		graphTemplateRoute.GET("", controller.GetGraphTemplateList)
		graphTemplateRoute.GET("/:id", controller.GetGraphTemplateDetail)
		graphTemplateRoute.POST("", controller.CreateGraphTemplate)
		graphTemplateRoute.PUT("/:id", controller.UpdateGraphTemplate)
		graphTemplateRoute.DELETE("/:id", controller.DeleteGraphTemplate)
		graphTemplateRoute.POST("/suggest-template-params", controller.SuggestTemplateParams)
		graphTemplateRoute.POST("/suggest-relations", controller.SuggestRelations)
	}

	// 搜索路由
	searchRoute := apiRouter.Group("/search")
	searchRoute.Use(middleware.UserTokenAuth(model.RoleCommonUser))
	{
		searchRoute.POST("", controller.Search)
		searchRoute.POST("/vector", controller.VectorSearch)
		searchRoute.POST("/fulltext", controller.FulltextSearch)
		searchRoute.POST("/hybrid", controller.HybridSearch)
		searchRoute.GET("/suggestions", controller.SearchSuggestions)
		searchRoute.GET("/history", controller.GetSearchHistory)
	}

	// 向量化处理路由
	embeddingRoute := apiRouter.Group("/embedding")
	embeddingRoute.Use(middleware.UserTokenAuth(model.RoleCommonUser))
	{
		embeddingRoute.POST("/process", controller.ProcessEmbedding)
		embeddingRoute.GET("/models", controller.GetAvailableEmbeddingModels)
		embeddingRoute.GET("/models/groups", controller.GetEmbeddingModelGroups)
		embeddingRoute.GET("/models/default", controller.GetDefaultEmbeddingModel)
		embeddingRoute.GET("/models/rerank", controller.GetDefaultRerankModel)
		embeddingRoute.GET("/models/:model_name", controller.GetEmbeddingModelInfo)
		embeddingRoute.GET("/channels/:channel_id/models", controller.GetChannelEmbeddingModels)
		embeddingRoute.POST("/models/validate", controller.ValidateEmbeddingModel)
	}

	// RAG 路由组
	ragRoute := apiRouter.Group("/rag")
	ragRoute.Use(middleware.UserTokenAuth(model.RoleCommonUser))
	{
		// ragRoute.POST("/ask", ragQAController.Ask)
		ragRoute.POST("/search", ragQAController.SearchKnowledge)
		ragRoute.POST("/migrate/questions-summary-entities", controller.GenerateQuestionsSummaryAndEntitiesMigration)
		ragRoute.GET("/config", ragQAController.GetRAGConfig)
		ragRoute.GET("/stats", ragQAController.GetRAGStats)
		ragRoute.GET("/conversations/:conversation_id/history", ragQAController.GetConversationHistory)

		// RAG任务管理路由
		ragRoute.GET("/jobs/:job_id", controller.GetRAGJob)
		ragRoute.GET("/jobs", controller.ListRAGJobs)
		ragRoute.PUT("/jobs/:job_id/cancel", controller.CancelRAGJob)
	}

	// 隐藏管理接口：检索块重拆（仅管理员，不在 swagger 文档中展示）
	ragAdminRoute := apiRouter.Group("/admin/rag")
	ragAdminRoute.Use(middleware.UserTokenAuth(model.RoleAdminUser))
	{
		ragAdminRoute.POST("/reprocess-retrieval-chunks", controller.ReprocessRetrievalChunks)
		ragAdminRoute.POST("/chunk-es-backfills", controller.CreateRAGChunkESBackfill)
	}

	// RAG V2 路由组 - 统一挂载在 /api/rag/v2 下
	ragV2Route := ragRoute.Group("/v2")
	ragV2Route.Use(middleware.Logger())
	ragV2Route.Use(middleware.HashidsDecoder())
	ragV2Route.Use(middleware.RequestDecoder())
	ragV2Route.Use(middleware.ResponseEncoder())

	ragV2CommonRoute := ragV2Route.Group("")
	ragV2CommonRoute.Use(middleware.UserTokenAuth(model.RoleCommonUser))
	{
		ragV2CommonRoute.GET("/jobs/by-related", controller.GetRagJobsByRelatedIDV2)
		ragV2CommonRoute.PUT("/jobs/:job_id/cancel", controller.CancelRagJobV2)
		ragV2CommonRoute.POST("/jobs/:job_id/retry", controller.RetryRagJobStepV2)
		ragV2CommonRoute.POST("/jobs/batch-retry", controller.BatchRetryRagJobStepV2)
		ragV2CommonRoute.POST("/jobs/batch-continue", controller.BatchContinueRagJobsV2)
	}

	ragV2AdminRoute := ragV2Route.Group("")
	ragV2AdminRoute.Use(middleware.UserTokenAuth(model.RoleCommonUser))
	{
		pc := controller.NewRagPipelineController(model.DB)
		gc := controller.NewGraphPipelineController(model.DB)
		wc := controller.NewWikiPipelineController(model.DB)

		ragV2AdminRoute.GET("/pipelines", pc.ListPipelines)
		ragV2AdminRoute.GET("/pipelines/:id", pc.GetPipeline)
		ragV2AdminRoute.POST("/pipelines", pc.CreatePipeline)
		ragV2AdminRoute.PUT("/pipelines/:id", pc.UpdatePipeline)
		ragV2AdminRoute.DELETE("/pipelines/:id", pc.DeletePipeline)

		ragV2AdminRoute.GET("/strategies", pc.ListStrategies)
		ragV2AdminRoute.POST("/strategies", pc.CreateStrategy)
		ragV2AdminRoute.PUT("/strategies/:id", pc.UpdateStrategy)
		ragV2AdminRoute.POST("/strategies/reorder", pc.ReorderStrategies)
		ragV2AdminRoute.DELETE("/strategies/:id", pc.DeleteStrategy)

		// 图谱管线/策略管理（kind=graph，与 RAG 配置同表隔离）
		ragV2AdminRoute.GET("/graph-pipelines", gc.ListPipelines)
		ragV2AdminRoute.GET("/graph-pipelines/:id", gc.GetPipeline)
		ragV2AdminRoute.POST("/graph-pipelines", gc.CreatePipeline)
		ragV2AdminRoute.PUT("/graph-pipelines/:id", gc.UpdatePipeline)
		ragV2AdminRoute.DELETE("/graph-pipelines/:id", gc.DeletePipeline)

		ragV2AdminRoute.GET("/graph-strategies", gc.ListStrategies)
		ragV2AdminRoute.POST("/graph-strategies", gc.CreateStrategy)
		ragV2AdminRoute.PUT("/graph-strategies/:id", gc.UpdateStrategy)
		ragV2AdminRoute.POST("/graph-strategies/reorder", gc.ReorderStrategies)
		ragV2AdminRoute.DELETE("/graph-strategies/:id", gc.DeleteStrategy)

		// Wiki 管线/策略管理（kind=wiki，与 RAG/图谱配置同表隔离）
		ragV2AdminRoute.GET("/wiki-pipelines", wc.ListPipelines)
		ragV2AdminRoute.GET("/wiki-pipelines/:id", wc.GetPipeline)
		ragV2AdminRoute.POST("/wiki-pipelines", wc.CreatePipeline)
		ragV2AdminRoute.PUT("/wiki-pipelines/:id", wc.UpdatePipeline)
		ragV2AdminRoute.DELETE("/wiki-pipelines/:id", wc.DeletePipeline)

		ragV2AdminRoute.GET("/wiki-strategies", wc.ListStrategies)
		ragV2AdminRoute.POST("/wiki-strategies", wc.CreateStrategy)
		ragV2AdminRoute.PUT("/wiki-strategies/:id", wc.UpdateStrategy)
		ragV2AdminRoute.POST("/wiki-strategies/reorder", wc.ReorderStrategies)
		ragV2AdminRoute.DELETE("/wiki-strategies/:id", wc.DeleteStrategy)
	}

	// 外部知识库API路由（用于Dify等外部系统集成）
	externalKnowledgeController := controller.NewExternalKnowledgeController()
	externalKnowledgeRoute := apiRouter.Group("/external-knowledge")
	externalKnowledgeRoute.Use(middleware.ExternalAPIKeyAuth())
	{
		externalKnowledgeRoute.POST("/retrieval", externalKnowledgeController.Retrieval)
	}
	// 外部 Wiki 只读 API：API Key 必须绑定到具体知识库。
	externalWikiController := controller.NewExternalWikiController(model.DB)
	externalWikiRoute := apiRouter.Group("/external-wiki")
	externalWikiRoute.Use(middleware.ExternalAPIKeyAuth())
	{
		externalWikiRoute.GET("/categories", externalWikiController.ListCategories)
		externalWikiRoute.GET("/pages", externalWikiController.ListPages)
		externalWikiRoute.GET("/pages/:page_id", externalWikiController.GetPage)
		externalWikiRoute.GET("/search", externalWikiController.Search)
	}

	// API密钥管理路由
	apiKeyController := controller.NewAPIKeyController()
	apiKeyRoute := apiRouter.Group("/api-keys")
	apiKeyRoute.Use(middleware.UserTokenAuth(model.RoleAdminUser))
	{
		apiKeyRoute.POST("", apiKeyController.CreateAPIKey)
		apiKeyRoute.GET("", apiKeyController.GetAPIKeys)
		apiKeyRoute.DELETE("/:id", apiKeyController.DeleteAPIKey)
		apiKeyRoute.POST("/:id/disable", apiKeyController.DisableAPIKey)
		apiKeyRoute.POST("/:id/enable", apiKeyController.EnableAPIKey)
	}

	// 新增：知识库相关的API密钥管理路由（供有权限的用户访问特定知识库的API密钥）
	libraryApiKeyRoute := apiRouter.Group("/libraries/:library_id/api-keys")
	libraryApiKeyRoute.Use(middleware.UserTokenAuth(model.RoleCommonUser))
	{
		libraryApiKeyRoute.POST("", apiKeyController.CreateAPIKey)
		libraryApiKeyRoute.GET("", apiKeyController.GetAPIKeys)
		libraryApiKeyRoute.DELETE("/:key_id", apiKeyController.DeleteAPIKey)
		libraryApiKeyRoute.POST("/:key_id/disable", apiKeyController.DisableAPIKey)
		libraryApiKeyRoute.POST("/:key_id/enable", apiKeyController.EnableAPIKey)
	}

	// 新增：空间相关的API密钥管理路由（供有权限的用户访问特定空间的API密钥）
	spaceApiKeyRoute := apiRouter.Group("/spaces/:space_id/api-keys")
	spaceApiKeyRoute.Use(middleware.UserTokenAuth(model.RoleCommonUser))
	{
		spaceApiKeyRoute.POST("", apiKeyController.CreateAPIKey)
		spaceApiKeyRoute.GET("", apiKeyController.GetAPIKeys)
		spaceApiKeyRoute.DELETE("/:key_id", apiKeyController.DeleteAPIKey)
		spaceApiKeyRoute.POST("/:key_id/disable", apiKeyController.DisableAPIKey)
		spaceApiKeyRoute.POST("/:key_id/enable", apiKeyController.EnableAPIKey)
	}

	// 快捷方式路由
	shortcutsRoute := apiRouter.Group("/shortcuts")
	shortcutsRoute.Use(middleware.UserTokenAuth(model.RoleCommonUser))
	{
		shortcutsRoute.POST("", controller.CreateShortcut)
		shortcutsRoute.GET("", controller.ListShortcuts)
		shortcutsRoute.GET("/by_related", controller.GetShortcutByTypeRelatedID)
		shortcutsRoute.DELETE("/:id", controller.DeleteShortcut)
	}

	// 收藏路由
	favoritesRoute := apiRouter.Group("/favorites")
	favoritesRoute.Use(middleware.UserTokenAuth(model.RoleCommonUser))
	{
		favoritesRoute.POST("/toggle", controller.ToggleFavorite)
		favoritesRoute.GET("", controller.ListFavorites)
	}

	// Elasticsearch 管理路由
	adminESRoute := apiRouter.Group("/admin/elasticsearch")
	adminESRoute.Use(middleware.UserTokenAuth(model.RoleAdminUser))
	{
		adminESRoute.GET("/status", controller.GetElasticsearchStatus)
		adminESRoute.POST("/refresh", controller.RefreshElasticsearchIndex)
	}

	// 平台管理员文件管理路由
	adminFileRoute := apiRouter.Group("/admin/files")
	adminFileRoute.Use(middleware.UserTokenAuth(model.RoleAdminUser))
	{
		// 批量导入现有文档到 Elasticsearch
		adminFileRoute.POST("/import-to-es", controller.BatchImportToES)
	}

	fileVersionRoute := apiRouter.Group("/file-body-versions")
	fileVersionRoute.Use(middleware.UserTokenAuth(model.RoleCommonUser))
	{
		// 文件版本管理
		// 创建/保存版本
		fileVersionRoute.POST("/file-body/:file_body_id", controller.CreateFileBodyVersion)
		// 获取版本列表（关联查出对应版本的file_bodies）
		fileVersionRoute.GET("/:file_id", controller.GetFileBodyVersionList)
		// 编辑版本名
		fileVersionRoute.PUT("/:id", controller.UpdateFileBodyVersion)
		// 删除版本
		fileVersionRoute.DELETE("/:id", controller.DeleteFileBodyVersion)
	}

	// WebSocket 管理路由（仅管理员可访问）
	wsAdminRoute := apiRouter.Group("/admin/ws")
	wsAdminRoute.Use(middleware.UserTokenAuth(model.RoleAdminUser))
	{
		wsAdminRoute.GET("/connections", controller.GetWSConnections)
		wsAdminRoute.GET("/metrics", controller.GetWSMetrics)
		wsAdminRoute.POST("/agents/:id/ban", controller.BanWSAgent)
		wsAdminRoute.POST("/agents/:id/unban", controller.UnbanWSAgent)
	}
	// 全平台全局统计（内部服务调用，不经过 UserTokenAuth）
	adminPlatformRoute := apiRouter.Group("/admin/platform")
	{
		adminPlatformRoute.GET("/global-stats", controller.GetGlobalStats)
	}

	SetKmApiRouter(apiRouter)

	// WPS 集成路由
	wpsRouter := apiRouter.Group("/wps")
	{
		// 文件基础信息接口
		wpsRouter.GET("/v3/3rd/files/:file_id", controller.GetWPSFile)
		wpsRouter.GET("/v3/3rd/files/:file_id/download", controller.GetWPSFileDownload)
		wpsRouter.GET("/v3/3rd/files/:file_id/permission", controller.GetWPSFilePermission)
		// // 用户信息接口
		wpsRouter.GET("/v3/3rd/users", controller.GetWPSUsers)
		// // 水印接口
		// wpsRouter.GET("/v3/3rd/files/:file_id/watermark", controller.GetWPSFileWatermark)
		// // 文件编辑接口
		// wpsRouter.POST("/v3/3rd/files/:file_id/upload", controller.UpdateWPSFile)
		wpsRouter.PUT("/v3/3rd/files/:file_id/name", controller.RenameWPSFile)
		// 三阶段上传接口
		wpsRouter.GET("/v3/3rd/files/:file_id/upload/prepare", controller.PrepareWPSFileUpload)
		wpsRouter.POST("/v3/3rd/files/:file_id/upload/address", controller.GetWPSFileUploadAddress)
		wpsRouter.PUT("/v3/3rd/files/:file_id/upload/execute", controller.ExecuteWPSFileUpload)
		wpsRouter.POST("/v3/3rd/files/:file_id/upload/complete", controller.CompleteWPSFileUpload)
		wpsRouter.GET("/ticket", controller.GenerateTicket)
		// // 文件版本管理接口
		// wpsRouter.GET("/v3/3rd/files/:file_id/versions", controller.GetWPSFileVersions)
		// wpsRouter.GET("/v3/3rd/files/:file_id/versions/:version", controller.GetWPSFileVersion)
		// wpsRouter.GET("/v3/3rd/files/:file_id/versions/:version/download", controller.GetWPSFileVersionDownload)
	}

}
