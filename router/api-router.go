package router

import (
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/middleware"

	// Import oauth package to register providers via init()
	_ "github.com/QuantumNous/new-api/oauth"

	"github.com/gin-contrib/gzip"
	"github.com/gin-gonic/gin"
)

func SetApiRouter(router *gin.Engine) {
	apiRouter := router.Group("/api")
	apiRouter.Use(middleware.RouteTag("api"))
	apiRouter.Use(gzip.Gzip(gzip.DefaultCompression))
	apiRouter.Use(middleware.BodyStorageCleanup()) // 清理请求体存储
	apiRouter.Use(middleware.GlobalAPIRateLimit())
	anonymousRequestBodyLimit := middleware.AnonymousRequestBodyLimit()
	{
		apiRouter.GET("/setup", controller.GetSetup)
		apiRouter.POST("/setup", anonymousRequestBodyLimit, controller.PostSetup)
		apiRouter.GET("/status", controller.GetStatus)
		apiRouter.GET("/uptime/status", controller.GetUptimeKumaStatus)
		apiRouter.GET("/models", middleware.UserAuth(), controller.DashboardListModels)
		apiRouter.GET("/status/test", middleware.AdminAuth(), controller.TestStatus)
		// 公告接口使用 TryUserAuth（非强制鉴权）：未登录时按浏览器语言返回公告，
		// 已登录则可读取用户账户的语言设置，从而返回对应语言的公告
		apiRouter.GET("/notice", middleware.TryUserAuth(), controller.GetNotice)
		apiRouter.GET("/user-agreement", controller.GetUserAgreement)
		apiRouter.GET("/privacy-policy", controller.GetPrivacyPolicy)
		apiRouter.GET("/about", controller.GetAbout)
		//apiRouter.GET("/midjourney", controller.GetMidjourney)
		apiRouter.GET("/home_page_content", controller.GetHomePageContent)
		apiRouter.GET("/provider/public_config", controller.GetProviderPublicConfig)
		apiRouter.GET("/web_colors", controller.GetWebColors) // 获取网站主题色（无需登录）
		apiRouter.GET("/pricing", middleware.TryUserAuth(), controller.GetPricing)
		apiRouter.GET("/perf-metrics", middleware.TryUserAuth(), controller.GetPerfMetrics)
		apiRouter.GET("/model-performance", middleware.TryUserAuth(), controller.GetModelPerformance)
		apiRouter.GET("/model-performance/summary", middleware.TryUserAuth(), controller.GetModelPerformanceSummary)
		apiRouter.GET("/perf-metrics/summary", middleware.TryUserAuth(), controller.GetPerfMetricsSummary)
		apiRouter.GET("/upstream-monitor", middleware.TryUserAuth(), controller.GetMarketplaceUpstreamMonitor)
		apiRouter.GET("/upstream-monitor/summary", middleware.TryUserAuth(), controller.GetMarketplaceUpstreamMonitorSummary)
		apiRouter.PUT("/pricing/sort", middleware.UserAuth(), controller.UpdatePricingSort)
		// Registration mail uses the captcha-gated POST below. The legacy GET is
		// retained only for authenticated account email binding, not as a bypass.
		apiRouter.GET("/verification", middleware.UserAuth(), middleware.TurnstileCheck(), controller.SendEmailVerification)
		apiRouter.GET("/reset_password", middleware.CriticalRateLimit(), middleware.TurnstileCheck(), controller.SendPasswordResetEmail)
		apiRouter.POST("/user/reset", middleware.CriticalRateLimit(), anonymousRequestBodyLimit, controller.ResetPassword)
		// OAuth routes - specific routes must come before :provider wildcard
		apiRouter.GET("/oauth/state", middleware.CriticalRateLimit(), controller.GenerateOAuthCode)
		apiRouter.POST("/oauth/email/bind", middleware.CriticalRateLimit(), anonymousRequestBodyLimit, controller.EmailBind)
		// Non-standard OAuth (WeChat, Telegram) - keep original routes
		apiRouter.GET("/oauth/wechat/qr", middleware.CriticalRateLimit(), controller.WeChatLoginQR)
		apiRouter.GET("/oauth/wechat/callback", middleware.CriticalRateLimit(), controller.WeChatLoginCallback)
		apiRouter.POST("/oauth/wechat/confirm", middleware.CriticalRateLimit(), anonymousRequestBodyLimit, controller.WeChatLoginConfirm)
		apiRouter.POST("/oauth/wechat/poll", middleware.WechatLoginPollRateLimit(), anonymousRequestBodyLimit, controller.WeChatLoginPoll)
		apiRouter.GET("/oauth/wechat", middleware.CriticalRateLimit(), controller.WeChatAuth)
		apiRouter.POST("/oauth/wechat/bind", middleware.UserAuth(), middleware.CriticalRateLimit(), anonymousRequestBodyLimit, controller.WeChatBind)
		apiRouter.GET("/oauth/telegram/login", middleware.CriticalRateLimit(), controller.TelegramLogin)
		apiRouter.GET("/oauth/telegram/bind", middleware.CriticalRateLimit(), controller.TelegramBind)
		// Standard OAuth providers (GitHub, Discord, OIDC, LinuxDO) - unified route
		apiRouter.GET("/oauth/:provider", middleware.CriticalRateLimit(), controller.HandleOAuth)
		apiRouter.GET("/ratio_config", middleware.CriticalRateLimit(), controller.GetRatioConfig)

		apiRouter.POST("/stripe/webhook", anonymousRequestBodyLimit, controller.StripeWebhook)
		apiRouter.POST("/creem/webhook", anonymousRequestBodyLimit, controller.CreemWebhook)
		apiRouter.POST("/waffo/webhook", anonymousRequestBodyLimit, controller.WaffoWebhook)
		// Waffo Pancake uses separate test/prod webhook endpoints.  Keep this
		// callback public (like the other payment webhooks); the handler
		// verifies the signature and enforces that the payload mode matches the
		// path segment before issuing a subscription.
		apiRouter.POST("/waffo-pancake/webhook/:env", anonymousRequestBodyLimit, controller.WaffoPancakeWebhook)
		apiRouter.POST("/telegram/webhook", anonymousRequestBodyLimit, controller.TelegramWebhook)
		apiRouter.POST("/telegram/miniapp/bind", anonymousRequestBodyLimit, controller.TelegramMiniAppBind)

		// 微信服务号「消息与事件推送」服务器接入端点（公开，微信服务器不带登录态）：
		//   GET  ：微信提交服务器配置时的 URL 校验，需原样返回 echostr；
		//   POST ：接收消息/事件推送（关注/取关、扫描带参二维码等），当前仅打印到控制台。
		// Token / EncodingAESKey 见 service.NewWechatMessageConfig()，目前是占位符。
		apiRouter.GET("/wechat/message", controller.VerifyWechatServer)
		apiRouter.POST("/wechat/message", anonymousRequestBodyLimit, controller.ReceiveWechatMessage)

		// 微信「普通链接二维码 + 网页授权(snsapi_base)」方案（公开，扫码后由网页直接调用）：
		//   GET /api/wechat/web_auth/token  ：用网页授权 code 换 openid，并返回要展示的信息；
		//   GET /api/wechat/web_auth/config ：返回网页授权跳转链接，便于前端/管理员核对。
		// AppID / Secret 见 controller/wechat_web_auth.go，目前是占位符。
		apiRouter.GET("/wechat/web_auth/token", controller.WechatWebAuthToken)
		apiRouter.GET("/wechat/web_auth/config", controller.WechatWebAuthDebugConfig)

		// Universal secure verification routes
		apiRouter.POST("/verify", middleware.UserAuth(), middleware.CriticalRateLimit(), controller.UniversalVerify)

		userRoute := apiRouter.Group("/user")
		{
			userRoute.POST("/register/captcha", anonymousRequestBodyLimit, controller.CreateRegistrationCaptcha)
			userRoute.POST("/register/captcha/verify", anonymousRequestBodyLimit, controller.VerifyRegistrationCaptcha)
			userRoute.POST("/register/verification", middleware.CriticalRateLimit(), anonymousRequestBodyLimit, middleware.TurnstileCheck(), controller.SendRegistrationEmailVerification)
			userRoute.POST("/register", middleware.CriticalRateLimit(), anonymousRequestBodyLimit, middleware.TurnstileCheck(), controller.Register)
			userRoute.POST("/login", middleware.CriticalRateLimit(), anonymousRequestBodyLimit, middleware.TurnstileCheck(), controller.Login)
			userRoute.POST("/login/2fa", middleware.CriticalRateLimit(), anonymousRequestBodyLimit, controller.Verify2FALogin)
			userRoute.POST("/passkey/login/begin", middleware.CriticalRateLimit(), anonymousRequestBodyLimit, controller.PasskeyLoginBegin)
			userRoute.POST("/passkey/login/finish", middleware.CriticalRateLimit(), anonymousRequestBodyLimit, controller.PasskeyLoginFinish)
			//userRoute.POST("/tokenlog", middleware.CriticalRateLimit(), controller.TokenLog)
			userRoute.GET("/logout", controller.Logout)
			userRoute.POST("/epay/notify", anonymousRequestBodyLimit, controller.EpayNotify)
			userRoute.GET("/epay/notify", controller.EpayNotify)
			userRoute.POST("/lakala/notify", anonymousRequestBodyLimit, controller.LakalaNotify) // 拉卡拉支付结果回调
			userRoute.GET("/groups", controller.GetUserGroups)

			selfRoute := userRoute.Group("/")
			selfRoute.Use(middleware.UserAuth())
			{
				selfRoute.GET("/self/groups", controller.GetUserGroups)
				selfRoute.GET("/self", controller.GetSelf) // 首页看板数据
				selfRoute.GET("/models", controller.GetUserModels)
				selfRoute.PUT("/self", controller.UpdateSelf)
				selfRoute.DELETE("/self", controller.DeleteSelf)
				selfRoute.GET("/token", controller.GenerateAccessToken)
				selfRoute.GET("/passkey", controller.PasskeyStatus)
				selfRoute.POST("/passkey/register/begin", controller.PasskeyRegisterBegin)
				selfRoute.POST("/passkey/register/finish", controller.PasskeyRegisterFinish)
				selfRoute.POST("/passkey/verify/begin", controller.PasskeyVerifyBegin)
				selfRoute.POST("/passkey/verify/finish", controller.PasskeyVerifyFinish)
				selfRoute.DELETE("/passkey", controller.PasskeyDelete)
				selfRoute.GET("/aff", controller.GetAffCode)
				selfRoute.GET("/aff/records", controller.GetUserAffRecords)              // 管理员邀请记录列表
				selfRoute.GET("/self/aff/records", controller.GetSelfAffRecords)         // 用户邀请记录列表
				selfRoute.GET("/topup/rebate/records", controller.GetTopUpRebateRecords) // 用户返利记录列表
				selfRoute.GET("/topup/info", controller.GetTopUpInfo)
				selfRoute.GET("/topup/self", controller.GetUserTopUps)
				apiRouter.GET("/topup/gift_config", controller.GetTopUpGiftConfig) // 获取充值赠送配置
				selfRoute.GET("/lakala/status", controller.GetLakalaTopUpStatus)
				selfRoute.GET("/redemption/self", controller.GetSelfRedemptionRecords)
				selfRoute.POST("/topup", middleware.CriticalRateLimit(), controller.TopUp)
				selfRoute.POST("/pay", middleware.CriticalRateLimit(), controller.RequestEpay)
				selfRoute.POST("/amount", controller.RequestAmount)
				selfRoute.POST("/stripe/pay", middleware.CriticalRateLimit(), controller.RequestStripePay)
				selfRoute.POST("/stripe/amount", controller.RequestStripeAmount)
				selfRoute.POST("/creem/pay", middleware.CriticalRateLimit(), controller.RequestCreemPay)
				selfRoute.POST("/waffo/pay", middleware.CriticalRateLimit(), controller.RequestWaffoPay)
				selfRoute.POST("/crypto/pay", middleware.CriticalRateLimit(), controller.RequestCryptoPay) // 加密货币充值下单
				selfRoute.POST("/crypto/confirm", controller.RequestCryptoConfirm)                         // 加密货币充值确认
				selfRoute.POST("/aff_transfer", controller.TransferAffQuota)
				selfRoute.PUT("/setting", controller.UpdateUserSetting)
				selfRoute.POST("/avatar", controller.UploadAvatar) // 上传头像

				// 2FA routes
				selfRoute.GET("/2fa/status", controller.Get2FAStatus)
				selfRoute.POST("/2fa/setup", controller.Setup2FA)
				selfRoute.POST("/2fa/enable", controller.Enable2FA)
				selfRoute.POST("/2fa/disable", controller.Disable2FA)
				selfRoute.POST("/2fa/backup_codes", controller.RegenerateBackupCodes)

				// Check-in routes
				selfRoute.GET("/checkin", controller.GetCheckinStatus)
				selfRoute.POST("/checkin", middleware.TurnstileCheck(), controller.DoCheckin)

				// Questionnaire routes
				selfRoute.GET("/questionnaire", controller.GetMyUserQuestionnaires)

				// Custom OAuth bindings
				selfRoute.GET("/oauth/bindings", controller.GetUserOAuthBindings)
				selfRoute.DELETE("/oauth/bindings/:provider_id", controller.UnbindCustomOAuth)
			}

			// 问卷提交：公开接口（登录可选），未登录用户可通过域名归属服务商提交；
			// QuestionnaireSubmitRateLimit 仅作用于这条问卷提交路由（5 次/60 秒 + 20 次/小时/IP），
			// 防止匿名刷库，不影响其他接口。
			userRoute.POST("/questionnaire", middleware.TryUserAuth(), middleware.QuestionnaireSubmitRateLimit(), middleware.AnonymousRequestBodyLimit(), controller.SubmitUserQuestionnaire)
			// 问卷附件上传：两个公开接口（登录可选），白名单与 body 上限互不复用。
			// 请求体在 multipart 解析前按各自上限截断，魔数/大小/类型白名单在控制器内校验；
			// QuestionnaireUploadRateLimit 仅作用于这两条问卷上传路由（5 次/60 秒 + 20 次/小时，按 IP），
			// 不影响其他上传功能。问题截图（/userQuestion）：仅图片，单张 5MB。
			// 限流放在 body 读取之前，避免已超额请求仍被缓冲整段 multipart。
			userRoute.POST("/questionnaire/screenshot", middleware.TryUserAuth(), middleware.QuestionnaireUploadRateLimit(), middleware.RequestBodyLimit(controller.QuestionnaireScreenshotBodyLimit), controller.UploadQuestionnaireScreenshot)
			// 合作申请资料：文档宽白名单（含图片），单个 10MB
			userRoute.POST("/questionnaire/attachment", middleware.TryUserAuth(), middleware.QuestionnaireUploadRateLimit(), middleware.RequestBodyLimit(controller.QuestionnaireAttachmentBodyLimit), controller.UploadQuestionnaireAttachment)

			adminRoute := userRoute.Group("/")
			adminRoute.Use(middleware.AdminOrModuleAuth("user"))
			{
				adminRoute.GET("/", controller.GetAllUsers)
				adminRoute.GET("/search", controller.SearchUsers)
				adminRoute.GET("/:id/oauth/bindings", controller.GetUserOAuthBindingsByAdmin)
				adminRoute.DELETE("/:id/oauth/bindings/:provider_id", controller.UnbindCustomOAuthByAdmin)
				adminRoute.DELETE("/:id/bindings/:binding_type", controller.AdminClearUserBinding)
				adminRoute.GET("/:id/invitees", controller.GetUserInvitees)
				adminRoute.GET("/:id", controller.GetUser)
				adminRoute.POST("/", controller.CreateUser)
				adminRoute.POST("/manage", controller.ManageUser)
				adminRoute.PUT("/", controller.UpdateUser)
				adminRoute.DELETE("/:id", controller.DeleteUser)
				adminRoute.DELETE("/:id/reset_passkey", controller.AdminResetPasskey)

				// 用户模型专属折扣按调用分组配置，仅用于余额支付的输入输出 token。
				adminRoute.GET("/:id/model_discounts", controller.AdminGetUserModelDiscounts)
				adminRoute.PUT("/:id/model_discounts", controller.AdminUpsertUserModelDiscount)
				adminRoute.DELETE("/:id/model_discounts", controller.AdminDeleteUserModelDiscount)

				// Admin 2FA routes
				adminRoute.GET("/2fa/stats", controller.Admin2FAStats)
				adminRoute.DELETE("/:id/2fa", controller.AdminDisable2FA)
			}

			// 充值记录管理：账单中心(billing)与用户管理(user)页面共用，两个模块任一即可访问；
			// 服务商站长与被授予 providerBilling 的分站成员经 controller 内的范围解析只看本站记录
			userBillingRoute := userRoute.Group("/")
			userBillingRoute.Use(middleware.UserAuth())
			{
				userBillingRoute.GET("/topup", controller.GetAllTopUps)
				// 邀请明细页查看被邀请人的充值记录，非管理员仅能查询自己直接邀请的用户
				userBillingRoute.GET("/topup/invitee", controller.GetInviteeTopUps)
				userBillingRoute.POST("/topup/detail", controller.GetUserTopupDetails)
				// 补单是资金入账操作，仅限主站管理员与被授权用户，不对分站开放
				userBillingRoute.POST("/topup/complete", middleware.AdminOrModuleAuth("billing", "user"), controller.AdminCompleteTopUp)
			}
		}

		// Subscription billing (plans, purchase, admin management)
		subscriptionRoute := apiRouter.Group("/subscription")
		subscriptionRoute.Use(middleware.UserAuth())
		{
			subscriptionRoute.GET("/plans", controller.GetSubscriptionPlans)
			subscriptionRoute.GET("/self", controller.GetSubscriptionSelf)
			subscriptionRoute.GET("/self/usage", controller.GetSubscriptionUsage)
			subscriptionRoute.PUT("/self/preference", controller.UpdateSubscriptionPreference)
			subscriptionRoute.POST("/epay/pay", middleware.CriticalRateLimit(), controller.SubscriptionRequestEpay)
			subscriptionRoute.POST("/stripe/pay", middleware.CriticalRateLimit(), controller.SubscriptionRequestStripePay)
			subscriptionRoute.POST("/creem/pay", middleware.CriticalRateLimit(), controller.SubscriptionRequestCreemPay)
			subscriptionRoute.POST("/waffo-pancake/pay", middleware.CriticalRateLimit(), controller.SubscriptionRequestWaffoPancakePay)
			subscriptionRoute.POST("/crypto/pay", middleware.CriticalRateLimit(), controller.SubscriptionRequestCryptoPay) // 加密货币订阅
			subscriptionRoute.POST("/crypto/confirm", controller.SubscriptionRequestCryptoConfirm)                         // 加密货币订阅确认
			subscriptionRoute.POST("/orders/:id/resume", middleware.CriticalRateLimit(), controller.ResumeSubscriptionOrder)
			subscriptionRoute.GET("/lakala/status", controller.GetSubscriptionLakalaStatus) // 拉卡拉订阅订单状态轮询
		}
		subscriptionAdminRoute := apiRouter.Group("/subscription/admin")
		subscriptionAdminRoute.Use(middleware.AdminOrModuleAuth("subscription"))
		{
			subscriptionAdminRoute.GET("/plans", controller.AdminListSubscriptionPlans)
			subscriptionAdminRoute.GET("/plan_group_models", controller.ListSubscriptionPlanGroupModels)
			subscriptionAdminRoute.POST("/plans", controller.AdminCreateSubscriptionPlan)
			subscriptionAdminRoute.PUT("/plans/:id", controller.AdminUpdateSubscriptionPlan)
			subscriptionAdminRoute.PATCH("/plans/:id", controller.AdminUpdateSubscriptionPlanStatus)
			subscriptionAdminRoute.POST("/bind", controller.AdminBindSubscription)
			// 空投订阅：管理员向指定用户授予全局配置的空投套餐
			subscriptionAdminRoute.POST("/airdrop", controller.AdminGrantAirdropSubscription)
		}

		// User subscription management (admin)：订阅管理与用户管理页的订阅弹窗共用，两个模块任一即可访问
		subscriptionUserAdminRoute := apiRouter.Group("/subscription/admin")
		subscriptionUserAdminRoute.Use(middleware.AdminOrModuleAuth("subscription", "user"))
		{
			subscriptionUserAdminRoute.GET("/users/:id/subscriptions", controller.AdminListUserSubscriptions)
			subscriptionUserAdminRoute.POST("/users/:id/subscriptions", controller.AdminCreateUserSubscription)
			subscriptionUserAdminRoute.POST("/user_subscriptions/:id/invalidate", controller.AdminInvalidateUserSubscription)
			subscriptionUserAdminRoute.DELETE("/user_subscriptions/:id", controller.AdminDeleteUserSubscription)
		}

		// Subscription payment callbacks (no auth)
		apiRouter.POST("/subscription/epay/notify", anonymousRequestBodyLimit, controller.SubscriptionEpayNotify)
		apiRouter.GET("/subscription/epay/notify", controller.SubscriptionEpayNotify)
		apiRouter.GET("/subscription/epay/return", controller.SubscriptionEpayReturn)
		apiRouter.POST("/subscription/epay/return", anonymousRequestBodyLimit, controller.SubscriptionEpayReturn)
		apiRouter.POST("/subscription/lakala/notify", anonymousRequestBodyLimit, controller.SubscriptionLakalaNotify) // 拉卡拉订阅支付结果回调
		optionRoute := apiRouter.Group("/option")
		optionRoute.Use(middleware.RootAuth())
		{
			optionRoute.GET("/", controller.GetOptions)
			optionRoute.PUT("/", controller.UpdateOption)
			optionRoute.PUT("/billing", controller.UpdateBillingOptionsBulk)
			optionRoute.GET("/main_site_discounts", controller.GetMainSiteDiscountSettings)
			optionRoute.PUT("/main_site_discounts", controller.UpdateMainSiteDiscountSettings)
			optionRoute.PATCH("/main_site_discounts", controller.PatchMainSiteModelDiscountGroups)
			optionRoute.GET("/main_site_discounts/rules", controller.ListMainSiteModelDiscountRules)
			optionRoute.DELETE("/main_site_discounts/rules", controller.RemoveMainSiteModelDiscountRule)
			optionRoute.GET("/model_paid_quota_rules", controller.ListMainModelPaidQuotaRules)
			optionRoute.GET("/model_paid_quota_rules/models", controller.ListMainPaidQuotaRuleGroupModels)
			optionRoute.PUT("/model_paid_quota_rules", controller.UpdateMainModelPaidQuotaRule)
			optionRoute.GET("/channel_affinity_cache", controller.GetChannelAffinityCacheStats)
			optionRoute.DELETE("/channel_affinity_cache", controller.ClearChannelAffinityCache)
			optionRoute.POST("/rest_model_ratio", controller.ResetModelRatio)
			optionRoute.POST("/migrate_console_setting", controller.MigrateConsoleSetting)      // 用于迁移检测的旧键，下个版本会删除
			optionRoute.POST("/web_logo", controller.UploadWebLogo)                             // 上传网站logo
			optionRoute.POST("/web_colors", controller.SetWebColors)                            // 设置网站主色和辅色
			optionRoute.POST("/update_crypto_chain_config", controller.UpdateCryptoChainConfig) // 更新加密货币链配置
			optionRoute.POST("/update_crypto_rate", controller.UpdateCryptoRate)                // 更新加密货币汇率
			optionRoute.POST("/web_support", controller.SetWebSupport)                          // 设置网站客服
			optionRoute.POST("/add_version_log", controller.AddVersionLog)                      // 添加版本日志
			optionRoute.GET("/get_version_log", controller.GetAllVersionLog)                    // 获取所有版本日志
			optionRoute.GET("/get_version_log/:id", controller.GetVersionLogById)               // 获取版本日志详情
			optionRoute.PUT("/update_version_log/:id", controller.UpdateVersionLogById)         // 更新版本日志详情
			optionRoute.DELETE("/delete_version_log/:id", controller.DeleteVersionLogById)      // 删除版本日志
			// 微信服务号配置（主站管理员）
			optionRoute.GET("/wechat_official_config", controller.GetWechatOfficialConfig)
			optionRoute.POST("/wechat_official_config", controller.SaveWechatOfficialConfig)
			optionRoute.POST("/wechat_official_config/qrcode", controller.GenerateWechatOfficialQRCode)
			optionRoute.DELETE("/wechat_official_config", controller.DeleteWechatOfficialConfig)
		}

		// Telegram webhook 管理接口（管理员）
		telegramAdminRoute := apiRouter.Group("/telegram/admin")
		telegramAdminRoute.Use(middleware.RootAuth())
		{
			telegramAdminRoute.POST("/setWebhook", controller.SetTelegramWebhook)
			telegramAdminRoute.POST("/deleteWebhook", controller.DeleteTelegramWebhook)
			telegramAdminRoute.POST("/getWebhookInfo", controller.GetTelegramWebhookInfo)
		}

		// 加密货币公开读取接口（普通用户登录即可调用）
		optionReadRoute := apiRouter.Group("/option")
		optionReadRoute.Use(middleware.UserAuth())
		{
			optionReadRoute.GET("/get_crypto_chain_config", controller.GetCryptoChainConfig)  // 获取加密货币链配置
			optionReadRoute.GET("/get_crypto_rate", controller.GetCryptoRate)                 // 获取加密货币汇率
			optionReadRoute.POST("/wechat_qrcode", controller.UploadWechatCustomerQrcode)     // 上传微信客服二维码
			optionReadRoute.POST("/telegram_qrcode", controller.UploadTelegramCustomerQrcode) // 上传Telegram客服二维码
			optionReadRoute.POST("/qq_qrcode", controller.UploadQQCustomerQrcode)             // 上传QQ客服二维码
		}

		// 币种 Stripe 价格配置（管理后台）
		currencyStripeRoute := apiRouter.Group("/currency-stripe-config")
		currencyStripeRoute.Use(middleware.RootAuth())
		{
			currencyStripeRoute.GET("/", controller.GetAdminCurrencyStripeConfigs)
			currencyStripeRoute.PUT("/", controller.UpdateAdminCurrencyStripeConfig)
		}

		// Custom OAuth provider management (root only)
		customOAuthRoute := apiRouter.Group("/custom-oauth-provider")
		customOAuthRoute.Use(middleware.RootAuth())
		{
			customOAuthRoute.POST("/discovery", controller.FetchCustomOAuthDiscovery)
			customOAuthRoute.GET("/", controller.GetCustomOAuthProviders)
			customOAuthRoute.GET("/:id", controller.GetCustomOAuthProvider)
			customOAuthRoute.POST("/", controller.CreateCustomOAuthProvider)
			customOAuthRoute.PUT("/:id", controller.UpdateCustomOAuthProvider)
			customOAuthRoute.DELETE("/:id", controller.DeleteCustomOAuthProvider)
		}
		performanceRoute := apiRouter.Group("/performance")
		performanceRoute.Use(middleware.RootAuth())
		{
			performanceRoute.GET("/stats", controller.GetPerformanceStats)
			performanceRoute.DELETE("/disk_cache", controller.ClearDiskCache)
			performanceRoute.POST("/reset_stats", controller.ResetPerformanceStats)
			performanceRoute.POST("/gc", controller.ForceGC)
			performanceRoute.GET("/logs", controller.GetLogFiles)
			performanceRoute.DELETE("/logs", controller.CleanupLogFiles)
		}
		ratioSyncRoute := apiRouter.Group("/ratio_sync")
		ratioSyncRoute.Use(middleware.RootAuth())
		{
			ratioSyncRoute.GET("/channels", controller.GetSyncableChannels)
			ratioSyncRoute.POST("/fetch", controller.FetchUpstreamRatios)
		}
		channelMonitorRoute := apiRouter.Group("/channel-monitor")
		channelMonitorRoute.Use(middleware.AdminAuth())
		{
			channelMonitorRoute.GET("/catalog", controller.GetChannelMonitorCatalog)
			channelMonitorRoute.GET("/auto-test/status", middleware.RootAuth(), controller.GetAutomaticChannelTestStatus)
			channelMonitorRoute.GET("/auto-test/models", middleware.RootAuth(), controller.GetAutomaticChannelTestModels)
			channelMonitorRoute.PUT("/config", controller.SaveChannelMonitorConfig)
			channelMonitorRoute.DELETE("/config", controller.DeleteChannelMonitorConfig)
			channelMonitorRoute.GET("/preview", controller.PreviewChannelMonitorConfig)
			channelMonitorRoute.POST("/sync", controller.SyncChannelMonitorsNow)
			channelMonitorRoute.POST("/legacy/:channel_id/migrate", controller.MigrateLegacyChannelMonitor)
			channelMonitorRoute.DELETE("/legacy/:channel_id", controller.DeleteLegacyChannelMonitor)
		}

		channelRoute := apiRouter.Group("/channel")
		channelRoute.Use(middleware.AdminOrModuleAuth("channel"))
		{
			channelRoute.GET("/", controller.GetAllChannels)
			channelRoute.GET("/search", controller.SearchChannels)
			channelRoute.GET("/models", controller.ChannelListModels)
			channelRoute.GET("/models_enabled", controller.EnabledListModels)
			channelRoute.GET("/:id", controller.GetChannel)
			channelRoute.POST("/:id/key", middleware.RootAuth(), middleware.CriticalRateLimit(), middleware.DisableCache(), middleware.SecureVerificationRequired(), controller.GetChannelKey)
			channelRoute.GET("/test", controller.TestAllChannels)
			channelRoute.GET("/test/:id", controller.TestChannel)
			channelRoute.GET("/update_balance", controller.UpdateAllChannelsBalance)
			channelRoute.GET("/update_balance/:id", controller.UpdateChannelBalance)
			channelRoute.POST("/", controller.AddChannel)
			channelRoute.PUT("/", controller.UpdateChannel)
			channelRoute.DELETE("/disabled", controller.DeleteDisabledChannel)
			channelRoute.POST("/tag/disabled", controller.DisableTagChannels)
			channelRoute.POST("/tag/enabled", controller.EnableTagChannels)
			channelRoute.PUT("/tag", controller.EditTagChannels)
			channelRoute.DELETE("/:id", controller.DeleteChannel)
			channelRoute.POST("/batch", controller.DeleteChannelBatch)
			channelRoute.POST("/fix", controller.FixChannelsAbilities)
			channelRoute.GET("/fetch_models/:id", controller.FetchUpstreamModels)
			channelRoute.POST("/fetch_models", middleware.RootAuth(), controller.FetchModels)
			channelRoute.POST("/codex/oauth/start", controller.StartCodexOAuth)
			channelRoute.POST("/codex/oauth/complete", controller.CompleteCodexOAuth)
			channelRoute.POST("/:id/codex/oauth/start", controller.StartCodexOAuthForChannel)
			channelRoute.POST("/:id/codex/oauth/complete", controller.CompleteCodexOAuthForChannel)
			channelRoute.POST("/:id/codex/refresh", controller.RefreshCodexChannelCredential)
			channelRoute.GET("/:id/codex/usage", controller.GetCodexChannelUsage)
			channelRoute.GET("/:id/upstream_monitor/config", controller.GetChannelUpstreamMonitorConfig)
			channelRoute.PUT("/:id/upstream_monitor/config", controller.SaveChannelUpstreamMonitorConfig)
			channelRoute.GET("/:id/upstream_monitor", controller.GetChannelUpstreamMonitor)
			channelRoute.POST("/ollama/pull", controller.OllamaPullModel)
			channelRoute.POST("/ollama/pull/stream", controller.OllamaPullModelStream)
			channelRoute.DELETE("/ollama/delete", controller.OllamaDeleteModel)
			channelRoute.GET("/ollama/version/:id", controller.OllamaVersion)
			channelRoute.POST("/batch/tag", controller.BatchSetChannelTag)
			channelRoute.GET("/tag/models", controller.GetTagModels)
			channelRoute.POST("/copy/:id", controller.CopyChannel)
			channelRoute.POST("/multi_key/manage", controller.ManageMultiKeys)
			channelRoute.POST("/upstream_updates/apply", controller.ApplyChannelUpstreamModelUpdates)
			channelRoute.POST("/upstream_updates/apply_all", controller.ApplyAllChannelUpstreamModelUpdates)
			channelRoute.POST("/upstream_updates/detect", controller.DetectChannelUpstreamModelUpdates)
			channelRoute.POST("/upstream_updates/detect_all", controller.DetectAllChannelUpstreamModelUpdates)
		}
		tokenRoute := apiRouter.Group("/token")
		tokenRoute.Use(middleware.UserAuth())
		{
			tokenRoute.GET("/", controller.GetAllTokens)
			tokenRoute.GET("/search", middleware.SearchRateLimit(), controller.SearchTokens)
			tokenRoute.GET("/:id", controller.GetToken)
			tokenRoute.POST("/:id/key", middleware.CriticalRateLimit(), middleware.DisableCache(), controller.GetTokenKey)
			tokenRoute.POST("/", controller.AddToken)
			tokenRoute.PUT("/", controller.UpdateToken)
			tokenRoute.DELETE("/:id", controller.DeleteToken)
			tokenRoute.POST("/batch", controller.DeleteTokenBatch)
			tokenRoute.POST("/batch/keys", middleware.CriticalRateLimit(), middleware.DisableCache(), controller.GetTokenKeysBatch)
		}

		usageRoute := apiRouter.Group("/usage")
		usageRoute.Use(middleware.CORS(), middleware.CriticalRateLimit())
		{
			tokenUsageRoute := usageRoute.Group("/token")
			tokenUsageRoute.Use(middleware.TokenAuthReadOnly())
			{
				tokenUsageRoute.GET("/", controller.GetTokenUsage)
			}
		}

		redemptionRoute := apiRouter.Group("/redemption")
		redemptionRoute.Use(middleware.AdminOrModuleAuth("redemption"))
		{
			redemptionRoute.GET("/", controller.GetAllRedemptions)
			redemptionRoute.GET("/search", controller.SearchRedemptions)
			redemptionRoute.GET("/:id", controller.GetRedemption)
			redemptionRoute.POST("/", controller.AddRedemption)
			redemptionRoute.PUT("/", controller.UpdateRedemption)
			redemptionRoute.PUT("/sent", controller.UpdateRedemptionSent) // 批量标记/取消兑换码发放状态
			redemptionRoute.DELETE("/invalid", controller.DeleteInvalidRedemption)
			redemptionRoute.DELETE("/:id", controller.DeleteRedemption)
		}
		questionnaireAdminRoute := apiRouter.Group("/questionnaire") // 问卷管理（主站管理员）
		questionnaireAdminRoute.Use(middleware.AdminOrModuleAuth("questionSurvey"))
		{
			questionnaireAdminRoute.GET("", controller.GetUserQuestionnairesAdmin)
			questionnaireAdminRoute.GET("/", controller.GetUserQuestionnairesAdmin)
			questionnaireAdminRoute.DELETE("/:id", controller.DeleteUserQuestionnaire)
		}
		logRoute := apiRouter.Group("/log")
		logRoute.GET("/", middleware.AdminOrModuleAuth("callLog"), controller.GetAllLogs) // 使用日志(管理员)
		logRoute.DELETE("/", middleware.AdminOrModuleAuth("callLog"), controller.DeleteHistoryLogs)
		logRoute.GET("/stat", middleware.AdminOrModuleAuth("callLog"), controller.GetLogsStat)
		logRoute.GET("/calls", middleware.AdminOrModuleAuth("callLog"), controller.GetAdminCallLogs)
		logRoute.GET("/calls/stat", middleware.AdminOrModuleAuth("callLog"), controller.GetAdminCallLogsStat)
		logRoute.GET("/self/stat", middleware.UserAuth(), controller.GetLogsSelfStat)
		logRoute.GET("/channel_affinity_usage_cache", middleware.AdminOrModuleAuth("callLog"), controller.GetChannelAffinityUsageCacheStats)
		logRoute.GET("/search", middleware.AdminOrModuleAuth("callLog"), controller.SearchAllLogs)
		logRoute.GET("/self", middleware.UserAuth(), controller.GetUserLogs) // 使用日志(用户)
		logRoute.GET("/self/search", middleware.UserAuth(), middleware.SearchRateLimit(), controller.SearchUserLogs)

		dataRoute := apiRouter.Group("/data")
		dataRoute.GET("/self/invitee", middleware.UserAuth(), controller.GetSelfInviteeDashboardData)
		dataRoute.GET("/users", middleware.AdminOrModuleAuth("operational"), controller.GetQuotaDatesByUser)
		dataRoute.GET("/self", middleware.UserAuth(), controller.GetUserQuotaDates)                                        // 消耗与请求趋势(用户)
		dataRoute.GET("/", middleware.AdminOrModuleAuth("operational"), controller.GetAllQuotaDates)                       // 消耗与请求趋势(管理员)
		dataRoute.GET("/modelPopularRank", middleware.AdminOrModuleAuth("operational"), controller.GetAllModelPopularRank) // 模型热度排行(管理员)
		dataRoute.GET("/self/modelPopularRank", middleware.UserAuth(), controller.GetUserModelPopularRank)                 // 模型热度排行(用户)
		dataRoute.GET("/modelQuotaRadio", middleware.AdminOrModuleAuth("operational"), controller.GetAllModelQuotaRadio)   // 模型额度占比(管理员)
		dataRoute.GET("/self/modelQuotaRadio", middleware.UserAuth(), controller.GetUserModelQuotaRadio)                   // 模型额度占比(用户)

		billRoute := apiRouter.Group("/bill")
		billRoute.GET("/", middleware.UserAuth(), controller.GetAllBill)      // 账单中心数据概览(管理员全平台/站长与分站成员本站)
		billRoute.GET("/self", middleware.UserAuth(), controller.GetSelfBill) // 账单中心数据概览

		billRoute.GET("/distributor", middleware.UserAuth(), controller.GetDistributorBill) // 账单中心数据概览(分销商)

		// 运营中心接口
		providerRoute := apiRouter.Group("/provider")
		providerRoute.Use(middleware.UserAuth())
		{
			providerRoute.GET("/self", controller.GetProviderSelf)
			providerRoute.PUT("/self", controller.UpdateProviderSelf)
			providerRoute.PUT("/domains", controller.SaveProviderSelfDomains)
			providerRoute.POST("/domains", controller.CreateProviderSelfDomain)
			providerRoute.PUT("/domains/:domain_id", controller.UpdateProviderSelfDomain)
			providerRoute.DELETE("/domains/:domain_id", controller.DeleteProviderSelfDomain)
			providerRoute.GET("/config", controller.GetProviderSelfConfig)
			providerRoute.POST("/logo", controller.UploadProviderLogo)
			providerRoute.PUT("/config", controller.UpsertProviderSelfConfig)
			providerRoute.GET("/reward/config", controller.GetProviderRewardConfig)
			providerRoute.PUT("/reward/config", controller.UpsertProviderRewardConfig)
			providerRoute.GET("/reward/summary", controller.GetProviderRewardSummary)
			providerRoute.POST("/subscription/airdrop", controller.ProviderGrantAirdropSubscription)
			providerRoute.GET("/redemption", controller.GetProviderRedemptions)
			providerRoute.GET("/redemption/search", controller.SearchProviderRedemptions)
			providerRoute.POST("/redemption", controller.AddProviderRedemption)
			providerRoute.PUT("/redemption", controller.UpdateProviderRedemption)
			providerRoute.PUT("/redemption/sent", controller.UpdateProviderRedemptionSent) // 批量标记/取消本服务商兑换码发放状态
			providerRoute.DELETE("/redemption/invalid", controller.DeleteInvalidProviderRedemption)
			providerRoute.GET("/redemption/:id", controller.GetProviderRedemption)
			providerRoute.DELETE("/redemption/:id", controller.DeleteProviderRedemption)
			providerRoute.GET("/profits", controller.GetProviderProfits)
			providerRoute.GET("/logs", controller.GetProviderUserLogs)
			providerRoute.GET("/logs/stat", controller.GetProviderUserLogsStat)
			providerRoute.GET("/users", controller.GetProviderUsers)
			providerRoute.GET("/tree/users", controller.GetTreeProviderUsers) //服务商用户管理---tree型结构
			providerRoute.GET("/users/search", controller.SearchProviderUsers)
			providerRoute.GET("/users/:id/invitees", controller.GetProviderUserInvitees)
			providerRoute.GET("/users/:id/model_discounts", controller.ProviderGetUserModelDiscounts)
			providerRoute.PUT("/users/:id/model_discounts", controller.ProviderUpsertUserModelDiscount)
			providerRoute.DELETE("/users/:id/model_discounts", controller.ProviderDeleteUserModelDiscount)
			providerRoute.GET("/users/:id", controller.GetProviderUser)
			providerRoute.POST("/users", controller.CreateProviderUser)
			providerRoute.PUT("/users", controller.UpdateProviderUser)
			providerRoute.POST("/users/manage", controller.ManageProviderUser)
			providerRoute.DELETE("/users/:id", controller.DeleteProviderUser)
			// 服务商所有者管理其私有订阅套餐：模型候选列表、套餐增改、启停。
			// 与 Admin 订阅接口并行，但 provider_id 被强制绑定到当前服务商，仅能操作自有套餐。
			providerRoute.GET("/subscription/models", controller.ProviderListSubscriptionPlanModels)
			providerRoute.GET("/subscription/groups", controller.ProviderListSubscriptionPlanGroups)
			providerRoute.GET("/subscription/plan_group_models", controller.ListSubscriptionPlanGroupModels)
			providerRoute.GET("/subscription/plans", controller.ProviderListSubscriptionPlans)
			providerRoute.POST("/subscription/plans", controller.ProviderCreateSubscriptionPlan)
			providerRoute.PUT("/subscription/plans/:id", controller.ProviderUpdateSubscriptionPlan)
			providerRoute.PATCH("/subscription/plans/:id", controller.ProviderUpdateSubscriptionPlanStatus)
			providerRoute.GET("/base_models", controller.ListProviderBaseModels)
			// 模型定价自动同步：读取/保存开关、手动立即同步
			providerRoute.GET("/model_pricing/sync_config", controller.GetProviderModelPricingSyncConfig)
			providerRoute.PUT("/model_pricing/sync_config", controller.UpdateProviderModelPricingSyncConfig)
			providerRoute.POST("/model_pricing/sync", controller.SyncProviderModelPricing)
			providerRoute.GET("/model_pricing", controller.ListProviderModelPricing)
			providerRoute.POST("/model_pricing", controller.UpsertProviderModelPricing)
			providerRoute.PUT("/model_pricing", controller.UpsertProviderModelPricing)
			providerRoute.DELETE("/model_pricing/:id", controller.DeleteProviderModelPricing)
			providerRoute.POST("/withdraw/request", controller.AddProviderWithdrawRequest)    // 添加提现申请
			providerRoute.GET("/withdraw/list", controller.GetProviderWithdrawList)           // 提现申请列表
			providerRoute.GET("/withdraw/dashboard", controller.GetProviderWithdrawDashboard) // 提现申请数据概览
			providerRoute.POST("/withdraw/cancel", controller.CancelProviderWithdrawRequest)  // 取消提现申请
			providerRoute.GET("/options/:id", controller.GetProviderOptions)                  // 获取服务商配置
			providerRoute.PUT("/options/:id", controller.UpdateProviderOption)                // 更新服务商配置
			// 微信服务号配置（服务商管理员）
			providerRoute.GET("/wechat_official_config", controller.GetWechatOfficialConfig)
			providerRoute.POST("/wechat_official_config", controller.SaveWechatOfficialConfig)
			providerRoute.POST("/wechat_official_config/qrcode", controller.GenerateWechatOfficialQRCode)
			providerRoute.DELETE("/wechat_official_config", controller.DeleteWechatOfficialConfig)
			// 服务商 owner 问卷管理（本站记录）
			providerRoute.GET("/questionnaires", controller.GetProviderUserQuestionnaires)
			providerRoute.DELETE("/questionnaires/:id", controller.DeleteProviderUserQuestionnaire)
		}
		providerAdminRoute := apiRouter.Group("/provider/admin") //服务商管理
		providerAdminRoute.Use(middleware.AdminOrModuleAuth("provider"))
		{
			providerAdminRoute.GET("", controller.AdminListProviders)
			providerAdminRoute.GET("/", controller.AdminListProviders)
			providerAdminRoute.GET("/owner_candidates", controller.AdminListProviderOwnerCandidates)
			providerAdminRoute.POST("", controller.AdminCreateProvider)
			providerAdminRoute.POST("/", controller.AdminCreateProvider)
			providerAdminRoute.PUT("/:id", controller.AdminUpdateProvider)
			providerAdminRoute.DELETE("/:id", controller.AdminDisableProvider)
			providerAdminRoute.DELETE("/:id/permanent", controller.AdminDeleteProvider)
			providerAdminRoute.PUT("/:id/enable", controller.AdminEnableProvider)
			providerAdminRoute.POST("/logo", controller.AdminUploadProviderLogo)
			providerAdminRoute.PUT("/:id/config", controller.AdminUpsertProviderConfig)
			providerAdminRoute.GET("/:id/wechat_official_config", controller.GetWechatOfficialConfig)
			providerAdminRoute.POST("/:id/wechat_official_config", controller.SaveWechatOfficialConfig)
			providerAdminRoute.POST("/:id/wechat_official_config/qrcode", controller.GenerateWechatOfficialQRCode)
			providerAdminRoute.DELETE("/:id/wechat_official_config", controller.DeleteWechatOfficialConfig)
			providerAdminRoute.GET("/:id/options", controller.AdminGetProviderOptions)
			providerAdminRoute.PUT("/:id/options", controller.AdminUpdateProviderOption)
			providerAdminRoute.PUT("/:id/nav_modules", controller.AdminUpdateProviderNavModules)
			providerAdminRoute.GET("/:id/reward/config", controller.AdminGetProviderRewardConfig)
			providerAdminRoute.PUT("/:id/reward/config", controller.AdminUpsertProviderRewardConfig)
			providerAdminRoute.GET("/:id/reward/summary", controller.AdminGetProviderRewardSummary)
			providerAdminRoute.GET("/:id/profits", controller.AdminGetProviderProfits)
			providerAdminRoute.PUT("/:id/domains", controller.AdminSaveProviderDomains)
			providerAdminRoute.POST("/:id/domains", controller.AdminCreateProviderDomain)
			providerAdminRoute.PUT("/:id/domains/:domain_id", controller.AdminUpdateProviderDomain)
			providerAdminRoute.DELETE("/:id/domains/:domain_id", controller.AdminDeleteProviderDomain)
			providerAdminRoute.GET("/base_models", controller.AdminListProviderBaseModels)
			// 模型定价自动同步（管理员）：读取/保存开关、手动同步
			providerAdminRoute.GET("/:id/model_pricing/sync_config", controller.AdminGetProviderModelPricingSyncConfig)
			providerAdminRoute.PUT("/:id/model_pricing/sync_config", controller.AdminUpdateProviderModelPricingSyncConfig)
			providerAdminRoute.POST("/:id/model_pricing/sync", controller.AdminSyncProviderModelPricing)
			providerAdminRoute.GET("/:id/model_pricing", controller.AdminListProviderModelPricing)
			providerAdminRoute.GET("/:id/model_pricing/paid_quota_groups", middleware.RootAuth(), controller.ListProviderPaidQuotaRuleGroups)
			providerAdminRoute.POST("/:id/model_pricing", controller.AdminUpsertProviderModelPricing)
			providerAdminRoute.PUT("/:id/model_pricing", controller.AdminUpsertProviderModelPricing)
			providerAdminRoute.DELETE("/:id/model_pricing/:pricing_id", controller.AdminDeleteProviderModelPricing)
		}

		// 服务商利润汇总（管理员）：独立于"服务商管理"页面，单独授权
		providerAdminProfitsRoute := apiRouter.Group("/provider/admin")
		providerAdminProfitsRoute.Use(middleware.AdminOrModuleAuth("providerProfits"))
		{
			providerAdminProfitsRoute.GET("/profits", controller.AdminGetProviderProfitOverview)
		}

		// 提现审核（管理员）：独立于"服务商管理"页面，单独授权
		providerAdminWithdrawRoute := apiRouter.Group("/provider/admin")
		providerAdminWithdrawRoute.Use(middleware.AdminOrModuleAuth("providerWithdraw"))
		{
			providerAdminWithdrawRoute.GET("/withdraw/list", controller.AdminGetProviderWithdrawList)            // 提现申请列表
			providerAdminWithdrawRoute.GET("/withdraw/dashboard", controller.AdminGetProviderWithdrawDashboard)  // 提现申请数据概览
			providerAdminWithdrawRoute.POST("/withdraw/approve", controller.AdminApproveProviderWithdrawRequest) // 提现申请审核
		}

		// 微信二维码：主站管理员(role>=管理员)与分站站长(provider owner)可调用。
		// 具体鉴权由 controller 内部负责（与 UpdatePricingSort 一致）。
		//
		// 【测试/正式切换】下面两条路由二选一：
		//   - 正式环境：保留“永久二维码”那行，注释掉“临时二维码”那行（当前状态）。
		//   - 联调测试：注释掉“永久二维码”那行，启用“临时二维码”那行（有效期为 10 分钟）。
		wechatQRCodeRoute := apiRouter.Group("/wechat")
		wechatQRCodeRoute.Use(middleware.UserAuth())
		{
			wechatQRCodeRoute.POST("/qrcode", controller.CreateWechatPermanentQRCode) // 生成永久二维码（正式环境）
			//wechatQRCodeRoute.POST("/qrcode", controller.CreateWechatTemporaryQRCode) // 生成临时二维码（10 分钟过期，仅联调测试）
		}

		// 运营数据模块接口
		operationRoute := apiRouter.Group("/operation")
		{
			operationRoute.GET("/providers", middleware.AdminOrModuleAuth("operational"), controller.GetProviders) // 服务商列表
			operationRoute.GET("/dashboard", middleware.UserAuth(), controller.GetDashboardByPeriod)               // 看板数据
			operationRoute.GET("/records", middleware.UserAuth(), controller.GetRecords)                           // 列表数据
		}

		logRoute.Use(middleware.CORS(), middleware.CriticalRateLimit())
		{
			logRoute.GET("/token", middleware.TokenAuthReadOnly(), controller.GetLogByKey)
		}
		groupRoute := apiRouter.Group("/group")
		groupRoute.Use(middleware.AdminOrAnyModuleAuth()) // 分组列表为管理页面共享查询，持有任意主站模块权限即可
		{
			groupRoute.GET("/", controller.GetGroups)
		}

		prefillGroupRoute := apiRouter.Group("/prefill_group")
		prefillGroupRoute.Use(middleware.AdminOrModuleAuth("models", "channel")) // 渠道与模型编辑弹窗共用
		{
			prefillGroupRoute.GET("/", controller.GetPrefillGroups)
			prefillGroupRoute.POST("/", controller.CreatePrefillGroup)
			prefillGroupRoute.PUT("/", controller.UpdatePrefillGroup)
			prefillGroupRoute.DELETE("/:id", controller.DeletePrefillGroup)
		}

		mjRoute := apiRouter.Group("/mj")
		mjRoute.GET("/self", middleware.UserAuth(), controller.GetUserMidjourney)
		mjRoute.GET("/", middleware.AdminOrModuleAuth("callLog"), controller.GetAllMidjourney)

		taskRoute := apiRouter.Group("/task")
		{
			taskRoute.GET("/self", middleware.UserAuth(), controller.GetUserTask)
			taskRoute.GET("/", middleware.AdminOrModuleAuth("callLog"), controller.GetAllTask)
		}

		vendorRoute := apiRouter.Group("/vendors")
		vendorRoute.Use(middleware.AdminOrModuleAuth("models"))
		{
			vendorRoute.GET("/", controller.GetAllVendors)
			vendorRoute.GET("/search", controller.SearchVendors)
			vendorRoute.GET("/:id", controller.GetVendorMeta)
			vendorRoute.POST("/", controller.CreateVendorMeta)
			vendorRoute.PUT("/", controller.UpdateVendorMeta)
			vendorRoute.DELETE("/:id", controller.DeleteVendorMeta)
		}

		modelsRoute := apiRouter.Group("/models")
		modelsRoute.Use(middleware.AdminOrModuleAuth("models"))
		{
			modelsRoute.GET("/sync_upstream/preview", controller.SyncUpstreamPreview)
			modelsRoute.POST("/sync_upstream", controller.SyncUpstreamModels)
			modelsRoute.GET("/missing", controller.GetMissingModels)
			modelsRoute.GET("/", controller.GetAllModelsMeta)
			modelsRoute.GET("/search", controller.SearchModelsMeta)
			modelsRoute.POST("/translate", controller.TranslateModelContent)
			modelsRoute.GET("/:id", controller.GetModelMeta)
			modelsRoute.POST("/", controller.CreateModelMeta)
			modelsRoute.PUT("/", controller.UpdateModelMeta)
			modelsRoute.DELETE("/:id", controller.DeleteModelMeta)
		}

		// Deployments (model deployment management)
		deploymentsRoute := apiRouter.Group("/deployments")
		deploymentsRoute.Use(middleware.AdminOrModuleAuth("deployment"))
		{
			deploymentsRoute.GET("/settings", controller.GetModelDeploymentSettings)
			deploymentsRoute.POST("/settings/test-connection", controller.TestIoNetConnection)
			deploymentsRoute.GET("/", controller.GetAllDeployments)
			deploymentsRoute.GET("/search", controller.SearchDeployments)
			deploymentsRoute.POST("/test-connection", controller.TestIoNetConnection)
			deploymentsRoute.GET("/hardware-types", controller.GetHardwareTypes)
			deploymentsRoute.GET("/locations", controller.GetLocations)
			deploymentsRoute.GET("/available-replicas", controller.GetAvailableReplicas)
			deploymentsRoute.POST("/price-estimation", controller.GetPriceEstimation)
			deploymentsRoute.GET("/check-name", controller.CheckClusterNameAvailability)
			deploymentsRoute.POST("/", controller.CreateDeployment)

			deploymentsRoute.GET("/:id", controller.GetDeployment)
			deploymentsRoute.GET("/:id/logs", controller.GetDeploymentLogs)
			deploymentsRoute.GET("/:id/containers", controller.ListDeploymentContainers)
			deploymentsRoute.GET("/:id/containers/:container_id", controller.GetContainerDetails)
			deploymentsRoute.PUT("/:id", controller.UpdateDeployment)
			deploymentsRoute.PUT("/:id/name", controller.UpdateDeploymentName)
			deploymentsRoute.POST("/:id/extend", controller.ExtendDeployment)
			deploymentsRoute.DELETE("/:id", controller.DeleteDeployment)
		}

		// 抖音私信卡片管理：数据在外部服务，本地仅代理转发（Bearer API Key 由系统设置提供）
		douyinCardRoute := apiRouter.Group("/douyin_card")
		douyinCardRoute.Use(middleware.AdminAuth())
		{
			douyinCardRoute.GET("/", controller.GetDouyinCards)
			douyinCardRoute.POST("/", controller.AddDouyinCard)
			douyinCardRoute.PUT("/", controller.UpdateDouyinCard)
			douyinCardRoute.DELETE("/:id", controller.DeleteDouyinCard)
			// 基础URL（只读）：供控制台「复制」按钮拼接卡片链接 {基础URL}/?id={卡片ID}
			douyinCardRoute.GET("/base_url", controller.GetDouyinCardBaseUrl)
			// 卡片图片上传（私信卡片 Logo / 推广链接微信头像、二维码）：
			// 保存在本站 static/card 目录，返回 URL 由前端随卡片数据提交给外部接口
			douyinCardRoute.POST("/upload", middleware.RequestBodyLimit(controller.DouyinCardImageBodyLimit), controller.UploadDouyinCardImage)
		}

		// 支付对账
		wechatTradeBillRoute := apiRouter.Group("/wechat_trade_bill")
		wechatTradeBillRoute.Use(middleware.AdminOrModuleAuth("reconciliation"))
		{
			wechatTradeBillRoute.GET("/stat", controller.GetWechatTradeBillStat)
			wechatTradeBillRoute.GET("/list", controller.GetWechatTradeBillList)
			wechatTradeBillRoute.GET("/:id", controller.GetWechatTradeBillDetail)
			wechatTradeBillRoute.POST("/run", controller.RunWechatTradeBill)
		}
		//CLI Proxy API接口集成进allrouter中
		voRoute := apiRouter.Group("/v0")
		//voRoute.Use(middleware.UserAuth())
		{

			//
			managementRoute := voRoute.Group("/management")
			managementRoute.Use(middleware.UserAuth())
			//managementRoute.Use(middleware.CriticalRateLimit()) //关键接口限流中间件”，用来防刷、防爆破
			managementRoute.GET("/qwen-auth-url", controller.GetQwenAuthUrl)
			managementRoute.GET("/codex-auth-url", controller.GetCodexAuthUrl)
			managementRoute.GET("/anthropic-auth-url", controller.GetAnthropicAuthUrl)
			managementRoute.GET("/antigravity-auth-url", controller.GetAntigravityAuthUrl)
			managementRoute.GET("/gemini-cli-auth-url", middleware.CriticalRateLimit(), controller.GetGeminiCliAuthUrl)
			managementRoute.GET("/kimi-auth-url", controller.GetKimiAuthUrl)
			managementRoute.POST("/iflow-auth-url", controller.IflowAuth)
			managementRoute.POST("/oauth-callback", controller.OAuthCallBack)
			managementRoute.GET("/get-auth-status", controller.GetAuthStatus)
			managementRoute.GET("/useroauths", middleware.CriticalRateLimit(), controller.GetUserOAuths)
			managementRoute.DELETE("/oauthDelete/:id", middleware.CriticalRateLimit(), controller.DeleteOAuth)
			managementRoute.GET("/downloadoauth", middleware.CriticalRateLimit(), controller.DownloadOauth)
			managementRoute.POST("/auth-files/status", middleware.CriticalRateLimit(), controller.UpdateAuthFileStatus)
			managementRoute.GET("/get-oauth-success-count", middleware.CriticalRateLimit(), controller.GetUserAuthSuccessCount)
		}
		//voRoute := apiRouter.Group("/v0/admin")
		voAdminRoute := voRoute.Group("/admin")
		{
			voAdminRoute.Use(middleware.AdminAuth())
			adminManagementRoute := voAdminRoute.Group("/management")
			//商家入驻文件所有列表
			adminManagementRoute.GET("/useroauths", middleware.CriticalRateLimit(), controller.GetAllUserOAuths)

		}

	}
}
