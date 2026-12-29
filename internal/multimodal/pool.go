package multimodal

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/ledger"
	"github.com/RelayMux/relaymux/internal/pluginrt"
	"github.com/RelayMux/relaymux/internal/pricing"
	"github.com/RelayMux/relaymux/internal/router"
	"github.com/RelayMux/relaymux/internal/store"
)

// WithPollConcurrency sets the number of workers in each independent task lane.
func WithPollConcurrency(n int) Option {
	return func(s *Service) {
		if n > 0 {
			s.pollConcurrency = min(n, 100)
		}
	}
}

type eligibleCandidate struct {
	cand     router.Candidate
	bundle   domain.PluginBundle
	manifest pluginrt.Manifest
}

func (item eligibleCandidate) async(req SubmitRequest) bool {
	return item.manifest.Async || item.manifest.LongSubmitFor(req.Endpoint) || req.PreferAsync
}

type taskAdmission struct {
	eligibleCandidate
	task    domain.AsyncTask
	hold    domain.Hold
	release func()
}

func (s *Service) admitCandidate(ctx context.Context, req SubmitRequest, eligible []eligibleCandidate, holdMicro int64, retailSnapshot, requestJSON string, prices pricing.PriceContext) (taskAdmission, error) {
	var backlogged []eligibleCandidate
	var sawDraining, sawSaturated bool
	for _, item := range eligible {
		var release func()
		if item.async(req) {
			if !s.router.ProviderShapingAvailable(item.cand.Provider, 0) {
				backlogged = append(backlogged, item)
				continue
			}
			release = func() {}
		} else {
			permit, status := s.router.AcquireProviderPermit(item.cand.Provider, 0)
			if status != router.PermitAcquired {
				sawSaturated = true
				continue
			}
			release = permit.Release
		}

		admitted, err := func() (taskAdmission, error) {
			transferred := false
			defer func() {
				if !transferred {
					release()
				}
			}()
			task, hold, err := s.admitOnRoute(ctx, req, item, holdMicro, retailSnapshot, requestJSON, prices)
			if err != nil {
				return taskAdmission{}, err
			}
			transferred = true
			return taskAdmission{eligibleCandidate: item, task: task, hold: hold, release: release}, nil
		}()
		if errors.Is(err, domain.ErrRouteDraining) || errors.Is(err, domain.ErrReferenceIncrease) {
			sawDraining = true
			continue
		}
		return admitted, err
	}

	// Async tasks may wait for capacity with a pinned route, without occupying a slot.
	for _, item := range backlogged {
		task, hold, err := s.admitOnRoute(ctx, req, item, holdMicro, retailSnapshot, requestJSON, prices)
		if errors.Is(err, domain.ErrRouteDraining) || errors.Is(err, domain.ErrReferenceIncrease) {
			sawDraining = true
			continue
		}
		if err != nil {
			return taskAdmission{}, err
		}
		return taskAdmission{eligibleCandidate: item, task: task, hold: hold, release: func() {}}, nil
	}
	if sawDraining {
		return taskAdmission{}, domain.ErrRouteDraining
	}
	if sawSaturated {
		return taskAdmission{}, domain.ErrConcurrencyLimited
	}
	return taskAdmission{}, domain.ErrNoRoutes
}

func (s *Service) admitOnRoute(ctx context.Context, req SubmitRequest, item eligibleCandidate, holdMicro int64, retailSnapshot, requestJSON string, prices pricing.PriceContext) (domain.AsyncTask, domain.Hold, error) {
	if s.beforeAdmitHook != nil {
		s.beforeAdmitHook(ctx, item.cand.Route.ID)
	}
	timeoutSec := item.manifest.TimeoutSec
	if durableMediaPlugin(item.bundle.ID) {
		_, target, err := s.store.ManagedTarget(ctx, item.cand.Route.ID, "")
		if err != nil {
			return domain.AsyncTask{}, domain.Hold{}, err
		}
		if target.Durable() {
			timeoutSec = domain.ExecutionSeconds
		}
	}
	if timeoutSec <= 0 {
		timeoutSec = 600
	}
	now := s.nowFn()
	purchase, _, err := prices.SupplierAttempt(req.RequestID, 1, item.cand.Route)
	if err != nil {
		return domain.AsyncTask{}, domain.Hold{}, err
	}
	return s.store.AdmitAsyncTask(ctx, store.AdmitTaskRequest{
		Task: domain.AsyncTask{
			UserID:        req.Auth.User.ID,
			APIKeyID:      req.Auth.Key.ID,
			ModelID:       req.Model.ID,
			ProviderID:    item.cand.Provider.ID,
			RouteID:       item.cand.Route.ID,
			PluginID:      item.bundle.ID,
			Modality:      req.Model.Modality,
			Endpoint:      req.Endpoint,
			RequestJSON:   requestJSON,
			WebhookURL:    strings.TrimSpace(req.WebhookURL),
			WebhookSecret: req.WebhookSecret,
			TimeoutAt:     now.Add(time.Duration(timeoutSec) * time.Second),
		},
		Hold: store.HoldRequest{
			Claim:            req.Claim,
			RequestID:        req.RequestID,
			UserID:           req.Auth.User.ID,
			APIKeyID:         req.Auth.Key.ID,
			ModelID:          req.Model.ID,
			ModelBillingMode: req.Model.BillingMode,
			Endpoint:         req.Endpoint,
			HoldMicro:        holdMicro,
			EstInputTokens:   ledger.EstimateRequestInputTokens(req.Payload, len(requestJSON)),
			EstOutputTokens:  ledger.EstimateHoldOutputTokens(req.Model, req.Payload, s.ledger.HoldConfig()),
			RequestedUnits:   ledger.ExtractRequestedCount(req.Payload),
			RetailSnapshot:   retailSnapshot,
			RetailRevision:   req.Model.RetailRevision,
			LedgerGeneration: prices.LedgerGeneration, PricePlanRevision: prices.ExpectedPlanRevision(),
			Now: now,
		},
		Purchase:         &purchase,
		MaxAsyncTasks:    req.Auth.Limits.MaxAsyncTasks,
		BypassRateLimits: req.Auth.Limits.BypassRateLimits,
	})
}

// runTaskLane consumes a leased batch without starting one goroutine per task.
func runTaskLane(ctx context.Context, tasks []domain.AsyncTask, concurrency int, work func(domain.AsyncTask)) {
	if len(tasks) == 0 {
		return
	}
	queue := make(chan domain.AsyncTask, len(tasks))
	for _, task := range tasks {
		queue <- task
	}
	close(queue)
	var workers sync.WaitGroup
	for range min(concurrency, len(tasks)) {
		workers.Go(func() {
			for task := range queue {
				if ctx.Err() != nil {
					return
				}
				work(task)
			}
		})
	}
	workers.Wait()
}

func (s *Service) releaseQueuedLease(ctx context.Context, task domain.AsyncTask) {
	if task.LeaseUntil == nil {
		return
	}
	dbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	if err := s.store.ReleaseQueuedTaskLease(dbCtx, task.ID, *task.LeaseUntil); err != nil {
		s.logger.Error("release queued submit lease failed", "task", task.ID, "error", err)
	}
}
