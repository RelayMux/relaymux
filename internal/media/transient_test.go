package media

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/store"
)

func TestTransientInputLifecycleAndExtensions(t *testing.T) {
	if got := extensionForContentType("application/json"); got != ".json" {
		t.Fatalf("json ext = %q", got)
	}
	if got := extensionForContentType("text/plain; charset=utf-8"); got != ".txt" {
		t.Fatalf("txt ext = %q", got)
	}
	if got := extensionForContentType("audio/midi"); got != ".mid" {
		t.Fatalf("midi ext = %q", got)
	}
	if got := sanitizeContentType("text/plain; charset=utf-8", "", ""); got != "text/plain; charset=utf-8" {
		t.Fatalf("text/plain charset not preserved: %q", got)
	}
	for _, ct := range []string{"application/json", "text/plain; charset=utf-8", "audio/midi"} {
		if mustForceAttachment(ct) {
			t.Fatalf("unexpected force attachment for %q", ct)
		}
	}

	var mu sync.Mutex
	objs := map[string][]byte{}
	s3Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.URL.Path, "/tx-bucket/")
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodPut:
			raw, _ := io.ReadAll(r.Body)
			objs[key] = raw
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			raw, ok := objs[key]
			if !ok {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "audio/wav")
			_, _ = w.Write(raw)
		case http.MethodDelete:
			delete(objs, key)
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer s3Srv.Close()

	ctx := t.Context()
	st, err := store.Open(ctx, store.Config{Driver: store.DriverSQLite, DSN: ":memory:", SecretKey: rand.Text()})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	actor := domain.Actor{UserID: "admin", IP: "127.0.0.1"}
	if _, err := st.SaveMediaS3Settings(ctx, actor, domain.S3Config{
		Enabled: true, Endpoint: s3Srv.URL, Region: "auto", Bucket: "tx-bucket", Prefix: "relay",
		AccessKeyID: "AK", SecretAccessKey: "SK", ForcePathStyle: true, SignedURLTTLSec: 900, RetentionDays: 7,
	}, false); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	svc := NewService(st, egress.NewPool(egress.Options{SSRF: egress.SSRFPolicy{AllowLoopback: true}}))
	svc.nowFn = func() time.Time { return now }

	payload := []byte("RIFF\x24\x00\x00\x00WAVEfmt-test")
	sum := sha256.Sum256(payload)
	shaHex := hex.EncodeToString(sum[:])

	staged, err := svc.StageTransientInput(ctx, "tx_1", ".wav", "audio/wav", bytes.NewReader(payload), int64(len(payload)), shaHex, time.Hour)
	if err != nil {
		t.Fatalf("StageTransientInput: %v", err)
	}
	if !strings.HasPrefix(staged.StorageKey, "relay/tmp/transcriptions/2026/12/tx_1.wav") {
		t.Fatalf("unexpected transient key: %q", staged.StorageKey)
	}
	// Must NOT insert into customer media_assets table.
	var count int
	if err := st.SQLDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM media_assets`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("transient input polluted media_assets: count=%d err=%v", count, err)
	}

	stream, err := svc.OpenTransientInput(ctx, staged.StorageKey)
	if err != nil {
		t.Fatalf("OpenTransientInput: %v", err)
	}
	gotBytes, _ := io.ReadAll(stream.Body)
	_ = stream.Body.Close()
	if !bytes.Equal(gotBytes, payload) {
		t.Fatalf("transient stream mismatch")
	}

	// Refuse to open or delete non-transient customer keys.
	if _, err := svc.OpenTransientInput(ctx, "relay/assets/2026/12/user.wav"); !errors.Is(err, domain.ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for customer asset key, got %v", err)
	}
	mu.Lock()
	objs["relay/assets/2026/12/user.wav"] = []byte("keep-me")
	mu.Unlock()
	if err := svc.DeleteTransientInput(ctx, "relay/assets/2026/12/user.wav"); err != nil {
		t.Fatalf("unexpected error ignoring non-transient key: %v", err)
	}
	mu.Lock()
	if _, ok := objs["relay/assets/2026/12/user.wav"]; !ok {
		t.Fatal("DeleteTransientInput must never delete customer asset key")
	}
	mu.Unlock()

	// Advance past TTL and verify CleanupExpired sweeps transient object.
	now = now.Add(2 * time.Hour)
	cleaned, err := svc.CleanupExpired(ctx)
	if err != nil || cleaned != 1 {
		t.Fatalf("CleanupExpired = (%d, %v), want (1, nil)", cleaned, err)
	}
	mu.Lock()
	if _, ok := objs[staged.StorageKey]; ok {
		t.Fatal("expired transient object was not deleted from S3")
	}
	mu.Unlock()

	// Verify InspectAssetForUser hides cross-tenant and expired assets behind ErrNotFound.
	u1, _ := st.CreateUser(ctx, domain.User{Email: "u1@example.test", PasswordHash: "x"})
	u2, _ := st.CreateUser(ctx, domain.User{Email: "u2@example.test", PasswordHash: "x"})
	readyAsset, err := svc.StageBytes(ctx, StageBytesRequest{UserID: u1.ID, Data: payload, ContentType: "audio/wav"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.InspectAssetForUser(ctx, readyAsset.Asset.ID, u1.ID); err != nil {
		t.Fatalf("owner inspect failed: %v", err)
	}
	if _, _, err := svc.InspectAssetForUser(ctx, readyAsset.Asset.ID, u2.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("cross-tenant inspect = %v, want ErrNotFound", err)
	}
	now = now.Add(8 * 24 * time.Hour)
	if _, _, err := svc.InspectAssetForUser(ctx, readyAsset.Asset.ID, u1.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expired asset inspect = %v, want ErrNotFound", err)
	}
}
