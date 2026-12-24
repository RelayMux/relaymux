package domain

type PortalModulesConfig struct {
	Overview   bool `json:"overview"`
	Models     bool `json:"models"`
	Keys       bool `json:"keys"`
	Usage      bool `json:"usage"`
	Tasks      bool `json:"tasks"`
	Billing    bool `json:"billing"`
	Plans      bool `json:"plans"`
	Playground bool `json:"playground"`
}

type ConsoleConfig struct {
	RegistrationEnabled bool                `json:"registration_enabled"`
	PortalModules       PortalModulesConfig `json:"portal_modules"`
	RedeemPurchaseURL   string              `json:"redeem_purchase_url,omitempty"`
	// Pointer fields keep ConsoleConfig comparable while distinguishing an
	// omitted patch from an explicit empty list ([] clears stored entries).
	FAQItems           *[]FAQItem         `json:"faq_items,omitempty"`
	GatewayEndpoints   *[]GatewayEndpoint `json:"gateway_endpoints,omitempty"`
	FooterLinks        *FooterLinksConfig `json:"footer_links,omitempty"`
	CORSAllowedOrigins *[]string          `json:"cors_allowed_origins,omitempty"`
}

func DefaultConsoleConfig() ConsoleConfig {
	return ConsoleConfig{
		RegistrationEnabled: false,
		PortalModules: PortalModulesConfig{
			Overview:   true,
			Models:     true,
			Keys:       true,
			Usage:      true,
			Tasks:      true,
			Billing:    true,
			Plans:      true,
			Playground: true,
		},
	}
}

func (c ConsoleConfig) Validate() error {
	if err := c.validateFAQItems(); err != nil {
		return err
	}
	if err := c.validateGatewayEndpoints(); err != nil {
		return err
	}
	if err := c.validateFooterLinks(); err != nil {
		return err
	}
	if err := c.validateCORSAllowedOrigins(); err != nil {
		return err
	}
	return c.validateRedeemPurchaseURL()
}

// CommerceSettingsPatch merges onto stored commerce settings; nil fields keep stored values.
type CommerceSettingsPatch struct {
	Revision         *int64    `json:"revision"`
	BaseCurrency     *Currency `json:"base_currency"`
	MarginFloorBPS   *int64    `json:"margin_floor_bps"`
	SyncFX           *bool     `json:"sync_fx"`
	DefaultRetailPPM *int64    `json:"default_retail_ppm,string,omitempty"`
}

type GuardrailsSettingsPatch struct {
	RuleCategories      *[]string                          `json:"rule_categories,omitempty"`
	ExternalEndpoints   *[]GuardrailsExternalEndpointPatch `json:"external_endpoints,omitempty"`
	ExternalProvider    *string                            `json:"external_provider"`
	ExternalStage       *string                            `json:"external_stage"`
	CheckLatestUserOnly *bool                              `json:"check_latest_user_only"`
	CacheTTLSec         *int                               `json:"cache_ttl_sec"`
	BlockControversial  *bool                              `json:"block_controversial"`
	Mode                *string                            `json:"mode"`
	FailurePolicy       *string                            `json:"failure_policy"`
	ExternalURL         *string                            `json:"external_url"`
	ExternalModel       *string                            `json:"external_model"`
	ExternalAPIKey      *string                            `json:"external_api_key"`
	ExternalTimeoutMs   *int                               `json:"external_timeout_ms"`
	ExemptTiers         *[]string                          `json:"exempt_tiers"`
	ExemptModels        *[]string                          `json:"exempt_models"`
}

type PaymuxSettingsPatch struct {
	CurrencyUnits *map[Currency]int64 `json:"currency_units"`
	Enabled       *bool               `json:"enabled"`
	Endpoint      *string             `json:"endpoint"`
	Secret        *string             `json:"secret"`
}

type S3SettingsPatch struct {
	Enabled         *bool   `json:"enabled"`
	Endpoint        *string `json:"endpoint"`
	Region          *string `json:"region"`
	Bucket          *string `json:"bucket"`
	Prefix          *string `json:"prefix"`
	AccessKeyID     *string `json:"access_key_id"`
	SecretAccessKey *string `json:"secret_access_key"`
	ForcePathStyle  *bool   `json:"force_path_style"`
	SignedURLTTLSec *int    `json:"signed_url_ttl_sec"`
	RetentionDays   *int    `json:"retention_days"`
	MaxStageBytes   *int64  `json:"max_stage_bytes"`
	ScheduleHours   *int    `json:"schedule_hours"`
}

type PortalModulesPatch struct {
	Overview   *bool `json:"overview"`
	Models     *bool `json:"models"`
	Keys       *bool `json:"keys"`
	Usage      *bool `json:"usage"`
	Tasks      *bool `json:"tasks"`
	Billing    *bool `json:"billing"`
	Plans      *bool `json:"plans"`
	Playground *bool `json:"playground"`
}

type ConsoleConfigPatch struct {
	RegistrationEnabled *bool               `json:"registration_enabled"`
	PortalModules       *PortalModulesPatch `json:"portal_modules"`
	RedeemPurchaseURL   *string             `json:"redeem_purchase_url"`
	FAQItems            *[]FAQItem          `json:"faq_items"`
	GatewayEndpoints    *[]GatewayEndpoint  `json:"gateway_endpoints"`
	FooterLinks         *FooterLinksConfig  `json:"footer_links"`
	CORSAllowedOrigins  *[]string           `json:"cors_allowed_origins"`
}

type SettingsAtomicPatch struct {
	Commerce      *CommerceSettingsPatch   `json:"commerce"`
	Guardrails    *GuardrailsSettingsPatch `json:"guardrails"`
	Paymux        *PaymuxSettingsPatch     `json:"paymux"`
	MediaS3       *S3SettingsPatch         `json:"media_s3"`
	BackupS3      *S3SettingsPatch         `json:"backup_s3"`
	ConsoleConfig *ConsoleConfigPatch      `json:"console_config"`
}

func (p SettingsAtomicPatch) IsEmpty() bool {
	return p.Commerce == nil && p.Guardrails == nil && p.Paymux == nil &&
		p.MediaS3 == nil && p.BackupS3 == nil && p.ConsoleConfig == nil
}

type SettingsSnapshot struct {
	Settings      CommerceSettings   `json:"settings"`
	Guardrails    GuardrailsSettings `json:"guardrails"`
	Paymux        PaymuxSettings     `json:"paymux"`
	MediaS3       S3Config           `json:"media_s3"`
	BackupS3      S3Config           `json:"backup_s3"`
	ConsoleConfig ConsoleConfig      `json:"console_config"`
}
