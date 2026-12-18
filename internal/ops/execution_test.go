package ops

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/store"
)

func TestScopedExecution(t *testing.T) {
	for _, code := range []int{404, 429, 503} {
		t.Run(http.StatusText(code), func(t *testing.T) {
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == "GET" {
					w.WriteHeader(404)
					return
				}
				n := calls.Add(1)
				if code == 429 && n == 1 {
					w.Header().Set("X-Execution-State", "unclaimed")
				}
				if code == 429 && n == 2 {
					w.WriteHeader(202)
					w.Write([]byte(`{"id":"req","handle":"fc-test"}`))
					return
				}
				w.WriteHeader(code)
			}))
			defer srv.Close()
			cfg := domain.S3Config{Enabled: true, Endpoint: srv.URL, Bucket: "scope", AccessKeyID: "fixture", SecretAccessKey: strings.Repeat("a", 40), Region: "us-east-1", ForcePathStyle: true, SignedURLTTLSec: 120, RetentionDays: 1, MaxStageBytes: 1 << 20}
			pool := egress.NewPool(egress.Options{SSRF: egress.SSRFPolicy{AllowedCIDRs: []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}}})
			c, err := NewS3Client(cfg, pool)
			if err != nil {
				t.Fatal(err)
			}
			e := store.Execution{Request: "req", Deployment: "d", Revision: 2, Deadline: time.Now().Unix() + 1500}
			urls, err := c.DeliveryURLs(e.Key(), e.Deadline)
			if err != nil || len(urls) != 4 {
				t.Fatal(err)
			}
			for k, v := range urls {
				u, err := url.Parse(v)
				if err != nil || !strings.Contains(u.Path, e.Key()) || strings.Contains(v, cfg.SecretAccessKey) || len(u.Query().Get("X-Amz-Signature")) != 64 ||
					strings.Contains(u.Query().Get("X-Amz-SignedHeaders"), "if-none-match") != (k == "claim" || k == "result") {
					t.Fatal("wrong signed operation", k)
				}
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			d := Dispatch{Storage: c, URL: srv.URL, Execution: e, Options: egress.RequestOptions{Mode: domain.EgressDirect}}
			if err = d.Prepare(map[string]any{"request_id": "req"}); err != nil {
				t.Fatal(err)
			}
			phase, handle := d.Send(ctx)
			if code == 429 {
				if phase != "accepted" || handle != "fc-test" || calls.Load() != 2 {
					t.Fatal(phase, handle, calls.Load())
				}
			} else if phase != "unknown" || calls.Load() != 1 {
				t.Fatal("uncertain submission replayed")
			}
		})
	}
}
