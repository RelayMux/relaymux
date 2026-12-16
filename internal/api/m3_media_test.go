package api

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/media"
	"github.com/RelayMux/relaymux/internal/store"
)

func TestMediaSignedStreamingEndpoint(t *testing.T) {
	var (
		mu   sync.Mutex
		objs = map[string][]byte{}
	)
	s3Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.URL.Path, "/whitelabel-bucket/")
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodPut:
			b, _ := io.ReadAll(r.Body)
			objs[key] = b
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			b, ok := objs[key]
			if !ok {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write(b)
		}
	}))
	defer s3Srv.Close()

	ctx := context.Background()
	st, err := store.Open(ctx, store.Config{Driver: store.DriverSQLite, DSN: ":memory:", SecretKey: "media-http-test"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = st.Close() }()

	u, err := st.CreateUser(ctx, domain.User{Email: "viduser@example.test", PasswordHash: "hash", Role: domain.RoleUser, Status: "active"})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if _, err := st.SaveMediaS3Settings(ctx, domain.Actor{UserID: "admin"}, domain.S3Config{
		Enabled:         true,
		Endpoint:        s3Srv.URL,
		Region:          "auto",
		Bucket:          "whitelabel-bucket",
		AccessKeyID:     "AKIA",
		SecretAccessKey: "SECRET",
		ForcePathStyle:  true,
	}, false); err != nil {
		t.Fatalf("SaveMediaS3Settings: %v", err)
	}

	srv, err := NewServer(st, nil, "0.3.0-m3", nil, WithEgressOptions(egress.Options{
		SSRF: egress.SSRFPolicy{AllowLoopback: true},
	}))
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	payload := []byte("ftypisom-sample-video-bytes")
	staged, err := srv.media.StageBytes(ctx, media.StageBytesRequest{
		UserID:      u.ID,
		Data:        payload,
		ContentType: "video/mp4",
	})
	if err != nil {
		t.Fatalf("StageBytes: %v", err)
	}

	// Valid signed URL streams bytes without requiring an API key.
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, staged.SignedPath, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET valid signed media = %d, body=%s", rec.Code, rec.Body.String())
	}
	if !bytes.Equal(rec.Body.Bytes(), payload) {
		t.Fatalf("streamed bytes mismatch")
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing nosniff header")
	}
	if !strings.HasPrefix(rec.Header().Get("Cache-Control"), "private, max-age=") {
		t.Fatalf("unexpected Cache-Control: %q", rec.Header().Get("Cache-Control"))
	}

	// Tampered signature must return 403.
	badRec := httptest.NewRecorder()
	srv.ServeHTTP(badRec, httptest.NewRequest(http.MethodGet, staged.SignedPath+"00", nil))
	if badRec.Code != http.StatusForbidden {
		t.Fatalf("GET tampered media = %d, want 403", badRec.Code)
	}

	// Expired signature must return 403.
	expRec := httptest.NewRecorder()
	srv.ServeHTTP(expRec, httptest.NewRequest(http.MethodGet, "/v1/media/"+staged.Asset.ID+"?exp=1&sig=deadbeef", nil))
	if expRec.Code != http.StatusForbidden {
		t.Fatalf("GET expired media = %d, want 403", expRec.Code)
	}
}
