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

// DrainAndStop executes the transactional admission drain fence, waits boundedly for in-flight tasks
// on the old revision to finish (keeping provider & credentials available for polling), and stops the remote target.
func (s *Service) DrainAndStop(ctx context.Context, actor domain.Actor, deploymentID, idempotencyKey string) (domain.ComputeJob, domain.ComputeDeployment, error) {
	if !s.enabled {
		return domain.ComputeJob{}, domain.ComputeDeployment{}, domain.ErrComputeDisabled
	}
	dep, err := s.store.GetComputeDeployment(ctx, deploymentID, true)
	if err != nil {
		return domain.ComputeJob{}, domain.ComputeDeployment{}, err
	}
	if strings.TrimSpace(idempotencyKey) == "" {
		idempotencyKey = fmt.Sprintf("stop:%s:rev%d", dep.ID, dep.Revision)
	}
	if job, found, err := s.priorMutation(ctx, dep, idempotencyKey, domain.ComputeActionStop); found || err != nil {
		return job, dep, err
	}
	// An undeployed dedicated revision still reserves a lease. Retire its
	// binding only after observing absence, never stop a service by name alone.
	unusedBinding := dep.LeaseID != "" && dep.RemoteAppID == "" && dep.PublishedRouteID == nil &&
		(dep.LifecycleState == domain.ComputeStateDraft || dep.LifecycleState == domain.ComputeStateFailed || dep.LifecycleState == domain.ComputeStateDraining)
	if !unusedBinding && (dep.LifecycleState == domain.ComputeStateStopped || dep.LifecycleState == domain.ComputeStateDraft || dep.RemoteAppID == "") {
		return domain.ComputeJob{}, dep, domain.ErrConflict
	}
	_, dctx, drv, err := s.resolveDriverContext(ctx, dep.ConnectionID)
	if err != nil {
		return domain.ComputeJob{}, domain.ComputeDeployment{}, err
	}
	if dep.LeaseID != "" {
		l, e := s.store.GetResourceLease(ctx, dep.LeaseID)
		if e != nil {
			return domain.ComputeJob{}, dep, e
		}
		dctx.Lease = &l
	}
	caps := drv.Capabilities()
	if !caps.Stop || !caps.Observe {
		return domain.ComputeJob{}, dep, domain.ErrUnsupportedAction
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
		return job, latestDep, err
	}
	if err = s.store.ClaimMutation(ctx, job, dep, s.nowFn().Add(defaultJobLease)); err != nil {
		finishErr := s.store.FinishComputeJob(ctx, job.ID, domain.ComputeJobFailed, "", "", "{}", "revision already changed or busy")
		return job, dep, errors.Join(err, finishErr)
	}

	fail := func(cause error, uncertain bool) (domain.ComputeJob, domain.ComputeDeployment, error) {
		save, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		msg := scrubLog(cause.Error(), dctx.Secrets...)
		var writeErr error
		if uncertain {
			writeErr = s.store.MarkComputeJobNeedsReconcile(save, job.ID, dep.RemoteAppID, "", msg)
			cause = fmt.Errorf("%w: %s", ErrUncertainOutcome, msg)
		} else {
			writeErr = s.store.FinishComputeJob(save, job.ID, domain.ComputeJobFailed, dep.RemoteAppID, "", "{}", msg)
		}
		final, readErr := s.store.GetComputeJob(save, job.ID)
		return final, dep, errors.Join(cause, writeErr, readErr)
	}
	deadline := s.nowFn().Add(s.drainMaxWait)
	routeID := ""
	activeAtStart := 0
	if dep.PublishedRouteID != nil {
		routeID = *dep.PublishedRouteID
		snap, err := s.store.BeginRouteDrain(ctx, actor, routeID)
		if err != nil {
			return fail(err, false)
		}
		activeAtStart = snap.ActiveTasks
	}
	dep.LifecycleState = domain.ComputeStateDraining
	dep.DrainDeadlineAt = &deadline
	if _, err = s.store.UpdateComputeDeployment(ctx, actor, "compute.deployment.drain.start", dep); err != nil {
		return fail(err, false)
	}
	remaining := activeAtStart
	if routeID != "" {
		ticker := time.NewTicker(s.drainPoll)
		defer ticker.Stop()
		for remaining > 0 {
			if !s.nowFn().Before(deadline) {
				return fail(fmt.Errorf("%w: %d calls still active", domain.ErrRouteDraining, remaining), false)
			}
			select {
			case <-ctx.Done():
				return fail(ctx.Err(), false)
			case <-ticker.C:
				remaining, err = s.store.CountActiveRouteTasks(ctx, routeID)
				if err != nil {
					return fail(err, false)
				}
			}
		}
		if err = s.store.CompleteRouteDrain(ctx, actor, routeID); err != nil {
			return fail(err, false)
		}
	}
	if err = ctx.Err(); err != nil {
		return fail(err, false)
	}
	var cleanLog string
	if !unusedBinding {
		dctx.JobID = job.ID
		stopRes, stopErr := drv.Stop(ctx, dctx, dep)
		cleanLog = scrubLog(stopRes.Logs, dctx.Secrets...)
		if stopErr != nil {
			return fail(stopErr, errors.Is(stopErr, ErrUncertainOutcome) || errors.Is(stopErr, context.DeadlineExceeded) || errors.Is(stopErr, context.Canceled))
		}
		if !stopRes.Stopped {
			return fail(ErrUncertainOutcome, true)
		}
	}
	if err = s.confirmStopped(ctx, drv, dctx, dep, !unusedBinding); err != nil {
		return fail(err, true)
	}
	dep.LifecycleState = domain.ComputeStateStopped
	dep.DrainDeadlineAt = nil
	dep.LastError = ""
	updatedDep, err := s.store.UpdateComputeDeployment(ctx, actor, "compute.deployment.stop.succeeded", dep)
	if err != nil {
		return fail(err, true)
	}
	resBytes, _ := json.Marshal(map[string]any{
		"stopped":               true,
		"stop_requested":        !unusedBinding,
		"active_at_drain_start": activeAtStart,
		"remaining_at_stop":     remaining,
	})
	if err = s.store.FinishComputeJob(ctx, job.ID, domain.ComputeJobSucceeded, dep.RemoteAppID, cleanLog, string(resBytes), ""); err != nil {
		return fail(err, true)
	}
	finalJob, err := s.store.GetComputeJob(ctx, job.ID)
	return finalJob, updatedDep, err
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
