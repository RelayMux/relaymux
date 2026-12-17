package domain

import "time"

// AsyncTaskFilter narrows async task listings on existing async_tasks columns.
// TaskID matches the primary key id exactly; Since is inclusive and Until is exclusive.
type AsyncTaskFilter struct {
	UserID string
	Status string
	TaskID string
	Since  time.Time
	Until  time.Time
	Limit  int
}

// AsyncTaskView keeps every domain.AsyncTask field and adds the computed duration_ms.
type AsyncTaskView struct {
	AsyncTask
	DurationMs int64 `json:"duration_ms"`
}

// TaskDurationMs returns elapsed whole milliseconds from created_at to completed_at
// for terminal tasks, or to now for active tasks. Negative clock skew clamps to zero
// and zero timestamps return zero so the JSON integer stays sane.
func TaskDurationMs(t AsyncTask, now time.Time) int64 {
	if t.CreatedAt.IsZero() {
		return 0
	}
	start := t.CreatedAt.UTC()
	end := now.UTC()
	if t.Status.IsTerminal() && t.CompletedAt != nil && !t.CompletedAt.IsZero() {
		end = t.CompletedAt.UTC()
	}
	if end.Before(start) {
		return 0
	}
	ms := end.Sub(start).Milliseconds()
	if ms < 0 {
		return 0
	}
	return ms
}
