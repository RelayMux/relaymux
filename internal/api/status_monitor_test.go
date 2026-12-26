package api

import (
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

func TestStatusFallbackUsesOnlySiteSnapshot(t *testing.T) {
	dir := t.TempDir()
	at := time.Now().UTC().Unix()
	if err := saveStatusCache(dir, "tenant.example.test", domain.StatusSnapshot{Version: 1, CheckedAt: at,
		Summary: domain.StatusNormal, Components: []domain.StatusComponent{{Name: "Tenant model", State: domain.StatusNormal}}}); err != nil {
		t.Fatal(err)
	}
	handler := StatusFallback(dir, "tenant.example.test")
	page := httptest.NewRecorder()
	handler.ServeHTTP(page, httptest.NewRequest("GET", "/status", nil))
	if page.Code != 200 || !strings.Contains(page.Body.String(), "out of date") || !strings.Contains(page.Body.String(), "Tenant model") {
		t.Fatalf("fallback HTML: %s", page.Body.String())
	}
	resp := httptest.NewRecorder()
	handler.ServeHTTP(resp, httptest.NewRequest("GET", "/api/v1/public/status/v1", nil))
	var snap domain.StatusSnapshot
	if err := json.Unmarshal(resp.Body.Bytes(), &snap); err != nil || snap.CheckedAt != at || !snap.Stale || snap.Summary != domain.StatusUnknown {
		t.Fatalf("fallback is not marked stale: %+v, %v", snap, err)
	}
	isolated := httptest.NewRecorder()
	StatusFallback(dir, "other.example.test").ServeHTTP(isolated, httptest.NewRequest("GET", "/api/v1/public/status/v1", nil))
	if strings.Contains(isolated.Body.String(), "Tenant model") {
		t.Fatalf("cache leaked across sites: %s", isolated.Body.String())
	}
}

func TestStatusLowSampleObservationAndGroupPropagation(t *testing.T) {
	clean := inferenceStatus("model:a", "A", "llm", []store.StatusSample{{ModelID: "a", Modality: domain.ModalityLLM}}, nil)
	if clean.State != domain.StatusUnknown || !clean.Observation.HasCleanSuccess || clean.Observation.HasFailure {
		t.Fatalf("expected clean low-sample observation: %+v", clean)
	}
	failed := inferenceStatus("model:b", "B", "llm", []store.StatusSample{{ModelID: "b", Modality: domain.ModalityLLM, Failed: true}}, nil)
	if failed.State != domain.StatusUnknown || !failed.Observation.HasFailure || failed.Observation.HasCleanSuccess {
		t.Fatalf("expected failing low-sample observation: %+v", failed)
	}
	empty := inferenceStatus("model:c", "C", "llm", nil, nil)
	if empty.State != domain.StatusUnknown || empty.Observation.HasFailure || empty.Observation.HasCleanSuccess {
		t.Fatalf("expected zero-traffic observation: %+v", empty)
	}

	models := []domain.PublicModelStatus{{ID: "a", Modality: domain.ModalityLLM}, {ID: "b", Modality: domain.ModalityLLM}}
	samples := []store.StatusSample{
		{ModelID: "a", Modality: domain.ModalityLLM, Failed: false},
		{ModelID: "b", Modality: domain.ModalityLLM, Failed: true},
	}
	components := statusComponents(nil, models, samples, nil)
	group := components[2]
	if group.ID != "group:llm" || group.State != domain.StatusUnknown || !group.Observation.HasFailure || group.Observation.HasCleanSuccess {
		t.Fatalf("expected group to propagate child low-sample failure: %+v", group)
	}
}

func TestStatusAdminIncidentsAPI(t *testing.T) {
	cacheDir := t.TempDir()
	srv, st := openM1TestServer(t)
	srv.statusCache = cacheDir
	ctx := t.Context()

	adminPass := rand.Text() + "1z!"
	adminUser, err := srv.AuthService().CreateUser(ctx, "status-admin@example.test", adminPass, domain.RoleAdmin, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, adminTok, adminSess, err := srv.AuthService().Login(ctx, adminUser.Email, adminPass, "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	userPass := rand.Text() + "1z!"
	normalUser, err := srv.AuthService().CreateUser(ctx, "status-user@example.test", userPass, domain.RoleUser, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, userTok, userSess, err := srv.AuthService().Login(ctx, normalUser.Email, userPass, "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}

	site := "status-a.example.test"
	otherSite := "status-b.example.test"
	now := time.Now().UTC().Truncate(time.Minute)
	for _, m := range []time.Time{now.Add(-2 * time.Minute), now.Add(-time.Minute)} {
		if _, err := st.SaveStatusMinute(ctx, site, m, []domain.StatusComponent{
			{ID: "gateway", Group: "platform", State: domain.StatusNormal},
			{ID: "model:stuck", Name: "Stuck", Group: "audio", State: domain.StatusDegraded},
		}); err != nil {
			t.Fatal(err)
		}
	}
	snapA, err := st.StatusSnapshot(ctx, site)
	if err != nil || len(snapA.Incidents) != 1 {
		t.Fatalf("expected seeded incident: %+v err=%v", snapA, err)
	}
	incID := snapA.Incidents[0].ID
	if err := saveStatusCache(cacheDir, site, snapA); err != nil {
		t.Fatal(err)
	}
	if err := saveStatusCache(cacheDir, otherSite, domain.StatusSnapshot{Version: 1, CheckedAt: now.Unix(), Summary: domain.StatusNormal}); err != nil {
		t.Fatal(err)
	}

	call := func(method, target, tok, csrf string, want int) string {
		t.Helper()
		req := httptest.NewRequest(method, target, nil)
		if tok != "" {
			req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: tok})
		}
		if csrf != "" {
			req.Header.Set(auth.CSRFHeaderName, csrf)
		}
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s status=%d want=%d body=%s", method, target, w.Code, want, w.Body.String())
		}
		return w.Body.String()
	}

	// Auth, RBAC, and CSRF enforcement.
	call(http.MethodGet, "/api/v1/admin/status/incidents", "", "", http.StatusUnauthorized)
	call(http.MethodGet, "/api/v1/admin/status/incidents", userTok, userSess.CSRFToken, http.StatusForbidden)
	call(http.MethodPost, "/api/v1/admin/status/incidents/"+incID+"/resolve", "", "", http.StatusUnauthorized)
	call(http.MethodPost, "/api/v1/admin/status/incidents/"+incID+"/resolve", userTok, userSess.CSRFToken, http.StatusForbidden)
	call(http.MethodPost, "/api/v1/admin/status/incidents/"+incID+"/resolve", adminTok, "", http.StatusForbidden)

	// Invalid open_only query and 404.
	call(http.MethodGet, "/api/v1/admin/status/incidents?open_only=maybe", adminTok, "", http.StatusBadRequest)
	call(http.MethodPost, "/api/v1/admin/status/incidents/does-not-exist/resolve", adminTok, adminSess.CSRFToken, http.StatusNotFound)

	// List open incidents.
	var listResp struct {
		Incidents []store.AdminStatusIncident `json:"incidents"`
	}
	if err := json.Unmarshal([]byte(call(http.MethodGet, "/api/v1/admin/status/incidents?site="+site+"&open_only=true", adminTok, "", http.StatusOK)), &listResp); err != nil {
		t.Fatal(err)
	}
	if len(listResp.Incidents) != 1 || listResp.Incidents[0].ID != incID {
		t.Fatalf("unexpected list response: %+v", listResp)
	}

	// Resolve incident: updates snapshot, invalidates only affected site cache, writes audit log.
	var resolved store.AdminStatusIncident
	if err := json.Unmarshal([]byte(call(http.MethodPost, "/api/v1/admin/status/incidents/"+incID+"/resolve", adminTok, adminSess.CSRFToken, http.StatusOK)), &resolved); err != nil {
		t.Fatal(err)
	}
	if resolved.ID != incID || resolved.EndsAt == 0 {
		t.Fatalf("unexpected resolved incident: %+v", resolved)
	}
	if _, err := os.Stat(statusCachePath(cacheDir, site)); !os.IsNotExist(err) {
		t.Fatalf("expected affected site cache invalidated, stat err=%v", err)
	}
	if _, err := os.Stat(statusCachePath(cacheDir, otherSite)); err != nil {
		t.Fatalf("expected unrelated site cache preserved, stat err=%v", err)
	}

	// Double resolve returns 409 Conflict.
	call(http.MethodPost, "/api/v1/admin/status/incidents/"+incID+"/resolve", adminTok, adminSess.CSRFToken, http.StatusConflict)

	// Verify audit log recorded.
	logs, err := st.ListAuditLogs(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	foundAudit := false
	for _, entry := range logs {
		if entry.Action == "status.resolve_incident" && entry.Target == incID {
			foundAudit = true
			break
		}
	}
	if !foundAudit {
		t.Fatalf("missing status.resolve_incident audit log in %+v", logs)
	}
}

func TestStatusTimelineETagAndInMemoryCache(t *testing.T) {
	srv, st := openM1TestServer(t)
	ctx := t.Context()

	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	srv.statusMem.now = func() time.Time { return now }

	site := domain.DefaultBrandHost
	model, err := st.UpsertModel(ctx, domain.Model{
		ID: "cached-model", DisplayName: "Cached model", Modality: domain.ModalityLLM,
		AccessMode: domain.AccessPublic, BillingMode: domain.BillingPerCall, FixedMicro: 1,
		VisibleInStorefront: true, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Seed degraded incident over two minutes and populate memory cache via gatherStatus/save.
	saveMinute := func(at time.Time, comps []domain.StatusComponent) {
		t.Helper()
		genBefore := st.StatusGeneration()
		saved, snap, err := st.SaveStatusMinuteSnapshot(ctx, site, at, comps)
		if err != nil || !saved {
			t.Fatalf("save minute %s: saved=%t err=%v", at, saved, err)
		}
		if _, _, _, err := srv.statusMem.set(site, snap, now, genBefore+1); err != nil {
			t.Fatal(err)
		}
	}
	saveMinute(now.Add(-time.Minute), []domain.StatusComponent{
		{ID: "gateway", Group: "platform", State: domain.StatusNormal},
		{ID: "model:" + model.ID, Name: model.DisplayName, Group: "llm", State: domain.StatusDegraded},
	})
	saveMinute(now, []domain.StatusComponent{
		{ID: "gateway", Group: "platform", State: domain.StatusNormal},
		{ID: "model:" + model.ID, Name: model.DisplayName, Group: "llm", State: domain.StatusDegraded},
	})

	getTimeline := func(ifNoneMatch string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/public/status/v1", nil)
		req.Host = site
		if ifNoneMatch != "" {
			req.Header.Set("If-None-Match", ifNoneMatch)
		}
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		return w
	}

	first := getTimeline("")
	if first.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", first.Code, first.Body.String())
	}
	etag1 := first.Header().Get("ETag")
	if etag1 == "" {
		t.Fatal("missing ETag header")
	}
	if cc := first.Header().Get("Cache-Control"); cc != "private, no-cache" {
		t.Fatalf("unexpected Cache-Control: %q", cc)
	}
	if vary := first.Header().Get("Vary"); !strings.Contains(vary, "Host") {
		t.Fatalf("expected Vary to contain Host, got %q", vary)
	}

	// Matching strong, weak, list, and wildcard If-None-Match return 304 with empty body.
	for _, header := range []string{etag1, "W/" + etag1, `"other", W/` + etag1, "*"} {
		resp := getTimeline(header)
		if resp.Code != http.StatusNotModified || resp.Body.Len() != 0 {
			t.Fatalf("If-None-Match=%q: got status=%d bodyLen=%d", header, resp.Code, resp.Body.Len())
		}
	}
	if resp := getTimeline(`"stale-etag"`); resp.Code != http.StatusOK || resp.Body.Len() == 0 {
		t.Fatalf("mismatched ETag expected 200 with body, got %d len=%d", resp.Code, resp.Body.Len())
	}

	// Corrupt snapshot_json in DB without bumping statusGen to prove warm cache avoids DB/JSON read.
	if _, err := st.SQLDB().ExecContext(ctx, `UPDATE public_status_snapshots SET snapshot_json = '{corrupt' WHERE site = ?`, site); err != nil {
		t.Fatal(err)
	}
	statusReq := httptest.NewRequest(http.MethodGet, "/api/v1/public/status", nil)
	statusReq.Host = site
	statusRec := httptest.NewRecorder()
	srv.ServeHTTP(statusRec, statusReq)
	if statusRec.Code != http.StatusOK {
		t.Fatalf("/api/v1/public/status failed on warm cache: %d %s", statusRec.Code, statusRec.Body.String())
	}
	var pubStatus struct {
		ObservedStatus string    `json:"observed_status"`
		CheckedAt      time.Time `json:"checked_at"`
	}
	if err := json.Unmarshal(statusRec.Body.Bytes(), &pubStatus); err != nil {
		t.Fatal(err)
	}
	if pubStatus.ObservedStatus != domain.StatusDegraded || pubStatus.CheckedAt.Unix() != now.Unix() {
		t.Fatalf("unexpected warm public status: %+v", pubStatus)
	}
	lowerBody := strings.ToLower(statusRec.Body.String())
	for _, forbidden := range []string{"provider", "route", "upstream", "cost"} {
		if strings.Contains(lowerBody, forbidden) {
			t.Fatalf("white-label leak %q in %s", forbidden, statusRec.Body.String())
		}
	}

	// Advancing past statusMaxAge transitions ETag and summary to stale/unknown.
	// Cache a snapshot whose checkedAt is 140s ago (fresh at cache time, flips stale in 15s inside the 30s TTL window).
	origNow := now
	nearStaleAt := now.Add(-140 * time.Second).Truncate(time.Minute)
	now = nearStaleAt.Add(140 * time.Second)
	freshSnap := domain.StatusSnapshot{
		Policy: domain.StatusPolicy, Version: 1, CheckedAt: nearStaleAt.Unix(), Summary: domain.StatusDegraded,
		Components: []domain.StatusComponent{{ID: "gateway", Group: "platform", State: domain.StatusNormal}},
		Incidents:  []domain.StatusIncident{},
	}
	freshRaw, err := json.Marshal(freshSnap)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SQLDB().ExecContext(ctx, `UPDATE public_status_snapshots SET snapshot_json = ? WHERE site = ?`, string(freshRaw), site); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := srv.statusMem.set(site, freshSnap, now, st.StatusGeneration()); err != nil {
		t.Fatal(err)
	}
	beforeStale := getTimeline("")
	etagFresh := beforeStale.Header().Get("ETag")
	if beforeStale.Code != http.StatusOK || strings.Contains(beforeStale.Body.String(), `"stale":true`) {
		t.Fatalf("expected fresh snapshot before stale cutoff: %s", beforeStale.Body.String())
	}
	// Advance 15s: still within 30s statusMemCacheTTL, now past 150s statusMaxAge (tests lazy stale encode path).
	now = now.Add(15 * time.Second)
	staleResp := getTimeline(etagFresh)
	if staleResp.Code != http.StatusOK {
		t.Fatalf("expected 200 on stale transition, got %d", staleResp.Code)
	}
	etagStale := staleResp.Header().Get("ETag")
	if etagStale == "" || etagStale == etagFresh {
		t.Fatalf("expected new ETag on stale transition: old=%s new=%s", etagFresh, etagStale)
	}
	var staleSnap domain.StatusSnapshot
	if err := json.Unmarshal(staleResp.Body.Bytes(), &staleSnap); err != nil || !staleSnap.Stale || staleSnap.Summary != domain.StatusUnknown {
		t.Fatalf("expected stale unknown snapshot: %+v err=%v", staleSnap, err)
	}
	if resp := getTimeline(etagStale); resp.Code != http.StatusNotModified {
		t.Fatalf("expected 304 for matching stale ETag, got %d", resp.Code)
	}
	// /api/v1/public/status also reflects stale -> unknown in memory.
	staleStatusReq := httptest.NewRequest(http.MethodGet, "/api/v1/public/status", nil)
	staleStatusReq.Host = site
	staleStatusRec := httptest.NewRecorder()
	srv.ServeHTTP(staleStatusRec, staleStatusReq)
	if err := json.Unmarshal(staleStatusRec.Body.Bytes(), &pubStatus); err != nil {
		t.Fatal(err)
	}
	if pubStatus.ObservedStatus != domain.StatusUnknown || pubStatus.CheckedAt.Unix() != nearStaleAt.Unix() {
		t.Fatalf("expected stale public status unknown: %+v", pubStatus)
	}

	// Restore valid snapshot via a new minute -> ETag changes immediately.
	now = origNow.Add(time.Minute)
	saveMinute(now, []domain.StatusComponent{
		{ID: "gateway", Group: "platform", State: domain.StatusNormal},
		{ID: "model:" + model.ID, Name: model.DisplayName, Group: "llm", State: domain.StatusDegraded},
	})
	afterNewMin := getTimeline(etagStale)
	etag2 := afterNewMin.Header().Get("ETag")
	if afterNewMin.Code != http.StatusOK || etag2 == etagStale {
		t.Fatalf("expected new ETag after minute save: status=%d etag=%s", afterNewMin.Code, etag2)
	}

	// Resolve incident via store -> statusGen bumps -> immediate invalidation and new ETag.
	var snap2 domain.StatusSnapshot
	if err := json.Unmarshal(afterNewMin.Body.Bytes(), &snap2); err != nil || len(snap2.Incidents) != 1 {
		t.Fatalf("expected 1 open incident: %+v err=%v", snap2.Incidents, err)
	}
	if _, err := st.ResolveStatusIncident(ctx, domain.Actor{UserID: "admin"}, snap2.Incidents[0].ID, now); err != nil {
		t.Fatal(err)
	}
	afterResolve := getTimeline(etag2)
	etag3 := afterResolve.Header().Get("ETag")
	if afterResolve.Code != http.StatusOK || etag3 == etag2 {
		t.Fatalf("expected new ETag after incident resolve: status=%d etag=%s", afterResolve.Code, etag3)
	}

	// Model withdrawal via store -> statusGen bumps -> immediate invalidation and new ETag.
	model.VisibleInStorefront = false
	if _, err := st.UpsertModel(ctx, model); err != nil {
		t.Fatal(err)
	}
	afterWithdraw := getTimeline(etag3)
	etag4 := afterWithdraw.Header().Get("ETag")
	if afterWithdraw.Code != http.StatusOK || etag4 == etag3 || strings.Contains(afterWithdraw.Body.String(), model.DisplayName) {
		t.Fatalf("expected withdrawn model invalidated immediately: status=%d etag=%s body=%s", afterWithdraw.Code, etag4, afterWithdraw.Body.String())
	}

	// Multi-replica 30s TTL refresh: mutate DB directly without bumping statusGen.
	mutated := domain.StatusSnapshot{
		Policy: domain.StatusPolicy, Version: 1, CheckedAt: now.Unix(), Summary: domain.StatusMaintained,
		Components: []domain.StatusComponent{{ID: "gateway", Group: "platform", State: domain.StatusMaintained}},
		Incidents:  []domain.StatusIncident{},
	}
	rawMutated, err := json.Marshal(mutated)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SQLDB().ExecContext(ctx, `UPDATE public_status_snapshots SET snapshot_json = ? WHERE site = ?`, string(rawMutated), site); err != nil {
		t.Fatal(err)
	}
	if stillCached := getTimeline(etag4); stillCached.Code != http.StatusNotModified {
		t.Fatalf("expected cache hit within 30s TTL, got %d", stillCached.Code)
	}
	now = now.Add(statusMemCacheTTL)
	refreshed := getTimeline(etag4)
	if refreshed.Code != http.StatusOK || !strings.Contains(refreshed.Body.String(), `"status":"maintenance"`) {
		t.Fatalf("expected cache refresh after 30s TTL, got %d %s", refreshed.Code, refreshed.Body.String())
	}
}

func TestStatusBaselineTTLCache(t *testing.T) {
	srv, st := openM1TestServer(t)
	ctx := t.Context()
	site := domain.DefaultBrandHost

	model, err := st.UpsertModel(ctx, domain.Model{
		ID: "baseline-llm", DisplayName: "Baseline LLM", Modality: domain.ModalityLLM,
		AccessMode: domain.AccessPublic, BillingMode: domain.BillingPerCall, FixedMicro: 1,
		VisibleInStorefront: true, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	prov, err := st.CreateProvider(ctx, domain.Provider{
		Name: "baseline-p", BaseURL: "https://baseline.example.test", ProtocolType: domain.ProtocolOpenAIChat, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	route, err := st.CreateRoute(ctx, domain.ModelRoute{
		ModelID: model.ID, ProviderID: prov.ID, UpstreamModel: "up", Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	user, err := srv.AuthService().CreateUser(ctx, "baseline@example.test", rand.Text()+"1z!", domain.RoleUser, 1000)
	if err != nil {
		t.Fatal(err)
	}
	key, _, err := srv.AuthService().CreateAPIKey(ctx, user.ID, "k", nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	t0 := time.Date(2026, 12, 26, 15, 0, 0, 0, time.UTC)
	insertSample := func(reqID string, ttft int64, createdAt time.Time) {
		t.Helper()
		if _, err := st.SQLDB().ExecContext(ctx,
			`INSERT INTO public_status_requests (request_id, site, model_id, admitted_at, unavailable) VALUES (?, ?, ?, ?, FALSE)`,
			reqID, site, model.ID, createdAt.Unix(),
		); err != nil {
			t.Fatal(err)
		}
		if _, err := st.SQLDB().ExecContext(ctx,
			`INSERT INTO usage_records (request_id, user_id, api_key_id, model_id, route_id, provider_id, protocol, status_code, error_code, is_stream, ttft_ms, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, 200, '', TRUE, ?, ?)`,
			reqID, user.ID, key.ID, model.ID, route.ID, prov.ID, string(domain.ProtocolOpenAIChat), ttft, createdAt.UTC().Format(time.RFC3339Nano),
		); err != nil {
			t.Fatal(err)
		}
	}

	// Empty baseline is cached for 20 minutes.
	empty, err := srv.statusBaseline(ctx, site, t0)
	if err != nil || len(empty) != 0 {
		t.Fatalf("expected empty baseline: %+v err=%v", empty, err)
	}
	insertSample("req-1", 120, t0.Add(-time.Hour))
	cachedEmpty, err := srv.statusBaseline(ctx, site, t0.Add(19*time.Minute))
	if err != nil || len(cachedEmpty) != 0 {
		t.Fatalf("expected cached empty baseline within 20m: %+v err=%v", cachedEmpty, err)
	}

	// After 20 minutes, baseline refreshes and picks up req-1.
	t1 := t0.Add(statusBaselineTTL)
	refreshed1, err := srv.statusBaseline(ctx, site, t1)
	if err != nil || len(refreshed1) != 1 || refreshed1[0].TTFT != 120 {
		t.Fatalf("expected refreshed baseline with 1 sample: %+v err=%v", refreshed1, err)
	}

	// Second sample added inside TTL window must not trigger recomputation.
	insertSample("req-2", 240, t0.Add(-30*time.Minute))
	still1, err := srv.statusBaseline(ctx, site, t1.Add(19*time.Minute))
	if err != nil || len(still1) != 1 {
		t.Fatalf("expected baseline cache hit within 20m: %+v err=%v", still1, err)
	}

	// Past TTL, baseline picks up both samples.
	refreshed2, err := srv.statusBaseline(ctx, site, t1.Add(statusBaselineTTL))
	if err != nil || len(refreshed2) != 2 {
		t.Fatalf("expected refreshed baseline with 2 samples: %+v err=%v", refreshed2, err)
	}

	// Clock moving backward before cached computedAt triggers recomputation.
	insertSample("req-3", 360, t0.Add(-20*time.Minute))
	back, err := srv.statusBaseline(ctx, site, t1.Add(statusBaselineTTL-time.Minute))
	if err != nil || len(back) != 3 {
		t.Fatalf("expected recompute when clock moves backward: %+v err=%v", back, err)
	}
}
