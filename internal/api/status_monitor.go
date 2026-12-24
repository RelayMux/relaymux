package api

import (
	"context"
	"errors"
	"net/http"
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
		baseline, err := s.fullStore.StatusBaseline(ctx, site.Host, at)
		if err != nil {
			return err
		}
		saved, err := s.fullStore.SaveStatusMinute(ctx, site.Host, at, statusComponents(platform, storefront, samples, baseline))
		if err != nil {
			return err
		}
		if saved && s.statusCache != "" {
			snap, err := s.fullStore.StatusSnapshot(ctx, site.Host)
			if err != nil {
				return err
			}
			if err := saveStatusCache(s.statusCache, site.Host, snap); err != nil {
				return err
			}
		}
	}
	return nil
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
	snap := s.publicStatusSnapshot(r)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, snap)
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

func (s *Server) publicStatusSnapshot(r *http.Request) domain.StatusSnapshot {
	site := s.resolveBrandForRequest(r).Host
	snap, err := s.fullStore.StatusSnapshot(r.Context(), site)
	if errors.Is(err, domain.ErrNotFound) {
		return readStatusCache("", site)
	}
	if err != nil {
		return readStatusCache(s.statusCache, site)
	}
	snap.Stale = time.Since(time.Unix(snap.CheckedAt, 0)) > statusMaxAge
	if snap.Stale {
		snap.Summary = domain.StatusUnknown
	}
	return snap
}
