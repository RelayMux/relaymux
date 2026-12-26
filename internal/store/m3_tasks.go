package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

// AdmitTaskRequest atomically checks DB active async tasks, reserves ledger funds, and inserts a queued task.
type AdmitTaskRequest struct {
	Task             domain.AsyncTask
	Hold             HoldRequest
	Purchase         *domain.SupplierAttempt
	MaxAsyncTasks    int
	BypassRateLimits bool
}

// FinalizeTaskRequest atomically commits terminal task state, freezes ledger usage, and writes webhook Outbox.
type FinalizeTaskRequest struct {
	ExpectedLease  *time.Time
	TaskID         string
	Status         domain.AsyncTaskStatus
	ResultJSON     string
	ErrorCode      string
	ErrorMessage   string
	WebhookPayload string
	Usage          domain.UsageRecord
	ReleaseHold    bool
	SupplierCost   *domain.SupplierCost
	Now            time.Time
}

// AdmitAsyncTask runs the active-task concurrency check, balance/subscription hold, and task insert in ONE tx.
func (s *Store) AdmitAsyncTask(ctx context.Context, req AdmitTaskRequest) (domain.AsyncTask, domain.Hold, error) {
	task := req.Task
	if task.ID == "" {
		task.ID = newID("tsk")
	}
	if req.Hold.RequestID == "" {
		req.Hold.RequestID = newID("req")
	}
	task.RequestID = req.Hold.RequestID
	if task.RequestJSON == "" {
		task.RequestJSON = "{}"
	}
	if task.ResultJSON == "" {
		task.ResultJSON = "{}"
	}
	now := req.Hold.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	now = now.UTC()
	if task.TimeoutAt.IsZero() {
		task.TimeoutAt = now.Add(10 * time.Minute)
	}
	encSecret, err := s.encryptSecret(task.WebhookSecret)
	if err != nil {
		return domain.AsyncTask{}, domain.Hold{}, err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.AsyncTask{}, domain.Hold{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if req.Purchase != nil {
		if err := s.lockReferenceSourceForAttempt(ctx, tx, task.RouteID); err != nil {
			return domain.AsyncTask{}, domain.Hold{}, err
		}
	}

	// Serialize concurrent admissions per user on PostgreSQL; SQLite already serializes writers.
	lockQ := s.rebind(`SELECT id FROM users WHERE id = ?`)
	if s.driver == DriverPostgres {
		lockQ += ` FOR UPDATE`
	}
	var lockedUID string
	if err := tx.QueryRowContext(ctx, lockQ, task.UserID).Scan(&lockedUID); err != nil {
		if err == sql.ErrNoRows {
			return domain.AsyncTask{}, domain.Hold{}, domain.ErrNotFound
		}
		return domain.AsyncTask{}, domain.Hold{}, err
	}

	// Shared transactional drain fence: lock the target route row before creating holds or tasks.
	// Serializes directly with BeginRouteDrain so a pre-selected request can never admit onto a draining route.
	routeLockQ := s.rebind(`SELECT enabled, drain_state FROM model_routes WHERE id = ?`)
	if s.driver == DriverPostgres {
		routeLockQ += ` FOR UPDATE`
	}
	var (
		routeEnabled    bool
		routeDrainState string
	)
	if err := tx.QueryRowContext(ctx, routeLockQ, task.RouteID).Scan(&routeEnabled, &routeDrainState); err != nil {
		if err == sql.ErrNoRows {
			return domain.AsyncTask{}, domain.Hold{}, domain.ErrNoRoutes
		}
		return domain.AsyncTask{}, domain.Hold{}, err
	}
	if !routeEnabled || domain.RouteDrainState(routeDrainState) != domain.RouteDrainActive {
		return domain.AsyncTask{}, domain.Hold{}, domain.ErrRouteDraining
	}

	// Enforce DB-backed active async task concurrency limit (honoring bypass_rate_limits).
	if !req.BypassRateLimits && req.MaxAsyncTasks > 0 {
		var activeCount int
		if err := tx.QueryRowContext(ctx, s.rebind(`
			SELECT COUNT(*) FROM async_tasks
			WHERE user_id = ? AND status IN ('queued', 'submitting', 'in_progress')
		`), task.UserID).Scan(&activeCount); err != nil {
			return domain.AsyncTask{}, domain.Hold{}, err
		}
		if activeCount >= req.MaxAsyncTasks {
			return domain.AsyncTask{}, domain.Hold{}, domain.ErrAsyncTaskLimit
		}
	}

	holdRec, err := s.holdBalanceTx(ctx, tx, req.Hold, now)
	if err != nil {
		return domain.AsyncTask{}, domain.Hold{}, err
	}
	if req.Purchase != nil {
		attempt := *req.Purchase
		if attempt.RouteID != task.RouteID || attempt.ProviderID != task.ProviderID {
			return domain.AsyncTask{}, domain.Hold{}, domain.ErrInvalidConfig
		}
		attempt.RequestID = task.RequestID
		if err := s.startAttemptTx(ctx, tx, attempt); err != nil {
			return domain.AsyncTask{}, domain.Hold{}, err
		}
	}

	nowVal := s.nowParam(now)
	if _, err := tx.ExecContext(ctx, s.rebind(`
		INSERT INTO async_tasks (
			id, request_id, user_id, api_key_id, model_id, provider_id, route_id, plugin_id,
			modality, endpoint, status, request_json, upstream_task_id, result_json,
			error_code, error_message, webhook_url, webhook_secret_enc,
			poll_attempts, next_poll_at, lease_until, timeout_at, created_at, updated_at, completed_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'queued', ?, '', ?, '', '', ?, ?, 0, ?, NULL, ?, ?, ?, NULL)
	`),
		task.ID, task.RequestID, task.UserID, task.APIKeyID, task.ModelID, task.ProviderID, task.RouteID, task.PluginID,
		string(task.Modality), task.Endpoint, task.RequestJSON, task.ResultJSON,
		task.WebhookURL, encSecret, nowVal, s.nowParam(task.TimeoutAt), nowVal, nowVal,
	); err != nil {
		return domain.AsyncTask{}, domain.Hold{}, classifyDBErr(err)
	}

	if err := tx.Commit(); err != nil {
		return domain.AsyncTask{}, domain.Hold{}, err
	}
	created, err := s.GetAsyncTask(ctx, task.ID, false)
	if err != nil {
		return domain.AsyncTask{}, domain.Hold{}, err
	}
	return created, holdRec, nil
}

func (s *Store) GetAsyncTask(ctx context.Context, id string, includeSecret bool) (domain.AsyncTask, error) {
	q := s.rebind(`
		SELECT id, request_id, user_id, api_key_id, model_id, provider_id, route_id, plugin_id,
		       modality, endpoint, status, request_json, upstream_task_id, result_json,
		       error_code, error_message, webhook_url, webhook_secret_enc,
		       poll_attempts, next_poll_at, lease_until, timeout_at, created_at, updated_at, completed_at
		FROM async_tasks WHERE id = ?
	`)
	return s.scanAsyncTask(s.db.QueryRowContext(ctx, q, strings.TrimSpace(id)), includeSecret)
}

func (s *Store) ListAsyncTasks(ctx context.Context, userID, statusFilter string, limit int) ([]domain.AsyncTask, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var (
		conds []string
		args  []any
	)
	if u := strings.TrimSpace(userID); u != "" {
		conds = append(conds, "user_id = ?")
		args = append(args, u)
	}
	if st := strings.TrimSpace(statusFilter); st != "" {
		conds = append(conds, "status = ?")
		args = append(args, st)
	}
	q := `
		SELECT id, request_id, user_id, api_key_id, model_id, provider_id, route_id, plugin_id,
		       modality, endpoint, status, request_json, upstream_task_id, result_json,
		       error_code, error_message, webhook_url, webhook_secret_enc,
		       poll_attempts, next_poll_at, lease_until, timeout_at, created_at, updated_at, completed_at
		FROM async_tasks
	`
	if len(conds) > 0 {
		q += " WHERE " + strings.Join(conds, " AND ")
	}
	q += " ORDER BY created_at DESC, id DESC LIMIT ?"
	args = append(args, limit)

	rows, err := s.db.QueryContext(ctx, s.rebind(q), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.AsyncTask{}
	for rows.Next() {
		t, err := s.scanAsyncTask(rows, false)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) CountActiveAsyncTasks(ctx context.Context, userID string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, s.rebind(`
		SELECT COUNT(*) FROM async_tasks
		WHERE user_id = ? AND status IN ('queued', 'submitting', 'in_progress')
	`), strings.TrimSpace(userID)).Scan(&n)
	return n, err
}

// TransitionTaskSubmitting atomically moves a task from queued -> submitting with a worker lease.
func (s *Store) TransitionTaskSubmitting(ctx context.Context, id string, leaseUntil time.Time, expected ...*time.Time) (bool, error) {
	now := time.Now().UTC()
	var leased *time.Time
	if len(expected) > 0 {
		leased = expected[0]
	}
	res, err := s.db.ExecContext(ctx, s.rebind(`
		UPDATE async_tasks
		SET status = 'submitting', lease_until = ?, updated_at = ?
		WHERE id = ? AND status = 'queued' AND (? OR (lease_until IS NULL AND ?) OR lease_until = ?)
	`), s.nowParam(leaseUntil), s.nowParam(now), strings.TrimSpace(id), len(expected) == 0, leased == nil, s.nullableTimeParam(leased))
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// TransitionTaskInProgress atomically moves submitting -> in_progress, pinning upstream_task_id & next_poll_at.
func (s *Store) TransitionTaskInProgress(ctx context.Context, id, upstreamTaskID string, nextPollAt time.Time, expected ...*time.Time) (bool, error) {
	now := time.Now().UTC()
	var leased *time.Time
	if len(expected) > 0 {
		leased = expected[0]
	}
	res, err := s.db.ExecContext(ctx, s.rebind(`
		UPDATE async_tasks
		SET status = 'in_progress', upstream_task_id = ?, next_poll_at = ?, lease_until = NULL, updated_at = ?
		WHERE id = ? AND status = 'submitting' AND (? OR lease_until = ?)
	`), strings.TrimSpace(upstreamTaskID), s.nowParam(nextPollAt), s.nowParam(now), strings.TrimSpace(id), leased == nil, s.nullableTimeParam(leased))
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// RenewTaskLease extends only the live submitting or in_progress lease held by this worker.
func (s *Store) RenewTaskLease(ctx context.Context, id string, expected, next, now time.Time) (bool, error) {
	res, err := s.db.ExecContext(ctx, s.rebind(`
		UPDATE async_tasks SET lease_until = ?, updated_at = ?
		WHERE id = ? AND status IN ('submitting', 'in_progress') AND lease_until = ?
		  AND lease_until > ? AND timeout_at > ?
	`), s.nowParam(next), s.nowParam(now), id, s.nowParam(expected), s.nowParam(now), s.nowParam(now))
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

func (s *Store) ReleaseQueuedTaskLease(ctx context.Context, id string, expected time.Time) error {
	_, err := s.db.ExecContext(ctx, s.rebind(`
		UPDATE async_tasks SET lease_until = NULL
		WHERE id = ? AND status = 'queued' AND lease_until = ?
	`), id, s.nowParam(expected))
	return err
}

// UpdateTaskPollProgress increments poll_attempts, clears lease_until, and schedules next_poll_at.
func (s *Store) UpdateTaskPollProgress(ctx context.Context, id string, nextPollAt time.Time, leased ...*time.Time) error {
	var match any
	if len(leased) > 0 && leased[0] != nil {
		match = s.nowParam(*leased[0])
	}
	now := time.Now().UTC()
	_, err := s.db.ExecContext(ctx, s.rebind(`
		UPDATE async_tasks
		SET poll_attempts = poll_attempts + 1, next_poll_at = ?, lease_until = NULL, updated_at = ?
		WHERE id = ? AND status = 'in_progress' AND (? OR lease_until=?)
	`), s.nowParam(nextPollAt), s.nowParam(now), strings.TrimSpace(id), match == nil, match)
	return err
}

// LeaseDueTasks atomically acquires a leased batch of queued, due-to-poll, or timed-out tasks.
func (s *Store) LeaseDueTasks(ctx context.Context, now time.Time, leaseDur time.Duration, limit int) ([]domain.AsyncTask, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	now = now.UTC()
	nowVal := s.nowParam(now)
	leaseVal := s.nowParam(now.Add(leaseDur))

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	q := `
		SELECT id FROM async_tasks
		WHERE (lease_until IS NULL OR lease_until <= ?)
		  AND (
			  status = 'queued'
			  OR (status = 'in_progress' AND (next_poll_at IS NULL OR next_poll_at <= ?))
			  OR (status='submitting' AND EXISTS(SELECT 1 FROM compute_executions x WHERE x.owner_id=async_tasks.id))
			  OR (status IN ('submitting', 'in_progress') AND timeout_at <= ?)
		  )
		ORDER BY created_at ASC
		LIMIT ?
	`
	if s.driver == DriverPostgres {
		q += ` FOR UPDATE SKIP LOCKED`
	}
	rows, err := tx.QueryContext(ctx, s.rebind(q), nowVal, nowVal, nowVal, limit)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, nil
	}

	for _, id := range ids {
		if _, err := tx.ExecContext(ctx, s.rebind(`
			UPDATE async_tasks SET lease_until = ?, updated_at = ? WHERE id = ?
		`), leaseVal, nowVal, id); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}

	out := make([]domain.AsyncTask, 0, len(ids))
	for _, id := range ids {
		t, err := s.GetAsyncTask(ctx, id, false)
		if err == nil {
			out = append(out, t)
		}
	}
	return out, nil
}

// FinalizeAsyncTask atomically commits terminal task state, writes the webhook Outbox row,
// freezes pending ledger usage onto holds, and applies exact-once settlement or release.
func (s *Store) FinalizeAsyncTask(ctx context.Context, req FinalizeTaskRequest) (bool, error) {
	if !req.Status.IsTerminal() {
		return false, fmt.Errorf("%w: target status %q is not terminal", domain.ErrInvalidConfig, req.Status)
	}
	if req.ResultJSON == "" {
		req.ResultJSON = "{}"
	}
	if req.Usage.CreatedAt.IsZero() {
		req.Usage.CreatedAt = time.Now().UTC()
	}
	pending := pendingUsage{Record: req.Usage, ReplayUsage: req.Usage.ReplayUsage, Release: req.ReleaseHold, Cost: req.SupplierCost}
	pendingRaw, err := json.Marshal(pending)
	if err != nil {
		return false, err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()

	var curStatus, reqID, webhookURL string
	err = tx.QueryRowContext(ctx, s.rebind(`
		SELECT status, request_id, webhook_url FROM async_tasks WHERE id = ?
	`), strings.TrimSpace(req.TaskID)).Scan(&curStatus, &reqID, &webhookURL)
	if err == sql.ErrNoRows {
		return false, domain.ErrNotFound
	}
	if err != nil {
		return false, err
	}
	if !domain.AllowedTaskTransition(domain.AsyncTaskStatus(curStatus), req.Status) {
		return false, nil
	}

	now := req.Now.UTC()
	if now.IsZero() {
		now = time.Now().UTC()
	}
	nowVal := s.nowParam(now)
	res, err := tx.ExecContext(ctx, s.rebind(`
		UPDATE async_tasks
		SET status = ?, result_json = ?, error_code = ?, error_message = ?,
		    lease_until = NULL, completed_at = ?, updated_at = ?
        WHERE id = ? AND status = ? AND (? OR lease_until=?)
        AND (? OR timeout_at>?)
    `), string(req.Status), req.ResultJSON, req.ErrorCode, req.ErrorMessage, nowVal, nowVal, req.TaskID, curStatus,
		req.ExpectedLease == nil, s.nullableTimeParam(req.ExpectedLease), req.Status != domain.TaskCompleted || req.ExpectedLease == nil, nowVal)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return false, nil
	}

	// Freeze pending_usage_json inside the SAME tx as terminal task state so crashes still recover exact billing.
	if _, err := tx.ExecContext(ctx, s.rebind(`
		UPDATE holds SET pending_usage_json = ?, updated_at = ?
		WHERE request_id = ? AND status = 'held' AND pending_usage_json IS NULL
	`), string(pendingRaw), nowVal, reqID); err != nil {
		return false, err
	}

	// Transactional Outbox for customer webhook delivery when configured.
	if strings.TrimSpace(webhookURL) != "" && strings.TrimSpace(req.WebhookPayload) != "" {
		if _, err := tx.ExecContext(ctx, s.rebind(`
			INSERT INTO task_webhook_deliveries (
				event_id, task_id, url, payload_json, status, attempts, next_retry_at,
				last_http_status, last_error, created_at, updated_at
			) VALUES (?, ?, ?, ?, 'pending', 0, ?, 0, '', ?, ?)
		`), newID("evt"), req.TaskID, webhookURL, req.WebhookPayload, nowVal, nowVal, nowVal); err != nil {
			return false, classifyDBErr(err)
		}
	}

	if err := tx.Commit(); err != nil {
		return false, err
	}

	// Immediately apply frozen settlement/release (RecoverUsage also retries if this call fails).
	if err := s.applyPending(ctx, pending); err != nil {
		return true, err
	}
	return true, nil
}

// GetHoldRetailSnapshot loads the pinned retail pricing book snapshot saved at admission time.
func (s *Store) GetHoldRetailSnapshot(ctx context.Context, requestID string) (string, error) {
	var raw string
	err := s.db.QueryRowContext(ctx, s.rebind(`
		SELECT COALESCE(retail_snapshot_json, '{}') FROM holds WHERE request_id = ?
	`), strings.TrimSpace(requestID)).Scan(&raw)
	if err == sql.ErrNoRows {
		return "", domain.ErrNotFound
	}
	return raw, err
}

// GetPendingSupplierAttempt loads the pinned procurement cost snapshot for a task's request_id.
func (s *Store) GetPendingSupplierAttempt(ctx context.Context, requestID string) (domain.SupplierAttempt, error) {
	var (
		a       domain.SupplierAttempt
		cur, fx sql.NullString
		ratePPM sql.NullInt64
	)
	err := s.db.QueryRowContext(ctx, s.rebind(`
		SELECT request_id, attempt, route_id, provider_id, cost_revision, cost_snapshot_json, currency, fx_id, rate_ppm
		FROM supplier_attempts WHERE request_id = ? AND status = 'pending' ORDER BY attempt DESC LIMIT 1
	`), strings.TrimSpace(requestID)).Scan(
		&a.RequestID, &a.Attempt, &a.RouteID, &a.ProviderID, &a.Revision, &a.Snapshot, &cur, &fx, &ratePPM,
	)
	if err == sql.ErrNoRows {
		return domain.SupplierAttempt{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.SupplierAttempt{}, err
	}
	if cur.Valid {
		a.Currency = domain.Currency(cur.String)
	}
	if fx.Valid {
		a.FXID = fx.String
	}
	if ratePPM.Valid {
		a.RatePPM = ratePPM.Int64
	}
	return a, nil
}

func (s *Store) scanAsyncTask(sc rowScanner, includeSecret bool) (domain.AsyncTask, error) {
	var (
		t                        domain.AsyncTask
		modality, status, secEnc string
		np, lu, ta, ca, ua, comp any
	)
	err := sc.Scan(
		&t.ID, &t.RequestID, &t.UserID, &t.APIKeyID, &t.ModelID, &t.ProviderID, &t.RouteID, &t.PluginID,
		&modality, &t.Endpoint, &status, &t.RequestJSON, &t.UpstreamTaskID, &t.ResultJSON,
		&t.ErrorCode, &t.ErrorMessage, &t.WebhookURL, &secEnc,
		&t.PollAttempts, &np, &lu, &ta, &ca, &ua, &comp,
	)
	if err == sql.ErrNoRows {
		return domain.AsyncTask{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.AsyncTask{}, err
	}
	t.Modality = domain.Modality(modality)
	t.Status = domain.AsyncTaskStatus(status)
	t.HasWebhookSecret = secEnc != ""
	if includeSecret && secEnc != "" {
		plain, err := s.decryptSecret(secEnc)
		if err != nil {
			return domain.AsyncTask{}, err
		}
		t.WebhookSecret = plain
	}
	t.NextPollAt = parseNullableSQLTime(np)
	t.LeaseUntil = parseNullableSQLTime(lu)
	t.TimeoutAt = parseSQLTime(ta)
	t.CreatedAt = parseSQLTime(ca)
	t.UpdatedAt = parseSQLTime(ua)
	t.CompletedAt = parseNullableSQLTime(comp)
	return t, nil
}
