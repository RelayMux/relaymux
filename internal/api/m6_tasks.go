package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

const taskDateRangeErrorMsg = "from and to must use YYYY-MM-DD or RFC3339 format"

// parseAsyncTaskDateRange resolves inclusive UTC date bounds into a half-open
// [since, until) interval, matching the M5 usage date semantics.
func parseAsyncTaskDateRange(r *http.Request) (since, until time.Time, errMsg string) {
	q := r.URL.Query()
	fromRaw := strings.TrimSpace(q.Get("from"))
	toRaw := strings.TrimSpace(q.Get("to"))
	if fromRaw != "" {
		t, ok := parseUsageBound(fromRaw, false)
		if !ok {
			return time.Time{}, time.Time{}, taskDateRangeErrorMsg
		}
		since = t.UTC()
	}
	if toRaw != "" {
		t, ok := parseUsageBound(toRaw, true)
		if !ok {
			return time.Time{}, time.Time{}, taskDateRangeErrorMsg
		}
		until = t.UTC()
	}
	if !since.IsZero() && !until.IsZero() && !until.After(since) {
		return time.Time{}, time.Time{}, "from must be on or before to"
	}
	return since, until, ""
}

func parseAsyncTaskFilter(r *http.Request, limit int) (domain.AsyncTaskFilter, string) {
	since, until, errMsg := parseAsyncTaskDateRange(r)
	if errMsg != "" {
		return domain.AsyncTaskFilter{}, errMsg
	}
	q := r.URL.Query()
	return domain.AsyncTaskFilter{
		UserID: strings.TrimSpace(q.Get("user_id")),
		Status: strings.TrimSpace(q.Get("status")),
		TaskID: strings.TrimSpace(q.Get("task_id")),
		Since:  since,
		Until:  until,
		Limit:  limit,
	}, ""
}
