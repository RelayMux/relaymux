package media

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/store"
)

func newMockS3Server(t *testing.T) (*httptest.Server, map[string][]byte, *sync.Mutex) {
	t.Helper()
	var mu sync.Mutex
	objs := map[string][]byte{}
	ctypes := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 ") {
			http.Error(w, "missing sigv4", http.StatusForbidden)
			return
		}
		key := strings.TrimPrefix(r.URL.Path, "/media-bucket/")
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodPut:
			b, _ := io.ReadAll(r.Body)
			objs[key] = b
			ctypes[key] = r.Header.Get("Content-Type")
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			b, ok := objs[key]
			if !ok {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", ctypes[key])
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(b)
		case http.MethodDelete:
			delete(objs, key)
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, objs, &mu
}

func openTestMediaService(t *testing.T, s3URL string, allowLoopback bool) (*Service, *store.Store, string) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, store.Config{Driver: store.DriverSQLite, DSN: ":memory:", SecretKey: "unit-test-secret"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	user, err := st.CreateUser(ctx, domain.User{Email: "media@example.test", PasswordHash: "hash", Role: domain.RoleUser, Status: "active"})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	if _, err := st.SaveMediaS3Settings(ctx, domain.Actor{UserID: "admin"}, domain.S3Config{
		Enabled:         true,
		Endpoint:        s3URL,
		Region:          "auto",
		Bucket:          "media-bucket",
		Prefix:          "custody",
		AccessKeyID:     "AKIA_MEDIA",
		SecretAccessKey: "SECRET_MEDIA",
		ForcePathStyle:  true,
		SignedURLTTLSec: 600,
		RetentionDays:   7,
		MaxStageBytes:   1024 * 1024,
	}, false); err != nil {
		t.Fatalf("SaveMediaS3Settings: %v", err)
	}

	pool := egress.NewPool(egress.Options{SSRF: egress.SSRFPolicy{AllowLoopback: allowLoopback}})
	return NewService(st, pool), st, user.ID
}

func TestStageFromURLVerifyStreamAndRejectTamperedOrExpired(t *testing.T) {
	s3Srv, _, _ := newMockS3Server(t)
	vendorPayload := []byte("\x89PNG\r\n\x1a\nwhite-label-video-frame")
	vendorSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(vendorPayload)
	}))
	defer vendorSrv.Close()

	svc, _, userID := openTestMediaService(t, s3Srv.URL, true)
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	svc.nowFn = func() time.Time { return now }

	staged, err := svc.StageFromURL(context.Background(), StageURLRequest{
		UserID:    userID,
		SourceURL: vendorSrv.URL + "/secret-vendor-asset/clip.png",
	})
	if err != nil {
		t.Fatalf("StageFromURL: %v", err)
	}
	if strings.Contains(staged.SignedPath, vendorSrv.URL) || strings.Contains(staged.Asset.StorageKey, "secret-vendor-asset") {
		t.Fatalf("upstream vendor URL leaked: path=%q key=%q", staged.SignedPath, staged.Asset.StorageKey)
	}

	u, err := url.Parse(staged.SignedPath)
	if err != nil {
		t.Fatalf("parse signed path: %v", err)
	}
	exp, err := ParseExpiry(u.Query().Get("exp"))
	if err != nil {
		t.Fatalf("ParseExpiry: %v", err)
	}
	sig := u.Query().Get("sig")

	// Valid signature streams exact bytes.
	opened, err := svc.VerifyAndOpen(context.Background(), staged.Asset.ID, exp, sig)
	if err != nil {
		t.Fatalf("VerifyAndOpen valid: %v", err)
	}
	got, _ := io.ReadAll(opened.Stream.Body)
	_ = opened.Stream.Body.Close()
	if !bytes.Equal(got, vendorPayload) || opened.ContentType != "image/png" || opened.ForceAttachment {
		t.Fatalf("unexpected opened asset: len=%d ct=%q attach=%v", len(got), opened.ContentType, opened.ForceAttachment)
	}

	// Tampered signature must fail with ErrInvalidSignature.
	if _, err := svc.VerifyAndOpen(context.Background(), staged.Asset.ID, exp, strings.Repeat("0", len(sig))); !errors.Is(err, domain.ErrInvalidSignature) {
		t.Fatalf("expected ErrInvalidSignature for tampered sig, got %v", err)
	}

	// Expired timestamp must fail with ErrInvalidSignature.
	svc.nowFn = func() time.Time { return now.Add(11 * time.Minute) }
	if _, err := svc.VerifyAndOpen(context.Background(), staged.Asset.ID, exp, sig); !errors.Is(err, domain.ErrInvalidSignature) {
		t.Fatalf("expected ErrInvalidSignature after expiry, got %v", err)
	}
}

func TestStageFromURLBlocksSSRFAndSizeCap(t *testing.T) {
	s3Srv, _, _ := newMockS3Server(t)
	vendorSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(bytes.Repeat([]byte("A"), 2048))
	}))
	defer vendorSrv.Close()

	// 1. Default strict egress blocks loopback vendor URL!
	strictSvc, _, strictUser := openTestMediaService(t, s3Srv.URL, false)
	if _, err := strictSvc.StageFromURL(context.Background(), StageURLRequest{
		UserID:    strictUser,
		SourceURL: vendorSrv.URL + "/internal",
	}); err == nil {
		t.Fatal("expected SSRF block when staging loopback URL")
	}

	// 2. Oversized payload rejected before writing to S3.
	allowSvc, _, userID := openTestMediaService(t, s3Srv.URL, true)
	if _, err := allowSvc.StageFromURL(context.Background(), StageURLRequest{
		UserID:    userID,
		SourceURL: vendorSrv.URL + "/big",
		MaxBytes:  512,
	}); !errors.Is(err, domain.ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for oversized media, got %v", err)
	}

	// 3. SVG staged via StageBytes forces attachment disposition to prevent XSS.
	staged, err := allowSvc.StageBytes(context.Background(), StageBytesRequest{
		UserID:      userID,
		Data:        []byte("<svg onload=alert(1)></svg>"),
		ContentType: "image/svg+xml",
	})
	if err != nil {
		t.Fatalf("StageBytes svg: %v", err)
	}
	u, _ := url.Parse(staged.SignedPath)
	exp, _ := ParseExpiry(u.Query().Get("exp"))
	opened, err := allowSvc.VerifyAndOpen(context.Background(), staged.Asset.ID, exp, u.Query().Get("sig"))
	if err != nil {
		t.Fatalf("VerifyAndOpen svg: %v", err)
	}
	_ = opened.Stream.Body.Close()
	if !opened.ForceAttachment {
		t.Fatal("expected ForceAttachment=true for image/svg+xml")
	}
}
