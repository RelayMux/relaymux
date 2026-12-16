package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/pluginrt"
	"github.com/RelayMux/relaymux/plugins"
)

func (s *Server) seedBuiltinPlugins(ctx context.Context) {
	if s.fullStore == nil {
		return
	}
	builtins, err := plugins.ListBuiltin()
	if err != nil {
		s.logger.Warn("load embedded plugins failed", "error", err)
		return
	}
	for _, bp := range builtins {
		if _, err := s.fullStore.GetPlugin(ctx, bp.ID); err == nil {
			continue
		}
		_, err := s.fullStore.UpsertPlugin(ctx, domain.Actor{}, domain.PluginBundle{
			ID:           bp.ID,
			Version:      bp.Version,
			Modality:     bp.Modality,
			ManifestJSON: bp.ManifestJSON,
			SourceJS:     bp.SourceJS,
			Enabled:      true,
		})
		if err != nil {
			s.logger.Warn("seed builtin plugin failed", "plugin_id", bp.ID, "error", err)
		}
	}
}

func (s *Server) handleAdminListPlugins(w http.ResponseWriter, r *http.Request) {
	items, err := s.fullStore.ListPlugins(r.Context(), false)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": items})
}

func (s *Server) handleAdminUpsertPlugin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID       string `json:"id"`
		Version  string `json:"version"`
		Modality string `json:"modality"`
		SourceJS string `json:"source_js"`
		Enabled  *bool  `json:"enabled"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid plugin payload", "")
		return
	}
	if pathID := strings.TrimSpace(r.PathValue("id")); pathID != "" {
		body.ID = pathID
	}
	body.ID = strings.TrimSpace(body.ID)
	body.SourceJS = strings.TrimSpace(body.SourceJS)
	if body.SourceJS == "" {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "source_js is required", "")
		return
	}

	// Execute pure manifest() hook inside bounded Goja sandbox to validate syntax and metadata before persisting.
	manifest, err := s.plugins.Manifest(r.Context(), body.ID, body.SourceJS)
	if err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_plugin", err.Error(), "")
		return
	}
	if body.ID == "" {
		body.ID = manifest.ID
	}
	if body.ID != manifest.ID {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_plugin", "plugin id must match manifest().id", "")
		return
	}
	version := strings.TrimSpace(body.Version)
	if version == "" {
		version = manifest.Version
	}
	modality := domain.Modality(strings.TrimSpace(body.Modality))
	if modality == "" {
		modality = manifest.Modality
	}
	manifestBytes, _ := json.Marshal(manifest)
	enabled := true
	if body.Enabled != nil {
		enabled = *body.Enabled
	}

	saved, err := s.fullStore.UpsertPlugin(r.Context(), adminActor(r), domain.PluginBundle{
		ID:           body.ID,
		Version:      version,
		Modality:     modality,
		ManifestJSON: string(manifestBytes),
		SourceJS:     body.SourceJS,
		Enabled:      enabled,
	})
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	status := http.StatusOK
	if r.Method == http.MethodPost {
		status = http.StatusCreated
	}
	writeJSON(w, status, saved)
}

func (s *Server) handleAdminDeletePlugin(w http.ResponseWriter, r *http.Request) {
	if err := s.fullStore.DeletePlugin(r.Context(), adminActor(r), r.PathValue("id")); err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminTestPlugin(w http.ResponseWriter, r *http.Request) {
	pluginID := strings.TrimSpace(r.PathValue("id"))
	bundle, err := s.fullStore.GetPlugin(r.Context(), pluginID)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}

	var body struct {
		Fixture *pluginrt.ContractFixture `json:"fixture,omitempty"`
	}
	_ = decodeJSONBody(r, &body)

	var fixture pluginrt.ContractFixture
	if body.Fixture != nil {
		fixture = *body.Fixture
	} else {
		// Fallback to embedded builtin fixture if available for this plugin ID.
		if builtins, err := plugins.ListBuiltin(); err == nil {
			for _, bp := range builtins {
				if bp.ID == pluginID {
					_ = json.Unmarshal([]byte(bp.FixtureJSON), &fixture)
					break
				}
			}
		}
	}

	report := s.plugins.VerifyContract(r.Context(), bundle.ID, bundle.SourceJS, fixture)
	writeJSON(w, http.StatusOK, report)
}
