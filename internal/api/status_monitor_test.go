package api

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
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
