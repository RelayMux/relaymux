package guardrails

import (
	"context"
	"errors"
	"math"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

const (
	maxEndpointAttempts = 3
	failureCooldown     = 30 * time.Second
	authCooldown        = 60 * time.Second
)

type endpointPool struct {
	mu       sync.Mutex
	now      func() time.Time
	revision int64
	states   map[string]*endpointCircuit
}

type endpointCircuit struct {
	config              domain.GuardrailsExternalEndpoint
	currentWeight       int
	consecutiveFailures int
	openUntil           time.Time
	probeInFlight       bool
	lastError           string
	lastStatusCode      int
	totalCalls          uint64
	totalFailures       uint64
	generation          uint64
}

type endpointAttempt struct {
	endpoint   domain.GuardrailsExternalEndpoint
	circuit    *endpointCircuit
	generation uint64
	probe      bool
}

type EndpointStats struct {
	ID                  string `json:"id"`
	Name                string `json:"name"`
	Status              string `json:"status"`
	ConsecutiveFailures int    `json:"consecutive_failures"`
	RetryAfterSec       int    `json:"retry_after_sec"`
	LastError           string `json:"last_error"`
}

func (e *Engine) callPool(ctx context.Context, revision int64, endpoints []domain.GuardrailsExternalEndpoint, stage string, input moderationInput, manual bool) (Verdict, error) {
	var longest time.Duration
	for _, ep := range endpoints {
		longest = max(longest, time.Duration(ep.TimeoutMs)*time.Millisecond)
	}
	budget := longest
	if len(endpoints) > 1 {
		budget += min(longest, time.Second)
	}
	poolCtx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	var tried [maxEndpointAttempts]string
	var lastErr error
	for i := range min(len(endpoints), maxEndpointAttempts) {
		if err := poolCtx.Err(); err != nil {
			return Verdict{}, err
		}
		attempt := e.pool.acquire(revision, endpoints, tried[:i], manual)
		if attempt.circuit == nil {
			break
		}
		tried[i] = attempt.endpoint.ID
		result, status, err := e.callExternal(poolCtx, attempt.endpoint, stage, input)
		openedForAuth := e.pool.finish(attempt, status, err, err != nil && ctx.Err() != nil)
		if openedForAuth {
			e.logger.Warn("guardrails moderation endpoint authentication failed", "endpoint_id", attempt.endpoint.ID, "http_status", status)
		}
		if err == nil {
			return result, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errors.New("external moderation endpoints are unavailable")
	}
	return Verdict{}, lastErr
}

func (p *endpointPool) acquire(revision int64, endpoints []domain.GuardrailsExternalEndpoint, tried []string, manual bool) endpointAttempt {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	var selected endpointAttempt
	var totalWeight int
	for _, ep := range endpoints {
		if selected.circuit != nil && selected.endpoint.Priority != ep.Priority {
			break
		}
		if slices.Contains(tried, ep.ID) {
			continue
		}
		state := p.circuit(revision, ep)
		if state == nil {
			continue
		}
		needsProbe := manual || !state.openUntil.IsZero()
		if needsProbe && (state.probeInFlight || (!manual && now.Before(state.openUntil))) {
			continue
		}
		state.currentWeight += ep.Weight
		totalWeight += ep.Weight
		if selected.circuit == nil || state.currentWeight > selected.circuit.currentWeight {
			selected = endpointAttempt{endpoint: ep, circuit: state, generation: state.generation, probe: needsProbe}
		}
	}
	if state := selected.circuit; state != nil {
		state.currentWeight -= totalWeight
		state.totalCalls++
		if selected.probe {
			state.probeInFlight = true
		}
	}
	return selected
}

// circuit is called with p.mu held. Stale snapshots may use unchanged circuits.
func (p *endpointPool) circuit(revision int64, ep domain.GuardrailsExternalEndpoint) *endpointCircuit {
	identity := ep.WithoutAPIKey()
	state := p.states[ep.ID]
	if revision < p.revision {
		if state != nil && state.config == identity {
			return state
		}
		return nil
	}
	p.revision = revision
	if state == nil || state.config != identity {
		state = &endpointCircuit{config: identity}
		if p.states == nil {
			p.states = make(map[string]*endpointCircuit)
		}
		p.states[ep.ID] = state
	}
	return state
}

func (p *endpointPool) finish(attempt endpointAttempt, status int, err error, canceled bool) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	state := attempt.circuit
	if attempt.probe {
		state.probeInFlight = false
	}
	if canceled || attempt.generation != state.generation {
		return false
	}
	state.lastStatusCode = status
	if err == nil {
		state.consecutiveFailures = 0
		state.openUntil = time.Time{}
		state.lastError = ""
		return false
	}
	state.totalFailures++
	state.consecutiveFailures++
	state.lastError = err.Error()
	authFailure := status == http.StatusUnauthorized || status == http.StatusForbidden
	switch {
	case authFailure:
		state.openUntil = p.now().Add(authCooldown)
	case !state.openUntil.IsZero() || state.consecutiveFailures >= 3:
		state.openUntil = p.now().Add(failureCooldown)
	default:
		return false
	}
	// Already-running calls cannot close a circuit that opened after they started.
	state.generation++
	return authFailure
}

func configuredEndpoints(cfg domain.GuardrailsSettings) []domain.GuardrailsExternalEndpoint {
	if len(cfg.ExternalEndpoints) != 0 {
		return cfg.ExternalEndpoints
	}
	return cfg.EffectiveExternalEndpoints()
}

func (e *Engine) InvalidateSettings(cfg domain.GuardrailsSettings) {
	p := &e.pool
	p.mu.Lock()
	defer p.mu.Unlock()
	if cfg.Revision < p.revision {
		return
	}
	p.revision = cfg.Revision
	active := make(map[string]domain.GuardrailsExternalEndpoint)
	for _, ep := range configuredEndpoints(cfg) {
		active[ep.ID] = ep.Normalized().WithoutAPIKey()
	}
	for id, state := range p.states {
		if active[id] != state.config {
			delete(p.states, id)
		}
	}
	e.InvalidateCache()
}

func (e *Engine) StatsForConfig(cfg domain.GuardrailsSettings) Stats {
	stats := e.Stats()
	endpoints := configuredEndpoints(cfg)
	stats.Endpoints = make([]EndpointStats, 0, len(endpoints))
	p := &e.pool
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	for _, ep := range endpoints {
		item := EndpointStats{ID: ep.ID, Name: ep.Name, Status: "healthy"}
		if state := p.states[ep.ID]; state != nil {
			item.ConsecutiveFailures = state.consecutiveFailures
			item.LastError = state.lastError
			if !state.openUntil.IsZero() {
				item.Status = "circuit_open"
				item.RetryAfterSec = max(0, int(math.Ceil(state.openUntil.Sub(now).Seconds())))
			}
		}
		stats.Endpoints = append(stats.Endpoints, item)
	}
	return stats
}
