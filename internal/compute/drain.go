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

type preparedDrain struct {
	actor         domain.Actor
	dep           domain.ComputeDeployment
	publicDep     domain.ComputeDeployment
	job           domain.ComputeJob
	dctx          DriverContext
	drv           Driver
	unusedBinding bool
	routeID       string
	activeAtStart int
	deadline      time.Time
}

// DrainAndStop executes the transactional admission drain fence, waits boundedly for in-flight tasks
// on the old revision to finish (keeping provider & credentials available for polling), and stops the remote target.
func (s *Service) DrainAndStop(ctx context.Context, actor domain.Actor, deploymentID, idempotencyKey string) (domain.ComputeJob, domain.ComputeDeployment, error) {
	p, done, err := s.prepareDrainAndStop(ctx, actor, deploymentID, idempotencyKey)
	if done || err != nil {
		return p.job, p.publicDep, err
	}
	return s.executeDrainAndStop(ctx, p)
}

// StartDrainAndStop synchronously fences route admission and transitions the deployment to draining,
// then runs drain wait, remote stop, and stop confirmation in the background detached from HTTP context.
func (s *Service) StartDrainAndStop(ctx context.Context, actor domain.Actor, deploymentID, idempotencyKey string) (domain.ComputeJob, domain.ComputeDeployment, error) {
	p, done, err := s.prepareDrainAndStop(ctx, actor, deploymentID, idempotencyKey)
	if done || err != nil {
		return p.job, p.publicDep, err
	}
	launched := s.launchBackground(func(bgCtx context.Context) {
		defer func() {
			if rec := recover(); rec != nil {
				s.logger.Error("background compute drain-stop panicked", "deployment_id", p.dep.ID, "job_id", p.job.ID, "panic", fmt.Sprint(rec))
				_, _, _ = s.failDrainJob(bgCtx, p, "", errors.New("internal error during drain-stop; reconcile remote state"), true)
			}
		}()
		if _, _, runErr := s.executeDrainAndStop(bgCtx, p); runErr != nil {
			s.logger.Warn("background compute drain-stop finished with error", "deployment_id", p.dep.ID, "job_id", p.job.ID, "error", runErr)
		}
	})
	if !launched {
		return s.failDrainJob(context.Background(), p, "", context.Canceled, false)
	}
	return p.job, p.publicDep, nil
}

func (s *Service) prepareDrainAndStop(ctx context.Context, actor domain.Actor, deploymentID, idempotencyKey string) (preparedDrain, bool, error) {
	if !s.enabled {
		return preparedDrain{}, true, domain.ErrComputeDisabled
	}
	dep, err := s.store.GetComputeDeployment(ctx, deploymentID, true)
	if err != nil {
		return preparedDrain{}, true, err
	}
	publicDep := dep
	publicDep.InferenceSecret = ""

	if strings.TrimSpace(idempotencyKey) == "" {
		idempotencyKey = fmt.Sprintf("stop:%s:rev%d", dep.ID, dep.Revision)
	}
	if job, found, err := s.priorMutation(ctx, dep, idempotencyKey, domain.ComputeActionStop); found || err != nil {
		return preparedDrain{job: job, publicDep: publicDep}, true, err
	}
	// An undeployed dedicated revision still reserves a lease. Retire its
	// binding only after observing absence, never stop a service by name alone.
	unusedBinding := dep.LeaseID != "" && dep.RemoteAppID == "" && dep.PublishedRouteID == nil &&
		(dep.LifecycleState == domain.ComputeStateDraft || dep.LifecycleState == domain.ComputeStateFailed || dep.LifecycleState == domain.ComputeStateDraining)
	if !unusedBinding && (dep.LifecycleState == domain.ComputeStateStopped || dep.LifecycleState == domain.ComputeStateDraft || dep.RemoteAppID == "") {
		return preparedDrain{publicDep: publicDep}, true, domain.ErrConflict
	}
	_, dctx, drv, err := s.resolveDriverContext(ctx, dep.ConnectionID)
	if err != nil {
		return preparedDrain{}, true, err
	}
	if dep.LeaseID != "" {
		l, e := s.store.GetResourceLease(ctx, dep.LeaseID)
		if e != nil {
			return preparedDrain{publicDep: publicDep}, true, e
		}
		dctx.Lease = &l
	}
	caps := drv.Capabilities()
	if !caps.Stop || !caps.Observe {
		return preparedDrain{publicDep: publicDep}, true, domain.ErrUnsupportedAction
	}
	if dep.InferenceSecret != "" {
		dctx.Secrets = append(dctx.Secrets, dep.InferenceSecret)
	}

	depID := dep.ID
	job, created, err := s.store.CreateOrGetComputeJob(ctx, domain.ComputeJob{
		DeploymentID:   &depID,
		ConnectionID:   dep.ConnectionID,
		Revision:       dep.Revision,
		Action:         domain.ComputeActionStop,
		IdempotencyKey: idempotencyKey,
		Status:         domain.ComputeJobQueued,
	})
	if err != nil || !created {
		latestDep, _ := s.store.GetComputeDeployment(ctx, dep.ID, false)
		return preparedDrain{job: job, publicDep: latestDep}, true, err
	}
	if err = s.store.ClaimMutation(ctx, job, dep, s.nowFn().Add(defaultJobLease)); err != nil {
		finishErr := s.store.FinishComputeJob(ctx, job.ID, domain.ComputeJobFailed, "", "", "{}", "revision already changed or busy")
		return preparedDrain{job: job, publicDep: publicDep}, true, errors.Join(err, finishErr)
	}

	p := preparedDrain{
		actor:         actor,
		dep:           dep,
		publicDep:     publicDep,
		job:           job,
		dctx:          dctx,
		drv:           drv,
		unusedBinding: unusedBinding,
		deadline:      s.nowFn().Add(s.drainMaxWait),
	}
	if dep.PublishedRouteID != nil {
		p.routeID = *dep.PublishedRouteID
		snap, err := s.store.BeginRouteDrain(ctx, actor, p.routeID)
		if err != nil {
			finalJob, finalDep, failErr := s.failDrainJob(ctx, p, "", err, false)
			return preparedDrain{job: finalJob, publicDep: finalDep}, true, failErr
		}
		p.activeAtStart = snap.ActiveTasks
	}
	p.dep.LifecycleState = domain.ComputeStateDraining
	p.dep.DrainDeadlineAt = &p.deadline
	p.dep.LastError = ""
	started, err := s.store.UpdateComputeDeployment(ctx, actor, "compute.deployment.drain.start", p.dep)
	if err != nil {
		finalJob, finalDep, failErr := s.failDrainJob(ctx, p, "", err, false)
		return preparedDrain{job: finalJob, publicDep: finalDep}, true, failErr
	}
	p.publicDep = started
	if runningJob, getErr := s.store.GetComputeJob(ctx, job.ID); getErr == nil {
		p.job = runningJob
	} else {
		p.job.Status = domain.ComputeJobRunning
	}
	return p, false, nil
}

func (s *Service) executeDrainAndStop(ctx context.Context, p preparedDrain) (domain.ComputeJob, domain.ComputeDeployment, error) {
	dep := p.dep
	dctx := p.dctx
	remaining := p.activeAtStart
	if p.routeID != "" {
		ticker := time.NewTicker(s.drainPoll)
		defer ticker.Stop()
		for remaining > 0 {
			if !s.nowFn().Before(p.deadline) {
				return s.failDrainJob(ctx, p, "", fmt.Errorf("%w: %d calls still active", domain.ErrRouteDraining, remaining), false)
			}
			select {
			case <-ctx.Done():
				return s.failDrainJob(ctx, p, "", ctx.Err(), false)
			case <-ticker.C:
				var err error
				remaining, err = s.store.CountActiveRouteTasks(ctx, p.routeID)
				if err != nil {
					return s.failDrainJob(ctx, p, "", err, false)
				}
			}
		}
		if err := s.store.CompleteRouteDrain(ctx, p.actor, p.routeID); err != nil {
			return s.failDrainJob(ctx, p, "", err, false)
		}
	}
	if err := ctx.Err(); err != nil {
		return s.failDrainJob(ctx, p, "", err, false)
	}
	var cleanLog string
	if !p.unusedBinding {
		dctx.JobID = p.job.ID
		stopRes, stopErr := p.drv.Stop(ctx, dctx, dep)
		cleanLog = scrubLog(stopRes.Logs, dctx.Secrets...)
		if stopErr != nil {
			return s.failDrainJob(ctx, p, cleanLog, stopErr, errors.Is(stopErr, ErrUncertainOutcome) || errors.Is(stopErr, context.DeadlineExceeded) || errors.Is(stopErr, context.Canceled))
		}
		if !stopRes.Stopped {
			return s.failDrainJob(ctx, p, cleanLog, ErrUncertainOutcome, true)
		}
	}
	if err := s.confirmStopped(ctx, p.drv, dctx, dep, !p.unusedBinding); err != nil {
		return s.failDrainJob(ctx, p, cleanLog, err, true)
	}

	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), persistOutcomeTimeout)
	defer cancel()
	dep.LifecycleState = domain.ComputeStateStopped
	dep.DrainDeadlineAt = nil
	dep.LastError = ""
	updatedDep, err := s.store.UpdateComputeDeployment(saveCtx, p.actor, "compute.deployment.stop.succeeded", dep)
	if err != nil {
		return s.failDrainJob(ctx, p, cleanLog, err, true)
	}
	resBytes, _ := json.Marshal(map[string]any{
		"stopped":               true,
		"stop_requested":        !p.unusedBinding,
		"active_at_drain_start": p.activeAtStart,
		"remaining_at_stop":     remaining,
	})
	if err = s.store.FinishComputeJob(saveCtx, p.job.ID, domain.ComputeJobSucceeded, dep.RemoteAppID, cleanLog, string(resBytes), ""); err != nil {
		return s.failDrainJob(ctx, p, cleanLog, err, true)
	}
	finalJob, err := s.store.GetComputeJob(saveCtx, p.job.ID)
	return finalJob, updatedDep, err
}

func (s *Service) failDrainJob(ctx context.Context, p preparedDrain, cleanLog string, cause error, uncertain bool) (domain.ComputeJob, domain.ComputeDeployment, error) {
	save, cancel := context.WithTimeout(context.WithoutCancel(ctx), persistOutcomeTimeout)
	defer cancel()
	msg := scrubLog(cause.Error(), p.dctx.Secrets...)
	var writeErr error
	auditAction := "compute.deployment.stop.failed"
	if uncertain {
		auditAction = "compute.deployment.stop.unconfirmed"
		writeErr = s.store.MarkComputeJobNeedsReconcile(save, p.job.ID, p.dep.RemoteAppID, cleanLog, msg)
		cause = fmt.Errorf("%w: %s", ErrUncertainOutcome, msg)
	} else {
		writeErr = s.store.FinishComputeJob(save, p.job.ID, domain.ComputeJobFailed, p.dep.RemoteAppID, cleanLog, "{}", msg)
	}
	updatedDep := p.publicDep
	dep := p.dep
	dep.LastError = msg
	if saved, err := s.store.UpdateComputeDeployment(save, p.actor, auditAction, dep); err == nil {
		updatedDep = saved
	}
	final, readErr := s.store.GetComputeJob(save, p.job.ID)
	return final, updatedDep, errors.Join(cause, writeErr, readErr)
}

func (s *Service) confirmStopped(ctx context.Context, drv Driver, dctx DriverContext, dep domain.ComputeDeployment, requested bool) error {
	ctx, cancel := context.WithTimeout(ctx, s.stopWait)
	defer cancel()

	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		observed, err := drv.Observe(ctx, dctx, dep)
		if err == nil && (observed.State == RemoteStateStopped || observed.State == RemoteStateNotFound) {
			return nil
		}
		// An unused binding has no stop request to wait for.
		if !requested {
			return errors.Join(ErrUncertainOutcome, err)
		}
		timer := time.NewTimer(s.stopPoll)
		select {
		case <-ctx.Done():
			timer.Stop()
			return errors.Join(ctx.Err(), err)
		case <-timer.C:
		}
	}
}

func (s *Service) priorMutation(ctx context.Context, d domain.ComputeDeployment, key string, action domain.ComputeJobAction) (domain.ComputeJob, bool, error) {
	j, err := s.store.GetComputeJobByIdempotencyKey(ctx, strings.TrimSpace(key))
	if err == nil {
		if j.DeploymentID == nil || *j.DeploymentID != d.ID || j.Revision != d.Revision || j.Action != action {
			return domain.ComputeJob{}, false, domain.ErrConflict
		}
		switch j.Status {
		case domain.ComputeJobNeedsReconcile:
			return j, true, domain.ErrReconcileRequired
		case domain.ComputeJobFailed:
			return j, true, fmt.Errorf("%w: prior action failed", domain.ErrConflict)
		}
		return j, true, nil
	}
	if !errors.Is(err, domain.ErrNotFound) {
		return j, false, err
	}
	j, pending, err := s.store.FindUnconfirmedDeploymentJob(ctx, d.ID)
	if err == nil && pending {
		err = domain.ErrReconcileRequired
	}
	return j, false, err
}
