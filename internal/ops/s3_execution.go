package ops

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/url"
	"strconv"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

// ExecutionRoot pins the bucket and prefix, without exposing the address in a build.
func (c *S3Client) ExecutionRoot() string {
	raw, _ := c.objectURL(c.BuildKey("compute/executions/"))
	h := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(h[:])
}

// Presign exactly one operation. The conditional header is part of the signature.
func (c *S3Client) executionURL(method, key string, exclusive bool, until int64) (string, error) {
	now := c.nowFn().UTC()
	ttl := until - now.Unix()
	if ttl <= 0 || ttl > domain.ExecutionSeconds+120 {
		return "", domain.ErrInvalidConfig
	}
	raw, err := c.objectURL(c.BuildKey("compute/executions/" + key))
	if err != nil {
		return "", err
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	date, stamp := now.Format("20060102"), now.Format("20060102T150405Z")
	q := u.Query()
	q.Set("X-Amz-Algorithm", "AWS4-HMAC-SHA256")
	q.Set("X-Amz-Credential", c.cfg.AccessKeyID+"/"+date+"/"+c.cfg.Region+"/s3/aws4_request")
	q.Set("X-Amz-Date", stamp)
	q.Set("X-Amz-Expires", strconv.FormatInt(ttl, 10))
	headers := map[string]string{"host": u.Host}
	signed := "host"
	if exclusive {
		headers["if-none-match"] = "*"
		signed += ";if-none-match"
	}
	q.Set("X-Amz-SignedHeaders", signed)
	u.RawQuery = awsCanonicalQuery(q)
	auth := BuildSigV4Authorization(method, u, headers, "UNSIGNED-PAYLOAD", c.cfg.AccessKeyID, c.cfg.SecretAccessKey, c.cfg.Region, "s3", stamp, date)
	_, signature, ok := strings.Cut(auth, "Signature=")
	if !ok {
		return "", domain.ErrInvalidConfig
	}
	return u.String() + "&X-Amz-Signature=" + signature, nil
}

func (c *S3Client) DeliveryURLs(key string, until int64) (map[string]string, error) {
	out := map[string]string{}
	for _, part := range []string{"claim", "read_claim", "result", "progress"} {
		method, file := "PUT", part
		if part == "read_claim" {
			method, file = "GET", "claim"
		}
		u, err := c.executionURL(method, key+"/"+file, part == "claim" || part == "result", until)
		if err != nil {
			return nil, err
		}
		out[part] = u
	}
	return out, nil
}

func (c *S3Client) ExecutionObject(ctx context.Context, key, part string) ([]byte, error) {
	obj, err := c.GetObject(ctx, c.BuildKey("compute/executions/"+key+"/"+part))
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, domain.ErrNotFound
		}
		return nil, domain.ErrMediaUnavailable
	}
	defer obj.Body.Close()
	limit := int64(4096)
	if part == "result" {
		limit = 16 << 20
	}
	raw, err := io.ReadAll(io.LimitReader(obj.Body, limit+1))
	if err != nil || int64(len(raw)) > limit {
		return nil, domain.ErrMediaUnavailable
	}
	return raw, nil
}

// ExecutionMediaURL is consumed by trusted gateway media staging only.
func (c *S3Client) ExecutionMediaURL(e store.Execution) (string, error) {
	return c.executionURL("GET", e.Key()+"/media", false, c.nowFn().Unix()+120)
}

func (c *S3Client) OpenExecutionMedia(ctx context.Context, e store.Execution) (*ObjectStream, error) {
	return c.GetObject(ctx, c.BuildKey("compute/executions/"+e.Key()+"/media"))
}

func (c *S3Client) DeleteExecutionMedia(ctx context.Context, e store.Execution) error {
	return c.DeleteObject(ctx, c.BuildKey("compute/executions/"+e.Key()+"/media"))
}

func (c *S3Client) DeleteExecution(ctx context.Context, key string) error {
	for _, part := range []string{"result", "progress", "claim"} {
		if err := c.DeleteObject(ctx, c.BuildKey("compute/executions/"+key+"/"+part)); err != nil && !errors.Is(err, domain.ErrNotFound) {
			return domain.ErrMediaUnavailable
		}
	}
	return nil
}
