package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/netip"
	"path"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/brand"
	"github.com/RelayMux/relaymux/internal/catalog"
	"github.com/RelayMux/relaymux/internal/compute"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/guardrails"
	"github.com/RelayMux/relaymux/internal/ledger"
	"github.com/RelayMux/relaymux/internal/media"
	"github.com/RelayMux/relaymux/internal/multimodal"
	"github.com/RelayMux/relaymux/internal/ops"
	"github.com/RelayMux/relaymux/internal/payment"
	"github.com/RelayMux/relaymux/internal/pluginrt"
	"github.com/RelayMux/relaymux/internal/pricing"
	"github.com/RelayMux/relaymux/internal/pricingsync"
	"github.com/RelayMux/relaymux/internal/ratelimit"
	"github.com/RelayMux/relaymux/internal/router"
	"github.com/RelayMux/relaymux/internal/store"
	"github.com/RelayMux/relaymux/internal/subscription"
)

// Store defines the minimal persistence contract needed by the HTTP edge in M0.
type Store interface {
	Driver() store.Driver
	PingContext(ctx context.Context) error
	ResolveBrandByHost(ctx context.Context, host string) (domain.BrandConfig, error)
}

// Option customizes Server construction (used e.g. to pass custom egress SSRF policy in tests).
type Option func(*serverOptions)

type serverOptions struct {
	egressOpts        egress.Options
	holdConfig        ledger.HoldConfig
	guardrailsHook    guardrails.Hook
	multimodalOpts    []multimodal.Option
	computeOpts       []compute.Option
	proxyProbeURL     string
	registerMaxReq    int
	registerWindow    time.Duration
	authActionMaxReq  int
	authActionWindow  time.Duration
	loginGuardClock   func() time.Time
	trustedProxies    []netip.Prefix
	probeBatchTimeout time.Duration
}

// WithProxyProbeURLForTest overrides the fixed server-controlled proxy probe endpoint in tests only.
func WithProxyProbeURLForTest(url string) Option {
	return func(o *serverOptions) {
		o.proxyProbeURL = strings.TrimSpace(url)
	}
}

// WithMultimodalOptions customizes the M3 multimodal async engine (e.g. dev HTTP webhooks in tests).
func WithMultimodalOptions(opts ...multimodal.Option) Option {
	return func(o *serverOptions) {
		o.multimodalOpts = append(o.multimodalOpts, opts...)
	}
}

// WithComputeOptions configures the optional M8 managed compute control plane.
func WithComputeOptions(opts ...compute.Option) Option {
	return func(o *serverOptions) {
		o.computeOpts = append(o.computeOpts, opts...)
	}
}

// WithEgressOptions overrides the default isolated egress pool options.
func WithEgressOptions(opts egress.Options) Option {
	return func(o *serverOptions) {
		o.egressOpts = opts
	}
}

// WithProviderProbeTimeoutForTest shortens the batch probe timeout in tests only; it can never exceed 10s.
func WithProviderProbeTimeoutForTest(d time.Duration) Option {
	return func(o *serverOptions) {
		if d > 0 && d <= probeBatchMaxTimeout {
			o.probeBatchTimeout = d
		}
	}
}

// WithHoldConfig overrides the default dynamic pre-hold bounds.
func WithHoldConfig(cfg ledger.HoldConfig) Option {
	return func(o *serverOptions) {
		o.holdConfig = cfg
	}
}

// WithGuardrailsHook injects a custom Pre/Post content safety hook (defaults to NoopHook).
func WithGuardrailsHook(h guardrails.Hook) Option {
	return func(o *serverOptions) {
		o.guardrailsHook = h
	}
}

// WithRegisterRateLimitForTest overrides the per-IP self-registration limiter in tests only.
func WithRegisterRateLimitForTest(maxReq int, window time.Duration) Option {
	return func(o *serverOptions) {
		if maxReq > 0 {
			o.registerMaxReq = maxReq
		}
		if window > 0 {
			o.registerWindow = window
		}
	}
}

// Server serves health probes, public brand metadata, AI discovery endpoints,
// the embedded React SPA, the 4-protocol LLM data plane, and minimal M1 admin CRUD.
type Server struct {
	store             Store
	fullStore         *store.Store
	brand             *brand.Resolver
	egress            *egress.Pool
	auth              *auth.Service
	ratelimit         *ratelimit.Enforcer
	registerLimiter   *ratelimit.IPLimiter
	authActionLimiter *ratelimit.IPLimiter
	loginGuard        *ratelimit.LoginGuard
	trustedProxies    []netip.Prefix
	catalog           *catalog.Service
	router            *router.Router
	ledger            *ledger.Service
	fx                *pricing.FXService
	pricingsync       *pricingsync.Service
	subscription      *subscription.Service
	payment           *payment.Service
	media             *media.Service
	plugins           *pluginrt.Runtime
	multimodal        *multimodal.Service
	compute           *compute.Service
	backup            *ops.BackupService
	guardrails        *guardrails.Evaluator
	guardrailEngine   *guardrails.Engine
	webFS             fs.FS
	indexHTML         []byte
	version           string
	proxyProbeURL     string
	probeSem          chan struct{}
	probeBatchTimeout time.Duration
	logger            *slog.Logger
	mux               *http.ServeMux
}

// NewServer constructs the HTTP handler, wiring M1 subsystems automatically when backed by *store.Store.
func NewServer(st Store, webFS fs.FS, version string, logger *slog.Logger, opts ...Option) (*Server, error) {
	if st == nil {
		return nil, fmt.Errorf("%w: store is required", domain.ErrInvalidConfig)
	}
	if logger == nil {
		logger = slog.Default()
	}
	if strings.TrimSpace(version) == "" {
		version = "0.2.0-m1"
	}

	so := serverOptions{
		holdConfig:        ledger.DefaultHoldConfig(),
		registerMaxReq:    5,
		registerWindow:    10 * time.Minute,
		authActionMaxReq:  30,
		authActionWindow:  time.Minute,
		probeBatchTimeout: probeBatchMaxTimeout,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&so)
		}
	}

	var indexHTML []byte
	if webFS != nil {
		if raw, err := fs.ReadFile(webFS, "index.html"); err == nil {
			indexHTML = raw
		}
	}

	s := &Server{
		store:             st,
		brand:             brand.NewResolver(st, logger),
		webFS:             webFS,
		indexHTML:         indexHTML,
		version:           version,
		proxyProbeURL:     defaultProxyProbeURL,
		probeSem:          make(chan struct{}, probeBatchMaxConcurrency),
		probeBatchTimeout: so.probeBatchTimeout,
		logger:            logger,
		mux:               http.NewServeMux(),
		registerLimiter:   ratelimit.NewIPLimiter(so.registerMaxReq, so.registerWindow),
		authActionLimiter: ratelimit.NewIPLimiter(so.authActionMaxReq, so.authActionWindow),
		loginGuard:        ratelimit.NewLoginGuard(so.loginGuardClock),
		trustedProxies:    so.trustedProxies,
	}
	if so.proxyProbeURL != "" {
		s.proxyProbeURL = so.proxyProbeURL
	}
	if full, ok := st.(*store.Store); ok {
		pool := egress.NewPool(so.egressOpts)
		s.fullStore = full
		s.egress = pool
		s.fx = pricing.NewFXService(full, pool, logger)
		s.pricingsync = pricingsync.NewService(full, pool)
		s.subscription = subscription.NewService(full)
		s.payment = payment.NewService(full, payment.NewPaymuxAdapter(pool))
		s.media = media.NewService(full, pool)
		s.plugins = pluginrt.NewRuntime(pool)
		s.guardrailEngine = guardrails.NewEngine(full, pool, logger)
		grHook := so.guardrailsHook
		if grHook == nil {
			grHook = s.guardrailEngine
		}
		s.guardrails = guardrails.NewEvaluator(grHook, logger)
		s.auth = auth.NewService(full)
		s.auth.SetTrustedProxies(so.trustedProxies)
		s.ratelimit = ratelimit.NewEnforcer()
		s.catalog = catalog.NewService(full, pool)
		s.router = router.New(full)
		s.ledger = ledger.NewService(full, so.holdConfig)
		s.multimodal = multimodal.NewService(full, pool, s.catalog, s.router, s.ledger, s.media, s.plugins, logger, so.multimodalOpts...)
		s.compute = compute.NewService(full, pool, s.catalog, logger, so.computeOpts...)
		s.backup = ops.NewBackupService(full, pool, logger)
		s.seedBuiltinPlugins(context.Background())
		s.seedBuiltinComputeArtifacts(context.Background())
		if s.compute.Enabled() {
			if n, recErr := s.compute.RecoverOnBoot(context.Background()); recErr != nil {
				logger.Warn("compute boot recovery failed", "error", recErr)
			} else if n > 0 {
				logger.Info("marked interrupted compute jobs for reconciliation", "count", n)
			}
		}
	}
	s.registerRoutes()
	return s, nil
}

// AuthService exposes auth.Service for startup admin bootstrapping.
func (s *Server) AuthService() *auth.Service {
	return s.auth
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ctx := context.WithValue(r.Context(), ctxKeyClientIP, s.clientIP(r))
	s.mux.ServeHTTP(w, r.WithContext(ctx))
}

func (s *Server) registerRoutes() {
	s.mux.HandleFunc("GET /health", s.handleHealth)
	s.mux.HandleFunc("GET /api/v1/brand", s.handleBrand)
	s.mux.HandleFunc("GET /llms.txt", s.handleLLMsTxt)
	s.mux.HandleFunc("GET /openapi.json", s.handleOpenAPI)
	s.mux.HandleFunc("POST /mcp", s.handleMCP)

	if s.fullStore != nil {
		// Data-plane 4-protocol LLM endpoints (keyless 401 probe guard enforced on all).
		s.mux.HandleFunc("POST /v1/chat/completions", s.handleOpenAIChat)
		s.mux.HandleFunc("POST /v1/responses", s.handleOpenAIResponses)
		s.mux.HandleFunc("POST /v1/embeddings", s.handleOpenAIEmbeddings)
		s.mux.HandleFunc("POST /v1/rerank", s.handleRerank)
		s.mux.HandleFunc("POST /v1/messages", s.handleAnthropicMessages)
		s.mux.HandleFunc("POST /v1beta/models/", s.handleGeminiModels)
		s.mux.HandleFunc("GET /v1/models", s.handleDataModels)
		s.mux.HandleFunc("GET /v1/usage", s.handleDataUsage)
		s.mux.HandleFunc("POST /v1/images/generations", s.handleImagesGenerations)
		s.mux.HandleFunc("POST /v1/images/edits", s.handleImagesEdits)
		for _, endpoint := range []string{"/v1/images/upscale", "/v1/images/layer-split", "/v1/cv/infer"} {
			s.mux.HandleFunc("POST "+endpoint, func(w http.ResponseWriter, r *http.Request) {
				s.handleMultimodalSubmit(w, r, domain.ModalityImage, endpoint, true)
			})
		}
		s.mux.HandleFunc("POST /v1/videos", s.handleVideosCreate)
		s.mux.HandleFunc("GET /v1/videos/{id}", s.handleGetVideo)
		s.mux.HandleFunc("GET /v1/videos/{id}/content", s.handleVideoContent)
		s.mux.HandleFunc("HEAD /v1/videos/{id}/content", s.handleVideoContent)
		s.mux.HandleFunc("DELETE /v1/videos/{id}", s.handleDeleteVideo)
		s.mux.HandleFunc("POST /v1/audio/speech", s.handleAudioSpeech)
		s.mux.HandleFunc("POST /v1/audio/generations", s.handleAudioGenerations)
		s.mux.HandleFunc("POST /v1/audio/transcriptions", s.handleAudioTranscriptions)
		s.mux.HandleFunc("POST /v1/audio/translations", s.handleAudioTranslations)
		s.mux.HandleFunc("POST /v1/audio/music", s.handleAudioMusic)
		s.mux.HandleFunc("GET /v1/tasks", s.handleListTasks)
		s.mux.HandleFunc("GET /v1/tasks/{id}", s.handleGetTask)
		s.mux.HandleFunc("POST /v1/tasks/{id}/cancel", s.handleCancelTask)
		s.mux.HandleFunc("GET /v1/media/{id}", s.handleGetMedia)
		s.mux.HandleFunc("HEAD /v1/media/{id}", s.handleGetMedia)

		// Auth endpoints.
		s.mux.HandleFunc("POST /api/v1/auth/login", s.handleLogin)
		s.mux.HandleFunc("POST /api/v1/auth/logout", s.handleLogout)
		s.mux.HandleFunc("GET /api/v1/auth/me", s.handleMe)
		s.mux.HandleFunc("GET /api/v1/auth/session", s.handleSessionStatus)

		s.registerCommerceRoutes()
		s.registerM5Routes()
		s.registerM6SessionRoutes()
		s.registerM8ComputeRoutes()
		// Minimal M1 Admin CRUD (session cookie + admin role + CSRF on mutations).
		s.mux.HandleFunc("GET /api/v1/admin/proxies", s.requireAdmin(s.handleAdminListProxies))
		s.mux.HandleFunc("POST /api/v1/admin/proxies", s.requireAdmin(s.handleAdminCreateProxy))
		s.mux.HandleFunc("PUT /api/v1/admin/proxies/{id}", s.requireAdmin(s.handleAdminUpdateProxy))
		s.mux.HandleFunc("DELETE /api/v1/admin/proxies/{id}", s.requireAdmin(s.handleAdminDeleteProxy))

		s.mux.HandleFunc("GET /api/v1/admin/providers", s.requireAdmin(s.handleAdminListProviders))
		s.mux.HandleFunc("POST /api/v1/admin/providers", s.requireAdmin(s.handleAdminCreateProvider))
		s.mux.HandleFunc("PUT /api/v1/admin/providers/{id}", s.requireAdmin(s.handleAdminUpdateProvider))
		s.mux.HandleFunc("DELETE /api/v1/admin/providers/{id}", s.requireAdmin(s.handleAdminDeleteProvider))
		s.mux.HandleFunc("POST /api/v1/admin/providers/{id}/probe", s.requireAdmin(s.handleAdminProbeProvider))
		s.mux.HandleFunc("POST /api/v1/admin/providers/probe-batch", s.requireAdmin(s.handleAdminProbeProvidersBatch))
		s.mux.HandleFunc("POST /api/v1/admin/providers/{id}/reset-circuit", s.requireAdmin(s.handleAdminResetProviderCircuit))

		s.mux.HandleFunc("GET /api/v1/admin/models", s.requireAdmin(s.handleAdminListModels))
		s.mux.HandleFunc("POST /api/v1/admin/models", s.requireAdmin(s.handleAdminUpsertModel))
		s.mux.HandleFunc("PUT /api/v1/admin/models/{id}", s.requireAdmin(s.handleAdminUpsertModel))
		s.mux.HandleFunc("DELETE /api/v1/admin/models/{id}", s.requireAdmin(s.handleAdminDeleteModel))

		s.mux.HandleFunc("GET /api/v1/admin/models/{id}/routes", s.requireAdmin(s.handleAdminListRoutes))
		s.mux.HandleFunc("POST /api/v1/admin/models/{id}/routes", s.requireAdmin(s.handleAdminCreateRoute))
		s.mux.HandleFunc("PUT /api/v1/admin/routes/{id}", s.requireAdmin(s.handleAdminUpdateRoute))
		s.mux.HandleFunc("DELETE /api/v1/admin/routes/{id}", s.requireAdmin(s.handleAdminDeleteRoute))

		s.mux.HandleFunc("GET /api/v1/admin/tiers", s.requireAdmin(s.handleAdminListTiers))
		s.mux.HandleFunc("POST /api/v1/admin/tiers", s.requireAdmin(s.handleAdminCreateTier))
		s.mux.HandleFunc("PUT /api/v1/admin/tiers/{id}", s.requireAdmin(s.handleAdminUpdateTier))

		s.mux.HandleFunc("GET /api/v1/admin/users", s.requireAdmin(s.handleAdminListUsers))
		s.mux.HandleFunc("POST /api/v1/admin/users", s.requireAdmin(s.handleAdminCreateUser))
		s.mux.HandleFunc("PUT /api/v1/admin/users/{id}/tier", s.requireAdmin(s.handleAdminSetUserTier))
		s.mux.HandleFunc("POST /api/v1/admin/users/{id}/adjust", s.requireAdmin(s.handleAdminAdjustBalance))

		s.mux.HandleFunc("GET /api/v1/admin/keys", s.requireAdmin(s.handleAdminListKeys))
		s.mux.HandleFunc("POST /api/v1/admin/keys", s.requireAdmin(s.handleAdminCreateKey))
		s.mux.HandleFunc("PUT /api/v1/admin/keys/{id}", s.requireAdmin(s.handleAdminUpdateKey))
		s.mux.HandleFunc("DELETE /api/v1/admin/keys/{id}", s.requireAdmin(s.handleAdminRevokeKey))

		s.mux.HandleFunc("GET /api/v1/admin/plugins", s.requireAdmin(s.handleAdminListPlugins))
		s.mux.HandleFunc("POST /api/v1/admin/plugins", s.requireAdmin(s.handleAdminUpsertPlugin))
		s.mux.HandleFunc("PUT /api/v1/admin/plugins/{id}", s.requireAdmin(s.handleAdminUpsertPlugin))
		s.mux.HandleFunc("DELETE /api/v1/admin/plugins/{id}", s.requireAdmin(s.handleAdminDeletePlugin))
		s.mux.HandleFunc("POST /api/v1/admin/plugins/{id}/test", s.requireAdmin(s.handleAdminTestPlugin))

		s.mux.HandleFunc("GET /api/v1/admin/tasks", s.requireAdmin(s.handleAdminListTasks))
		s.mux.HandleFunc("POST /api/v1/admin/tasks/{id}/cancel", s.requireAdmin(s.handleAdminCancelTask))

		s.mux.HandleFunc("GET /api/v1/admin/guardrails/rules", s.requireAdmin(s.handleAdminListGuardrailRules))
		s.mux.HandleFunc("GET /api/v1/admin/guardrails/stats", s.requireAdmin(s.handleAdminGuardrailStats))
		s.mux.HandleFunc("POST /api/v1/admin/guardrails/test", s.requireAdmin(s.handleAdminTestGuardrails))
		s.mux.HandleFunc("POST /api/v1/admin/guardrails/rules/batch", s.requireAdmin(s.handleAdminBatchCreateGuardrailRules))
		s.mux.HandleFunc("POST /api/v1/admin/guardrails/rules", s.requireAdmin(s.handleAdminCreateGuardrailRule))
		s.mux.HandleFunc("PUT /api/v1/admin/guardrails/rules/{id}", s.requireAdmin(s.handleAdminUpdateGuardrailRule))
		s.mux.HandleFunc("DELETE /api/v1/admin/guardrails/rules/{id}", s.requireAdmin(s.handleAdminDeleteGuardrailRule))

		s.mux.HandleFunc("GET /api/v1/admin/ops/backups", s.requireAdmin(s.handleAdminListBackups))
		s.mux.HandleFunc("POST /api/v1/admin/ops/backups/run", s.requireAdmin(s.handleAdminRunBackup))

		// M5 console admin operations.
		s.mux.HandleFunc("GET /api/v1/admin/dashboard", s.requireAdmin(s.handleAdminDashboard))
		s.mux.HandleFunc("GET /api/v1/admin/usage", s.requireAdmin(s.handleAdminListUsage))
		s.mux.HandleFunc("GET /api/v1/admin/usage/{request_id}", s.requireAdmin(s.handleAdminUsageDetail))
		s.mux.HandleFunc("GET /api/v1/admin/users/{id}", s.requireAdmin(s.handleAdminUserDetail))
		s.mux.HandleFunc("PUT /api/v1/admin/users/{id}/status", s.requireAdmin(s.handleAdminSetUserStatus))
		s.mux.HandleFunc("POST /api/v1/admin/proxies/{id}/test", s.requireAdmin(s.handleAdminTestProxy))
		s.mux.HandleFunc("PUT /api/v1/admin/auth/password", s.requireAdmin(s.handleAdminChangePassword))
		s.mux.HandleFunc("GET /api/v1/admin/subscriptions", s.requireAdmin(s.handleAdminListSubscriptions))
		s.mux.HandleFunc("POST /api/v1/admin/subscriptions/{id}/extend", s.requireAdmin(s.handleAdminExtendSubscription))
		s.mux.HandleFunc("POST /api/v1/admin/subscriptions/{id}/revoke", s.requireAdmin(s.handleAdminRevokeSubscription))
		s.mux.HandleFunc("POST /api/v1/admin/subscriptions/{id}/reset-quota", s.requireAdmin(s.handleAdminResetSubscriptionQuota))
		s.mux.HandleFunc("GET /api/v1/admin/orders", s.requireAdmin(s.handleAdminListOrders))
		s.mux.HandleFunc("GET /api/v1/admin/announcements", s.requireAdmin(s.handleAdminListAnnouncements))
		s.mux.HandleFunc("POST /api/v1/admin/announcements", s.requireAdmin(s.handleAdminCreateAnnouncement))
		s.mux.HandleFunc("PUT /api/v1/admin/announcements/{id}", s.requireAdmin(s.handleAdminUpdateAnnouncement))
		s.mux.HandleFunc("DELETE /api/v1/admin/announcements/{id}", s.requireAdmin(s.handleAdminDeleteAnnouncement))
	}

	s.mux.HandleFunc("/api/", s.handleAPINotFound)
	s.mux.HandleFunc("/", s.handleWeb)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()

	status := domain.HealthStatus{
		Status:    "ok",
		Version:   s.version,
		Database:  string(s.store.Driver()),
		Timestamp: time.Now().UTC(),
	}

	if err := s.store.PingContext(ctx); err != nil {
		status.Status = "degraded"
		writeJSON(w, http.StatusServiceUnavailable, status)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) handleBrand(w http.ResponseWriter, r *http.Request) {
	brand := s.resolveBrandForRequest(r)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, brand)
}

func (s *Server) handleAPINotFound(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusNotFound, map[string]string{
		"error": "api endpoint not found",
	})
}

func (s *Server) handleWeb(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	cleaned := path.Clean("/" + r.URL.Path)
	rel := strings.TrimPrefix(cleaned, "/")

	if hasHiddenSegment(rel) {
		http.NotFound(w, r)
		return
	}

	if rel != "" && rel != "index.html" && s.webFS != nil {
		if info, err := fs.Stat(s.webFS, rel); err == nil && !info.IsDir() {
			if strings.HasPrefix(rel, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			http.FileServer(http.FS(s.webFS)).ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(rel, "assets/") {
			http.NotFound(w, r)
			return
		}
	}

	brand := s.resolveBrandForRequest(r)
	if brand.APIBaseURL == "" {
		brand.APIBaseURL = effectiveAPIBaseURL(brand, r)
	}

	rendered, err := RenderBrandedHTML(s.indexHTML, brand)
	if err != nil {
		s.logger.Error("render branded html failed", "error", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-RelayMux-Brand-Host", brand.Host)
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodGet {
		_, _ = w.Write(rendered)
	}
}

func (s *Server) resolveBrandForRequest(r *http.Request) domain.BrandConfig {
	return s.brand.ResolveHost(r.Context(), r.Host, r.Header.Get("X-Forwarded-Host"))
}

func effectiveAPIBaseURL(cfg domain.BrandConfig, r *http.Request) string {
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	return brand.EffectiveAPIBaseURL(cfg, scheme, r.Host)
}

func hasHiddenSegment(rel string) bool {
	if rel == "" {
		return false
	}
	for _, seg := range strings.Split(rel, "/") {
		if strings.HasPrefix(seg, ".") {
			return true
		}
	}
	return false
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
