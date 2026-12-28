package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

type adminSettingsUpdateRequest struct {
	Revision       *int64                          `json:"revision"`
	BaseCurrency   *domain.Currency                `json:"base_currency"`
	MarginFloorBPS *int64                          `json:"margin_floor_bps"`
	SyncFX         *bool                           `json:"sync_fx"`
	Commerce       *domain.CommerceSettingsPatch   `json:"commerce"`
	Guardrails     *domain.GuardrailsSettingsPatch `json:"guardrails"`
	Paymux         *domain.PaymuxSettingsPatch     `json:"paymux"`
	MediaS3        *domain.S3SettingsPatch         `json:"media_s3"`
	BackupS3       *domain.S3SettingsPatch         `json:"backup_s3"`
	ConsoleConfig  *domain.ConsoleConfigPatch      `json:"console_config"`
}

type adminSettingsResponse struct {
	domain.CommerceSettings
	Settings      domain.CommerceSettings   `json:"settings"`
	Guardrails    domain.GuardrailsSettings `json:"guardrails"`
	Paymux        domain.PaymuxSettings     `json:"paymux"`
	MediaS3       domain.S3Config           `json:"media_s3"`
	BackupS3      domain.S3Config           `json:"backup_s3"`
	ConsoleConfig domain.ConsoleConfig      `json:"console_config"`
}

func (s *Server) handleAdminSettings(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPut {
		s.handleAdminSettingsUpdate(w, r)
		return
	}
	s.handleAdminSettingsGet(w, r)
}

func (s *Server) handleAdminSettingsGet(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.fullStore.CommerceSettings(r.Context())
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	grCfg, err := s.fullStore.GuardrailsSettings(r.Context())
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	pmCfg, err := s.fullStore.PaymuxSettings(r.Context(), false)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	mediaS3, err := s.fullStore.MediaS3Settings(r.Context(), false)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	backupS3, err := s.fullStore.BackupS3Settings(r.Context(), false)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	consoleCfg, err := s.fullStore.ConsoleConfig(r.Context())
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	q, err := s.fullStore.LatestFX(r.Context())
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		writeDomainError(w, "", err, "")
		return
	}
	payload := map[string]any{
		"settings":       cfg,
		"guardrails":     grCfg,
		"paymux":         pmCfg,
		"media_s3":       mediaS3,
		"backup_s3":      backupS3,
		"console_config": consoleCfg,
		"fx_status":      "missing",
	}
	if err == nil {
		payload["usd_cny"] = q
		payload["fx_status"] = "current"
		if q.Stale(time.Now()) {
			payload["fx_status"] = "stale"
		}
	}
	writeJSON(w, http.StatusOK, payload)
}

func (s *Server) handleAdminSettingsUpdate(w http.ResponseWriter, r *http.Request) {
	const maxBodyBytes = 1 << 20 // fits max FAQ/endpoint configs including CJK UTF-8
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	dec.DisallowUnknownFields()
	var body adminSettingsUpdateRequest
	err := dec.Decode(&body)
	if err == nil {
		if trailing := dec.Decode(new(any)); trailing == nil {
			err = errors.New("unexpected trailing JSON")
		} else if !errors.Is(trailing, io.EOF) {
			err = trailing
		}
	}
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeProtocolError(w, "", http.StatusRequestEntityTooLarge, "invalid_request", "settings payload exceeds size limit", "")
			return
		}
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid settings payload", "")
		return
	}
	patch, ok := body.toPatch()
	if !ok {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "provide revision, base_currency, margin_floor_bps and sync_fx", "")
		return
	}
	snap, err := s.fullStore.SaveSettingsAtomic(r.Context(), adminActor(r), patch)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	if patch.Guardrails != nil {
		s.guardrailEngine.InvalidateSettings(snap.Guardrails)
	}
	if patch.ConsoleConfig != nil {
		s.invalidateCORSCache()
	}
	writeJSON(w, http.StatusOK, adminSettingsResponse{
		CommerceSettings: snap.Settings,
		Settings:         snap.Settings,
		Guardrails:       snap.Guardrails,
		Paymux:           snap.Paymux,
		MediaS3:          snap.MediaS3,
		BackupS3:         snap.BackupS3,
		ConsoleConfig:    snap.ConsoleConfig,
	})
}

func (body adminSettingsUpdateRequest) toPatch() (domain.SettingsAtomicPatch, bool) {
	patch := domain.SettingsAtomicPatch{
		Guardrails:    body.Guardrails,
		Paymux:        body.Paymux,
		MediaS3:       body.MediaS3,
		BackupS3:      body.BackupS3,
		ConsoleConfig: body.ConsoleConfig,
	}
	hasFlat := body.Revision != nil || body.BaseCurrency != nil || body.MarginFloorBPS != nil || body.SyncFX != nil
	if hasFlat {
		if body.Commerce != nil || body.Revision == nil || body.MarginFloorBPS == nil || body.SyncFX == nil {
			return patch, false
		}
		patch.Commerce = &domain.CommerceSettingsPatch{
			Revision:       body.Revision,
			BaseCurrency:   body.BaseCurrency,
			MarginFloorBPS: body.MarginFloorBPS,
			SyncFX:         body.SyncFX,
		}
	} else if body.Commerce != nil {
		if body.Commerce.Revision == nil {
			return patch, false
		}
		patch.Commerce = body.Commerce
	}
	if patch.IsEmpty() {
		return patch, false
	}
	return patch, true
}
