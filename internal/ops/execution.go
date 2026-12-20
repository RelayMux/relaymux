package ops

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/store"
)

func ExecutionStorage(ctx context.Context, st *store.Store, pool *egress.Pool, root string) (*S3Client, error) {
	cfg, err := st.MediaS3Settings(ctx, true)
	if err != nil {
		return nil, err
	}
	c, err := NewS3Client(cfg, pool)
	if err != nil {
		return nil, err
	}
	// The worker only accepts HTTPS grants bound to this exact root.
	endpoint, err := url.Parse(c.cfg.Endpoint)
	if err != nil || endpoint.Scheme != "https" || endpoint.User != nil || endpoint.RawQuery != "" || endpoint.ForceQuery || endpoint.Fragment != "" {
		return nil, domain.ErrInvalidConfig
	}
	if root != "" && c.ExecutionRoot() != root {
		return nil, domain.ErrMediaUnavailable
	}
	return c, nil
}

type ExecutionResult struct {
	Status   string          `json:"status"`
	Digest   string          `json:"digest"`
	Artifact string          `json:"artifact"`
	At       int64           `json:"at"`
	Result   json.RawMessage `json:"result"`
}

func (c *S3Client) ObserveExecution(ctx context.Context, st *store.Store, e store.Execution) ([]byte, error) {
	if e.Phase == "failed" {
		return []byte(`{"status":"failed"}`), nil
	}
	raw, err := c.ExecutionObject(ctx, e.Key(), "result")
	terminal := true
	if errors.Is(err, domain.ErrNotFound) {
		terminal = false
		raw, err = c.ExecutionObject(ctx, e.Key(), "progress")
		if errors.Is(err, domain.ErrNotFound) {
			// Once every grant has expired, a missing claim is conclusive on
			// the same strongly consistent store that passed the trial.
			if time.Now().Unix() > e.Deadline+60 {
				if _, check := c.ExecutionObject(ctx, e.Key(), "claim"); errors.Is(check, domain.ErrNotFound) {
					if err = st.RecordExecution(ctx, e, "failed", "", time.Now().Unix()); err != nil {
						return nil, err
					}
					return []byte(`{"status":"failed"}`), nil
				} else if check != nil {
					return nil, check
				}
			}
			return nil, nil
		}
	}
	if err != nil {
		return nil, err
	}
	var r ExecutionResult
	if json.Unmarshal(raw, &r) != nil || r.Digest != e.Digest || r.Artifact != e.Artifact ||
		(terminal && r.Status != "completed" && r.Status != "failed") || (!terminal && r.Status != "running") {
		return nil, domain.ErrConflict
	}
	if err = st.RecordExecution(ctx, e, r.Status, "", r.At); err != nil {
		return nil, err
	}
	if terminal {
		return raw, nil
	}
	return nil, nil
}

type Dispatch struct {
	Execution  store.Execution
	Data       []byte
	Media      bool
	URL, Token string
	Options    egress.RequestOptions
	Storage    *S3Client
}

func (d *Dispatch) Prepare(payload map[string]any) error {
	e := &d.Execution
	if e.Deadline <= time.Now().Unix()+60 {
		return context.DeadlineExceeded
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(raw)
	e.Digest = hex.EncodeToString(sum[:])
	urls, err := d.Storage.DeliveryURLs(e.Key(), e.Deadline)
	if err != nil {
		return err
	}
	if d.Media {
		urls["media"], err = d.Storage.executionURL("PUT", e.Key()+"/media", true, e.Deadline)
		if err != nil {
			return err
		}
	}
	// Preserve exact plugin-encoded bytes across languages for the digest.
	d.Data, err = json.Marshal(map[string]any{"payload": raw, "request_id": e.Request, "artifact": e.Artifact, "digest": e.Digest, "key": e.Key(), "deadline": e.Deadline, "urls": urls, "trial": e.Route == ""})
	return err
}

var executionHandle = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// Only an explicit, pre-claim refusal is retryable. Network errors, 404s and
// ambiguous load-balancer errors are reconciled against the original key.
func (d Dispatch) Send(ctx context.Context) (string, string) {
	for attempt := 0; attempt < 3; attempt++ {
		if time.Now().Unix()+60 >= d.Execution.Deadline {
			return "failed", ""
		}
		req, err := http.NewRequestWithContext(ctx, "POST", d.URL, bytes.NewReader(d.Data))
		if err != nil {
			return "failed", ""
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+d.Token)
		req.GetBody = nil
		resp, err := d.Storage.egress.Do(req, d.Options)
		if err != nil {
			return "unknown", ""
		}
		var ack struct{ ID, Handle string }
		err = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&ack)
		resp.Body.Close()
		if (resp.StatusCode == 429 || resp.StatusCode == 503) && resp.Header.Get("X-Execution-State") == "unclaimed" {
			if _, err = d.Storage.ExecutionObject(ctx, d.Execution.Key(), "claim"); !errors.Is(err, domain.ErrNotFound) {
				return "unknown", ""
			}
			if attempt == 2 {
				return "failed", ""
			}
			select {
			case <-ctx.Done():
				return "failed", ""
			case <-time.After(time.Second << attempt):
			}
			continue
		}
		if err != nil || resp.StatusCode != 202 || ack.ID != d.Execution.Request || !executionHandle.MatchString(ack.Handle) {
			return "unknown", ""
		}
		return "accepted", ack.Handle
	}
	return "unknown", ""
}
