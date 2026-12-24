package multimodal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/catalog"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/ledger"
	"github.com/RelayMux/relaymux/internal/media"
	"github.com/RelayMux/relaymux/internal/pluginrt"
	"github.com/RelayMux/relaymux/internal/pricing"
	"github.com/RelayMux/relaymux/internal/router"
	"github.com/RelayMux/relaymux/internal/store"
)

// CustomerTaskView is the strictly white-labeled customer projection of an async task.
// It never exposes provider, route, upstream_task_id, cost, margin, proxy, or plugin internals.
type CustomerTaskView struct {
	ID           string                 `json:"id"`
	Status       domain.AsyncTaskStatus `json:"status"`
	Model        string                 `json:"model"`
	Modality     domain.Modality        `json:"modality"`
	Result       map[string]any         `json:"result,omitempty"`
	ErrorCode    string                 `json:"error_code,omitempty"`
	ErrorMessage string                 `json:"error_message,omitempty"`
	CreatedAt    time.Time              `json:"created_at"`
	UpdatedAt    time.Time              `json:"updated_at"`
	CompletedAt  *time.Time             `json:"completed_at,omitempty"`
}

// SanitizeTask projects an internal AsyncTask into a white-label customer view.
func SanitizeTask(t domain.AsyncTask) CustomerTaskView {
	view := CustomerTaskView{
		ID:           t.ID,
		Status:       t.Status,
		Model:        t.ModelID,
		Modality:     t.Modality,
		ErrorCode:    t.ErrorCode,
		ErrorMessage: t.ErrorMessage,
		CreatedAt:    t.CreatedAt,
		UpdatedAt:    t.UpdatedAt,
		CompletedAt:  t.CompletedAt,
	}
	if strings.TrimSpace(t.ResultJSON) != "" && t.ResultJSON != "{}" {
		var res map[string]any
		if err := json.Unmarshal([]byte(t.ResultJSON), &res); err == nil && len(res) > 0 {
			view.Result = res
		}
	}
	return view
}

// SubmitRequest describes a validated customer multimodal invocation.
type SubmitRequest struct {
	Claim         store.RequestClaim
	RequestID     string
	Auth          auth.AuthContext
	Model         domain.Model
	Endpoint      string
	Zone          string
	SessionHash   string
	Payload       map[string]any
	WebhookURL    string
	WebhookSecret string
	PreferAsync   bool
}

// SubmitResponse describes either a completed sync response or a 202 queued async task.
type SubmitResponse struct {
	Async                bool
	Task                 CustomerTaskView
	Result               map[string]any
	AudioAssetID         string `json:"-"`
	FundingSource        string
	WalletFallbackNotice bool
}

// Option customizes the multimodal engine.
type Option func(*Service)

// WithAllowHTTPWebhook permits http:// customer webhook URLs (for local development & tests).
func WithAllowHTTPWebhook(allow bool) Option {
	return func(s *Service) { s.allowHTTPWebhook = allow }
}

// WithPollInterval overrides the background poller tick interval.
func WithPollInterval(d time.Duration) Option {
	return func(s *Service) {
		if d > 0 {
			s.pollInterval = d
		}
	}
}

// WithBeforeAdmitHook invokes a callback between route selection and task admission (for deterministic race tests).
func WithBeforeAdmitHook(fn func(ctx context.Context, routeID string)) Option {
	return func(s *Service) { s.beforeAdmitHook = fn }
}

// Service orchestrates the 6-state multimodal async engine, Poller, and signed webhooks.
type Service struct {
	dispatch         chan struct{}
	longSubmit       chan struct{}
	store            *store.Store
	egress           *egress.Pool
	catalog          *catalog.Service
	router           *router.Router
	ledger           *ledger.Service
	media            *media.Service
	plugins          *pluginrt.Runtime
	logger           *slog.Logger
	pollInterval     time.Duration
	leaseDuration    time.Duration
	pollConcurrency  int
	queuedPass       sync.Mutex
	pollPass         sync.Mutex
	allowHTTPWebhook bool
	beforeAdmitHook  func(ctx context.Context, routeID string)
	nowFn            func() time.Time
}

// NewService constructs the L4 multimodal execution engine.
func NewService(
	st *store.Store,
	pool *egress.Pool,
	cat *catalog.Service,
	rt *router.Router,
	ldg *ledger.Service,
	med *media.Service,
	plug *pluginrt.Runtime,
	logger *slog.Logger,
	opts ...Option,
) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	s := &Service{
		dispatch:        make(chan struct{}, 8),
		longSubmit:      make(chan struct{}, 8),
		store:           st,
		egress:          pool,
		catalog:         cat,
		router:          rt,
		ledger:          ldg,
		media:           med,
		plugins:         plug,
		logger:          logger,
		pollInterval:    2 * time.Second,
		leaseDuration:   30 * time.Second,
		pollConcurrency: 8,
		nowFn:           func() time.Time { return time.Now().UTC() },
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s
}

// Submit admits, holds funds, and either executes synchronously or queues an async multimodal task.
func (s *Service) Submit(ctx context.Context, req SubmitRequest) (SubmitResponse, error) {
	if err := s.validateWebhookURL(req.WebhookURL); err != nil {
		return SubmitResponse{}, err
	}

	retailBook, cfg, fx, err := s.loadPricing(ctx, req.Model)
	if err != nil {
		return SubmitResponse{}, err
	}
	reqOpts := pricing.ExtractRequestOptions(req.Payload)
	selectedBook, err := retailBook.Select(reqOpts)
	if err != nil {
		return SubmitResponse{}, err
	}

	candidates, err := s.router.SelectCandidates(ctx, router.SelectRequest{
		Model:       req.Model,
		Zone:        req.Zone,
		SessionHash: req.SessionHash,
		Evaluate:    s.marginEvaluator(ctx, retailBook, cfg, fx),
	})
	if err != nil {
		return SubmitResponse{}, err
	}

	var eligible []eligibleCandidate
	for _, cand := range candidates {
		pid := strings.TrimSpace(cand.Route.PluginID)
		if pid == "" {
			continue
		}
		pb, err := s.store.GetPlugin(ctx, pid)
		if err != nil || !pb.Enabled {
			continue
		}
		pb, err = s.store.RoutePlugin(ctx, cand.Route.ID, pid)
		if err != nil {
			return SubmitResponse{}, err
		}
		m, err := s.plugins.Manifest(ctx, pb.ID, pb.SourceJS)
		if err != nil {
			s.logger.Warn("skip invalid route plugin", "plugin_id", pid, "error", err)
			continue
		}
		nativeAzure := cand.Provider.OutboundProfile.CloudProvider == domain.CloudAzure && azurePluginAllows(pid, req.Endpoint)
		if cand.Provider.OutboundProfile.CloudProvider != "" && !nativeAzure {
			continue
		}
		if m.Modality != req.Model.Modality || (!nativeAzure && len(m.Endpoints) > 0 && !slices.Contains(m.Endpoints, req.Endpoint)) ||
			(req.Endpoint == "/v1/audio/speech" && len(m.Endpoints) == 0) {
			continue
		}
		if endpoint, _ := parseJSONObject(cand.Route.PluginConfigJSON)["endpoint"].(string); endpoint != "" && endpoint != req.Endpoint {
			continue
		}
		if pid == "workflow-image" {
			var cfg struct{ Contract domain.Workflow }
			if json.Unmarshal([]byte(cand.Route.PluginConfigJSON), &cfg) != nil || cfg.Contract.Validate() != nil {
				return SubmitResponse{}, domain.ErrInvalidConfig
			}
			if err := cfg.Contract.CheckInputs(req.Payload); err != nil {
				return SubmitResponse{}, err
			}
		}
		eligible = append(eligible, eligibleCandidate{cand: cand, bundle: pb, manifest: m})
	}
	if len(eligible) == 0 {
		return SubmitResponse{}, domain.ErrNoRoutes
	}

	holdMicro := estimateMultimodalHold(req.Model, selectedBook, req.Endpoint, req.Payload, s.ledger.HoldConfig())
	retailSnap, err := json.Marshal(selectedBook)
	if err != nil {
		return SubmitResponse{}, err
	}
	reqJSONBytes, err := json.Marshal(req.Payload)
	if err != nil {
		return SubmitResponse{}, err
	}

	admission, err := s.admitCandidate(ctx, req, eligible, holdMicro, string(retailSnap), string(reqJSONBytes))
	if err != nil {
		return SubmitResponse{}, err
	}
	defer admission.release()
	chosen, bundle, manifest := admission.cand, admission.bundle, admission.manifest
	admittedTask, holdRec := admission.task, admission.hold

	// Pin procurement snapshot before any upstream dispatch.
	if err := s.recordSupplierAttempt(ctx, admittedTask.RequestID, chosen.Route, cfg, fx); err != nil {
		_ = s.finalizeFailed(ctx, admittedTask, "purchase_unavailable", "unable to pin procurement price", http.StatusServiceUnavailable)
		return SubmitResponse{}, err
	}

	if manifest.Async || manifest.LongSubmitFor(req.Endpoint) || req.PreferAsync {
		return SubmitResponse{
			Async:                true,
			Task:                 SanitizeTask(admittedTask),
			FundingSource:        holdRec.FundingSource,
			WalletFallbackNotice: holdRec.WalletFallbackNotice,
		}, nil
	}

	// Synchronous plugin path (e.g. openai-images, openai-audio): submit & settle inline.
	updatedTask, err := s.submitClaimedTask(ctx, admittedTask, bundle, chosen, manifest, req.Payload)
	if err != nil {
		return SubmitResponse{}, err
	}
	view := SanitizeTask(updatedTask)
	if updatedTask.Status.IsActive() {
		return SubmitResponse{
			Async:                true,
			Task:                 view,
			FundingSource:        holdRec.FundingSource,
			WalletFallbackNotice: holdRec.WalletFallbackNotice,
		}, nil
	}
	if updatedTask.Status == domain.TaskFailed {
		switch updatedTask.ErrorCode {
		case "unsupported_mask":
			return SubmitResponse{}, fmt.Errorf("%w: the image route does not support masks", domain.ErrUnsupportedProtocol)
		case "unsupported_video_size":
			return SubmitResponse{}, fmt.Errorf("%w: the video route does not support the requested size", domain.ErrUnsupportedProtocol)
		case "invalid_image_request", "invalid_video_request", "invalid_audio_request", "invalid_speech_request":
			return SubmitResponse{}, domain.ErrInvalidConfig
		}
		return SubmitResponse{}, fmt.Errorf("%w: %s", domain.ErrPluginError, updatedTask.ErrorMessage)
	}
	var audioAssetID string
	if req.Endpoint == "/v1/audio/speech" {
		audioAssetID = ResultAssetID(view.Result, "audio")
		if audioAssetID == "" {
			return SubmitResponse{}, fmt.Errorf("%w: speech result missing a hosted audio asset", domain.ErrPluginError)
		}
	}
	return SubmitResponse{
		Async:                false,
		Task:                 view,
		Result:               view.Result,
		AudioAssetID:         audioAssetID,
		FundingSource:        holdRec.FundingSource,
		WalletFallbackNotice: holdRec.WalletFallbackNotice,
	}, nil
}

// Cancel terminates an active task, invokes plugin.cancel best-effort, and releases 100% of its hold.
func (s *Service) Cancel(ctx context.Context, taskID, userID string, isAdmin bool, requireAcknowledgement ...bool) (domain.AsyncTask, error) {
	task, err := s.store.GetAsyncTask(ctx, taskID, false)
	if err != nil {
		return domain.AsyncTask{}, err
	}
	if !isAdmin && task.UserID != userID {
		return domain.AsyncTask{}, domain.ErrNotFound
	}
	if task.Status.IsTerminal() {
		return task, nil
	}

	strict := len(requireAcknowledgement) > 0 && requireAcknowledgement[0]
	if strict && task.Status == domain.TaskSubmitting {
		return domain.AsyncTask{}, fmt.Errorf("%w: video submission is still being acknowledged", domain.ErrConflict)
	}
	if task.Status == domain.TaskInProgress && task.UpstreamTaskID != "" {
		if ok := s.tryUpstreamCancel(ctx, task); !ok && strict {
			return domain.AsyncTask{}, fmt.Errorf("%w: upstream did not confirm video cancellation", domain.ErrConflict)
		}
	}

	if err := s.finalizeCancelled(ctx, task); err != nil {
		return domain.AsyncTask{}, err
	}
	return s.store.GetAsyncTask(ctx, task.ID, false)
}

func (s *Service) tryUpstreamCancel(ctx context.Context, task domain.AsyncTask) bool {
	if durableMediaPlugin(task.PluginID) {
		_, t, err := s.store.ManagedTarget(ctx, task.RouteID, "")
		if err != nil || t.Durable() {
			return false
		}
	}
	bundle, err := s.store.RoutePlugin(ctx, task.RouteID, task.PluginID)
	if err != nil {
		return false
	}
	prov, err := s.store.GetProvider(ctx, task.ProviderID, true)
	if err != nil || prov.OutboundProfile.CloudProvider != "" {
		return false
	}
	route, err := s.store.GetRoute(ctx, task.RouteID)
	if err != nil {
		return false
	}
	proxyRec, err := s.catalog.ResolveProxy(ctx, prov)
	if err != nil {
		return false
	}
	egressOpts := egress.RequestOptions{
		Mode:         prov.EgressMode,
		ProxyRecord:  proxyRec,
		ExtraSecrets: []string{prov.APIKey},
	}
	cancelCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := s.plugins.Cancel(cancelCtx, bundle.ID, bundle.SourceJS, pluginrt.CancelInput{
		UpstreamTaskID: task.UpstreamTaskID,
		Model:          task.ModelID,
		UpstreamModel:  route.UpstreamModel,
		Provider: pluginrt.ProviderConfig{
			BaseURL:      prov.BaseURL,
			APIKey:       prov.APIKey,
			ExtraHeaders: prov.ExtraHeaders,
		},
		RouteConfig: parseJSONObject(route.PluginConfigJSON),
	}, pluginrt.ExecutionContext{EgressOpts: egressOpts})
	return err == nil && out.Cancelled
}

func (s *Service) validateWebhookURL(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return fmt.Errorf("%w: invalid webhook_url", domain.ErrInvalidConfig)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "https" && !(s.allowHTTPWebhook && scheme == "http") {
		return fmt.Errorf("%w: webhook_url must use https", domain.ErrInvalidConfig)
	}
	return nil
}

func (s *Service) loadPricing(ctx context.Context, m domain.Model) (pricing.Book, domain.CommerceSettings, domain.FXQuote, error) {
	book, err := pricing.Retail(m)
	if err != nil {
		return pricing.Book{}, domain.CommerceSettings{}, domain.FXQuote{}, err
	}
	cfg, err := s.store.CommerceSettings(ctx)
	if err != nil {
		return pricing.Book{}, domain.CommerceSettings{}, domain.FXQuote{}, err
	}
	var fx domain.FXQuote
	if cfg.Revision != 0 {
		fx, err = s.store.LatestFX(ctx)
		if errors.Is(err, domain.ErrNotFound) {
			err = nil
		}
	}
	return book, cfg, fx, err
}

func (s *Service) marginEvaluator(ctx context.Context, retail pricing.Book, cfg domain.CommerceSettings, fx domain.FXQuote) router.MarginEvaluator {
	return func(_ domain.Model, c domain.RouteWithProvider) router.MarginDecision {
		if err := s.store.CheckReferenceDispatch(ctx, c.Route, time.Now()); err != nil {
			s.logger.Warn("route blocked by supplier price review", "route_id", c.Route.ID, "error", err)
			return router.MarginDecision{Blocked: true}
		}
		if strings.TrimSpace(c.Route.CostSpecJSON) == "" || c.Route.CostSpecJSON == "{}" {
			return router.MarginDecision{}
		}
		cost, err := pricing.Procurement(c.Route.CostSpecJSON, cfg.BaseCurrency, fx)
		if err == nil {
			err = cost.Guard(retail, cfg.MarginFloorBPS)
		}
		if err == nil {
			return router.MarginDecision{}
		}
		if errors.Is(err, domain.ErrMarginInversion) {
			return router.MarginDecision{IsLossy: true}
		}
		return router.MarginDecision{Blocked: true}
	}
}

func (s *Service) recordSupplierAttempt(ctx context.Context, reqID string, r domain.ModelRoute, cfg domain.CommerceSettings, fx domain.FXQuote) error {
	a := domain.SupplierAttempt{
		RequestID:  reqID,
		Attempt:    1,
		RouteID:    r.ID,
		ProviderID: r.ProviderID,
		Revision:   r.CostRevision,
		Snapshot:   r.CostSpecJSON,
	}
	if strings.TrimSpace(r.CostSpecJSON) != "" && r.CostSpecJSON != "{}" {
		cost, err := pricing.Procurement(r.CostSpecJSON, cfg.BaseCurrency, fx)
		if err != nil {
			return err
		}
		snap, err := json.Marshal(cost)
		if err != nil {
			return err
		}
		a.Snapshot = string(snap)
		a.Currency = cost.Currency
		a.RatePPM = cost.Rate
		a.FXID = cost.FXID
	}
	return s.store.StartAttempt(ctx, a)
}

func estimateMultimodalHold(m domain.Model, book pricing.Book, endpoint string, payload map[string]any, cfg ledger.HoldConfig) int64 {
	q := pricing.Quantities{pricing.Calls: 1}
	n := readPositiveInt64(payload["n"], 1)
	defaultDur := int64(5)
	if endpoint == "/v1/audio/music" || endpoint == MusicTranscriptionEndpoint {
		defaultDur = 60
	}
	dur := readPositiveInt64(payload["duration"],
		readPositiveInt64(payload["seconds"],
			readPositiveInt64(payload["duration_seconds"], defaultDur)))
	chars := int64(len(fmt.Sprintf("%v", payload["input"])))
	if payload["input"] == nil {
		chars = 100
	}
	q[pricing.Images] = n
	q[pricing.Characters] = chars
	q[pricing.OutputMS] = dur * 1000
	q[pricing.AudioMS] = dur * 1000
	if endpoint == MusicTranscriptionEndpoint {
		if durMS := readPositiveInt64(payload["duration_ms"], 0); durMS > 0 {
			q[pricing.AudioMS] = durMS
		}
	}

	var estimated int64
	if quote, err := book.RetailQuote(q); err == nil && quote.Total > 0 {
		estimated = quote.Total
	}
	if m.BillingMode == domain.BillingPerCall && m.FixedMicro > estimated {
		estimated = m.FixedMicro
	}
	if m.MinHoldMicro > estimated {
		estimated = m.MinHoldMicro
	}
	if estimated <= 0 {
		if m.MinHoldMicro == 0 && isExplicitZeroRetail(book) {
			return 0
		}
		estimated = cfg.GlobalMinMicro
	}
	if cfg.GlobalMaxMicro > 0 && estimated > cfg.GlobalMaxMicro {
		estimated = cfg.GlobalMaxMicro
	}
	return estimated
}

func isExplicitZeroRetail(book pricing.Book) bool {
	if len(book.Items) == 0 {
		return false
	}
	for _, item := range book.Items {
		if len(item.Tiers) == 0 {
			return false
		}
		for _, tier := range item.Tiers {
			if tier.Price == nil || *tier.Price != 0 {
				return false
			}
		}
	}
	return true
}

func readPositiveInt64(v any, fallback int64) int64 {
	switch x := v.(type) {
	case float64:
		if !math.IsNaN(x) && !math.IsInf(x, 0) && x > 0 {
			return int64(math.Ceil(x))
		}
	case int:
		if x > 0 {
			return int64(x)
		}
	case int64:
		if x > 0 {
			return x
		}
	case json.Number:
		if f, err := x.Float64(); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) && f > 0 {
			return int64(math.Ceil(f))
		}
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(x), 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) && f > 0 {
			return int64(math.Ceil(f))
		}
	}
	return fallback
}

func parseJSONObject(raw string) map[string]any {
	out := map[string]any{}
	if strings.TrimSpace(raw) == "" {
		return out
	}
	_ = json.Unmarshal([]byte(raw), &out)
	return out
}
