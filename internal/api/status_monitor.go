package api

import (
	"context"
	"errors"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

const (
	statusMinSamples      = 10
	statusBaselineSamples = 30
	statusLatencyFactor   = 2
	statusMaxAge          = 150 * time.Second
)

func (s *Server) recordEarlyStatusFailure(ctx context.Context, model domain.Model, requestID string, err error) {
	if !model.VisibleInStorefront || !errors.Is(err, domain.ErrNoRoutes) && !errors.Is(err, domain.ErrUpstreamUnavailable) &&
		!errors.Is(err, domain.ErrMarginInversion) && !errors.Is(err, domain.ErrRouteDraining) && !errors.Is(err, domain.ErrReferenceIncrease) {
		return
	}
	probe, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	if err := s.fullStore.RecordStatusUnavailable(probe, requestID, model.ID, time.Now().UTC()); err != nil {
		s.logger.Warn("record public inference availability", "error", err)
	}
}

func (s *Server) runStatusMonitor(ctx context.Context) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case at := <-timer.C:
			check, cancel := context.WithTimeout(ctx, 15*time.Second)
			if err := s.gatherStatus(check, at.UTC().Truncate(time.Minute)); err != nil && ctx.Err() == nil {
				s.logger.Warn("public status check incomplete", "error", err)
			}
			cancel()
			timer.Reset(time.Until(time.Now().Truncate(time.Minute).Add(time.Minute)))
		}
	}
}

func (s *Server) gatherStatus(ctx context.Context, at time.Time) error {
	maintenance, err := s.fullStore.LedgerMaintenance(ctx)
	if err != nil || maintenance.Mode == "frozen" || maintenance.Mode == "verifying" {
		return err
	}
	storefront, err := s.fullStore.ListStorefrontModelAvailability(ctx)
	if err != nil {
		return err
	}
	brands, err := s.fullStore.ListBrands(ctx)
	if err != nil {
		return err
	}
	platform := s.platformStatus(ctx)
	for _, site := range brands {
		samples, err := s.fullStore.StatusSamples(ctx, site.Host, at)
		if err != nil {
			return err
		}
		baseline, err := s.statusBaseline(ctx, site.Host, at)
		if err != nil {
			return err
		}
		genBefore := s.fullStore.StatusGeneration()
		saved, snap, err := s.fullStore.SaveStatusMinuteSnapshot(ctx, site.Host, at, statusComponents(platform, storefront, samples, baseline))
		if err != nil {
			return err
		}
		if saved {
			if s.statusMem != nil {
				if s.fullStore.StatusGeneration() == genBefore+1 {
					if _, _, _, err := s.statusMem.set(site.Host, snap, s.statusMem.currentTime(), genBefore+1); err != nil {
						s.logger.Warn("status memory cache update failed", "error", err)
						s.statusMem.invalidate(site.Host)
					}
				} else {
					s.statusMem.invalidate(site.Host)
				}
			}
			if s.statusCache != "" {
				if err := saveStatusCache(s.statusCache, site.Host, snap); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (s *Server) statusBaseline(ctx context.Context, site string, at time.Time) ([]store.StatusSample, error) {
	if s.statusMem != nil {
		if cached, ok := s.statusMem.getBaseline(site, at); ok {
			return cached, nil
		}
	}
	baseline, err := s.fullStore.StatusBaseline(ctx, site, at)
	if err != nil {
		return nil, err
	}
	if s.statusMem != nil {
		s.statusMem.setBaseline(site, baseline, at)
	}
	return baseline, nil
}

func statusProbe(id string, err error) domain.StatusComponent {
	state := domain.StatusNormal
	if err != nil {
		state = domain.StatusOutage
	}
	return domain.StatusComponent{ID: id, Group: "platform", State: state}
}

func (s *Server) platformStatus(ctx context.Context) []domain.StatusComponent {
	apiProbe, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	apiErr := s.fullStore.PingContext(apiProbe)
	_, consoleErr := s.fullStore.ConsoleConfig(ctx)
	_, billingErr := s.fullStore.CommerceSettings(ctx)
	return []domain.StatusComponent{statusProbe("gateway", apiErr), statusProbe("console", consoleErr), statusProbe("billing", billingErr)}
}

func statusComponents(platform []domain.StatusComponent, models []domain.PublicModelStatus, samples, baseline []store.StatusSample) []domain.StatusComponent {
	out := slices.Clone(platform)
	index := map[string][]store.StatusSample{}
	history := map[string][]int64{}
	for _, sample := range baseline {
		model, group := "model:"+sample.ModelID, "group:"+string(sample.Modality)
		history[model] = append(history[model], sample.TTFT)
		history[group] = append(history[group], sample.TTFT)
	}
	for _, sample := range samples {
		model := "model:" + sample.ModelID
		group := "group:" + string(sample.Modality)
		index[model] = append(index[model], sample)
		index[group] = append(index[group], sample)
	}
	groups := map[domain.Modality]bool{}
	for _, m := range models {
		groups[m.Modality] = true
		id := "model:" + m.ID
		out = append(out, inferenceStatus(id, m.DisplayName, string(m.Modality), index[id], history[id]))
	}
	order := []domain.Modality{domain.ModalityLLM, domain.ModalityImage, domain.ModalityVideo, domain.ModalityAudio, domain.ModalityEmbedding, domain.ModalityRerank}
	for _, group := range order {
		if groups[group] {
			id := "group:" + string(group)
			aggregate := inferenceStatus(id, "", "modality", index[id], history[id])
			var total, outages, affected int
			var childFailure bool
			for _, c := range out {
				if c.Group != string(group) {
					continue
				}
				total++
				if c.State == domain.StatusOutage {
					outages++
				}
				if c.State == domain.StatusDegraded || c.State == domain.StatusOutage {
					affected++
				}
				if c.State == domain.StatusDegraded || c.State == domain.StatusOutage || c.Observation.HasFailure {
					childFailure = true
				}
			}
			if childFailure {
				aggregate.Observation.HasFailure = true
				aggregate.Observation.HasCleanSuccess = false
			}
			if total > 0 && outages == total {
				aggregate.State = domain.StatusOutage
			} else if affected > 0 || aggregate.State == domain.StatusOutage {
				aggregate.State = domain.StatusDegraded
			}
			out = append(out, aggregate)
		}
	}
	return out
}

func inferenceStatus(id, name, group string, samples []store.StatusSample, baseline []int64) domain.StatusComponent {
	c := domain.StatusComponent{ID: id, Name: name, Group: group, State: domain.StatusUnknown}
	if len(samples) < statusMinSamples {
		var failed int
		for _, sample := range samples {
			if sample.Failed {
				failed++
			}
		}
		if failed > 0 {
			c.Observation.HasFailure = true
		} else if len(samples) > 0 {
			c.Observation.HasCleanSuccess = true
		}
		return c
	}
	var failed int
	var firstToken, duration []int64
	var speeds []float64
	for _, sample := range samples {
		if sample.Failed {
			failed++
			continue
		}
		if sample.Modality == domain.ModalityLLM && sample.Streaming && sample.TTFT > 0 {
			firstToken = append(firstToken, sample.TTFT)
			if sample.GenerationMS > 0 && sample.Output > 0 {
				speeds = append(speeds, float64(sample.Output)*1000/float64(sample.GenerationMS))
			}
		} else if sample.Modality != domain.ModalityLLM && sample.Duration > 0 {
			duration = append(duration, sample.Duration)
		}
	}
	c.State = domain.StatusNormal
	switch {
	case failed == len(samples):
		c.State = domain.StatusOutage
	case failed*10 >= len(samples):
		c.State = domain.StatusDegraded
	}
	c.Metrics = domain.StatusMetrics{FirstTokenMS: medianStatusMillis(firstToken), CompletionMS: medianStatusMillis(duration)}
	if len(firstToken) >= statusMinSamples && len(baseline) >= statusBaselineSamples && c.State == domain.StatusNormal {
		previous := medianStatusMillis(baseline)
		if previous != nil && *previous > 0 && *c.Metrics.FirstTokenMS / *previous >= statusLatencyFactor {
			c.State = domain.StatusDegraded
		}
	}
	if len(speeds) > 0 {
		slices.Sort(speeds)
		mid := len(speeds) / 2
		value := (speeds[mid] + speeds[(len(speeds)-1)/2]) / 2
		c.Metrics.OutputTPS = &value
	}
	return c
}

func medianStatusMillis(values []int64) *int64 {
	if len(values) == 0 {
		return nil
	}
	slices.Sort(values)
	lo, hi := values[(len(values)-1)/2], values[len(values)/2]
	m := lo + (hi-lo)/2
	return &m
}

func (s *Server) handleStatusTimeline(w http.ResponseWriter, r *http.Request) {
	payload, err := s.publicStatusPayload(r)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Add("Vary", "Host")
	w.Header().Set("ETag", payload.etag)
	if matchIfNoneMatch(r.Header.Get("If-None-Match"), payload.etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(payload.body)
}

func (s *Server) handleScheduleStatusMaintenance(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Site   string                   `json:"site"`
		Window domain.StatusMaintenance `json:"window"`
	}
	if !decodeReferenceBody(w, r, &body) || body.Site == "" || body.Window.StartsAt < time.Now().UTC().Truncate(time.Minute).Unix() {
		writeDomainError(w, "", domain.ErrInvalidConfig, "")
		return
	}
	valid := slices.Contains([]string{"gateway", "console", "billing", "group:llm", "group:image", "group:video",
		"group:audio", "group:embedding", "group:rerank"}, body.Window.Component)
	if id, ok := strings.CutPrefix(body.Window.Component, "model:"); ok {
		model, err := s.fullStore.GetModel(r.Context(), id)
		if err != nil {
			writeDomainError(w, "", err, "")
			return
		}
		valid = model.Enabled && model.VisibleInStorefront
	}
	if !valid {
		writeDomainError(w, "", domain.ErrInvalidConfig, "")
		return
	}
	window, err := s.fullStore.ScheduleStatusMaintenance(r.Context(), adminActor(r), domain.NormalizeHost(body.Site), body.Window)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusCreated, window)
}

func (s *Server) handleAdminListStatusIncidents(w http.ResponseWriter, r *http.Request) {
	site := strings.TrimSpace(r.URL.Query().Get("site"))
	if site != "" {
		site = domain.NormalizeHost(site)
	}
	openOnly := false
	switch strings.ToLower(strings.TrimSpace(r.URL.Query().Get("open_only"))) {
	case "", "false", "0":
		openOnly = false
	case "true", "1":
		openOnly = true
	default:
		writeDomainError(w, "", domain.ErrInvalidConfig, "")
		return
	}
	incidents, err := s.fullStore.ListAdminStatusIncidents(r.Context(), site, openOnly)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"incidents": incidents})
}

func (s *Server) handleAdminResolveStatusIncident(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeDomainError(w, "", domain.ErrInvalidConfig, "")
		return
	}
	incident, err := s.fullStore.ResolveStatusIncident(r.Context(), adminActor(r), id, time.Now().UTC())
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	if s.statusMem != nil {
		s.statusMem.invalidate(incident.Site)
	}
	if s.statusCache != "" {
		if err := os.Remove(statusCachePath(s.statusCache, incident.Site)); err != nil && !os.IsNotExist(err) {
			s.logger.Warn("status cache invalidation failed", "error", err)
		}
	}
	writeJSON(w, http.StatusOK, incident)
}

func (s *Server) statusNow() time.Time {
	if s.statusMem != nil {
		return s.statusMem.currentTime()
	}
	return time.Now().UTC()
}

func (s *Server) publicStatusSummary(r *http.Request) (string, int64) {
	site := s.resolveBrandForRequest(r).Host
	now := s.statusNow()
	genBefore := s.fullStore.StatusGeneration()
	if summary, checkedAt, ok := s.statusMem.getSummary(site, now, genBefore); ok {
		return summary, checkedAt
	}
	snap, err := s.fullStore.StatusSnapshot(r.Context(), site)
	if errors.Is(err, domain.ErrNotFound) {
		return domain.StatusUnknown, 0
	}
	if err != nil {
		fallback := readStatusCache(s.statusCache, site)
		return fallback.Summary, fallback.CheckedAt
	}
	if s.fullStore.StatusGeneration() == genBefore {
		if summary, checkedAt, _, encErr := s.statusMem.set(site, snap, now, genBefore); encErr == nil {
			return summary, checkedAt
		}
	}
	if isStatusSnapshotStale(snap.CheckedAt, now) {
		return domain.StatusUnknown, snap.CheckedAt
	}
	return snap.Summary, snap.CheckedAt
}

func (s *Server) publicStatusPayload(r *http.Request) (statusEncodedPayload, error) {
	site := s.resolveBrandForRequest(r).Host
	now := s.statusNow()
	genBefore := s.fullStore.StatusGeneration()
	if payload, ok := s.statusMem.getPayload(site, now, genBefore); ok {
		return payload, nil
	}
	snap, err := s.fullStore.StatusSnapshot(r.Context(), site)
	if errors.Is(err, domain.ErrNotFound) {
		return encodeStatusSnapshot(readStatusCache("", site))
	}
	if err != nil {
		return encodeStatusSnapshot(readStatusCache(s.statusCache, site))
	}
	if s.fullStore.StatusGeneration() == genBefore {
		if _, _, payload, encErr := s.statusMem.set(site, snap, now, genBefore); encErr == nil {
			return payload, nil
		}
	}
	snap.Stale = isStatusSnapshotStale(snap.CheckedAt, now)
	if snap.Stale {
		snap.Summary = domain.StatusUnknown
	}
	return encodeStatusSnapshot(snap)
}
