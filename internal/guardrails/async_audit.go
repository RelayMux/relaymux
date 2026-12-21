package guardrails

import (
	"context"
	"sync"
	"sync/atomic"

	"github.com/RelayMux/relaymux/internal/domain"
)

const (
	auditQueueLimit = 256
	auditWorkers    = 4
	auditItemLimit  = 256 << 10
)

type auditJob struct {
	cfg   domain.GuardrailsSettings
	eval  EvalContext
	input moderationInput
	epoch uint64
}

type auditQueue struct {
	mu         sync.Mutex
	jobs       chan auditJob
	cancel     context.CancelFunc
	wg         sync.WaitGroup
	closeOnce  sync.Once
	closed     bool
	queued     atomic.Uint64
	completed  atomic.Uint64
	violations atomic.Uint64
	failures   atomic.Uint64
	dropped    atomic.Uint64
}

func (e *Engine) enqueueAudit(cfg domain.GuardrailsSettings, ec EvalContext, input moderationInput) {
	if len(cfg.EffectiveExternalEndpoints()) == 0 || (input.Text == "" && len(input.Images) == 0) {
		return
	}
	q := &e.audit
	size := len(input.Text)
	for _, image := range input.Images {
		size += len(image)
	}
	if size > auditItemLimit {
		q.dropped.Add(1)
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		q.dropped.Add(1)
		return
	}
	if q.jobs == nil {
		ctx, cancel := context.WithCancel(context.Background())
		q.cancel = cancel
		q.jobs = make(chan auditJob, auditQueueLimit)
		for range auditWorkers {
			q.wg.Go(func() { e.auditWorker(ctx) })
		}
	}
	select {
	case q.jobs <- auditJob{cfg: cfg, eval: ec, input: input, epoch: e.cache.epoch.Load()}:
		q.queued.Add(1)
	default:
		q.dropped.Add(1)
	}
}

func (e *Engine) auditWorker(ctx context.Context) {
	q := &e.audit
	for {
		select {
		case <-ctx.Done():
			return
		case job := <-q.jobs:
			if ctx.Err() != nil || job.epoch != e.cache.epoch.Load() {
				q.dropped.Add(1)
				continue
			}
			v, _, err := e.externalVerdict(ctx, job.cfg, job.cfg.EffectiveExternalEndpoints(), "post", job.input, false)
			if ctx.Err() != nil {
				q.dropped.Add(1)
				return
			}
			q.completed.Add(1)
			if err != nil {
				q.failures.Add(1)
				e.logger.Warn("guardrails post audit failed", "request_id", job.eval.RequestID, "model_id", job.eval.ModelID, "error", err)
			} else if !v.Allowed {
				q.violations.Add(1)
				e.logger.Warn("guardrails post audit violation", "request_id", job.eval.RequestID, "model_id", job.eval.ModelID, "source", v.Source)
			}
		}
	}
}

func (e *Engine) Close() {
	q := &e.audit
	q.closeOnce.Do(func() {
		q.mu.Lock()
		q.closed = true
		if q.cancel != nil {
			q.cancel()
		}
		q.mu.Unlock()
		q.wg.Wait()
		q.mu.Lock()
		defer q.mu.Unlock()
		for range len(q.jobs) {
			<-q.jobs
			q.dropped.Add(1)
		}
	})
}

type Stats struct {
	Endpoints       []EndpointStats `json:"endpoints"`
	KeywordCount    int             `json:"keyword_count"`
	RulesReady      bool            `json:"rules_ready"`
	CacheEntries    int             `json:"cache_entries"`
	CacheHits       uint64          `json:"cache_hits"`
	CacheMisses     uint64          `json:"cache_misses"`
	AuditQueueDepth int             `json:"audit_queue_depth"`
	AuditQueued     uint64          `json:"audit_queued"`
	AuditCompleted  uint64          `json:"audit_completed"`
	AuditViolations uint64          `json:"audit_violations"`
	AuditFailures   uint64          `json:"audit_failures"`
	AuditDropped    uint64          `json:"audit_dropped"`
}

func (e *Engine) Stats() Stats {
	index := e.index.Load()
	e.cache.mu.Lock()
	entries := e.cache.recent.Len()
	e.cache.mu.Unlock()
	e.audit.mu.Lock()
	depth := len(e.audit.jobs)
	e.audit.mu.Unlock()
	return Stats{
		KeywordCount: max(len(index.verdicts)-1, 0), RulesReady: index.err == nil,
		CacheEntries: entries, CacheHits: e.cache.hits.Load(), CacheMisses: e.cache.misses.Load(),
		AuditQueueDepth: depth, AuditQueued: e.audit.queued.Load(), AuditCompleted: e.audit.completed.Load(),
		AuditViolations: e.audit.violations.Load(), AuditFailures: e.audit.failures.Load(), AuditDropped: e.audit.dropped.Load(),
	}
}
