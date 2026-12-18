package media

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/store"
)

func TestStageFromURLSameOriginProtectedAudioAndCrossOriginBlock(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, store.Config{Driver: store.DriverSQLite, DSN: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	// Minimal in-memory mock S3 server for staging PUT/GET.
	var (
		s3Mu      sync.Mutex
		s3Objects = map[string][]byte{}
	)
	s3Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.URL.Path, "/")
		switch r.Method {
		case http.MethodPut:
			body, _ := io.ReadAll(r.Body)
			s3Mu.Lock()
			s3Objects[key] = body
			s3Mu.Unlock()
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			s3Mu.Lock()
			data, ok := s3Objects[key]
			s3Mu.Unlock()
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write(data)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer s3Srv.Close()

	actor := domain.Actor{UserID: "usr_admin", IP: "127.0.0.1"}
	_, err = st.SaveMediaS3Settings(ctx, actor, domain.S3Config{
		Enabled:         true,
		Endpoint:        s3Srv.URL,
		Bucket:          "rm-media",
		Region:          "us-east-1",
		AccessKeyID:     "ak-s3",
		SecretAccessKey: "sk-s3",
		ForcePathStyle:  true,
		SignedURLTTLSec: 900,
		RetentionDays:   7,
		MaxStageBytes:   2 * 1024 * 1024,
	}, false)
	if err != nil {
		t.Fatalf("save media s3 settings: %v", err)
	}

	user, err := st.CreateUser(ctx, domain.User{
		Email: "audio@example.test", PasswordHash: "hash", Role: domain.RoleUser, Status: "active",
	})
	if err != nil {
		t.Fatal(err)
	}

	const bearerSecret = "wk-audio-123.ws-secret-456"
	payload := bytes.Repeat([]byte("ID3AUDIO"), 16*1024) // 128 KiB synthetic audio stream
	upstreamSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+bearerSecret {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write(payload)
	}))
	defer upstreamSrv.Close()

	var crossOriginHits atomic.Int32
	otherOriginSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		crossOriginHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer otherOriginSrv.Close()

	pool := egress.NewPool(egress.Options{
		SSRF: egress.SSRFPolicy{AllowedCIDRs: []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}},
	})
	svc := NewService(st, pool)

	// 1. Same-origin protected stream succeeds and returns white-label signed path.
	staged, err := svc.StageFromURL(ctx, StageURLRequest{
		UserID:        user.ID,
		SourceURL:     upstreamSrv.URL + "/v1/audio/music/ace_1/content",
		ContentType:   "audio/mpeg",
		FilenameHint:  "ace_1.mp3",
		AuthHeader:    "Bearer " + bearerSecret,
		AllowedOrigin: upstreamSrv.URL,
		EgressOpts:    egress.RequestOptions{Mode: domain.EgressDirect},
	})
	if err != nil {
		t.Fatalf("same-origin protected StageFromURL failed: %v", err)
	}
	if staged.Asset.SizeBytes != int64(len(payload)) || !strings.HasPrefix(staged.SignedPath, "/v1/media/") {
		t.Fatalf("unexpected staged asset: %+v", staged)
	}

	// 2. Cross-origin request with AuthHeader MUST fail closed before sending any request (0 hits).
	_, err = svc.StageFromURL(ctx, StageURLRequest{
		UserID:        user.ID,
		SourceURL:     otherOriginSrv.URL + "/steal-token.mp3",
		AuthHeader:    "Bearer " + bearerSecret,
		AllowedOrigin: upstreamSrv.URL,
		EgressOpts:    egress.RequestOptions{Mode: domain.EgressDirect},
	})
	if !errors.Is(err, domain.ErrEgressBlocked) {
		t.Fatalf("expected ErrEgressBlocked on cross-origin protected download, got %v", err)
	}
	if crossOriginHits.Load() != 0 {
		t.Fatalf("cross-origin server received %d requests, want 0", crossOriginHits.Load())
	}

	// 3. Size cap enforcement fails cleanly.
	_, err = svc.StageFromURL(ctx, StageURLRequest{
		UserID:        user.ID,
		SourceURL:     upstreamSrv.URL + "/v1/audio/music/ace_1/content",
		AuthHeader:    "Bearer " + bearerSecret,
		AllowedOrigin: upstreamSrv.URL,
		MaxBytes:      1024,
		EgressOpts:    egress.RequestOptions{Mode: domain.EgressDirect},
	})
	if !errors.Is(err, domain.ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig when exceeding MaxBytes cap, got %v", err)
	}
}
