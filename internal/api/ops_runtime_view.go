package api

import (
	"math"
	"sort"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/ratelimit"
	"github.com/RelayMux/relaymux/internal/router"
	"github.com/RelayMux/relaymux/internal/store"
)

type runtimeOpsErrors struct {
	Gateway429Total       uint64 `json:"gateway_429_total"`
	Gateway429Concurrency uint64 `json:"gateway_429_concurrency"`
	Gateway429RPM         uint64 `json:"gateway_429_rpm"`
	Gateway429TPM         uint64 `json:"gateway_429_tpm"`
	Gateway429QueueTO     uint64 `json:"gateway_429_queue_timeout"`
	Upstream429           uint64 `json:"upstream_429"`
	Upstream5xx           uint64 `json:"upstream_5xx"`
	UpstreamNetworkErr    uint64 `json:"upstream_network_err"`
	Client4xx             uint64 `json:"client_4xx"`
	ClientAborted499      uint64 `json:"client_aborted_499"`
}

type runtimeOpsWindow struct {
	TotalRequests            uint64           `json:"total_requests"`
	Success2xx               uint64           `json:"success_2xx"`
	SLABps                   *int             `json:"sla_bps"`
	RPMCurrent1m             uint64           `json:"rpm_current_1m"`
	TTFTP50Ms                *int             `json:"ttft_p50_ms"`
	TTFTP95Ms                *int             `json:"ttft_p95_ms"`
	TTFTP99Ms                *int             `json:"ttft_p99_ms"`
	TTFTSamples              uint64           `json:"ttft_samples"`
	Errors                   runtimeOpsErrors `json:"errors"`
	ProactiveShapingSwitches uint64           `json:"proactive_shaping_switches"`
	PreFirstByteRetries      uint64           `json:"pre_first_byte_retries"`
}

type runtimeOpsSeriesPoint struct {
	TS                 string `json:"ts"`
	Requests           uint64 `json:"requests"`
	Success2xx         uint64 `json:"success_2xx"`
	Gateway429         uint64 `json:"gateway_429"`
	Upstream429        uint64 `json:"upstream_429"`
	Upstream5xx        uint64 `json:"upstream_5xx"`
	UpstreamNetworkErr uint64 `json:"upstream_network_err"`
	Client499          uint64 `json:"client_499"`
	ShapingSwitches    uint64 `json:"shaping_switches"`
	Retries            uint64 `json:"retries"`
	TTFTP95Ms          *int   `json:"ttft_p95_ms"`
}

type runtimeOpsProviderRow struct {
	ProviderID          string `json:"provider_id"`
	ProviderName        string `json:"provider_name"`
	Enabled             bool   `json:"enabled"`
	InFlight            int    `json:"in_flight"`
	MaxConcurrency      int    `json:"max_concurrency"`
	QueueDepth          int    `json:"queue_depth"`
	MaxQueueDepth       int    `json:"max_queue_depth"`
	RPM1m               int64  `json:"rpm_1m"`
	RPMLimit            int    `json:"rpm_limit"`
	TPM1m               int64  `json:"tpm_1m"`
	TPMLimit            int    `json:"tpm_limit"`
	CircuitOpen         bool   `json:"circuit_open"`
	CircuitRemainingSec int    `json:"circuit_remaining_sec"`
	CircuitReason       string `json:"circuit_reason"`
	Err4295m            uint64 `json:"err_429_5m"`
	Err5xx5m            uint64 `json:"err_5xx_5m"`
	NetErr5m            uint64 `json:"net_err_5m"`
	Shaping5m           uint64 `json:"shaping_5m"`
}

func providerToMeta(p domain.Provider) cachedProviderMeta {
	return cachedProviderMeta{
		ID: p.ID, Name: p.Name, LastError: p.LastError, Enabled: p.Enabled,
		MaxConcurrency: p.MaxConcurrency, RPMLimit: p.RPMLimit, TPMLimit: p.TPMLimit,
		MaxQueueDepth: p.MaxQueueDepth, CircuitOpenUntil: p.CircuitOpenUntil,
	}
}

func ttftBucketIndex(ms int) int {
	for i := 0; i < runtimeOpsTTFTBuckets-1; i++ {
		if ms <= ttftLogBoundsMs[i] {
			return i
		}
	}
	return runtimeOpsTTFTBuckets - 1
}

func histPercentileMs(hist [runtimeOpsTTFTBuckets]uint64, total uint64, p float64) *int {
	if total == 0 {
		return nil
	}
	target := max(uint64(1), uint64(math.Ceil(float64(total)*p)))
	var cum uint64
	for i, n := range hist {
		cum += n
		if cum >= target {
			v := ttftLogBoundsMs[i]
			return &v
		}
	}
	v := ttftLogBoundsMs[runtimeOpsTTFTBuckets-1]
	return &v
}

func (c *runtimeOpsCollector) snapshotWindows(nowMin int64) (runtimeOpsWindow, runtimeOpsWindow, []runtimeOpsSeriesPoint, map[string]providerErrBucket) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var agg5, agg60 runtimeMinuteBucket
	var cur1m uint64
	series := make([]runtimeOpsSeriesPoint, 0, runtimeOpsRingMinutes)
	for offset := runtimeOpsRingMinutes - 1; offset >= 0; offset-- {
		targetMin := nowMin - int64(offset)
		b := c.ring[modIdx(targetMin, runtimeOpsRingMinutes)]
		if b.minuteUnix != targetMin {
			b = runtimeMinuteBucket{minuteUnix: targetMin}
		}
		if offset == 0 {
			cur1m = b.totalRequests
		}
		addMinuteBucket(&agg60, b)
		if offset < 5 {
			addMinuteBucket(&agg5, b)
		}
		series = append(series, runtimeOpsSeriesPoint{
			TS:                 time.Unix(targetMin*60, 0).UTC().Format(time.RFC3339),
			Requests:           b.totalRequests,
			Success2xx:         b.success2xx,
			Gateway429:         b.gw429Conc + b.gw429RPM + b.gw429TPM + b.gw429QueueTO,
			Upstream429:        b.up429,
			Upstream5xx:        b.up5xx,
			UpstreamNetworkErr: b.upNetwork,
			Client499:          b.client499,
			ShapingSwitches:    b.shapingSwitches,
			Retries:            b.preFirstRetries,
			TTFTP95Ms:          histPercentileMs(b.ttftHist, b.ttftSamples, 0.95),
		})
	}
	provErr5m := make(map[string]providerErrBucket, len(c.providerErr))
	for id, ring := range c.providerErr {
		var sum providerErrBucket
		for _, pb := range ring.buckets {
			if pb.minuteUnix >= nowMin-4 && pb.minuteUnix <= nowMin {
				sum.err429 += pb.err429
				sum.err5xx += pb.err5xx
				sum.netErr += pb.netErr
				sum.shaping += pb.shaping
			}
		}
		if sum.err429+sum.err5xx+sum.netErr+sum.shaping > 0 {
			provErr5m[id] = sum
		}
	}
	return buildRuntimeWindow(agg5, cur1m), buildRuntimeWindow(agg60, cur1m), series, provErr5m
}

func addMinuteBucket(dst *runtimeMinuteBucket, src runtimeMinuteBucket) {
	dst.totalRequests += src.totalRequests
	dst.success2xx += src.success2xx
	dst.client4xx += src.client4xx
	dst.client499 += src.client499
	dst.gw429Conc += src.gw429Conc
	dst.gw429RPM += src.gw429RPM
	dst.gw429TPM += src.gw429TPM
	dst.gw429QueueTO += src.gw429QueueTO
	dst.up429 += src.up429
	dst.up5xx += src.up5xx
	dst.upNetwork += src.upNetwork
	dst.shapingSwitches += src.shapingSwitches
	dst.preFirstRetries += src.preFirstRetries
	dst.ttftSamples += src.ttftSamples
	for i := range dst.ttftHist {
		dst.ttftHist[i] += src.ttftHist[i]
	}
}

func buildRuntimeWindow(agg runtimeMinuteBucket, cur1m uint64) runtimeOpsWindow {
	var sla *int
	if agg.totalRequests > 0 {
		v := int((agg.success2xx * 10_000) / agg.totalRequests)
		sla = &v
	}
	return runtimeOpsWindow{
		TotalRequests: agg.totalRequests,
		Success2xx:    agg.success2xx,
		SLABps:        sla,
		RPMCurrent1m:  cur1m,
		TTFTP50Ms:     histPercentileMs(agg.ttftHist, agg.ttftSamples, 0.50),
		TTFTP95Ms:     histPercentileMs(agg.ttftHist, agg.ttftSamples, 0.95),
		TTFTP99Ms:     histPercentileMs(agg.ttftHist, agg.ttftSamples, 0.99),
		TTFTSamples:   agg.ttftSamples,
		Errors: runtimeOpsErrors{
			Gateway429Total:       agg.gw429Conc + agg.gw429RPM + agg.gw429TPM + agg.gw429QueueTO,
			Gateway429Concurrency: agg.gw429Conc,
			Gateway429RPM:         agg.gw429RPM,
			Gateway429TPM:         agg.gw429TPM,
			Gateway429QueueTO:     agg.gw429QueueTO,
			Upstream429:           agg.up429,
			Upstream5xx:           agg.up5xx,
			UpstreamNetworkErr:    agg.upNetwork,
			Client4xx:             agg.client4xx,
			ClientAborted499:      agg.client499,
		},
		ProactiveShapingSwitches: agg.shapingSwitches,
		PreFirstByteRetries:      agg.preFirstRetries,
	}
}

func mergeRuntimeProviders(
	now time.Time,
	metaByID map[string]cachedProviderMeta,
	rtProviders []router.ProviderRuntimeSnapshot,
	err5m map[string]providerErrBucket,
) ([]runtimeOpsProviderRow, int, int) {
	byID := make(map[string]*runtimeOpsProviderRow, len(metaByID)+len(rtProviders))
	ensure := func(id string) *runtimeOpsProviderRow {
		if row, ok := byID[id]; ok {
			return row
		}
		row := &runtimeOpsProviderRow{ProviderID: id, ProviderName: id, Enabled: true, MaxConcurrency: 20}
		byID[id] = row
		return row
	}
	for id, m := range metaByID {
		row := ensure(id)
		if m.Name != "" {
			row.ProviderName = m.Name
		}
		row.Enabled, row.RPMLimit, row.TPMLimit, row.MaxQueueDepth = m.Enabled, m.RPMLimit, m.TPMLimit, m.MaxQueueDepth
		if m.MaxConcurrency > 0 {
			row.MaxConcurrency = m.MaxConcurrency
		}
		if m.CircuitOpenUntil != nil && m.CircuitOpenUntil.After(now) {
			row.CircuitOpen, row.CircuitReason = true, m.LastError
			row.CircuitRemainingSec = max(1, int(math.Ceil(m.CircuitOpenUntil.Sub(now).Seconds())))
		}
	}
	for _, rp := range rtProviders {
		row := ensure(rp.ProviderID)
		row.InFlight, row.QueueDepth, row.RPM1m, row.TPM1m = rp.InFlight, rp.QueueDepth, rp.RPM1m, rp.TPM1m
		if rp.CircuitOpen {
			row.CircuitOpen = true
			row.CircuitRemainingSec = max(row.CircuitRemainingSec, rp.CircuitRemainingSec)
			if rp.CircuitReason != "" {
				row.CircuitReason = rp.CircuitReason
			}
		}
	}
	for id, eb := range err5m {
		row := ensure(id)
		row.Err4295m, row.Err5xx5m, row.NetErr5m, row.Shaping5m = eb.err429, eb.err5xx, eb.netErr, eb.shaping
	}
	rows := make([]runtimeOpsProviderRow, 0, len(byID))
	openCircuits, enabledCount := 0, 0
	for _, row := range byID {
		if row.MaxQueueDepth <= 0 {
			row.MaxQueueDepth = max(4, row.MaxConcurrency*2)
		}
		if row.Enabled {
			enabledCount++
		}
		if row.CircuitOpen {
			openCircuits++
		}
		rows = append(rows, *row)
	}
	sort.Slice(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if a.CircuitOpen != b.CircuitOpen {
			return a.CircuitOpen
		}
		if a.QueueDepth != b.QueueDepth {
			return a.QueueDepth > b.QueueDepth
		}
		if ea, eb := a.Err4295m+a.Err5xx5m+a.NetErr5m, b.Err4295m+b.Err5xx5m+b.NetErr5m; ea != eb {
			return ea > eb
		}
		if a.InFlight != b.InFlight {
			return a.InFlight > b.InFlight
		}
		if a.RPM1m != b.RPM1m {
			return a.RPM1m > b.RPM1m
		}
		return a.ProviderName < b.ProviderName
	})
	return rows, openCircuits, enabledCount
}

func classifyRuntimeHealth(last5m runtimeOpsWindow, rl ratelimit.Snapshot, db store.PoolStatsSnapshot, openCircuits, enabledCount int, metaDegraded bool) string {
	if (enabledCount > 0 && openCircuits >= enabledCount) ||
		(db.MaxOpenConns > 0 && db.InUse >= db.MaxOpenConns && db.WaitCount > 0) ||
		(last5m.TotalRequests >= 10 && last5m.SLABps != nil && *last5m.SLABps < 8500) {
		return "critical"
	}
	upErrs := last5m.Errors.Upstream429 + last5m.Errors.Upstream5xx + last5m.Errors.UpstreamNetworkErr
	if openCircuits > 0 || metaDegraded || rl.QueuedWaiters > 0 ||
		last5m.Errors.Gateway429Total > 0 || upErrs > 0 ||
		(last5m.TotalRequests >= 10 && last5m.SLABps != nil && *last5m.SLABps < 9800) {
		return "degraded"
	}
	return "healthy"
}
