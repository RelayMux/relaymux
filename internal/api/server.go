package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

// Store defines the minimal persistence contract needed by the HTTP edge in M0.
type Store interface {
	Driver() store.Driver
	PingContext(ctx context.Context) error
	ResolveBrandByHost(ctx context.Context, host string) (domain.BrandConfig, error)
}

// Server serves health probes, public brand metadata, AI discovery endpoints,
// and the embedded React SPA with zero-FOUC host-based white-label injection.
type Server struct {
	store     Store
	webFS     fs.FS
	indexHTML []byte
	version   string
	logger    *slog.Logger
	mux       *http.ServeMux
}

// NewServer constructs the M0 HTTP handler.
func NewServer(st Store, webFS fs.FS, version string, logger *slog.Logger) (*Server, error) {
	if st == nil {
		return nil, fmt.Errorf("%w: store is required", domain.ErrInvalidConfig)
	}
	if logger == nil {
		logger = slog.Default()
	}
	if strings.TrimSpace(version) == "" {
		version = "0.1.0-m0"
	}

	var indexHTML []byte
	if webFS != nil {
		if raw, err := fs.ReadFile(webFS, "index.html"); err == nil {
			indexHTML = raw
		}
	}

	s := &Server{
		store:     st,
		webFS:     webFS,
		indexHTML: indexHTML,
		version:   version,
		logger:    logger,
		mux:       http.NewServeMux(),
	}
	s.registerRoutes()
	return s, nil
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

func (s *Server) registerRoutes() {
	s.mux.HandleFunc("GET /health", s.handleHealth)
	s.mux.HandleFunc("GET /api/v1/brand", s.handleBrand)
	s.mux.HandleFunc("GET /llms.txt", s.handleLLMsTxt)
	s.mux.HandleFunc("GET /openapi.json", s.handleOpenAPI)
	s.mux.HandleFunc("/api/", s.handleAPINotFound)
	s.mux.HandleFunc("/", s.handleWeb)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()

	status := domain.HealthStatus{
		Status:    "ok",
		Version:   s.version,
		Database:  string(s.store.Driver()),
		Timestamp: time.Now().UTC(),
	}

	if err := s.store.PingContext(ctx); err != nil {
		status.Status = "degraded"
		writeJSON(w, http.StatusServiceUnavailable, status)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) handleBrand(w http.ResponseWriter, r *http.Request) {
	brand := s.resolveBrandForRequest(r)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, brand)
}

func (s *Server) handleLLMsTxt(w http.ResponseWriter, r *http.Request) {
	brand := s.resolveBrandForRequest(r)
	baseURL := effectiveAPIBaseURL(brand, r)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = fmt.Fprintf(w, "# %s\n\n> %s\n\n## Endpoints\n- Base URL: %s\n- OpenAPI 3.1: /openapi.json\n- Health Probe: /health\n- Docs Portal: /docs\n",
		brand.BrandName,
		brand.Description,
		baseURL,
	)
}

func (s *Server) handleOpenAPI(w http.ResponseWriter, r *http.Request) {
	brand := s.resolveBrandForRequest(r)
	baseURL := effectiveAPIBaseURL(brand, r)
	spec := map[string]any{
		"openapi": "3.1.0",
		"info": map[string]any{
			"title":       brand.BrandName + " Gateway API",
			"version":     s.version,
			"description": brand.Description,
		},
		"servers": []map[string]any{
			{"url": baseURL},
		},
		"paths": map[string]any{
			"/health": map[string]any{
				"get": map[string]any{
					"summary": "Gateway readiness probe",
				},
			},
			"/api/v1/brand": map[string]any{
				"get": map[string]any{
					"summary": "Resolve active white-label brand configuration for Host",
				},
			},
		},
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, spec)
}

func (s *Server) handleAPINotFound(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusNotFound, map[string]string{
		"error": "api endpoint not found",
	})
}

func (s *Server) handleWeb(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	cleaned := path.Clean("/" + r.URL.Path)
	rel := strings.TrimPrefix(cleaned, "/")

	if hasHiddenSegment(rel) {
		http.NotFound(w, r)
		return
	}

	// Serve embedded static assets directly (excluding index.html which requires SSR brand injection).
	if rel != "" && rel != "index.html" && s.webFS != nil {
		if info, err := fs.Stat(s.webFS, rel); err == nil && !info.IsDir() {
			if strings.HasPrefix(rel, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			http.FileServer(http.FS(s.webFS)).ServeHTTP(w, r)
			return
		}
		// Never fall back to index.html for missing hashed static asset paths.
		if strings.HasPrefix(rel, "assets/") {
			http.NotFound(w, r)
			return
		}
	}

	brand := s.resolveBrandForRequest(r)
	if brand.APIBaseURL == "" {
		brand.APIBaseURL = effectiveAPIBaseURL(brand, r)
	}

	rendered, err := RenderBrandedHTML(s.indexHTML, brand)
	if err != nil {
		s.logger.Error("render branded html failed", "error", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-RelayMux-Brand-Host", brand.Host)
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodGet {
		_, _ = w.Write(rendered)
	}
}

func (s *Server) resolveBrandForRequest(r *http.Request) domain.BrandConfig {
	host := r.Host
	if fwd := strings.TrimSpace(r.Header.Get("X-Forwarded-Host")); fwd != "" {
		if first, _, ok := strings.Cut(fwd, ","); ok {
			host = strings.TrimSpace(first)
		} else {
			host = fwd
		}
	}
	brand, err := s.store.ResolveBrandByHost(r.Context(), host)
	if err != nil {
		s.logger.Warn("brand resolution failed, falling back to default", "host", host, "error", err)
		return domain.DefaultBrand()
	}
	return brand
}

func effectiveAPIBaseURL(brand domain.BrandConfig, r *http.Request) string {
	if brand.APIBaseURL != "" {
		return brand.APIBaseURL
	}
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	host := strings.TrimSpace(r.Host)
	if host == "" {
		host = "localhost:8080"
	}
	return scheme + "://" + host + "/v1"
}

func hasHiddenSegment(rel string) bool {
	if rel == "" {
		return false
	}
	for _, seg := range strings.Split(rel, "/") {
		if strings.HasPrefix(seg, ".") {
			return true
		}
	}
	return false
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
