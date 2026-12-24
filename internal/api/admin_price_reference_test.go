package api

import (
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

func TestAdminReferencePriceReviewDoesNotPublish(t *testing.T) {
	srv, st := openM1TestServer(t)
	ctx := t.Context()
	pass := rand.Text() + "M18!"
	admin, err := srv.AuthService().CreateUser(ctx, "reference-admin@example.test", pass, domain.RoleAdmin, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, token, session, err := srv.AuthService().Login(ctx, admin.Email, pass, "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path, cookie, csrf, body string, status int) string {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: cookie})
		}
		req.Header.Set(auth.CSRFHeaderName, csrf)
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s %s got %d, want %d: %s", method, path, w.Code, status, w.Body.String())
		}
		return w.Body.String()
	}
	call("GET", referenceAdminPath+"/sources", "", "", "", 401)
	call("PUT", referenceAdminPath+"/sources/"+domain.PriceSourceOpenAIStandard, token, "", `{"enabled":true}`, 403)
	call("PUT", "/api/v1/admin/settings", token, session.CSRFToken, `{"revision":0,"base_currency":"CNY","margin_floor_bps":0,"sync_fx":false}`, 200)
	call("POST", "/api/v1/admin/models", token, session.CSRFToken,
		`{"id":"reference-test","display_name":"Reference model","billing_mode":"per_token","modality":"llm","input_micro_per_1m":4800000,"enabled":true}`, 200)
	before, err := st.GetModel(ctx, "reference-test")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	source := domain.PriceSourceOpenAIStandard
	_, lease, err := st.ClaimReferenceSource(ctx, source, now, time.Minute, true)
	if err != nil {
		t.Fatal(err)
	}
	digest := strings.Repeat("a", 64)
	check := store.ReferenceCheck{
		Version: domain.ReferenceVersion{Digest: digest, SourceDigest: digest, ParserVersion: 1},
		Prices: []domain.ReferencePrice{{ReferenceKey: domain.ReferenceKey{Model: "reference-test", Vendor: "openai", Currency: domain.USD, Meter: "input_tokens"},
			State: "priced", Raw: "$9.00", PriceMicro: 9_000_000, Basis: 1_000_000}},
	}
	if err := st.CompleteReferenceSource(ctx, source, lease, now, now.Add(time.Hour), check); err != nil {
		t.Fatal(err)
	}
	state, err := st.ReferenceSource(ctx, source)
	if err != nil {
		t.Fatal(err)
	}
	path := referenceAdminPath + "/versions/" + state.LatestID
	preview := call("GET", path, token, "", "", 200)
	if !strings.Contains(preview, `"price_micro":"9000000"`) {
		t.Fatal("reference amounts need a lossless representation")
	}
	body, err := json.Marshal(map[string]string{"digest": digest, "reason": "checked source"})
	if err != nil {
		t.Fatal(err)
	}
	call("POST", path+"/verify", token, session.CSRFToken, string(body), 204)
	preview = call("GET", path, token, "", "", 200)
	if !strings.Contains(preview, `"review_reason":"checked source"`) {
		t.Fatal("review not persisted")
	}
	public := call("GET", "/api/v1/public/models", "", "", "", 200)
	if strings.Contains(public, state.LatestID) || strings.Contains(public, `"review_reason"`) {
		t.Fatal("public surface exposed the reference library")
	}
	after, err := st.GetModel(ctx, "reference-test")
	if err != nil || after.InputMicroPer1M != before.InputMicroPer1M || after.RetailRevision != before.RetailRevision {
		t.Fatalf("verification changed the live retail quote: %+v %v", after, err)
	}
}
