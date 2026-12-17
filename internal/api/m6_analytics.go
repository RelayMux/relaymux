package api

import (
	"net/http"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

const defaultAnalyticsDays = 7

func parseModelAnalyticsQuery(r *http.Request, userID string) (domain.ModelAnalyticsQuery, string) {
	days, since, until, fromRaw, toRaw, errMsg := parseUsageDateRange(r, defaultAnalyticsDays)
	if errMsg != "" {
		return domain.ModelAnalyticsQuery{}, errMsg
	}
	now := time.Now().UTC()
	today := now.Truncate(24 * time.Hour)
	q := domain.ModelAnalyticsQuery{
		UserID:   userID,
		Days:     days,
		TopLimit: domain.ModelAnalyticsTopLimit,
	}
	if fromRaw == "" && toRaw == "" {
		start := today.AddDate(0, 0, -(days - 1))
		q.Since = start
		q.Until = today.AddDate(0, 0, 1)
		q.StartDay = start
		q.EndDay = today
		q.WindowSeconds = int64(days) * 86400
		return q, ""
	}
	q.Since = since
	q.Until = until
	if !until.IsZero() {
		q.EndDay = until.Add(-time.Nanosecond).UTC().Truncate(24 * time.Hour)
	} else {
		q.EndDay = today
	}
	if fromRaw == "" {
		// to-only: make the missing lower bound `days` UTC days ending on `to`,
		// keeping date-only inclusive and RFC3339 upper-bound semantics intact.
		start := q.EndDay.AddDate(0, 0, -(days - 1))
		q.StartDay = start
		q.Since = start
	} else if !since.IsZero() {
		q.StartDay = since.UTC().Truncate(24 * time.Hour)
	}
	if !q.StartDay.IsZero() {
		if q.EndDay.Before(q.StartDay) {
			q.EndDay = q.StartDay
		}
		if int(q.EndDay.Sub(q.StartDay)/(24*time.Hour))+1 > domain.ModelAnalyticsMaxDays {
			return domain.ModelAnalyticsQuery{}, "date range must be 366 days or fewer"
		}
	}
	switch {
	case !q.Since.IsZero() && !q.Until.IsZero():
		secs := int64(q.Until.Sub(q.Since) / time.Second)
		if secs <= 0 {
			secs = 1
		}
		q.WindowSeconds = secs
	case !q.Since.IsZero():
		secs := int64(now.Sub(q.Since) / time.Second)
		if secs <= 0 {
			secs = 1
		}
		q.WindowSeconds = secs
	default:
		q.WindowSeconds = int64(days) * 86400
	}
	return q, ""
}

func (s *Server) handleAdminModelTelemetry(w http.ResponseWriter, r *http.Request) {
	q, errMsg := parseModelAnalyticsQuery(r, "")
	if errMsg != "" {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", errMsg, "")
		return
	}
	telemetry, err := s.fullStore.ModelTelemetry(r.Context(), q)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, telemetry)
}

func (s *Server) handlePortalModelAnalytics(w http.ResponseWriter, r *http.Request) {
	q, errMsg := parseModelAnalyticsQuery(r, sessionUser(r.Context()).ID)
	if errMsg != "" {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", errMsg, "")
		return
	}
	analytics, err := s.fullStore.PortalModelAnalytics(r.Context(), q)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, analytics)
}
