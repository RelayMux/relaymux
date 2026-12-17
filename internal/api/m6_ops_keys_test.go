package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestM6KeyStatusPortalPauseEditResumeAuthAndRevoked(t *testing.T) {
	ctx := t.Context()
	srv, st := openM6APITestServer(t)
	owner, ownerTok, ownerCSRF := m6APIUser(t, srv, "m6-owner@example.test", domain.RoleUser)
	_, otherTok, otherCSRF := m6APIUser(t, srv, "m6-other@example.test", domain.RoleUser)
	key, rawKey := m6APIKey(t, srv, owner.ID, "m6-key")
	if got := m6APIDataUsageStatus(t, srv, rawKey); got != http.StatusOK {
		t.Fatalf("active key data-plane auth status=%d, want 200", got)
	}
	minted := m6APICall(t, srv, http.MethodPost, "/api/v1/portal/keys", `{"name":"m6-minted","allowed_models":["*"]}`, ownerTok, ownerCSRF, http.StatusCreated)
	if got := minted.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("portal key creation Cache-Control = %q, want no-store", got)
	}
	if !strings.Contains(minted.Body.String(), `"secret":"sk-rm-`) {
		t.Fatalf("portal key creation response missing secret: %s", minted.Body.String())
	}

	// CSRF is mandatory on the mutation.
	m6APICall(t, srv, http.MethodPut, "/api/v1/portal/keys/"+key.ID+"/status", `{"status":"disabled"}`, ownerTok, "", http.StatusForbidden)
	if got, err := st.GetAPIKeyByID(ctx, key.ID); err != nil || got.Status != domain.APIKeyStatusActive {
		t.Fatalf("key changed without CSRF: %+v err=%v", got, err)
	}

	// Only active|disabled payloads are accepted.
	for _, body := range []string{`{"status":"revoked"}`, `{"status":"bogus"}`, `{"status":""}`, `{"status":"active","extra":1}`, `not-json`} {
		m6APICall(t, srv, http.MethodPut, "/api/v1/portal/keys/"+key.ID+"/status", body, ownerTok, ownerCSRF, http.StatusBadRequest)
	}

	rec := m6APICall(t, srv, http.MethodPut, "/api/v1/portal/keys/"+key.ID+"/status", `{"status":"disabled"}`, ownerTok, ownerCSRF, http.StatusOK)
	var statusPayload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &statusPayload); err != nil {
		t.Fatalf("decode status payload: %v body=%s", err, rec.Body.String())
	}
	if len(statusPayload) != 2 || statusPayload["id"] != key.ID || statusPayload["status"] != domain.APIKeyStatusDisabled {
		t.Fatalf("status payload = %s, want exactly {id,status}", rec.Body.String())
	}
	if raw := rec.Body.String(); strings.Contains(raw, "key_hash") || strings.Contains(raw, "key_prefix") || strings.Contains(raw, rawKey) {
		t.Fatalf("status payload leaked key material: %s", raw)
	}
	if got := m6APIDataUsageStatus(t, srv, rawKey); got != http.StatusUnauthorized {
		t.Fatalf("disabled key data-plane auth status=%d, want 401", got)
	}

	// Paused keys remain editable and stay disabled.
	editRec := m6APICall(t, srv, http.MethodPut, "/api/v1/portal/keys/"+key.ID,
		`{"name":"edited-paused","allowed_models":["*"],"rpm_limit":7}`, ownerTok, ownerCSRF, http.StatusOK)
	var edited domain.APIKey
	if err := json.Unmarshal(editRec.Body.Bytes(), &edited); err != nil {
		t.Fatalf("decode edited key: %v", err)
	}
	if edited.Name != "edited-paused" || edited.Status != domain.APIKeyStatusDisabled || edited.RPMLimit == nil || *edited.RPMLimit != 7 {
		t.Fatalf("edited paused key mismatch: %+v", edited)
	}
	if got := m6APIDataUsageStatus(t, srv, rawKey); got != http.StatusUnauthorized {
		t.Fatalf("edited paused key data-plane auth status=%d, want 401", got)
	}

	// Another portal user cannot transition or edit this key.
	m6APICall(t, srv, http.MethodPut, "/api/v1/portal/keys/"+key.ID+"/status", `{"status":"active"}`, otherTok, otherCSRF, http.StatusNotFound)
	m6APICall(t, srv, http.MethodPut, "/api/v1/portal/keys/"+key.ID, `{"name":"hijack","allowed_models":["*"]}`, otherTok, otherCSRF, http.StatusNotFound)
	check, err := st.GetAPIKeyByID(ctx, key.ID)
	if err != nil || check.Status != domain.APIKeyStatusDisabled || check.Name != "edited-paused" {
		t.Fatalf("other user mutated key: %+v err=%v", check, err)
	}

	// Resume restores data-plane authentication.
	rec = m6APICall(t, srv, http.MethodPut, "/api/v1/portal/keys/"+key.ID+"/status", `{"status":"active"}`, ownerTok, ownerCSRF, http.StatusOK)
	statusPayload = nil
	if err := json.Unmarshal(rec.Body.Bytes(), &statusPayload); err != nil || len(statusPayload) != 2 || statusPayload["status"] != domain.APIKeyStatusActive {
		t.Fatalf("resume payload = %s err=%v", rec.Body.String(), err)
	}
	if got := m6APIDataUsageStatus(t, srv, rawKey); got != http.StatusOK {
		t.Fatalf("resumed key data-plane auth status=%d, want 200", got)
	}

	// Revoked is terminal: transitions return 409, edits and data-plane auth fail.
	m6APICall(t, srv, http.MethodDelete, "/api/v1/portal/keys/"+key.ID, "", ownerTok, ownerCSRF, http.StatusOK)
	if got := m6APIDataUsageStatus(t, srv, rawKey); got != http.StatusUnauthorized {
		t.Fatalf("revoked key data-plane auth status=%d, want 401", got)
	}
	for _, target := range []string{domain.APIKeyStatusActive, domain.APIKeyStatusDisabled} {
		m6APICall(t, srv, http.MethodPut, "/api/v1/portal/keys/"+key.ID+"/status",
			`{"status":"`+target+`"}`, ownerTok, ownerCSRF, http.StatusConflict)
	}
	m6APICall(t, srv, http.MethodPut, "/api/v1/portal/keys/"+key.ID,
		`{"name":"after-revoke","allowed_models":["*"]}`, ownerTok, ownerCSRF, http.StatusNotFound)
	final, err := st.GetAPIKeyByID(ctx, key.ID)
	if err != nil || final.Status != domain.APIKeyStatusRevoked || final.Name != "edited-paused" {
		t.Fatalf("final revoked key mismatch: %+v err=%v", final, err)
	}
}

func TestM6KeyStatusAdminAuditCSRFAndRevoked(t *testing.T) {
	ctx := t.Context()
	srv, st := openM6APITestServer(t)
	admin, adminTok, adminCSRF := m6APIUser(t, srv, "m6-admin@example.test", domain.RoleAdmin)
	customer, customerTok, customerCSRF := m6APIUser(t, srv, "m6-customer@example.test", domain.RoleUser)
	key, rawKey := m6APIKey(t, srv, customer.ID, "admin-status-key")
	path := "/api/v1/admin/keys/" + key.ID + "/status"

	// Role, session, and CSRF enforcement.
	m6APICall(t, srv, http.MethodPut, path, `{"status":"disabled"}`, customerTok, customerCSRF, http.StatusForbidden)
	m6APICall(t, srv, http.MethodPut, path, `{"status":"disabled"}`, "", "", http.StatusUnauthorized)
	m6APICall(t, srv, http.MethodPut, path, `{"status":"disabled"}`, adminTok, "", http.StatusForbidden)
	if got, err := st.GetAPIKeyByID(ctx, key.ID); err != nil || got.Status != domain.APIKeyStatusActive {
		t.Fatalf("key changed before authorized mutation: %+v err=%v", got, err)
	}
	m6APICall(t, srv, http.MethodPut, path, `{"status":"revoked"}`, adminTok, adminCSRF, http.StatusBadRequest)
	m6APICall(t, srv, http.MethodPut, "/api/v1/admin/keys/key_missing_m6/status", `{"status":"disabled"}`, adminTok, adminCSRF, http.StatusNotFound)

	// Admin pause audits atomically and disables real data-plane auth.
	rec := m6APICall(t, srv, http.MethodPut, path, `{"status":"disabled"}`, adminTok, adminCSRF, http.StatusOK)
	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode admin status: %v", err)
	}
	if len(payload) != 2 || payload["id"] != key.ID || payload["status"] != domain.APIKeyStatusDisabled {
		t.Fatalf("admin status payload = %s", rec.Body.String())
	}
	if raw := rec.Body.String(); strings.Contains(raw, "key_hash") || strings.Contains(raw, "key_prefix") || strings.Contains(raw, rawKey) {
		t.Fatalf("admin status payload leaked key material: %s", raw)
	}
	if got := m6APIDataUsageStatus(t, srv, rawKey); got != http.StatusUnauthorized {
		t.Fatalf("admin-disabled key data-plane auth status=%d, want 401", got)
	}
	logs, total, err := st.ListAuditLogsFiltered(ctx, domain.AuditLogFilter{Action: "api_key.status.update", Limit: 10})
	if err != nil || total != 1 || len(logs) != 1 {
		t.Fatalf("admin key audit total=%d logs=%+v err=%v", total, logs, err)
	}
	if logs[0].ActorID != admin.ID || logs[0].Target != key.ID {
		t.Fatalf("admin key audit actor/target mismatch: %+v", logs[0])
	}
	var detail map[string]any
	if err := json.Unmarshal(logs[0].Detail, &detail); err != nil ||
		detail["status"] != domain.APIKeyStatusDisabled || detail["previous_status"] != domain.APIKeyStatusActive {
		t.Fatalf("admin key audit detail = %s err=%v", logs[0].Detail, err)
	}

	// Resume restores data-plane auth and appends a second audit row.
	m6APICall(t, srv, http.MethodPut, path, `{"status":"active"}`, adminTok, adminCSRF, http.StatusOK)
	if got := m6APIDataUsageStatus(t, srv, rawKey); got != http.StatusOK {
		t.Fatalf("admin-resumed key data-plane auth status=%d, want 200", got)
	}
	logs, total, err = st.ListAuditLogsFiltered(ctx, domain.AuditLogFilter{Action: "api_key.status.update", Limit: 10})
	if err != nil || total != 2 || len(logs) != 2 {
		t.Fatalf("admin key audits after resume total=%d err=%v", total, err)
	}

	// Audit insert failure rolls back the status update at the API boundary too.
	if _, err := st.SQLDB().ExecContext(ctx, `CREATE TRIGGER m6_fail_api_key_audit BEFORE INSERT ON admin_audit_logs BEGIN SELECT RAISE(ABORT, 'forced audit failure'); END;`); err != nil {
		t.Fatalf("create audit failure trigger: %v", err)
	}
	m6APICall(t, srv, http.MethodPut, path, `{"status":"disabled"}`, adminTok, adminCSRF, http.StatusInternalServerError)
	afterFail, err := st.GetAPIKeyByID(ctx, key.ID)
	if err != nil || afterFail.Status != domain.APIKeyStatusActive {
		t.Fatalf("status after audit failure = %+v err=%v, want active", afterFail, err)
	}
	if _, total, err = st.ListAuditLogsFiltered(ctx, domain.AuditLogFilter{Action: "api_key.status.update", Limit: 10}); err != nil || total != 2 {
		t.Fatalf("audit rows after failed admin update total=%d err=%v, want 2", total, err)
	}
	if _, err := st.SQLDB().ExecContext(ctx, `DROP TRIGGER m6_fail_api_key_audit;`); err != nil {
		t.Fatalf("drop audit failure trigger: %v", err)
	}

	// Revoke via admin API then ensure revoked is terminal and unaudited on 409.
	m6APICall(t, srv, http.MethodDelete, "/api/v1/admin/keys/"+key.ID, "", adminTok, adminCSRF, http.StatusOK)
	for _, target := range []string{domain.APIKeyStatusActive, domain.APIKeyStatusDisabled} {
		m6APICall(t, srv, http.MethodPut, path, `{"status":"`+target+`"}`, adminTok, adminCSRF, http.StatusConflict)
	}
	final, err := st.GetAPIKeyByID(ctx, key.ID)
	if err != nil || final.Status != domain.APIKeyStatusRevoked {
		t.Fatalf("final admin-revoked key = %+v err=%v", final, err)
	}
	if got := m6APIDataUsageStatus(t, srv, rawKey); got != http.StatusUnauthorized {
		t.Fatalf("admin-revoked key data-plane auth status=%d, want 401", got)
	}
	if _, total, err = st.ListAuditLogsFiltered(ctx, domain.AuditLogFilter{Action: "api_key.status.update", Limit: 10}); err != nil || total != 2 {
		t.Fatalf("conflict transitions wrote audit rows: total=%d err=%v", total, err)
	}
}
