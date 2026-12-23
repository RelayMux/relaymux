package media

import (
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"path"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/ops"
)

const defaultTransientInputTTL = 2 * time.Hour

// TransientInput describes a private, non-customer-visible temporary input staged in S3/R2
// (never persisted in media_assets and never signed for customer download).
type TransientInput struct {
	StorageKey  string
	ContentType string
	SizeBytes   int64
	SHA256      string
	ExpiresAt   time.Time
}

// CheckAvailable verifies that private S3/R2 media custody is enabled and configured.
func (s *Service) CheckAvailable(ctx context.Context) (domain.S3Config, error) {
	cfg, _, err := s.s3Client(ctx)
	return cfg, err
}

// StageTransientInput streams an uploaded transcription input directly to an isolated
// `tmp/transcriptions/<year>/<month>/<id>.<ext>` S3 object without writing to media_assets.
func (s *Service) StageTransientInput(
	ctx context.Context,
	id string,
	ext string,
	contentType string,
	body io.Reader,
	sizeBytes int64,
	shaHex string,
	ttl time.Duration,
) (TransientInput, error) {
	_, client, err := s.s3Client(ctx)
	if err != nil {
		return TransientInput{}, err
	}
	if sizeBytes <= 0 {
		return TransientInput{}, fmt.Errorf("%w: transient input must be non-empty", domain.ErrInvalidConfig)
	}
	if ttl <= 0 {
		ttl = defaultTransientInputTTL
	}
	cleanExt := strings.ToLower(strings.TrimSpace(ext))
	if cleanExt == "" || !strings.HasPrefix(cleanExt, ".") {
		cleanExt = extensionForContentType(contentType)
	}
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		cleanID = "tx_" + rand.Text()
	}
	now := s.nowFn()
	relKey := path.Join("tmp", "transcriptions", now.Format("2006"), now.Format("01"), cleanID+cleanExt)
	storageKey := client.BuildKey(relKey)
	ct := sanitizeContentType(contentType, "", cleanID+cleanExt)

	if err := client.PutObject(ctx, storageKey, body, sizeBytes, ct, shaHex); err != nil {
		return TransientInput{}, err
	}
	expiresAt := now.Add(ttl)
	s.trackTransientInput(storageKey, expiresAt)
	return TransientInput{
		StorageKey:  storageKey,
		ContentType: ct,
		SizeBytes:   sizeBytes,
		SHA256:      shaHex,
		ExpiresAt:   expiresAt,
	}, nil
}

// OpenTransientInput opens a streaming S3 reader for a private transient transcription object.
// It rejects any key outside the isolated `tmp/transcriptions/` namespace.
func (s *Service) OpenTransientInput(ctx context.Context, storageKey string) (*ops.ObjectStream, error) {
	if !isTransientTranscriptionKey(storageKey) {
		return nil, fmt.Errorf("%w: invalid transient input storage key", domain.ErrInvalidConfig)
	}
	_, client, err := s.s3Client(ctx)
	if err != nil {
		return nil, err
	}
	return client.GetObject(ctx, storageKey)
}

// DeleteTransientInput deletes an isolated transient transcription input from S3/R2.
// It refuses to touch customer media_assets keys (such as `assets/...`).
func (s *Service) DeleteTransientInput(ctx context.Context, storageKey string) error {
	storageKey = strings.TrimSpace(storageKey)
	if !isTransientTranscriptionKey(storageKey) {
		return nil
	}
	s.untrackTransientInput(storageKey)
	_, client, err := s.s3Client(ctx)
	if err != nil {
		return err
	}
	return client.DeleteObject(ctx, storageKey)
}

// CleanupExpiredTransientInputs deletes tracked transient objects past their TTL.
func (s *Service) CleanupExpiredTransientInputs(ctx context.Context) int {
	now := s.nowFn()
	var due []string
	s.transientMu.Lock()
	for key, exp := range s.transientInputs {
		if !exp.After(now) {
			due = append(due, key)
		}
	}
	s.transientMu.Unlock()
	if len(due) == 0 {
		return 0
	}
	_, client, err := s.s3Client(ctx)
	if err != nil || client == nil {
		return 0
	}
	cleaned := 0
	for _, key := range due {
		if delErr := client.DeleteObject(ctx, key); delErr == nil {
			s.untrackTransientInput(key)
			cleaned++
		}
	}
	return cleaned
}

// InspectAssetForUser verifies that assetID belongs to userID, is ready, and has not expired.
// Missing, expired, or cross-tenant assets uniformly return domain.ErrNotFound.
func (s *Service) InspectAssetForUser(ctx context.Context, assetID, userID string) (domain.MediaAsset, domain.S3Config, error) {
	cfg, _, err := s.s3Client(ctx)
	if err != nil {
		return domain.MediaAsset{}, cfg, err
	}
	assetID = strings.TrimSpace(assetID)
	userID = strings.TrimSpace(userID)
	if assetID == "" || userID == "" {
		return domain.MediaAsset{}, cfg, domain.ErrNotFound
	}
	asset, err := s.store.GetMediaAsset(ctx, assetID)
	if err != nil {
		return domain.MediaAsset{}, cfg, domain.ErrNotFound
	}
	now := s.nowFn()
	if asset.UserID != userID || asset.Status != domain.MediaReady || !asset.ExpiresAt.After(now) {
		return domain.MediaAsset{}, cfg, domain.ErrNotFound
	}
	return asset, cfg, nil
}

func (s *Service) trackTransientInput(storageKey string, expiresAt time.Time) {
	s.transientMu.Lock()
	defer s.transientMu.Unlock()
	if s.transientInputs == nil {
		s.transientInputs = map[string]time.Time{}
	}
	s.transientInputs[storageKey] = expiresAt
}

func (s *Service) untrackTransientInput(storageKey string) {
	s.transientMu.Lock()
	defer s.transientMu.Unlock()
	delete(s.transientInputs, storageKey)
}

func isTransientTranscriptionKey(storageKey string) bool {
	k := strings.TrimSpace(storageKey)
	if k == "" || strings.Contains(k, "..") {
		return false
	}
	return strings.HasPrefix(k, "tmp/transcriptions/") || strings.Contains(k, "/tmp/transcriptions/")
}
