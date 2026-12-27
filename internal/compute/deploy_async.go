package compute

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

const persistOutcomeTimeout = 10 * time.Second

// Shutdown cancels any in-flight background compute operations and waits for them
// to flush terminal/needs_reconcile state to storage, bounded by ctx.
func (s *Service) Shutdown(ctx context.Context) error {
	if s == nil {
		return nil
	}
	s.bgMu.Lock()
	s.bgClosed = true
	cancel := s.bgCancel
	s.bgMu.Unlock()
	if cancel != nil {
		cancel()
	}
	done := make(chan struct{})
	go func() {
		s.bgWG.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Close cancels any in-flight background compute operations and waits for them to exit.
func (s *Service) Close() {
	_ = s.Shutdown(context.Background())
}

func (s *Service) launchBackground(fn func(context.Context)) bool {
	s.bgMu.Lock()
	if s.bgClosed {
		s.bgMu.Unlock()
		return false
	}
	bgCtx := s.bgCtx
	s.bgWG.Add(1)
	s.bgMu.Unlock()
	go func() {
		defer s.bgWG.Done()
		fn(bgCtx)
	}()
	return true
}

type preparedDeploy struct {
	actor     domain.Actor
	prevState domain.ComputeDeploymentState
	dep       domain.ComputeDeployment
	publicDep domain.ComputeDeployment
	job       domain.ComputeJob
	dctx      DriverContext
	drv       Driver
	spec      DeploySpec
}

// Deploy submits an idempotent deployment job and waits synchronously for completion.
// It refuses blind retries whenever unconfirmed remote state exists and never auto-publishes.
func (s *Service) Deploy(ctx context.Context, actor domain.Actor, deploymentID, idempotencyKey string) (domain.ComputeJob, domain.ComputeDeployment, error) {
	p, done, err := s.prepareDeploy(ctx, actor, deploymentID, idempotencyKey)
	if done || err != nil {
		return p.job, p.publicDep, err
	}
	return s.executeDeploy(ctx, p)
}

// StartDeploy validates, claims, and transitions a deployment to deploying synchronously,
// then runs the remote driver deployment in a background goroutine detached from the caller's HTTP context.
// Browser refreshes, client disconnects, and reverse-proxy timeouts can no longer abort an active deploy.
func (s *Service) StartDeploy(ctx context.Context, actor domain.Actor, deploymentID, idempotencyKey string) (domain.ComputeJob, domain.ComputeDeployment, error) {
	p, done, err := s.prepareDeploy(ctx, actor, deploymentID, idempotencyKey)
	if done || err != nil {
		return p.job, p.publicDep, err
	}
	launched := s.launchBackground(func(bgCtx context.Context) {
		defer func() {
			if rec := recover(); rec != nil {
				s.logger.Error("background compute deploy panicked", "deployment_id", p.dep.ID, "job_id", p.job.ID, "panic", fmt.Sprint(rec))
				_, _, _ = s.markDeployUnconfirmed(bgCtx, p, "", "", "internal error during deployment; reconcile remote state")
			}
		}()
		if _, _, runErr := s.executeDeploy(bgCtx, p); runErr != nil {
			s.logger.Warn("background compute deploy finished with error", "deployment_id", p.dep.ID, "job_id", p.job.ID, "error", runErr)
		}
	})
	if !launched {
		saveCtx, cancel := context.WithTimeout(context.Background(), persistOutcomeTimeout)
		defer cancel()
		_ = s.store.FinishComputeJob(saveCtx, p.job.ID, domain.ComputeJobFailed, "", "", "{}", "server is shutting down")
		p.dep.LifecycleState = p.prevState
		p.dep.LastError = "server is shutting down"
		updatedDep, _ := s.store.UpdateComputeDeployment(saveCtx, actor, "compute.deployment.deploy.failed", p.dep)
		finalJob, _ := s.store.GetComputeJob(saveCtx, p.job.ID)
		return finalJob, updatedDep, context.Canceled
	}
	return p.job, p.publicDep, nil
}

func (s *Service) prepareDeploy(ctx context.Context, actor domain.Actor, deploymentID, idempotencyKey string) (preparedDeploy, bool, error) {
	if !s.enabled {
		return preparedDeploy{}, true, domain.ErrComputeDisabled
	}
	dep, err := s.store.GetComputeDeployment(ctx, deploymentID, true)
	if err != nil {
		return preparedDeploy{}, true, err
	}
	publicDep := dep
	publicDep.InferenceSecret = ""

	if strings.TrimSpace(idempotencyKey) == "" {
		idempotencyKey = fmt.Sprintf("deploy:%s:rev%d", dep.ID, dep.Revision)
	}
	if job, found, err := s.priorMutation(ctx, dep, idempotencyKey, domain.ComputeActionDeploy); found || err != nil {
		return preparedDeploy{job: job, publicDep: publicDep}, true, err
	}
	if dep.PublishedRouteID != nil || dep.LifecycleState != domain.ComputeStateDraft && dep.LifecycleState != domain.ComputeStateFailed {
		return preparedDeploy{publicDep: publicDep}, true, domain.ErrConflict
	}

	artifact, err := s.store.GetComputeArtifact(ctx, dep.ArtifactID)
	if err != nil {
		return preparedDeploy{}, true, err
	}
	if !artifact.Enabled {
		return preparedDeploy{}, true, fmt.Errorf("%w: artifact %s is disabled", domain.ErrInvalidConfig, artifact.ID)
	}
	_, dctx, drv, err := s.resolveDriverContext(ctx, dep.ConnectionID)
	if err != nil {
		return preparedDeploy{}, true, err
	}
	if dep.InferenceSecret != "" {
		dctx.Secrets = append(dctx.Secrets, dep.InferenceSecret)
	}

	spec, err := s.prepareDeployment(ctx, dep, artifact, dctx, drv)
	if err != nil {
		return preparedDeploy{publicDep: publicDep}, true, err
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
		return preparedDeploy{job: job, publicDep: latestDep}, true, err
	}

	lease := defaultJobLease
	if timed, ok := drv.(interface{ DeploymentTimeout() time.Duration }); ok {
		lease = max(lease, timed.DeploymentTimeout()+5*time.Minute)
	}
	if err = s.store.ClaimMutation(ctx, job, dep, s.nowFn().Add(lease)); err != nil {
		finishErr := s.store.FinishComputeJob(ctx, job.ID, domain.ComputeJobFailed, "", "", "{}", "revision already changed or busy")
		return preparedDeploy{job: job, publicDep: publicDep}, true, errors.Join(err, finishErr)
	}

	prevState := dep.LifecycleState
	dep.LifecycleState = domain.ComputeStateDeploying
	dep.LastError = ""
	started, err := s.store.UpdateComputeDeployment(ctx, actor, "compute.deployment.deploy.start", dep)
	if err != nil {
		saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), persistOutcomeTimeout)
		defer cancel()
		_ = s.store.FinishComputeJob(saveCtx, job.ID, domain.ComputeJobFailed, "", "", "{}", "failed to transition deployment to deploying")
		return preparedDeploy{job: job, publicDep: publicDep}, true, err
	}

	if runningJob, getErr := s.store.GetComputeJob(ctx, job.ID); getErr == nil {
		job = runningJob
	} else {
		job.Status = domain.ComputeJobRunning
	}

	dep.ScaledownWindowOverride = started.ScaledownWindowOverride
	spec.JobID = job.ID
	dctx.JobID = job.ID
	spec.Deployment = dep

	return preparedDeploy{
		actor:     actor,
		prevState: prevState,
		dep:       dep,
		publicDep: started,
		job:       job,
		dctx:      dctx,
		drv:       drv,
		spec:      spec,
	}, false, nil
}

func (s *Service) executeDeploy(ctx context.Context, p preparedDeploy) (domain.ComputeJob, domain.ComputeDeployment, error) {
	dep := p.dep
	dctx := p.dctx
	res, deployErr := p.drv.Deploy(ctx, dctx, p.spec)
	if res.InferenceSecret != "" {
		dctx.Secrets = append(dctx.Secrets, res.InferenceSecret)
	}
	cleanLog := scrubLog(res.Logs, dctx.Secrets...)

	if deployErr != nil {
		cleanErr := scrubLog(deployErr.Error(), dctx.Secrets...)
		if errors.Is(deployErr, ErrUncertainOutcome) || errors.Is(deployErr, context.DeadlineExceeded) || errors.Is(deployErr, context.Canceled) {
			return s.markDeployUnconfirmed(ctx, p, res.RemoteAppID, cleanLog, cleanErr)
		}
		saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), persistOutcomeTimeout)
		defer cancel()
		_ = s.store.FinishComputeJob(saveCtx, p.job.ID, domain.ComputeJobFailed, res.RemoteAppID, cleanLog, "{}", cleanErr)
		dep.LifecycleState = domain.ComputeStateFailed
		dep.LastError = cleanErr
		updatedDep, _ := s.store.UpdateComputeDeployment(saveCtx, p.actor, "compute.deployment.deploy.failed", dep)
		finalJob, _ := s.store.GetComputeJob(saveCtx, p.job.ID)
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

	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), persistOutcomeTimeout)
	defer cancel()
	updatedDep, err := s.store.UpdateComputeDeployment(saveCtx, p.actor, "compute.deployment.deploy.succeeded", dep)
	if err != nil {
		return s.markDeployUnconfirmed(ctx, p, dep.RemoteAppID, cleanLog, scrubLog(err.Error(), dctx.Secrets...))
	}
	updatedDep = s.confirmScaledownAfterDeploy(ctx, p.actor, updatedDep)
	resJSON, _ := json.Marshal(map[string]any{"remote_app_id": dep.RemoteAppID, "base_url": dep.BaseURL})
	if err = s.store.FinishComputeJob(saveCtx, p.job.ID, domain.ComputeJobSucceeded, dep.RemoteAppID, cleanLog, string(resJSON), ""); err != nil {
		return p.job, updatedDep, errors.Join(ErrUncertainOutcome, err)
	}
	finalJob, err := s.store.GetComputeJob(saveCtx, p.job.ID)
	return finalJob, updatedDep, err
}

func (s *Service) markDeployUnconfirmed(ctx context.Context, p preparedDeploy, remoteAppID, cleanLog, cleanErr string) (domain.ComputeJob, domain.ComputeDeployment, error) {
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), persistOutcomeTimeout)
	defer cancel()
	if err := s.store.MarkComputeJobNeedsReconcile(saveCtx, p.job.ID, remoteAppID, cleanLog, cleanErr); err != nil {
		return p.job, p.publicDep, errors.Join(ErrUncertainOutcome, err)
	}
	dep := p.dep
	dep.LastError = cleanErr
	updatedDep, updateErr := s.store.UpdateComputeDeployment(saveCtx, p.actor, "compute.deployment.deploy.unconfirmed", dep)
	finalJob, readErr := s.store.GetComputeJob(saveCtx, p.job.ID)
	return finalJob, updatedDep, errors.Join(fmt.Errorf("%w: %s", ErrUncertainOutcome, cleanErr), updateErr, readErr)
}
