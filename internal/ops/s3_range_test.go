package ops

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
)

func TestM10S3RangeRejectsInvalidHeadersAndRetainsSafeSize(t *testing.T) {
	var calls atomic.Int64
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Range") == "bytes=50-60" {
			w.Header().Set("Content-Range", "bytes */5")
			w.WriteHeader(416)
			return
		}
		w.Header().Set("Content-Range", "bytes 1-3/5")
		w.WriteHeader(206)
		_, _ = io.WriteString(w, "123")
	}))
	defer upstream.Close()
	client, err := NewS3Client(domain.S3Config{Enabled: true, Endpoint: upstream.URL, Bucket: "test", Region: "auto", AccessKeyID: "test-key",
		SecretAccessKey: "test-secret", ForcePathStyle: true}, egress.NewPool(egress.Options{SSRF: egress.SSRFPolicy{AllowLoopback: true}}))
	if err != nil {
		t.Fatal(err)
	}
	for _, input := range []string{"bytes=0-1,2-3", "bytes=1-0", "bytes=-0", "bytes=+1-2", "bytes=0-1\r\nX-Test: value", "bytes=9223372036854775808-"} {
		if _, err := client.GetObjectRange(t.Context(), "media", input); !errors.Is(err, domain.ErrRangeNotSatisfiable) {
			t.Errorf("%q should fail before egress: %v", input, err)
		}
	}
	if calls.Load() != 0 {
		t.Fatal("invalid range reached storage")
	}
	out, err := client.GetObjectRange(t.Context(), "media", "bytes=50-60")
	if !errors.Is(err, domain.ErrRangeNotSatisfiable) || out == nil || out.ContentRange != "bytes */5" {
		t.Fatalf("upstream range error lost object size: %+v %v", out, err)
	}
	if _, err := client.GetObjectRange(t.Context(), "media", "bytes=2-3"); !errors.Is(err, domain.ErrMediaUnavailable) {
		t.Fatalf("upstream returned a different range: %v", err)
	}
}

func TestM10S3RangeIsSentAndSigned(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") != "bytes=2-3" || !strings.Contains(r.Header.Get("Authorization"), "SignedHeaders=host;range;") {
			t.Error("missing signed Range header")
		}
		w.Header().Set("Content-Range", "bytes 2-3/5")
		w.WriteHeader(http.StatusPartialContent)
		_, _ = io.WriteString(w, "23")
	}))
	defer srv.Close()
	client, err := NewS3Client(domain.S3Config{Enabled: true, Endpoint: srv.URL, Bucket: "test", Region: "auto",
		AccessKeyID: "test-key", SecretAccessKey: "test-secret", ForcePathStyle: true},
		egress.NewPool(egress.Options{SSRF: egress.SSRFPolicy{AllowLoopback: true}}))
	if err != nil {
		t.Fatal(err)
	}
	ranged, ok := any(client).(interface {
		GetObjectRange(context.Context, string, string) (*ObjectStream, error)
	})
	if !ok {
		t.Fatal("S3 client does not support range requests")
	}
	stream, err := ranged.GetObjectRange(t.Context(), "media", "bytes=2-3")
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Body.Close()
	data, err := io.ReadAll(stream.Body)
	if err != nil || string(data) != "23" {
		t.Fatalf("range returned %q: %v", data, err)
	}
}
