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
	if final.Copyable {
		t.Fatalf("revoked key must not remain copyable")
	}
	m6APICall(t, srv, http.MethodGet, "/api/v1/portal/keys/"+key.ID+"/secret", "", ownerTok, "", http.StatusConflict)
}

func TestPortalKeySecretCopyOwnershipAndNoLeak(t *testing.T) {
	ctx := t.Context()
	srv, st := openM6APITestServer(t)
	owner, ownerTok, ownerCSRF := m6APIUser(t, srv, "secret-owner@example.test", domain.RoleUser)
	_, otherTok, _ := m6APIUser(t, srv, "secret-other@example.test", domain.RoleUser)

	mintedRec := m6APICall(t, srv, http.MethodPost, "/api/v1/portal/keys", `{"name":"copyable-key","allowed_models":["*"]}`, ownerTok, ownerCSRF, http.StatusCreated)
	var minted struct {
		Secret string        `json:"secret"`
		Key    domain.APIKey `json:"key"`
	}
	if err := json.Unmarshal(mintedRec.Body.Bytes(), &minted); err != nil {
		t.Fatalf("decode minted key: %v", err)
	}
	if minted.Secret == "" || !minted.Key.Copyable {
		t.Fatalf("expected newly minted key to be copyable: %+v", minted)
	}

	// List endpoint must never leak raw secret or ciphertext.
	listRec := m6APICall(t, srv, http.MethodGet, "/api/v1/portal/keys", "", ownerTok, "", http.StatusOK)
	if strings.Contains(listRec.Body.String(), minted.Secret) || strings.Contains(listRec.Body.String(), "key_ciphertext") {
		t.Fatalf("portal keys list leaked raw secret or ciphertext: %s", listRec.Body.String())
	}

	// Owner can retrieve exact raw secret with Cache-Control: no-store.
	secRec := m6APICall(t, srv, http.MethodGet, "/api/v1/portal/keys/"+minted.Key.ID+"/secret", "", ownerTok, "", http.StatusOK)
	if cc := secRec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("secret Cache-Control = %q, want no-store", cc)
	}
	var secPayload map[string]string
	if err := json.Unmarshal(secRec.Body.Bytes(), &secPayload); err != nil || secPayload["secret"] != minted.Secret || secPayload["id"] != minted.Key.ID {
		t.Fatalf("secret payload mismatch: got=%s want=%s err=%v", secRec.Body.String(), minted.Secret, err)
	}

	// Other user and anonymous requests are denied.
	m6APICall(t, srv, http.MethodGet, "/api/v1/portal/keys/"+minted.Key.ID+"/secret", "", otherTok, "", http.StatusNotFound)
	m6APICall(t, srv, http.MethodGet, "/api/v1/portal/keys/"+minted.Key.ID+"/secret", "", "", "", http.StatusUnauthorized)

	// Legacy keys without ciphertext report copyable=false and return 404 on /secret.
	legacy, err := st.CreateAPIKey(ctx, domain.APIKey{
		UserID:        owner.ID,
		Name:          "legacy-no-ciphertext",
		KeyPrefix:     "sk-rm-legacy",
		KeyHash:       "legacy-hash-unique-001",
		AllowedModels: []string{"*"},
		Status:        domain.APIKeyStatusActive,
	})
	if err != nil {
		t.Fatalf("create legacy key: %v", err)
	}
	if legacy.Copyable {
		t.Fatalf("legacy key without RawSecret must not be copyable")
	}
	m6APICall(t, srv, http.MethodGet, "/api/v1/portal/keys/"+legacy.ID+"/secret", "", ownerTok, "", http.StatusNotFound)

	// Revoking wipes ciphertext and blocks future secret retrieval.
	m6APICall(t, srv, http.MethodDelete, "/api/v1/portal/keys/"+minted.Key.ID, "", ownerTok, ownerCSRF, http.StatusOK)
	m6APICall(t, srv, http.MethodGet, "/api/v1/portal/keys/"+minted.Key.ID+"/secret", "", ownerTok, "", http.StatusConflict)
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

func TestM6KeyAllowlistCreateAndEdit(t *testing.T) {
	srv, st := openM6APITestServer(t)
	admin, adminTok, adminCSRF := m6APIUser(t, srv, "allowlist-admin@example.test", domain.RoleAdmin)
	owner, ownerTok, ownerCSRF := m6APIUser(t, srv, "allowlist-owner@example.test", domain.RoleUser)
	const portal = "/api/v1/portal/keys"
	const adminKeys = "/api/v1/admin/keys"
	invalid := `{"name":"fixture","allowed_ips":["192.0.2.1:80"]}`
	m6APICall(t, srv, http.MethodPost, portal, invalid, ownerTok, ownerCSRF, 400)
	adminInvalid := `{"user_id":"` + owner.ID + `","allowed_ips":["fe80::1%eth0"]}`
	m6APICall(t, srv, http.MethodPost, adminKeys, adminInvalid, adminTok, adminCSRF, 400)
	created := m6APICall(t, srv, http.MethodPost, portal, `{"name":"fixture","allowed_ips":["::ffff:192.0.2.5/120"]}`, ownerTok, ownerCSRF, 201)
	var payload struct {
		Key domain.APIKey `json:"key"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &payload); err != nil || len(payload.Key.AllowedIPs) != 1 || payload.Key.AllowedIPs[0] != "192.0.2.0/24" {
		t.Fatalf("portal create did not normalize allowlist: %v", err)
	}
	adminPath, portalPath := adminKeys+"/"+payload.Key.ID, portal+"/"+payload.Key.ID
	edit := `{"name":"edited","allowed_models":["fixture"],"allowed_ips":["2001:db8::5/64"],"rpm_limit":4,"max_concurrency":2,"budget_micro":1200,"expires_at":"2099-01-01T00:00:00Z"}`
	m6APICall(t, srv, http.MethodPut, adminPath, edit, ownerTok, ownerCSRF, 403)
	m6APICall(t, srv, http.MethodPut, adminPath, edit, "", "", 401)
	m6APICall(t, srv, http.MethodPut, adminPath, edit, adminTok, "", 403)
	m6APICall(t, srv, http.MethodPut, adminPath, invalid, adminTok, adminCSRF, 400)
	m6APICall(t, srv, http.MethodPut, portalPath, invalid, ownerTok, ownerCSRF, 400)
	updated := m6APICall(t, srv, http.MethodPut, adminPath, edit, adminTok, adminCSRF, 200)
	var key domain.APIKey
	if err := json.Unmarshal(updated.Body.Bytes(), &key); err != nil || key.Name != "edited" || len(key.AllowedIPs) != 1 || key.AllowedIPs[0] != "2001:db8::/64" ||
		len(key.AllowedModels) != 1 || key.AllowedModels[0] != "fixture" || key.RPMLimit == nil || *key.RPMLimit != 4 ||
		key.MaxConcurrency == nil || *key.MaxConcurrency != 2 || key.BudgetMicro == nil || *key.BudgetMicro != 1200 || key.ExpiresAt == nil || key.ExpiresAt.Year() != 2099 {
		t.Fatalf("admin update did not apply all fields: %v", err)
	}
	logs, total, err := st.ListAuditLogsFiltered(t.Context(), domain.AuditLogFilter{Action: "api_key.update", Limit: 10})
	if err != nil || total != 1 || len(logs) != 1 || logs[0].ActorID != admin.ID || logs[0].Target != key.ID {
		t.Fatalf("admin update did not audit exactly once: %v", err)
	}
	for _, route := range []struct{ path, token, csrf string }{{adminPath, adminTok, adminCSRF}, {portalPath, ownerTok, ownerCSRF}} {
		kept := m6APICall(t, srv, http.MethodPut, route.path, `{"name":"omitted"}`, route.token, route.csrf, 200)
		if !strings.Contains(kept.Body.String(), `"allowed_ips":["2001:db8::/64"]`) {
			t.Fatal("omitting allowed_ips changed the stored restriction")
		}
	}
	cleared := m6APICall(t, srv, http.MethodPut, portalPath, `{"name":"cleared","allowed_ips":[]}`, ownerTok, ownerCSRF, 200)
	if !strings.Contains(cleared.Body.String(), `"allowed_ips":[]`) {
		t.Fatal("explicit empty allowlist did not clear the restriction")
	}
	m6APICall(t, srv, http.MethodDelete, adminPath, "", adminTok, adminCSRF, 200)
	m6APICall(t, srv, http.MethodPut, adminPath, edit, adminTok, adminCSRF, 409)
}
