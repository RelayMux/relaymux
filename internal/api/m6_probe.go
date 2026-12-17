package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/RelayMux/relaymux/internal/catalog"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
)

const (
	probeBatchMaxConcurrency = 4
	probeBatchMaxTimeout     = 10 * time.Second
	maxProbeBatchBodyBytes   = 64 << 10
)

type providerProbeBatchRequest struct {
	ProviderIDs probeBatchProviderIDs `json:"provider_ids"`
}

type probeBatchProviderIDs struct {
	Present bool
	Null    bool
	Values  []string
}

func (p *probeBatchProviderIDs) UnmarshalJSON(data []byte) error {
	*p = probeBatchProviderIDs{Present: true}
	trimmed := bytes.TrimSpace(data)
	if bytes.Equal(trimmed, []byte("null")) {
		p.Null = true
		return nil
	}
	var values []string
	if err := json.Unmarshal(trimmed, &values); err != nil {
		return err
	}
	p.Values = values
	return nil
}

func decodeProviderProbeBatchRequest(w http.ResponseWriter, r *http.Request) (providerProbeBatchRequest, error) {
	if r.Body == nil {
		return providerProbeBatchRequest{}, nil
	}
	defer func() { _ = r.Body.Close() }()
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxProbeBatchBodyBytes))
	if err != nil {
		return providerProbeBatchRequest{}, err
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return providerProbeBatchRequest{}, nil
	}
	if trimmed[0] != '{' {
		return providerProbeBatchRequest{}, errors.New("provider probe-batch body must be a JSON object")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	var req providerProbeBatchRequest
	if err := dec.Decode(&req); err != nil {
		return providerProbeBatchRequest{}, err
	}
	if err := dec.Decode(new(any)); !errors.Is(err, io.EOF) {
		if err == nil {
			return providerProbeBatchRequest{}, errors.New("unexpected trailing JSON")
		}
		return providerProbeBatchRequest{}, err
	}
	return req, nil
}

func (s *Server) handleAdminProbeProvidersBatch(w http.ResponseWriter, r *http.Request) {
	req, err := decodeProviderProbeBatchRequest(w, r)
	if err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid provider_ids payload", "")
		return
	}
	ids, errMsg, err := s.resolveProbeBatchProviderIDs(r.Context(), req.ProviderIDs)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	if errMsg != "" {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", errMsg, "")
		return
	}
	results := s.runProviderProbeBatch(r.Context(), ids)
	if s.fullStore != nil {
		okCount, failedCount := 0, 0
		for _, res := range results {
			if res.OK {
				okCount++
			} else {
				failedCount++
			}
		}
		if err := s.fullStore.RecordProbeBatchAudit(r.Context(), adminActor(r), ids, okCount, failedCount); err != nil && r.Context().Err() == nil {
			s.logger.Error("provider probe batch audit failed", "error", err)
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"results": results})
}

func (s *Server) resolveProbeBatchProviderIDs(ctx context.Context, sel probeBatchProviderIDs) ([]string, string, error) {
	if !sel.Present {
		providers, err := s.fullStore.ListProviders(ctx, false)
		if err != nil {
			return nil, "", err
		}
		ids := make([]string, 0, len(providers))
		seen := make(map[string]struct{}, len(providers))
		for _, p := range providers {
			if !p.Enabled {
				continue
			}
			id := strings.TrimSpace(p.ID)
			if id == "" {
				continue
			}
			if _, ok := seen[id]; ok {
				continue
			}
			seen[id] = struct{}{}
			ids = append(ids, id)
		}
		return ids, "", nil
	}
	if sel.Null {
		return nil, "provider_ids must not be null", nil
	}
	if len(sel.Values) == 0 {
		return nil, "provider_ids must not be empty", nil
	}
	ids := make([]string, 0, len(sel.Values))
	seen := make(map[string]struct{}, len(sel.Values))
	for _, value := range sel.Values {
		id := strings.TrimSpace(value)
		if id == "" {
			return nil, "provider_ids must not contain empty values", nil
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	return ids, "", nil
}

func (s *Server) runProviderProbeBatch(ctx context.Context, ids []string) map[string]catalog.ProbeResult {
	results := make(map[string]catalog.ProbeResult, len(ids))
	if len(ids) == 0 {
		return results
	}
	workers := len(ids)
	if workers > probeBatchMaxConcurrency {
		workers = probeBatchMaxConcurrency
	}
	jobs := make(chan string, len(ids))
	for _, providerID := range ids {
		jobs <- providerID
	}
	close(jobs)
	var (
		wg sync.WaitGroup
		mu sync.Mutex
	)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for providerID := range jobs {
				res := s.probeProviderBounded(ctx, providerID)
				mu.Lock()
				results[providerID] = res
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return results
}

func (s *Server) probeProviderBounded(ctx context.Context, providerID string) catalog.ProbeResult {
	if ctx.Err() != nil {
		return providerProbeCanceledResult(providerID)
	}
	sem := s.probeSem
	if sem == nil {
		sem = make(chan struct{}, probeBatchMaxConcurrency)
	}
	select {
	case sem <- struct{}{}:
		defer func() { <-sem }()
	case <-ctx.Done():
		return providerProbeCanceledResult(providerID)
	}
	if ctx.Err() != nil {
		return providerProbeCanceledResult(providerID)
	}
	timeout := s.probeBatchTimeout
	if timeout <= 0 || timeout > probeBatchMaxTimeout {
		timeout = probeBatchMaxTimeout
	}
	// Start the per-provider timeout only after the shared semaphore slot is acquired.
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	res, err := s.catalog.ProbeProvider(probeCtx, providerID)
	if err != nil {
		return providerProbeErrorResult(providerID, err)
	}
	if res.ProviderID == "" {
		res.ProviderID = providerID
	}
	res.Error = egress.ScrubCredentials(res.Error)
	return res
}

func providerProbeCanceledResult(providerID string) catalog.ProbeResult {
	return catalog.ProbeResult{
		ProviderID: providerID,
		OK:         false,
		StatusCode: http.StatusServiceUnavailable,
		Error:      "provider probe canceled",
	}
}

func providerProbeErrorResult(providerID string, err error) catalog.ProbeResult {
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return catalog.ProbeResult{
			ProviderID: providerID,
			OK:         false,
			StatusCode: http.StatusNotFound,
			Error:      "provider not found",
		}
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return providerProbeCanceledResult(providerID)
	default:
		return catalog.ProbeResult{
			ProviderID: providerID,
			OK:         false,
			StatusCode: http.StatusServiceUnavailable,
			Error:      "provider probe failed",
		}
	}
}
