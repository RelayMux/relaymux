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
	if existing, getErr := s.store.GetComputeJobByIdempotencyKey(ctx, idempotencyKey); getErr == nil {
		latestDep, _ := s.store.GetComputeDeployment(ctx, dep.ID, false)
		return existing, latestDep, nil
	} else if !errors.Is(getErr, domain.ErrNotFound) {
		return domain.ComputeJob{}, domain.ComputeDeployment{}, getErr
	}

	_, dctx, drv, err := s.resolveDriverContext(ctx, dep.ConnectionID)
	if err != nil {
		return domain.ComputeJob{}, domain.ComputeDeployment{}, err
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
	claimed, err := s.store.StartComputeJob(ctx, job.ID, s.nowFn().Add(defaultJobLease))
	if err != nil || !claimed {
		latestJob, _ := s.store.GetComputeJob(ctx, job.ID)
		latestDep, _ := s.store.GetComputeDeployment(ctx, dep.ID, false)
		return latestJob, latestDep, err
	}

	// Step 1: Enter draining state through the transactional route drain fence.
	// Provider & encrypted credentials remain intact so Poller finishes active tasks without interruption.
	var (
		routeID       string
		activeAtStart int
		deadline      = s.nowFn().Add(s.drainMaxWait)
	)
	if dep.PublishedRouteID != nil && strings.TrimSpace(*dep.PublishedRouteID) != "" {
		routeID = strings.TrimSpace(*dep.PublishedRouteID)
		snap, drainErr := s.store.BeginRouteDrain(ctx, actor, routeID)
		if drainErr != nil && !errors.Is(drainErr, domain.ErrNotFound) {
			cleanErr := scrubLog(drainErr.Error(), dctx.Secrets...)
			_ = s.store.FinishComputeJob(ctx, job.ID, domain.ComputeJobFailed, dep.RemoteAppID, "", "{}", cleanErr)
			return job, dep, drainErr
		}
		activeAtStart = snap.ActiveTasks
		if snap.MaxTaskTimeout != nil && snap.MaxTaskTimeout.Before(deadline) {
			deadline = *snap.MaxTaskTimeout
		}
	}

	dep.LifecycleState = domain.ComputeStateDraining
	dep.DrainDeadlineAt = &deadline
	if _, err := s.store.UpdateComputeDeployment(ctx, actor, "compute.deployment.drain.start", dep); err != nil {
		return job, dep, err
	}

	// Step 2: Bounded wait until all admitted tasks on this route complete or hit the drain deadline.
	remaining := activeAtStart
	if routeID != "" && remaining > 0 {
		ticker := time.NewTicker(s.drainPoll)
		defer ticker.Stop()
		for remaining > 0 && s.nowFn().Before(deadline) {
			select {
			case <-ctx.Done():
				_ = s.store.MarkComputeJobNeedsReconcile(ctx, job.ID, dep.RemoteAppID, "", "drain interrupted before stop")
				return job, dep, ctx.Err()
			case <-ticker.C:
				cnt, cErr := s.store.CountActiveRouteTasks(ctx, routeID)
				if cErr == nil {
					remaining = cnt
				}
			}
		}
		_ = s.store.CompleteRouteDrain(ctx, actor, routeID)
	} else if routeID != "" {
		_ = s.store.CompleteRouteDrain(ctx, actor, routeID)
	}

	// Step 3: Stop remote platform workload.
	stopRes, stopErr := drv.Stop(ctx, dctx, dep)
	cleanLog := scrubLog(stopRes.Logs, dctx.Secrets...)
	if stopErr != nil {
		cleanErr := scrubLog(stopErr.Error(), dctx.Secrets...)
		if errors.Is(stopErr, ErrUncertainOutcome) || errors.Is(stopErr, context.DeadlineExceeded) {
			_ = s.store.MarkComputeJobNeedsReconcile(ctx, job.ID, dep.RemoteAppID, cleanLog, cleanErr)
			dep.LastError = cleanErr
			updatedDep, _ := s.store.UpdateComputeDeployment(ctx, actor, "compute.deployment.stop.unconfirmed", dep)
			finalJob, _ := s.store.GetComputeJob(ctx, job.ID)
			return finalJob, updatedDep, fmt.Errorf("%w: %s", ErrUncertainOutcome, cleanErr)
		}
		_ = s.store.FinishComputeJob(ctx, job.ID, domain.ComputeJobFailed, dep.RemoteAppID, cleanLog, "{}", cleanErr)
		dep.LastError = cleanErr
		updatedDep, _ := s.store.UpdateComputeDeployment(ctx, actor, "compute.deployment.stop.failed", dep)
		finalJob, _ := s.store.GetComputeJob(ctx, job.ID)
		return finalJob, updatedDep, stopErr
	}

	dep.LifecycleState = domain.ComputeStateStopped
	dep.DrainDeadlineAt = nil
	dep.LastError = ""
	updatedDep, err := s.store.UpdateComputeDeployment(ctx, actor, "compute.deployment.stop.succeeded", dep)
	if err != nil {
		return job, dep, err
	}
	resBytes, _ := json.Marshal(map[string]any{
		"stopped":               stopRes.Stopped,
		"active_at_drain_start": activeAtStart,
		"remaining_at_stop":     remaining,
	})
	_ = s.store.FinishComputeJob(ctx, job.ID, domain.ComputeJobSucceeded, dep.RemoteAppID, cleanLog, string(resBytes), "")
	finalJob, _ := s.store.GetComputeJob(ctx, job.ID)
	return finalJob, updatedDep, nil
}
