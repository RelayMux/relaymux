package compute

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/catalog"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/store"
)

const (
	defaultJobLease      = 15 * time.Minute
	defaultHealthTimeout = 10 * time.Second
	defaultDrainMaxWait  = 30 * time.Second
	defaultDrainPoll     = 200 * time.Millisecond
	defaultStopWait      = 60 * time.Second
	defaultStopPoll      = 2 * time.Second
)

// Option customizes the L4 managed compute control plane.
type Option func(*Service)

// WithEnabled controls whether managed compute operations are active.
func WithEnabled(enabled bool) Option {
	return func(s *Service) { s.enabled = enabled }
}

// WithDrivers registers platform drivers (e.g. Modal, Fake).
func WithDrivers(drivers ...Driver) Option {
	return func(s *Service) {
		for _, d := range drivers {
			s.registry.Register(d)
		}
	}
}

// WithDrainTiming customizes drain wait bounds and poll cadence (used in tests).
func WithDrainTiming(maxWait, pollInterval time.Duration) Option {
	return func(s *Service) {
		if maxWait > 0 {
			s.drainMaxWait = maxWait
		}
		if pollInterval > 0 {
			s.drainPoll = pollInterval
		}
	}
}

// WithStopConfirmationTiming sets the observation window after the driver acknowledges stop.
func WithStopConfirmationTiming(maxWait, pollInterval time.Duration) Option {
	return func(s *Service) {
		if maxWait > 0 {
			s.stopWait = maxWait
		}
		if pollInterval > 0 {
			s.stopPoll = pollInterval
		}
	}
}

// Service implements the Mod 9 (L4) managed compute control plane.
type Service struct {
	trials       chan struct{}
	preparedDir  string
	checkpoints  map[string]string
	images       map[string]string
	portable     map[string]portableProfile
	store        *store.Store
	egress       *egress.Pool
	catalog      *catalog.Service
	registry     *DriverRegistry
	logger       *slog.Logger
	enabled      bool
	drainMaxWait time.Duration
	drainPoll    time.Duration
	stopWait     time.Duration
	stopPoll     time.Duration
	nowFn        func() time.Time
}

// NewService constructs the L4 compute control plane. Compute is disabled by default unless enabled explicitly.
func NewService(st *store.Store, pool *egress.Pool, cat *catalog.Service, logger *slog.Logger, opts ...Option) *Service {
	if pool == nil {
		pool = egress.NewPool(egress.Options{})
	}
	if logger == nil {
		logger = slog.Default()
	}
	s := &Service{
		trials:       make(chan struct{}, 4),
		store:        st,
		egress:       pool,
		catalog:      cat,
		registry:     NewDriverRegistry(),
		logger:       logger,
		enabled:      false,
		drainMaxWait: defaultDrainMaxWait,
		drainPoll:    defaultDrainPoll,
		stopWait:     defaultStopWait,
		stopPoll:     defaultStopPoll,
		nowFn:        func() time.Time { return time.Now().UTC() },
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s
}

func (s *Service) Enabled() bool { return s.enabled }

func (s *Service) Capabilities() []domain.ComputeCapabilities {
	return s.registry.Capabilities()
}

// RecoverOnBoot transitions interrupted running jobs from a prior crash into needs_reconcile.
func (s *Service) RecoverOnBoot(ctx context.Context) (int64, error) {
	if s.store == nil {
		return 0, nil
	}
	return s.store.MarkInFlightComputeJobsForReconcile(ctx)
}

// VerifyConnection runs an idempotent credential & egress check via the bound platform driver.
func (s *Service) VerifyConnection(ctx context.Context, actor domain.Actor, connID, idempotencyKey string) (domain.ComputeJob, error) {
	if !s.enabled {
		return domain.ComputeJob{}, domain.ErrComputeDisabled
	}
	conn, dctx, drv, err := s.resolveDriverContext(ctx, connID)
	if err != nil {
		return domain.ComputeJob{}, err
	}
	if strings.TrimSpace(idempotencyKey) == "" {
		idempotencyKey = fmt.Sprintf("verify:%s:%d", conn.ID, s.nowFn().UnixNano())
	}
	job, created, err := s.store.CreateOrGetComputeJob(ctx, domain.ComputeJob{
		ConnectionID:   conn.ID,
		Action:         domain.ComputeActionVerifyConnection,
		IdempotencyKey: idempotencyKey,
		Status:         domain.ComputeJobQueued,
	})
	if err != nil || !created {
		return job, err
	}
	claimed, err := s.store.StartComputeJob(ctx, job.ID, s.nowFn().Add(defaultJobLease))
	if err != nil || !claimed {
		return s.store.GetComputeJob(ctx, job.ID)
	}

	res, vErr := drv.VerifyConnection(ctx, dctx)
	cleanLog := scrubLog(res.Logs, dctx.Secrets...)
	if vErr != nil {
		cleanErr := scrubLog(vErr.Error(), dctx.Secrets...)
		_ = s.store.FinishComputeJob(ctx, job.ID, domain.ComputeJobFailed, "", cleanLog, "{}", cleanErr)
		_ = s.store.RecordComputeConnectionStatus(ctx, actor, conn.ID, "error", cleanErr, nil)
		finalJob, _ := s.store.GetComputeJob(ctx, job.ID)
		return finalJob, vErr
	}

	now := s.nowFn()
	resBytes, _ := json.Marshal(map[string]any{
		"summary":   scrubLog(res.Summary, dctx.Secrets...),
		"egress_ip": res.EgressIP,
		"details":   res.Details,
	})
	_ = s.store.FinishComputeJob(ctx, job.ID, domain.ComputeJobSucceeded, "", cleanLog, string(resBytes), "")
	_ = s.store.RecordComputeConnectionStatus(ctx, actor, conn.ID, "verified", "", &now)
	return s.store.GetComputeJob(ctx, job.ID)
}

// Deploy submits an idempotent deployment job. It refuses blind retries whenever unconfirmed
// remote state exists and never auto-publishes a deployment into the customer catalog.
func (s *Service) Deploy(ctx context.Context, actor domain.Actor, deploymentID, idempotencyKey string) (domain.ComputeJob, domain.ComputeDeployment, error) {
	if !s.enabled {
		return domain.ComputeJob{}, domain.ComputeDeployment{}, domain.ErrComputeDisabled
	}
	dep, err := s.store.GetComputeDeployment(ctx, deploymentID, true)
	if err != nil {
		return domain.ComputeJob{}, domain.ComputeDeployment{}, err
	}
	if strings.TrimSpace(idempotencyKey) == "" {
		idempotencyKey = fmt.Sprintf("deploy:%s:rev%d", dep.ID, dep.Revision)
	}

	if job, found, err := s.priorMutation(ctx, dep, idempotencyKey, domain.ComputeActionDeploy); found || err != nil {
		return job, dep, err
	}
	if dep.PublishedRouteID != nil || dep.LifecycleState != domain.ComputeStateDraft && dep.LifecycleState != domain.ComputeStateFailed {
		return domain.ComputeJob{}, dep, domain.ErrConflict
	}

	artifact, err := s.store.GetComputeArtifact(ctx, dep.ArtifactID)
	if err != nil {
		return domain.ComputeJob{}, domain.ComputeDeployment{}, err
	}
	if !artifact.Enabled {
		return domain.ComputeJob{}, domain.ComputeDeployment{}, fmt.Errorf("%w: artifact %s is disabled", domain.ErrInvalidConfig, artifact.ID)
	}
	_, dctx, drv, err := s.resolveDriverContext(ctx, dep.ConnectionID)
	if err != nil {
		return domain.ComputeJob{}, domain.ComputeDeployment{}, err
	}
	if dep.InferenceSecret != "" {
		dctx.Secrets = append(dctx.Secrets, dep.InferenceSecret)
	}

	spec, err := s.prepareDeployment(ctx, dep, artifact, dctx, drv)
	if err != nil {
		return domain.ComputeJob{}, dep, err
	}
	depID := dep.ID
	job, created, err := s.store.CreateOrGetComputeJob(ctx, domain.ComputeJob{
		DeploymentID:   &depID,
		ConnectionID:   dep.ConnectionID,
		Revision:       dep.Revision,
		Action:         domain.ComputeActionDeploy,
		IdempotencyKey: idempotencyKey,
		Status:         domain.ComputeJobQueued,
	})
	if err != nil || !created {
		latestDep, _ := s.store.GetComputeDeployment(ctx, dep.ID, false)
		return job, latestDep, err
	}

	lease := defaultJobLease
	if timed, ok := drv.(interface{ DeploymentTimeout() time.Duration }); ok {
		lease = max(lease, timed.DeploymentTimeout()+5*time.Minute)
	}
	if err = s.store.ClaimMutation(ctx, job, dep, s.nowFn().Add(lease)); err != nil {
		finishErr := s.store.FinishComputeJob(ctx, job.ID, domain.ComputeJobFailed, "", "", "{}", "revision already changed or busy")
		return job, dep, errors.Join(err, finishErr)
	}

	dep.LifecycleState = domain.ComputeStateDeploying
	dep.LastError = ""
	if _, err := s.store.UpdateComputeDeployment(ctx, actor, "compute.deployment.deploy.start", dep); err != nil {
		return job, dep, err
	}

	spec.JobID = job.ID
	spec.Deployment = dep
	res, deployErr := drv.Deploy(ctx, dctx, spec)
	if res.InferenceSecret != "" {
		dctx.Secrets = append(dctx.Secrets, res.InferenceSecret)
	}
	cleanLog := scrubLog(res.Logs, dctx.Secrets...)

	if deployErr != nil {
		cleanErr := scrubLog(deployErr.Error(), dctx.Secrets...)
		if errors.Is(deployErr, ErrUncertainOutcome) || errors.Is(deployErr, context.DeadlineExceeded) || errors.Is(deployErr, context.Canceled) {
			// The caller may have disconnected after the cloud accepted the deployment.
			saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			if err := s.store.MarkComputeJobNeedsReconcile(saveCtx, job.ID, res.RemoteAppID, cleanLog, cleanErr); err != nil {
				return job, dep, errors.Join(ErrUncertainOutcome, err)
			}
			dep.LastError = cleanErr
			updatedDep, updateErr := s.store.UpdateComputeDeployment(saveCtx, actor, "compute.deployment.deploy.unconfirmed", dep)
			finalJob, readErr := s.store.GetComputeJob(saveCtx, job.ID)
			return finalJob, updatedDep, errors.Join(fmt.Errorf("%w: %s", ErrUncertainOutcome, cleanErr), updateErr, readErr)
		}
		_ = s.store.FinishComputeJob(ctx, job.ID, domain.ComputeJobFailed, res.RemoteAppID, cleanLog, "{}", cleanErr)
		dep.LifecycleState = domain.ComputeStateFailed
		dep.LastError = cleanErr
		updatedDep, _ := s.store.UpdateComputeDeployment(ctx, actor, "compute.deployment.deploy.failed", dep)
		finalJob, _ := s.store.GetComputeJob(ctx, job.ID)
		return finalJob, updatedDep, deployErr
	}

	// Deployment succeeded remotely: stay in `deployed` (never auto-publish or auto-sell).
	dep.RemoteAppID = strings.TrimSpace(res.RemoteAppID)
	if dep.RemoteAppID == "" {
		dep.RemoteAppID = dep.AppName
	}
	dep.BaseURL = strings.TrimRight(strings.TrimSpace(res.BaseURL), "/")
	if strings.TrimSpace(res.InferenceSecret) != "" {
		dep.InferenceSecret = strings.TrimSpace(res.InferenceSecret)
	}
	dep.LifecycleState = domain.ComputeStateDeployed
	dep.HealthStatus = "pending"
	dep.LastError = ""

	updatedDep, err := s.store.UpdateComputeDeployment(ctx, actor, "compute.deployment.deploy.succeeded", dep)
	if err != nil {
		return job, dep, err
	}
	resJSON, _ := json.Marshal(map[string]any{"remote_app_id": dep.RemoteAppID, "base_url": dep.BaseURL})
	if err = s.store.FinishComputeJob(ctx, job.ID, domain.ComputeJobSucceeded, dep.RemoteAppID, cleanLog, string(resJSON), ""); err != nil {
		return job, updatedDep, errors.Join(ErrUncertainOutcome, err)
	}
	finalJob, err := s.store.GetComputeJob(ctx, job.ID)
	return finalJob, updatedDep, err
}

// Reconcile queries actual remote platform state to safely resolve unconfirmed/crashed jobs before any retry.
func (s *Service) Reconcile(ctx context.Context, actor domain.Actor, deploymentID, idempotencyKey string) (domain.ComputeJob, domain.ComputeDeployment, error) {
	if !s.enabled {
		return domain.ComputeJob{}, domain.ComputeDeployment{}, domain.ErrComputeDisabled
	}
	dep, err := s.store.GetComputeDeployment(ctx, deploymentID, true)
	if err != nil {
		return domain.ComputeJob{}, domain.ComputeDeployment{}, err
	}
	_, dctx, drv, err := s.resolveDriverContext(ctx, dep.ConnectionID)
	if err != nil {
		return domain.ComputeJob{}, domain.ComputeDeployment{}, err
	}
	if dep.InferenceSecret != "" {
		dctx.Secrets = append(dctx.Secrets, dep.InferenceSecret)
	}

	unconfirmed, hasUnconfirmed, err := s.store.FindUnconfirmedDeploymentJob(ctx, dep.ID)
	if err != nil {
		return domain.ComputeJob{}, dep, err
	}
	if hasUnconfirmed && unconfirmed.Status == domain.ComputeJobRunning && unconfirmed.LeaseUntil != nil && unconfirmed.LeaseUntil.After(s.nowFn()) {
		return unconfirmed, dep, fmt.Errorf("%w: operation still running", domain.ErrReconcileRequired)
	}
	if strings.TrimSpace(idempotencyKey) == "" {
		idempotencyKey = fmt.Sprintf("reconcile:%s:%d", dep.ID, s.nowFn().UnixNano())
	}
	depID := dep.ID
	recJob, created, err := s.store.CreateOrGetComputeJob(ctx, domain.ComputeJob{
		DeploymentID:   &depID,
		ConnectionID:   dep.ConnectionID,
		Revision:       dep.Revision,
		Action:         domain.ComputeActionReconcile,
		IdempotencyKey: idempotencyKey,
		Status:         domain.ComputeJobQueued,
	})
	if err != nil || !created {
		latestDep, _ := s.store.GetComputeDeployment(ctx, dep.ID, false)
		return recJob, latestDep, err
	}
	claimed, err := s.store.StartComputeJob(ctx, recJob.ID, s.nowFn().Add(defaultJobLease))
	if err != nil || !claimed {
		return recJob, dep, errors.Join(domain.ErrReconcileRequired, err)
	}

	if dep.LeaseID != "" {
		l, e := s.store.GetResourceLease(ctx, dep.LeaseID)
		if e != nil {
			return recJob, dep, e
		}
		dctx.Lease = &l
	}
	if strings.HasPrefix(dep.ArtifactID, "build-") {
		b, e := s.buildFor(ctx, dep)
		if e != nil {
			return recJob, dep, e
		}
		dctx.Build = &b
		dctx.restore = !hasUnconfirmed && dep.LeaseID != "" && (dep.LifecycleState == domain.ComputeStateDeployed || dep.LifecycleState == domain.ComputeStateHealthy || dep.LifecycleState == domain.ComputeStatePublished)
	}
	obs, obsErr := drv.Observe(ctx, dctx, dep)
	if obs.InferenceSecret != "" {
		dctx.Secrets = append(dctx.Secrets, obs.InferenceSecret)
	}
	cleanLog := scrubLog(obs.Logs, dctx.Secrets...)
	if obsErr != nil {
		cleanErr := scrubLog(obsErr.Error(), dctx.Secrets...)
		_ = s.store.FinishComputeJob(ctx, recJob.ID, domain.ComputeJobFailed, "", cleanLog, "{}", cleanErr)
		latestDep, _ := s.store.GetComputeDeployment(ctx, dep.ID, false)
		return recJob, latestDep, obsErr
	}

	// A lease reservation with no recorded remote service cannot establish
	// ownership of a live application that happens to have the same name.
	if unconfirmed.Action == domain.ComputeActionStop && dep.LeaseID != "" && dep.RemoteAppID == "" && obs.State == RemoteStateRunning {
		obs.State = RemoteStateUnknown
	}
	var resolution domain.ComputeJobStatus
	var reason string
	switch obs.State {
	case RemoteStateRunning:
		if strings.TrimSpace(obs.RemoteAppID) != "" {
			dep.RemoteAppID = strings.TrimSpace(obs.RemoteAppID)
		}
		if strings.TrimSpace(obs.BaseURL) != "" {
			dep.BaseURL = strings.TrimRight(strings.TrimSpace(obs.BaseURL), "/")
		}
		if strings.TrimSpace(obs.InferenceSecret) != "" {
			dep.InferenceSecret = strings.TrimSpace(obs.InferenceSecret)
		}
		if dep.LifecycleState == domain.ComputeStateDraft || dep.LifecycleState == domain.ComputeStateDeploying || dep.LifecycleState == domain.ComputeStateFailed || dep.LifecycleState == domain.ComputeStateStopped {
			dep.LifecycleState = domain.ComputeStateDeployed
			dep.HealthStatus = "pending"
		}
		dep.LastError = ""
		resolution = domain.ComputeJobSucceeded
		if unconfirmed.Action == domain.ComputeActionStop {
			resolution = domain.ComputeJobFailed
			reason = "remote target still running after stop"
		}
	case RemoteStateStopped, RemoteStateNotFound:
		resolution = domain.ComputeJobFailed
		reason = "remote deployment not running after reconciliation"
		if unconfirmed.Action == domain.ComputeActionStop {
			resolution = domain.ComputeJobSucceeded
			reason = ""
		}
		if dep.LifecycleState == domain.ComputeStateStopped || dep.LifecycleState == domain.ComputeStateDraining || (hasUnconfirmed && unconfirmed.Action == domain.ComputeActionStop) {
			dep.LifecycleState = domain.ComputeStateStopped
			dep.DrainDeadlineAt = nil
		} else {
			dep.LifecycleState = domain.ComputeStateFailed
		}
	default:
		// Remote state remains unknown; do not fabricate success or failure.
		cleanErr := "remote platform state still unknown during reconciliation"
		_ = s.store.FinishComputeJob(ctx, recJob.ID, domain.ComputeJobFailed, dep.RemoteAppID, cleanLog, `{"reconciled_state":"unknown"}`, cleanErr)
		latestDep, _ := s.store.GetComputeDeployment(ctx, dep.ID, false)
		return recJob, latestDep, ErrUncertainOutcome
	}

	updatedDep, err := s.store.UpdateComputeDeployment(ctx, actor, "compute.deployment.reconcile", dep)
	if err != nil {
		return recJob, dep, err
	}
	resJSON, _ := json.Marshal(map[string]any{"state": obs.State, "remote_app_id": updatedDep.RemoteAppID, "base_url": updatedDep.BaseURL})
	if hasUnconfirmed {
		if err = s.store.FinishComputeJob(ctx, unconfirmed.ID, resolution, updatedDep.RemoteAppID, unconfirmed.SanitizedLog, string(resJSON), reason); err != nil {
			return recJob, updatedDep, err
		}
	}
	if err = s.store.FinishComputeJob(ctx, recJob.ID, domain.ComputeJobSucceeded, updatedDep.RemoteAppID, cleanLog, string(resJSON), ""); err != nil {
		return recJob, updatedDep, err
	}
	finalJob, err := s.store.GetComputeJob(ctx, recJob.ID)
	return finalJob, updatedDep, err
}

// HealthCheck verifies runtime readiness through the connection's fail-closed egress.
func (s *Service) HealthCheck(ctx context.Context, actor domain.Actor, deploymentID string) (domain.ComputeDeployment, error) {
	if !s.enabled {
		return domain.ComputeDeployment{}, domain.ErrComputeDisabled
	}
	dep, err := s.store.GetComputeDeployment(ctx, deploymentID, true)
	if err != nil {
		return domain.ComputeDeployment{}, err
	}
	if strings.TrimSpace(dep.BaseURL) == "" {
		return domain.ComputeDeployment{}, fmt.Errorf("%w: deployment has no base_url to probe", domain.ErrInvalidConfig)
	}
	conn, dctx, drv, err := s.resolveDriverContext(ctx, dep.ConnectionID)
	if err != nil {
		return domain.ComputeDeployment{}, err
	}
	secrets := append([]string{}, dctx.Secrets...)
	if dep.InferenceSecret != "" {
		secrets = append(secrets, dep.InferenceSecret)
	}

	if strings.HasPrefix(dep.ArtifactID, "build-") {
		b, e := s.buildFor(ctx, dep)
		if e != nil {
			return dep, e
		}
		if b.Target.Durable() {
			if e = s.observeControl(ctx, dep, dctx, drv); e != nil {
				return dep, e
			}
			// A reachable control plane says nothing about GPU readiness.
			if dep.HealthStatus != "healthy" {
				dep.HealthStatus = "control_ready"
				now := s.nowFn()
				dep.LastHealthAt = &now
				return s.store.UpdateComputeDeployment(ctx, actor, "compute.control.verified", dep)
			}
			dep.InferenceSecret = ""
			return dep, nil
		}
	}
	wait := defaultHealthTimeout
	if strings.HasPrefix(dep.ArtifactID, "build-") {
		wait = 115 * time.Second
	}
	probeCtx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	healthURL := strings.TrimRight(dep.BaseURL, "/") + "/health"
	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, healthURL, nil)
	if err != nil {
		return domain.ComputeDeployment{}, fmt.Errorf("%w: invalid health url", domain.ErrInvalidConfig)
	}
	if dep.InferenceSecret != "" {
		req.Header.Set("Authorization", "Bearer "+dep.InferenceSecret)
	}

	resp, doErr := s.egress.Do(req, egress.RequestOptions{
		Mode:         conn.EgressMode,
		ProxyRecord:  dctx.ProxyRecord,
		ExtraSecrets: secrets,
	})
	now := s.nowFn()
	if doErr != nil {
		dep.HealthStatus = "unhealthy"
		dep.LastHealthAt = &now
		dep.LastError = scrubLog(doErr.Error(), secrets...)
		_, _ = s.store.UpdateComputeDeployment(ctx, actor, "compute.deployment.health.failed", dep)
		return domain.ComputeDeployment{}, doErr
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 && strings.HasPrefix(dep.ArtifactID, "build-") {
		if err = s.verifyRuntime(ctx, dep, resp.Body); err != nil {
			dep.HealthStatus = "unhealthy"
			dep.LastError = "runtime identity mismatch"
			_, saveErr := s.store.UpdateComputeDeployment(ctx, actor, "compute.deployment.health.failed", dep)
			return domain.ComputeDeployment{}, errors.Join(err, saveErr)
		}
	} else {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 16<<10))
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		dep.HealthStatus = "unhealthy"
		dep.LastHealthAt = &now
		dep.LastError = fmt.Sprintf("health probe returned HTTP %d", resp.StatusCode)
		updated, _ := s.store.UpdateComputeDeployment(ctx, actor, "compute.deployment.health.failed", dep)
		return updated, fmt.Errorf("%w: health probe returned HTTP %d", domain.ErrDeploymentNotHealthy, resp.StatusCode)
	}

	dep.HealthStatus = "healthy"
	dep.LastHealthAt = &now
	dep.LastError = ""
	if dep.LifecycleState == domain.ComputeStateDeployed || dep.LifecycleState == domain.ComputeStateFailed {
		dep.LifecycleState = domain.ComputeStateHealthy
	}
	return s.store.UpdateComputeDeployment(ctx, actor, "compute.deployment.health.ok", dep)
}

func (s *Service) resolveDriverContext(ctx context.Context, connID string) (domain.ComputeConnection, DriverContext, Driver, error) {
	conn, err := s.store.GetComputeConnection(ctx, connID, true)
	if err != nil {
		return domain.ComputeConnection{}, DriverContext{}, nil, err
	}
	if !conn.Enabled {
		return domain.ComputeConnection{}, DriverContext{}, nil, fmt.Errorf("%w: compute connection is disabled", domain.ErrInvalidConfig)
	}
	drv, ok := s.registry.Get(conn.Driver)
	if !ok {
		return domain.ComputeConnection{}, DriverContext{}, nil, fmt.Errorf("%w: driver %q is not registered", domain.ErrUnsupportedAction, conn.Driver)
	}

	dctx := DriverContext{
		Pool: s.egress, workerKey: s.store.DeriveSubkey("compute/control/" + conn.ID),
		Connection: conn,
		Secrets:    extractCredentialSecrets(conn.CredentialJSON),
	}
	if conn.ProxyID != nil && strings.TrimSpace(*conn.ProxyID) != "" {
		proxyRec, pErr := s.store.GetProxy(ctx, *conn.ProxyID, true)
		if pErr != nil {
			return domain.ComputeConnection{}, DriverContext{}, nil, fmt.Errorf("%w: bound egress proxy unavailable", domain.ErrEgressBlocked)
		}
		if !proxyRec.Enabled {
			return domain.ComputeConnection{}, DriverContext{}, nil, fmt.Errorf("%w: bound egress proxy is disabled", domain.ErrEgressBlocked)
		}
		info, bErr := egress.BuildProxyURL(proxyRec)
		if bErr != nil {
			return domain.ComputeConnection{}, DriverContext{}, nil, bErr
		}
		dctx.ProxyRecord = &proxyRec
		dctx.ProxyURL = info.NormalizedURL
		dctx.Secrets = append(dctx.Secrets, info.Secrets...)
	} else if conn.EgressMode == domain.EgressProxyRequired {
		return domain.ComputeConnection{}, DriverContext{}, nil, fmt.Errorf("%w: proxy_required connection has no egress proxy configured", domain.ErrEgressBlocked)
	}
	return conn, dctx, drv, nil
}

func extractCredentialSecrets(credJSON string) []string {
	if strings.TrimSpace(credJSON) == "" {
		return nil
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(credJSON), &raw); err != nil {
		return []string{credJSON}
	}
	out := make([]string, 0, len(raw))
	for _, v := range raw {
		if s, ok := v.(string); ok && len(strings.TrimSpace(s)) >= 4 {
			out = append(out, strings.TrimSpace(s))
		}
	}
	return out
}
