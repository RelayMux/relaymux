package api

import (
	"net/http"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

type announcementPayload struct {
	ID       string     `json:"id"`
	Title    string     `json:"title"`
	Body     string     `json:"body"`
	Level    string     `json:"level"`
	Pinned   bool       `json:"pinned"`
	Enabled  *bool      `json:"enabled"`
	StartsAt *time.Time `json:"starts_at"`
	EndsAt   *time.Time `json:"ends_at"`
}

func (p announcementPayload) toDomain(id string) domain.Announcement {
	enabled := true
	if p.Enabled != nil {
		enabled = *p.Enabled
	}
	if id == "" {
		id = p.ID
	}
	return domain.Announcement{
		ID:       id,
		Title:    p.Title,
		Body:     p.Body,
		Level:    p.Level,
		Pinned:   p.Pinned,
		Enabled:  enabled,
		StartsAt: p.StartsAt,
		EndsAt:   p.EndsAt,
	}
}

func (s *Server) handleAdminListAnnouncements(w http.ResponseWriter, r *http.Request) {
	items, err := s.fullStore.ListAnnouncements(r.Context(), false, time.Now().UTC())
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": items})
}

func (s *Server) handleAdminCreateAnnouncement(w http.ResponseWriter, r *http.Request) {
	var body announcementPayload
	if err := decodeStrictJSONBody(w, r, &body, 32<<10); err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid announcement payload", "")
		return
	}
	created, err := s.fullStore.CreateAnnouncement(r.Context(), adminActor(r), body.toDomain(""))
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleAdminUpdateAnnouncement(w http.ResponseWriter, r *http.Request) {
	var body announcementPayload
	if err := decodeStrictJSONBody(w, r, &body, 32<<10); err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid announcement payload", "")
		return
	}
	updated, err := s.fullStore.UpdateAnnouncement(r.Context(), adminActor(r), body.toDomain(r.PathValue("id")))
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleAdminDeleteAnnouncement(w http.ResponseWriter, r *http.Request) {
	if err := s.fullStore.DeleteAnnouncement(r.Context(), adminActor(r), r.PathValue("id")); err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
