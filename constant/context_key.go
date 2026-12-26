package constant

type ContextKey string

const (
	ContextKeyTokenCountMeta  ContextKey = "token_count_meta"
	ContextKeyPromptTokens    ContextKey = "prompt_tokens"
	ContextKeyEstimatedTokens ContextKey = "estimated_tokens"

	ContextKeyOriginalModel    ContextKey = "original_model"
	ContextKeyRequestStartTime ContextKey = "request_start_time"

	/* token related keys */
	ContextKeyTokenUnlimited         ContextKey = "token_unlimited_quota"
	ContextKeyTokenKey               ContextKey = "token_key"
	ContextKeyTokenId                ContextKey = "token_id"
	ContextKeyTokenGroup             ContextKey = "token_group"
	ContextKeyTokenSpecificChannelId ContextKey = "specific_channel_id"
	ContextKeyTokenModelLimitEnabled ContextKey = "token_model_limit_enabled"
	ContextKeyTokenModelLimit        ContextKey = "token_model_limit"
	ContextKeyTokenCrossGroupRetry   ContextKey = "token_cross_group_retry"

	/* channel related keys */
	ContextKeyChannelId                ContextKey = "channel_id"
	ContextKeyChannelName              ContextKey = "channel_name"
	ContextKeyChannelCreateTime        ContextKey = "channel_create_time"
	ContextKeyChannelBaseUrl           ContextKey = "base_url"
	ContextKeyChannelType              ContextKey = "channel_type"
	ContextKeyChannelSetting           ContextKey = "channel_setting"
	ContextKeyChannelOtherSetting      ContextKey = "channel_other_setting"
	ContextKeyChannelParamOverride     ContextKey = "param_override"
	ContextKeyChannelHeaderOverride    ContextKey = "header_override"
	ContextKeyChannelOrganization      ContextKey = "channel_organization"
	ContextKeyChannelAutoBan           ContextKey = "auto_ban"
	ContextKeyChannelModelMapping      ContextKey = "model_mapping"
	ContextKeyChannelStatusCodeMapping ContextKey = "status_code_mapping"
	ContextKeyChannelIsMultiKey        ContextKey = "channel_is_multi_key"
	ContextKeyChannelMultiKeyIndex     ContextKey = "channel_multi_key_index"
	ContextKeyChannelKey               ContextKey = "channel_key"

	ContextKeyAutoGroup           ContextKey = "auto_group"
	ContextKeyAutoGroupIndex      ContextKey = "auto_group_index"
	ContextKeyAutoGroupRetryIndex ContextKey = "auto_group_retry_index"

	/* user related keys */
	ContextKeyUserId      ContextKey = "id"
	ContextKeyUserSetting ContextKey = "user_setting"
	ContextKeyUserQuota   ContextKey = "user_quota"
	ContextKeyUserStatus  ContextKey = "user_status"
	ContextKeyUserEmail   ContextKey = "user_email"
	ContextKeyUserGroup   ContextKey = "user_group"
	ContextKeyUsingGroup  ContextKey = "group"
	ContextKeyUserName    ContextKey = "username"

	ContextKeyProviderId               ContextKey = "provider_id"
	ContextKeyUserProviderId           ContextKey = "user_provider_id"
	ContextKeyProviderOwnerUserId      ContextKey = "provider_owner_user_id"
	ContextKeyProviderDomain           ContextKey = "provider_domain"
	ContextKeyProviderPublicModel      ContextKey = "provider_public_model"
	ContextKeyProviderBaseModel        ContextKey = "provider_base_model"
	ContextKeyProviderPricingId        ContextKey = "provider_pricing_id"
	ContextKeyProviderRelayPricing     ContextKey = "provider_relay_pricing"
	ContextKeyProviderPricingType      ContextKey = "provider_pricing_type"
	ContextKeyProviderPricingRatio     ContextKey = "provider_pricing_ratio"
	ContextKeyProviderDeltaRatio       ContextKey = "provider_delta_model_ratio"
	ContextKeyProviderDeltaPrice       ContextKey = "provider_delta_model_price"
	ContextKeyProviderImportPriceRatio ContextKey = "provider_import_price_ratio"
	// ContextKeyProviderImportCachePriceRatio 服务商缓存成本折扣（0=未设置，读取时按原价 1 计费，不跟随 import price ratio）
	ContextKeyProviderImportCachePriceRatio ContextKey = "provider_import_cache_price_ratio"
	ContextKeyProviderBaseQuota             ContextKey = "provider_base_quota"
	ContextKeyProviderUserQuota             ContextKey = "provider_user_quota"
	ContextKeyProviderPaidQuota             ContextKey = "provider_paid_quota"
	ContextKeyProviderCoveredCost           ContextKey = "provider_covered_cost_quota"
	ContextKeyProviderOwnerCost             ContextKey = "provider_owner_cost_quota"
	ContextKeyProviderProfitQuota           ContextKey = "provider_profit_quota"

	ContextKeyLocalCountTokens ContextKey = "local_count_tokens"

	ContextKeySystemPromptOverride ContextKey = "system_prompt_override"

	// ContextKeyFileSourcesToCleanup stores file sources that need cleanup when request ends
	ContextKeyFileSourcesToCleanup ContextKey = "file_sources_to_cleanup"

	// ContextKeyAdminRejectReason stores an admin-only reject/block reason extracted from upstream responses.
	// It is not returned to end users, but can be persisted into consume/error logs for debugging.
	ContextKeyAdminRejectReason ContextKey = "admin_reject_reason"

	ContextKeyModelContentAuditResponseText  ContextKey = "model_content_audit_response_text"
	ContextKeyModelContentAuditReasoningText ContextKey = "model_content_audit_reasoning_text"

	ContextKeyResponseStreamStatus ContextKey = "response_stream_status"

	// ContextKeyLanguage stores the user's language preference for i18n
	ContextKeyLanguage ContextKey = "language"
	ContextKeyIsStream ContextKey = "is_stream"
)
