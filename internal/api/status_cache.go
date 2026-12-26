package api

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func statusCachePath(dir, site string) string {
	return filepath.Join(dir, fmt.Sprintf("%x.json", sha256.Sum256([]byte(site))))
}

func saveStatusCache(dir, site string, snap domain.StatusSnapshot) error {
	if err := os.MkdirAll(dir, 0750); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "status-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := json.NewEncoder(f).Encode(snap); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), statusCachePath(dir, site))
}

func readStatusCache(dir, site string) domain.StatusSnapshot {
	missing := domain.StatusSnapshot{Version: 1, Summary: domain.StatusUnknown,
		Components: []domain.StatusComponent{}, Incidents: []domain.StatusIncident{}}
	if dir == "" {
		return missing
	}
	f, err := os.Open(statusCachePath(dir, site))
	if err != nil {
		return missing
	}
	defer f.Close()
	var snap domain.StatusSnapshot
	d := json.NewDecoder(io.LimitReader(f, 16<<20))
	if d.Decode(&snap) != nil || d.Decode(new(any)) != io.EOF || snap.Version != 1 || snap.CheckedAt <= 0 {
		return missing
	}
	snap.Stale = true
	snap.Summary = domain.StatusUnknown
	return snap
}

func (s *Server) invalidatePublicStatusCache(r *http.Request) {
	if s.statusMem != nil {
		s.statusMem.invalidateAll()
	}
	if s.statusCache == "" {
		return
	}
	brands, err := s.fullStore.ListBrands(r.Context())
	if err != nil {
		s.logger.Warn("status cache invalidation failed", "error", err)
		return
	}
	for _, site := range brands {
		if err := os.Remove(statusCachePath(s.statusCache, site.Host)); err != nil && !os.IsNotExist(err) {
			s.logger.Warn("status cache invalidation failed", "error", err)
		}
	}
}

func WithStatusCache(dir string) Option {
	return func(opt *serverOptions) { opt.statusCache = dir }
}

var staticStatus = template.Must(template.New("fallback").Parse(`<!doctype html><html lang="en">
<meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>Service status</title><style>html{font:1rem system-ui;color-scheme:light dark}main{max-width:48rem;margin:8vh auto;padding:1rem}li{margin:.5rem 0}</style>
<main><h1>Service status</h1><p>Live status is unavailable.</p>
{{if .Snapshot.CheckedAt}}<p>Last available check: {{.Checked}} UTC. This snapshot may be out of date.</p>
<ul>{{range .Snapshot.Components}}{{if .Name}}<li>{{.Name}}: {{.State}}</li>{{end}}{{end}}</ul>{{end}}
<a href="/api/v1/public/status/v1">Status API</a></main></html>`))

// StatusFallback reads only cached public data and does not need the gateway database.
func StatusFallback(dir, site string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/public/status/v1", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, readStatusCache(dir, site))
	})
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, _ *http.Request) {
		snap := readStatusCache(dir, site)
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = staticStatus.Execute(w, struct {
			Snapshot domain.StatusSnapshot
			Checked  string
		}{snap, time.Unix(snap.CheckedAt, 0).UTC().Format("2006-01-02 15:04")})
	})
	return mux
}
