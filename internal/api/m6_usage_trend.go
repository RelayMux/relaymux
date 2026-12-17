package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

const defaultPortalTrendDays = 1

func parsePortalUsageTrendQuery(r *http.Request, userID string) (domain.UsageTrendQuery, string) {
	raw := r.URL.Query()
	bucket := strings.ToLower(strings.TrimSpace(raw.Get("bucket")))
	if bucket == "" {
		bucket = domain.UsageTrendBucketHour
	}
	if bucket != domain.UsageTrendBucketHour && bucket != domain.UsageTrendBucketDay {
		return domain.UsageTrendQuery{}, "bucket must be hour or day"
	}
	days, since, until, fromRaw, toRaw, errMsg := parseUsageDateRange(r, defaultPortalTrendDays)
	if errMsg != "" {
		return domain.UsageTrendQuery{}, errMsg
	}
	untilRaw := strings.TrimSpace(raw.Get("until"))
	now := time.Now().UTC()
	if fromRaw == "" && toRaw == "" && untilRaw == "" {
		until = now
		if raw.Has("days") {
			since = now.Add(-time.Duration(days) * 24 * time.Hour)
		} else {
			since = now.Add(-24 * time.Hour)
		}
	} else {
		if until.IsZero() {
			until = now
		}
		if since.IsZero() {
			back := 24 * time.Hour
			if raw.Has("days") {
				back = time.Duration(days) * 24 * time.Hour
			}
			since = until.Add(-back)
		}
	}
	return domain.UsageTrendQuery{
		UserID:   userID,
		ModelID:  strings.TrimSpace(raw.Get("model")),
		APIKeyID: strings.TrimSpace(raw.Get("api_key_id")),
		Status:   strings.TrimSpace(raw.Get("status")),
		From:     since,
		Until:    until,
		Bucket:   bucket,
	}, ""
}

func (s *Server) handlePortalUsageTrend(w http.ResponseWriter, r *http.Request) {
	q, errMsg := parsePortalUsageTrendQuery(r, sessionUser(r.Context()).ID)
	if errMsg != "" {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", errMsg, "")
		return
	}
	trend, err := s.fullStore.UsageTrend(r.Context(), q)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, trend)
}
