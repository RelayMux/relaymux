package api

import (
	"context"
	"errors"
	"math"
	"net/http"
	"runtime"
	"sync"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/ratelimit"
)

const (
	runtimeOpsRingMinutes    = 60
	runtimeOpsMetaTimeout    = 150 * time.Millisecond
	runtimeOpsTTFTBuckets    = 16
	runtimeOpsMaxProviderErr = 256
)

var ttftLogBoundsMs = [runtimeOpsTTFTBuckets]int{
	50, 100, 200, 350, 500, 750, 1000, 1500,
	2000, 3000, 5000, 8000, 12000, 20000, 30000, 30000,
}

type upstreamErrKind uint8

const (
	upstreamErr429 upstreamErrKind = iota + 1
	upstreamErr5xx
	upstreamErrNetwork
)

type runtimeMinuteBucket struct {
	minuteUnix                                                             int64
	totalRequests, success2xx, client4xx, client499                        uint64
	gw429Conc, gw429RPM, gw429TPM, gw429QueueTO                            uint64
	up429, up5xx, upNetwork, shapingSwitches, preFirstRetries, ttftSamples uint64
	ttftHist                                                               [runtimeOpsTTFTBuckets]uint64
}

type providerErrBucket struct {
	minuteUnix                      int64
	err429, err5xx, netErr, shaping uint64
}

type providerErrRing struct {
	buckets [5]providerErrBucket
	lastMin int64
}

type cachedProviderMeta struct {
	ID, Name, LastError                               string
	Enabled                                           bool
	MaxConcurrency, RPMLimit, TPMLimit, MaxQueueDepth int
	CircuitOpenUntil                                  *time.Time
}

type runtimeOpsCollector struct {
	startedAt   time.Time
	nowFn       func() time.Time
	mu          sync.Mutex
	ring        [runtimeOpsRingMinutes]runtimeMinuteBucket
	providerErr map[string]*providerErrRing
	providerMap map[string]cachedProviderMeta
}

func newRuntimeOpsCollector() *runtimeOpsCollector {
	return &runtimeOpsCollector{
		startedAt:   time.Now().UTC(),
		nowFn:       time.Now,
		providerErr: make(map[string]*providerErrRing),
		providerMap: make(map[string]cachedProviderMeta),
	}
}

func modIdx(v int64, n int) int {
	idx := int(v % int64(n))
	if idx < 0 {
		idx += n
	}
	return idx
}

func (c *runtimeOpsCollector) bucketLocked(nowMin int64) *runtimeMinuteBucket {
	b := &c.ring[modIdx(nowMin, runtimeOpsRingMinutes)]
	if b.minuteUnix != nowMin {
		*b = runtimeMinuteBucket{minuteUnix: nowMin}
	}
	return b
}

func (c *runtimeOpsCollector) provBucketLocked(providerID string, nowMin int64) *providerErrBucket {
	if providerID == "" {
		return nil
	}
	ring := c.providerErr[providerID]
	if ring == nil {
		if len(c.providerErr) >= runtimeOpsMaxProviderErr {
			for id, r := range c.providerErr {
				if nowMin-r.lastMin >= 10 {
					delete(c.providerErr, id)
				}
			}
		}
		ring = &providerErrRing{}
		c.providerErr[providerID] = ring
	}
	ring.lastMin = nowMin
	b := &ring.buckets[modIdx(nowMin, 5)]
	if b.minuteUnix != nowMin {
		*b = providerErrBucket{minuteUnix: nowMin}
	}
	return b
}

func (c *runtimeOpsCollector) RecordGateway429(err error) {
	if c == nil {
		return
	}
	var limErr *ratelimit.LimitError
	reason := "rpm"
	if errors.As(err, &limErr) && limErr != nil {
		if limErr.Reason != "" {
			reason = limErr.Reason
		} else if errors.Is(limErr.Err, domain.ErrConcurrencyLimited) {
			reason = "concurrency"
		}
	} else if errors.Is(err, domain.ErrConcurrencyLimited) {
		reason = "concurrency"
	}
	c.mu.Lock()
	b := c.bucketLocked(c.nowFn().Unix() / 60)
	b.totalRequests++
	switch reason {
	case "concurrency", "queue_full", "async_task":
		b.gw429Conc++
	case "tpm":
		b.gw429TPM++
	case "queue_timeout":
		b.gw429QueueTO++
	default:
		b.gw429RPM++
	}
	c.mu.Unlock()
}

func (c *runtimeOpsCollector) RecordClient499() { c.RecordRequestOutcome(499, 0) }

func (c *runtimeOpsCollector) RecordRequestOutcome(statusCode, ttftMs int) {
	if c == nil {
		return
	}
	c.mu.Lock()
	b := c.bucketLocked(c.nowFn().Unix() / 60)
	b.totalRequests++
	switch {
	case statusCode >= 200 && statusCode < 300:
		b.success2xx++
		if ttftMs > 0 {
			b.ttftSamples++
			b.ttftHist[ttftBucketIndex(ttftMs)]++
		}
	case statusCode == 499:
		b.client499++
	case statusCode >= 400 && statusCode < 500:
		b.client4xx++
	}
	c.mu.Unlock()
}

func (c *runtimeOpsCollector) RecordUpstreamAttemptError(providerID string, kind upstreamErrKind) {
	if c == nil {
		return
	}
	nowMin := c.nowFn().Unix() / 60
	c.mu.Lock()
	b, pb := c.bucketLocked(nowMin), c.provBucketLocked(providerID, nowMin)
	switch kind {
	case upstreamErr429:
		b.up429++
		if pb != nil {
			pb.err429++
		}
	case upstreamErr5xx:
		b.up5xx++
		if pb != nil {
			pb.err5xx++
		}
	case upstreamErrNetwork:
		b.upNetwork++
		if pb != nil {
			pb.netErr++
		}
	}
	c.mu.Unlock()
}

func (c *runtimeOpsCollector) RecordShapingSwitch(providerID string) {
	if c == nil {
		return
	}
	nowMin := c.nowFn().Unix() / 60
	c.mu.Lock()
	c.bucketLocked(nowMin).shapingSwitches++
	if pb := c.provBucketLocked(providerID, nowMin); pb != nil {
		pb.shaping++
	}
	c.mu.Unlock()
}

func (c *runtimeOpsCollector) RecordPreFirstByteRetry() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.bucketLocked(c.nowFn().Unix()/60).preFirstRetries++
	c.mu.Unlock()
}

func (c *runtimeOpsCollector) RecordProviderSeen(p domain.Provider) {
	if c == nil || p.ID == "" {
		return
	}
	c.mu.Lock()
	if prev := c.providerMap[p.ID]; prev.Name == "" || p.Name != "" {
		c.providerMap[p.ID] = providerToMeta(p)
	}
	c.mu.Unlock()
}

func (s *Server) recordDataPlaneDomainErr(ctx context.Context, err error, upstreamOn5xx bool) {
	if s.runtimeOps == nil || err == nil {
		return
	}
	switch {
	case errors.Is(err, context.Canceled) || ctx.Err() != nil:
		s.runtimeOps.RecordClient499()
	case errors.Is(err, domain.ErrRateLimited) || errors.Is(err, domain.ErrConcurrencyLimited):
		s.runtimeOps.RecordGateway429(err)
	case egress.IsBlocked(err):
		if upstreamOn5xx {
			s.runtimeOps.RecordUpstreamAttemptError("", upstreamErrNetwork)
		}
		s.runtimeOps.RecordRequestOutcome(http.StatusServiceUnavailable, 0)
	case errors.Is(err, domain.ErrUpstreamUnavailable) || errors.Is(err, domain.ErrNoRoutes) || errors.Is(err, domain.ErrMarginInversion):
		if upstreamOn5xx && errors.Is(err, domain.ErrUpstreamUnavailable) {
			s.runtimeOps.RecordUpstreamAttemptError("", upstreamErr5xx)
		}
		s.runtimeOps.RecordRequestOutcome(http.StatusServiceUnavailable, 0)
	default:
		s.runtimeOps.RecordRequestOutcome(http.StatusBadRequest, 0)
	}
}

func (s *Server) handleAdminOpsRuntime(w http.ResponseWriter, r *http.Request) {
	now := s.runtimeOps.nowFn().UTC()
	metaDegraded, metaByID := s.loadRuntimeProviderMeta(r.Context())
	last5m, last60m, series, provErr5m := s.runtimeOps.snapshotWindows(now.Unix() / 60)
	rlSnap, rtSnap := s.ratelimit.Snapshot(), s.router.Snapshot()
	dbSnap, egSnap := s.fullStore.PoolStats(), s.egress.Stats()
	rows, openCircuits, enabledCount := mergeRuntimeProviders(now, metaByID, rtSnap.Providers, provErr5m)

	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	lastPauseMs := 0.0
	if mem.NumGC > 0 {
		lastPauseMs = math.Round((float64(mem.PauseNs[(mem.NumGC+255)%256])/1e6)*100) / 100
	}

	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"generated_at":  now.Format(time.RFC3339),
		"status":        classifyRuntimeHealth(last5m, rlSnap, dbSnap, openCircuits, enabledCount, metaDegraded),
		"meta_degraded": metaDegraded,
		"windows":       map[string]any{"last_5m": last5m, "last_60m": last60m},
		"series_60m":    series,
		"ratelimit":     rlSnap,
		"router": map[string]any{
			"open_circuits_count":    openCircuits,
			"circuit_trips":          rtSnap.CircuitTrips,
			"shaping_rate_saturated": rtSnap.ShapingRateSaturated,
			"shaping_slot_saturated": rtSnap.ShapingSlotSaturated,
			"queue":                  rtSnap.Queue,
		},
		"providers":   rows,
		"db_pool":     dbSnap,
		"egress_pool": egSnap,
		"process": map[string]any{
			"uptime_sec":       max(int64(0), int64(now.Sub(s.runtimeOps.startedAt).Seconds())),
			"goroutines":       runtime.NumGoroutine(),
			"gomaxprocs":       runtime.GOMAXPROCS(0),
			"num_cpu":          runtime.NumCPU(),
			"heap_alloc_bytes": mem.HeapAlloc,
			"heap_inuse_bytes": mem.HeapInuse,
			"heap_sys_bytes":   mem.HeapSys,
			"gc_cycles":        mem.NumGC,
			"last_gc_pause_ms": lastPauseMs,
		},
	})
}

func (s *Server) loadRuntimeProviderMeta(ctx context.Context) (bool, map[string]cachedProviderMeta) {
	metaByID := make(map[string]cachedProviderMeta)
	if s.fullStore == nil {
		return false, metaByID
	}
	metaCtx, cancel := context.WithTimeout(ctx, runtimeOpsMetaTimeout)
	providers, err := s.fullStore.ListProvidersCached(metaCtx)
	cancel()
	s.runtimeOps.mu.Lock()
	defer s.runtimeOps.mu.Unlock()
	if err == nil {
		s.runtimeOps.providerMap = make(map[string]cachedProviderMeta, len(providers))
		for _, p := range providers {
			m := providerToMeta(p)
			metaByID[p.ID], s.runtimeOps.providerMap[p.ID] = m, m
		}
		return false, metaByID
	}
	for id, m := range s.runtimeOps.providerMap {
		metaByID[id] = m
	}
	return true, metaByID
}
