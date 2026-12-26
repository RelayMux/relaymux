package ops

import (
	"bytes"
	"context"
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
)

func TestS3ClientSigV4PutGetDelete(t *testing.T) {
	const (
		accessKey = "AKIA_TEST_KEY"
		secretKey = "SECRET_TEST_KEY_12345"
		region    = "auto"
		bucket    = "relaymux-media"
	)

	var (
		mu      sync.Mutex
		objects = map[string][]byte{}
		ctypes  = map[string]string{}
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		sum := sha256.Sum256(raw)
		payloadHash := hex.EncodeToString(sum[:])

		amzDate := r.Header.Get("X-Amz-Date")
		if len(amzDate) < 8 || r.Header.Get("X-Amz-Content-Sha256") != payloadHash {
			http.Error(w, "missing or mismatched sigv4 headers", http.StatusForbidden)
			return
		}
		headers := map[string]string{
			"host":                 r.Host,
			"x-amz-content-sha256": payloadHash,
			"x-amz-date":           amzDate,
		}
		if ct := strings.TrimSpace(r.Header.Get("Content-Type")); ct != "" {
			headers["content-type"] = ct
		}
		expectedAuth := BuildSigV4Authorization(r.Method, r.URL, headers, payloadHash, accessKey, secretKey, region, "s3", amzDate, amzDate[:8])
		if r.Header.Get("Authorization") != expectedAuth {
			http.Error(w, "invalid sigv4 signature", http.StatusForbidden)
			return
		}

		prefix := "/" + bucket + "/"
		if !strings.HasPrefix(r.URL.Path, prefix) {
			http.NotFound(w, r)
			return
		}
		key := strings.TrimPrefix(r.URL.Path, prefix)

		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodPut:
			objects[key] = raw
			ctypes[key] = r.Header.Get("Content-Type")
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			data, ok := objects[key]
			if !ok {
				http.NotFound(w, r)
				return
			}
			if ct := ctypes[key]; ct != "" {
				w.Header().Set("Content-Type", ct)
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
		case http.MethodDelete:
			delete(objects, key)
			delete(ctypes, key)
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer srv.Close()

	pool := egress.NewPool(egress.Options{SSRF: egress.SSRFPolicy{AllowLoopback: true}})
	client, err := NewS3Client(domain.S3Config{
		Enabled:         true,
		Endpoint:        srv.URL,
		Region:          region,
		Bucket:          bucket,
		Prefix:          "tenant-a",
		AccessKeyID:     accessKey,
		SecretAccessKey: secretKey,
		ForcePathStyle:  true,
	}, pool)
	if err != nil {
		t.Fatalf("NewS3Client: %v", err)
	}

	ctx := context.Background()
	key := client.BuildKey("assets/sample image.png")
	payload := []byte("fake-png-binary-content")
	sum := sha256.Sum256(payload)
	hexSum := hex.EncodeToString(sum[:])

	if err := client.PutObject(ctx, key, bytes.NewReader(payload), int64(len(payload)), "image/png", hexSum); err != nil {
		t.Fatalf("PutObject: %v", err)
	}

	stream, err := client.GetObject(ctx, key)
	if err != nil {
		t.Fatalf("GetObject: %v", err)
	}
	got, _ := io.ReadAll(stream.Body)
	_ = stream.Body.Close()
	if !bytes.Equal(got, payload) || stream.ContentType != "image/png" {
		t.Fatalf("unexpected GetObject result: len=%d ct=%q", len(got), stream.ContentType)
	}

	if err := client.DeleteObject(ctx, key); err != nil {
		t.Fatalf("DeleteObject: %v", err)
	}
	if _, err := client.GetObject(ctx, key); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}
}

func TestS3ClientBlocksPrivateEndpointByDefault(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	client, err := NewS3Client(domain.S3Config{
		Enabled:         true,
		Endpoint:        srv.URL,
		Region:          "auto",
		Bucket:          "bucket",
		AccessKeyID:     "AKIA",
		SecretAccessKey: "SUPER_SECRET_SHOULD_NOT_LEAK",
		ForcePathStyle:  true,
	}, egress.NewPool(egress.Options{}))
	if err != nil {
		t.Fatalf("NewS3Client: %v", err)
	}
	err = client.PutObject(context.Background(), "k.bin", bytes.NewReader([]byte("x")), 1, "application/octet-stream", "")
	if err == nil {
		t.Fatal("expected SSRF-blocked error for loopback endpoint under default policy")
	}
	if strings.Contains(err.Error(), "SUPER_SECRET_SHOULD_NOT_LEAK") {
		t.Fatalf("S3 secret leaked in error: %v", err)
	}
}

type slowStreamReader struct {
	data  []byte
	pos   int
	chunk int
	delay time.Duration
}

func (r *slowStreamReader) Read(p []byte) (int, error) {
	if r.pos >= len(r.data) {
		return 0, io.EOF
	}
	time.Sleep(r.delay)
	end := min(len(r.data), r.pos+r.chunk, r.pos+len(p))
	n := copy(p, r.data[r.pos:end])
	r.pos += n
	return n, nil
}

func TestS3StatusErrorAndNoBodyLeak(t *testing.T) {
	const rawBody = "SECRET_STORAGE_DIAGNOSTIC_BODY_XYZ"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, rawBody, http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	pool := egress.NewPool(egress.Options{SSRF: egress.SSRFPolicy{AllowLoopback: true}})
	client, err := NewS3Client(domain.S3Config{
		Enabled:         true,
		Endpoint:        srv.URL,
		Region:          "auto",
		Bucket:          "bucket",
		AccessKeyID:     "AKIA",
		SecretAccessKey: "SECRET",
		ForcePathStyle:  true,
	}, pool)
	if err != nil {
		t.Fatalf("NewS3Client: %v", err)
	}

	ctx := context.Background()
	cases := []struct {
		op  string
		err error
	}{
		{"put", client.PutObject(ctx, "k", bytes.NewReader([]byte("x")), 1, "application/octet-stream", strings.Repeat("a", 64))},
		{"get", func() error { _, err := client.GetObjectRange(ctx, "k", ""); return err }()},
		{"delete", client.DeleteObject(ctx, "k")},
	}
	for _, tc := range cases {
		var se *S3StatusError
		if !errors.As(tc.err, &se) {
			t.Fatalf("%s: expected *S3StatusError, got %T: %v", tc.op, tc.err, tc.err)
		}
		if se.Op != tc.op || se.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("%s: unexpected S3StatusError %+v", tc.op, se)
		}
		if !errors.Is(tc.err, domain.ErrMediaUnavailable) {
			t.Fatalf("%s: expected ErrMediaUnavailable unwrap, got %v", tc.op, tc.err)
		}
		if strings.Contains(tc.err.Error(), rawBody) {
			t.Fatalf("%s: raw response body leaked in error: %v", tc.op, tc.err)
		}
	}
}

func TestS3WrapsTransportErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	pool := egress.NewPool(egress.Options{SSRF: egress.SSRFPolicy{AllowLoopback: true}})
	client, err := NewS3Client(domain.S3Config{
		Enabled:         true,
		Endpoint:        srv.URL,
		Region:          "auto",
		Bucket:          "bucket",
		AccessKeyID:     "AKIA",
		SecretAccessKey: "SECRET",
		ForcePathStyle:  true,
	}, pool)
	if err != nil {
		t.Fatalf("NewS3Client: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for name, err := range map[string]error{
		"put":    client.PutObject(ctx, "k", bytes.NewReader([]byte("x")), 1, "application/octet-stream", strings.Repeat("a", 64)),
		"get":    func() error { _, err := client.GetObjectRange(ctx, "k", ""); return err }(),
		"delete": client.DeleteObject(ctx, "k"),
	} {
		if !errors.Is(err, domain.ErrMediaUnavailable) || !errors.Is(err, context.Canceled) {
			t.Fatalf("%s: expected wrapped ErrMediaUnavailable + context.Canceled, got %v", name, err)
		}
	}
}

func TestS3PutObjectDoesNotUseShortWholeRequestHeaderBudget(t *testing.T) {
	payload := bytes.Repeat([]byte("S"), 60)
	sum := sha256.Sum256(payload)
	hexSum := hex.EncodeToString(sum[:])

	var received []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	// Pool transport ResponseHeaderTimeout only starts after request body EOF, whereas
	// egress.doWithHeaderBudget starts before body upload. Streaming over ~280ms must pass.
	pool := egress.NewPool(egress.Options{
		SSRF:                  egress.SSRFPolicy{AllowLoopback: true},
		ResponseHeaderTimeout: 120 * time.Millisecond,
	})
	client, err := NewS3Client(domain.S3Config{
		Enabled:         true,
		Endpoint:        srv.URL,
		Region:          "auto",
		Bucket:          "bucket",
		AccessKeyID:     "AKIA",
		SecretAccessKey: "SECRET",
		ForcePathStyle:  true,
	}, pool)
	if err != nil {
		t.Fatalf("NewS3Client: %v", err)
	}
	slow := &slowStreamReader{data: payload, chunk: 10, delay: 45 * time.Millisecond}
	if err := client.PutObject(context.Background(), "slow.bin", slow, int64(len(payload)), "application/octet-stream", hexSum); err != nil {
		t.Fatalf("steady streaming PutObject failed: %v", err)
	}
	if !bytes.Equal(received, payload) {
		t.Fatalf("uploaded payload mismatch: got=%d want=%d", len(received), len(payload))
	}
}
