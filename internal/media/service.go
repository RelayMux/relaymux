package media

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/ops"
	"github.com/RelayMux/relaymux/internal/store"
)

const (
	defaultMaxStageBytes int64 = 256 << 20 // 256 MiB
	defaultSignedTTLSec        = 900       // 15 minutes
	maxUploadTime              = 4 * time.Minute
	stagingGrace               = 5 * time.Minute // Longer than a live upload and its cleanup.
)

// StageURLRequest describes an upstream vendor media URL to stage into private S3/R2 custody.
type StageURLRequest struct {
	TaskID         string
	UserID         string
	SourceURL      string
	ContentType    string
	FilenameHint   string
	AuthHeader     string
	AuthHeaderName string
	AllowedOrigin  string
	PostJSON       string
	EgressOpts     egress.RequestOptions
	MaxBytes       int64
}

// StageBytesRequest describes in-memory media bytes (e.g. b64_json image or TTS audio) to stage.
type StageBytesRequest struct {
	TaskID      string
	UserID      string
	Data        []byte
	ContentType string
}

// StagedAsset is returned to internal callers with a white-label signed relative URL path.
type StagedAsset struct {
	Asset       domain.MediaAsset `json:"asset"`
	SignedPath  string            `json:"signed_path"`
	ExpiresUnix int64             `json:"expires_unix"`
}

// StageError carries only safe diagnostics across the plugin boundary.
type StageError struct {
	AssetID, Phase, Category string
	UploadMS, MarkReadyMS    int64
	CleanupPending           bool
}

func (e *StageError) Error() string { return "media staging failed during " + e.Phase }
func (e *StageError) Unwrap() error { return domain.ErrMediaUnavailable }
func (e *StageError) Is(target error) bool {
	return target == context.DeadlineExceeded && e.Category == "timeout"
}

// OpenedAsset wraps a streaming S3/R2 object ready to write to an HTTP response.
type OpenedAsset struct {
	Asset           domain.MediaAsset
	Stream          *ops.ObjectStream
	ContentType     string
	ForceAttachment bool
	CacheMaxAgeSec  int64
}

// Service manages S3/R2 white-label media custody and short-lived HMAC-signed URLs.
type Service struct {
	store           *store.Store
	egress          *egress.Pool
	signKey         []byte
	nowFn           func() time.Time
	transientMu     sync.Mutex
	transientInputs map[string]time.Time
}

// NewService constructs a white-label media custody service.
func NewService(st *store.Store, pool *egress.Pool) *Service {
	if pool == nil {
		pool = egress.NewPool(egress.Options{})
	}
	return &Service{
		store:           st,
		egress:          pool,
		signKey:         st.DeriveSubkey("media-url-v1"),
		nowFn:           func() time.Time { return time.Now().UTC() },
		transientInputs: map[string]time.Time{},
	}
}

// SignPath creates a white-label signed URL path (`/v1/media/{id}?exp=...&sig=...`).
func (s *Service) SignPath(assetID string, ttl time.Duration) (string, int64) {
	if ttl <= 0 {
		ttl = defaultSignedTTLSec * time.Second
	}
	exp := s.nowFn().Add(ttl).Unix()
	sig := s.computeSig(assetID, exp)
	return fmt.Sprintf("/v1/media/%s?exp=%d&sig=%s", assetID, exp, sig), exp
}

// VerifySignature checks the HMAC-SHA256 signature and expiration timestamp in constant time.
func (s *Service) VerifySignature(assetID string, expUnix int64, sigHex string) error {
	assetID = strings.TrimSpace(assetID)
	sigHex = strings.TrimSpace(sigHex)
	if assetID == "" || expUnix <= 0 || sigHex == "" {
		return domain.ErrInvalidSignature
	}
	if s.nowFn().Unix() > expUnix {
		return domain.ErrInvalidSignature
	}
	got, err := hex.DecodeString(sigHex)
	if err != nil {
		return domain.ErrInvalidSignature
	}
	expected := s.computeSigBytes(assetID, expUnix)
	if !hmac.Equal(got, expected) {
		return domain.ErrInvalidSignature
	}
	return nil
}

// StageFromURL fetches upstream media strictly via internal/egress (SSRF + proxy isolated),
// streams it to private S3/R2 custody, and returns a short-lived white-label signed path.
// The upstream SourceURL is never persisted or returned to customers.
func (s *Service) StageFromURL(ctx context.Context, req StageURLRequest) (StagedAsset, error) {
	cfg, client, err := s.s3Client(ctx)
	if err != nil {
		return StagedAsset{}, err
	}
	if strings.TrimSpace(req.UserID) == "" || strings.TrimSpace(req.SourceURL) == "" {
		return StagedAsset{}, fmt.Errorf("%w: user_id and source_url are required", domain.ErrInvalidConfig)
	}
	maxBytes := cfg.MaxStageBytes
	if maxBytes <= 0 {
		maxBytes = defaultMaxStageBytes
	}
	if req.MaxBytes > 0 && req.MaxBytes < maxBytes {
		maxBytes = req.MaxBytes
	}

	method := http.MethodGet
	var body io.Reader
	if req.PostJSON != "" {
		if !SameOriginURL(req.SourceURL, req.AllowedOrigin) {
			return StagedAsset{}, fmt.Errorf("%w: audio POST must use provider origin", domain.ErrEgressBlocked)
		}
		method, body = http.MethodPost, strings.NewReader(req.PostJSON)
	}
	httpReq, err := http.NewRequestWithContext(ctx, method, strings.TrimSpace(req.SourceURL), body)
	if err != nil {
		return StagedAsset{}, fmt.Errorf("%w: invalid source media url", domain.ErrInvalidConfig)
	}
	if method == http.MethodPost {
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set("Accept", "audio/*, application/octet-stream")
	}
	egressOpts := req.EgressOpts
	if httpReq.URL.User != nil {
		return StagedAsset{}, fmt.Errorf("%w: credentials in media URL", domain.ErrEgressBlocked)
	}
	if authHeader := strings.TrimSpace(req.AuthHeader); authHeader != "" {
		if strings.TrimSpace(req.AllowedOrigin) == "" || !SameOriginURL(req.SourceURL, req.AllowedOrigin) {
			return StagedAsset{}, fmt.Errorf("%w: protected media download refused across origins", domain.ErrEgressBlocked)
		}
		name := http.CanonicalHeaderKey(strings.TrimSpace(req.AuthHeaderName))
		switch name {
		case "", "Authorization":
			name = "Authorization"
		case "Api-Key", "X-Api-Key", "X-Goog-Api-Key", "Xi-Api-Key", "X-Ark-Api-Key":
		default:
			return StagedAsset{}, fmt.Errorf("%w: unsupported media authentication header", domain.ErrEgressBlocked)
		}
		httpReq.Header.Set(name, authHeader)
		egressOpts.ExtraSecrets = append([]string{}, egressOpts.ExtraSecrets...)
		egressOpts.ExtraSecrets = append(egressOpts.ExtraSecrets, authHeader)
		if tok := strings.TrimSpace(strings.TrimPrefix(authHeader, "Bearer ")); tok != "" && tok != authHeader {
			egressOpts.ExtraSecrets = append(egressOpts.ExtraSecrets, tok)
		}
	}
	resp, err := s.egress.Do(httpReq, egressOpts)
	if err != nil {
		return StagedAsset{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return StagedAsset{}, fmt.Errorf("%w: upstream media fetch returned status %d", domain.ErrMediaUnavailable, resp.StatusCode)
	}
	if resp.ContentLength > maxBytes {
		return StagedAsset{}, fmt.Errorf("%w: media exceeds %d byte staging cap", domain.ErrInvalidConfig, maxBytes)
	}
	if method == http.MethodPost {
		kind := sanitizeContentType(resp.Header.Get("Content-Type"), "", "")
		if strings.HasPrefix(kind, "audio/") {
			req.ContentType = kind
		} else if kind != "application/octet-stream" {
			return StagedAsset{}, fmt.Errorf("%w: speech response is not audio", domain.ErrMediaUnavailable)
		}
	}

	// Spool to a private temp file so large videos use O(1) memory while producing exact size + SHA-256 for SigV4.
	tmpFile, err := os.CreateTemp("", "relaymux-media-*")
	if err != nil {
		return StagedAsset{}, fmt.Errorf("create temp staging file: %w", err)
	}
	tmpPath := tmpFile.Name()
	defer func() {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
	}()

	hasher := sha256.New()
	limited := io.LimitReader(resp.Body, maxBytes+1)
	written, err := io.Copy(io.MultiWriter(tmpFile, hasher), limited)
	if err != nil {
		return StagedAsset{}, fmt.Errorf("read upstream media: %w", err)
	}
	if written > maxBytes {
		return StagedAsset{}, fmt.Errorf("%w: media exceeds %d byte staging cap", domain.ErrInvalidConfig, maxBytes)
	}
	if _, err := tmpFile.Seek(0, io.SeekStart); err != nil {
		return StagedAsset{}, err
	}

	ct := sanitizeContentType(req.ContentType, resp.Header.Get("Content-Type"), req.FilenameHint)
	if ct == "application/octet-stream" && written > 0 {
		var sniff [512]byte
		n, _ := tmpFile.Read(sniff[:])
		if n > 0 {
			ct = sanitizeContentType(http.DetectContentType(sniff[:n]), "", "")
		}
		if _, err := tmpFile.Seek(0, io.SeekStart); err != nil {
			return StagedAsset{}, err
		}
	}

	shaHex := hex.EncodeToString(hasher.Sum(nil))
	return s.uploadAndPersist(ctx, cfg, client, req.TaskID, req.UserID, ct, tmpFile, written, shaHex)
}

// StageBytes uploads already-buffered bytes (e.g. b64_json image or TTS audio) into private S3/R2 custody.
func (s *Service) StageBytes(ctx context.Context, req StageBytesRequest) (StagedAsset, error) {
	cfg, client, err := s.s3Client(ctx)
	if err != nil {
		return StagedAsset{}, err
	}
	if strings.TrimSpace(req.UserID) == "" {
		return StagedAsset{}, fmt.Errorf("%w: user_id is required", domain.ErrInvalidConfig)
	}
	maxBytes := cfg.MaxStageBytes
	if maxBytes <= 0 {
		maxBytes = defaultMaxStageBytes
	}
	if int64(len(req.Data)) > maxBytes {
		return StagedAsset{}, fmt.Errorf("%w: media exceeds %d byte staging cap", domain.ErrInvalidConfig, maxBytes)
	}
	ct := sanitizeContentType(req.ContentType, "", "")
	if ct == "application/octet-stream" && len(req.Data) > 0 {
		ct = sanitizeContentType(http.DetectContentType(req.Data), "", "")
	}
	sum := sha256.Sum256(req.Data)
	shaHex := hex.EncodeToString(sum[:])
	return s.uploadAndPersist(ctx, cfg, client, req.TaskID, req.UserID, ct, bytes.NewReader(req.Data), int64(len(req.Data)), shaHex)
}

// VerifyAndOpen validates a signed white-label media request and opens a streaming S3/R2 reader.
func (s *Service) VerifyAndOpen(ctx context.Context, assetID string, expUnix int64, sigHex string) (*OpenedAsset, error) {
	return s.VerifyAndOpenRange(ctx, assetID, expUnix, sigHex, "")
}

func (s *Service) VerifyAndOpenRange(ctx context.Context, assetID string, expUnix int64, sigHex, rangeHeader string) (*OpenedAsset, error) {
	if err := s.VerifySignature(assetID, expUnix, sigHex); err != nil {
		return nil, err
	}
	return s.openAsset(ctx, assetID, "", expUnix, rangeHeader)
}

// OpenAssetForUser opens private custody using the authenticated owner instead of a URL signature.
func (s *Service) OpenAssetForUser(ctx context.Context, assetID, userID string) (*OpenedAsset, error) {
	return s.OpenAssetForUserRange(ctx, assetID, userID, "")
}

func (s *Service) OpenAssetForUserRange(ctx context.Context, assetID, userID, rangeHeader string) (*OpenedAsset, error) {
	if userID == "" {
		return nil, domain.ErrNotFound
	}
	return s.openAsset(ctx, assetID, userID, 0, rangeHeader)
}

func (s *Service) openAsset(ctx context.Context, assetID, userID string, expUnix int64, rangeHeader string) (*OpenedAsset, error) {
	asset, err := s.store.GetMediaAsset(ctx, assetID)
	if err != nil {
		return nil, err
	}
	now := s.nowFn()
	if (userID != "" && asset.UserID != userID) || asset.Status != domain.MediaReady || !asset.ExpiresAt.After(now) {
		return nil, domain.ErrNotFound
	}
	opened := &OpenedAsset{Asset: asset, ContentType: asset.ContentType}
	size := asset.SizeBytes
	if size == 0 && asset.SHA256 == "" {
		size = -1
	}
	if err := ops.ValidateByteRangeBounds(rangeHeader, size); err != nil {
		return opened, err
	}
	_, client, err := s.s3Client(ctx)
	if err != nil {
		return nil, err
	}
	stream, err := client.GetObjectRange(ctx, asset.StorageKey, rangeHeader)
	opened.Stream = stream
	if errors.Is(err, domain.ErrRangeNotSatisfiable) {
		return opened, err
	}
	if err != nil {
		return nil, err
	}
	remaining := expUnix - now.Unix()
	if remaining < 0 {
		remaining = 0
	}
	if remaining > defaultSignedTTLSec {
		remaining = defaultSignedTTLSec
	}
	ct := asset.ContentType
	if ct == "" {
		ct = stream.ContentType
	}
	if ct == "" {
		ct = "application/octet-stream"
	}
	opened.ContentType = ct
	opened.ForceAttachment = mustForceAttachment(ct)
	opened.CacheMaxAgeSec = remaining
	return opened, nil
}

// CleanupExpired also reclaims interrupted or quarantined uploads after stagingGrace.
func (s *Service) CleanupExpired(ctx context.Context) (int, error) {
	cleaned := s.CleanupExpiredTransientInputs(ctx)
	now := s.nowFn()
	assets, err := s.store.ListMediaCleanupCandidates(ctx, now, now.Add(-stagingGrace), 100)
	if err != nil || len(assets) == 0 {
		return cleaned, err
	}
	_, client, err := s.s3Client(ctx)
	if err != nil {
		return cleaned, domain.ErrMediaUnavailable
	}
	for _, asset := range assets {
		done, cleanupErr := s.deleteAsset(ctx, client, asset, false)
		if done {
			cleaned++
		}
		err = errors.Join(err, cleanupErr)
	}
	return cleaned, err
}

func (s *Service) deleteAsset(ctx context.Context, client *ops.S3Client, asset domain.MediaAsset, retry bool) (bool, error) {
	if asset.Status != domain.MediaExpired {
		ok, err := s.store.TransitionMediaAssetStatus(ctx, asset.ID, asset.Status, domain.MediaExpired, s.nowFn())
		if err != nil || !ok {
			return false, err
		}
	}
	if err := client.DeleteObject(ctx, asset.StorageKey); err != nil {
		return false, domain.ErrMediaUnavailable
	}
	if retry {
		return false, nil // A PUT without a receipt could still commit after this DELETE.
	}
	return s.store.TransitionMediaAssetStatus(ctx, asset.ID, domain.MediaExpired, domain.MediaDeleted, s.nowFn())
}

// ParseExpiry parses the unix timestamp query parameter safely.
func ParseExpiry(raw string) (int64, error) {
	v, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || v <= 0 {
		return 0, domain.ErrInvalidSignature
	}
	return v, nil
}

func (s *Service) uploadAndPersist(
	ctx context.Context,
	cfg domain.S3Config,
	client *ops.S3Client,
	taskID string,
	userID string,
	contentType string,
	body io.Reader,
	sizeBytes int64,
	shaHex string,
) (StagedAsset, error) {
	ctx, cancel := context.WithTimeout(ctx, maxUploadTime)
	defer cancel()
	now := s.nowFn()
	ext := extensionForContentType(contentType)
	var taskPtr *string
	if t := strings.TrimSpace(taskID); t != "" {
		taskPtr = &t
	}
	expiresAt := now.Add(time.Duration(cfg.RetentionDays) * 24 * time.Hour)
	// Workers can upload identical bytes during the same clock tick.
	relKey := path.Join("assets", now.Format("2006"), now.Format("01"), shaHex[:12]+"-"+rand.Text()+ext)
	storageKey := client.BuildKey(relKey)

	created, err := s.store.CreateMediaAsset(ctx, domain.MediaAsset{
		TaskID:      taskPtr,
		UserID:      userID,
		StorageKey:  storageKey,
		ContentType: contentType,
		SizeBytes:   0,
		SHA256:      "",
		Status:      domain.MediaStaging,
		ExpiresAt:   expiresAt,
	})
	if err != nil {
		return StagedAsset{}, err
	}

	stage := &StageError{AssetID: created.ID, Phase: "object_upload", Category: "storage"}
	start := time.Now()
	err = client.PutObject(ctx, storageKey, body, sizeBytes, contentType, shaHex)
	stage.UploadMS = time.Since(start).Milliseconds()
	var ready domain.MediaAsset
	if err == nil {
		stage.Phase, stage.Category = "db_mark_ready", "database"
		start = time.Now()
		ready, err = s.store.MarkMediaAssetReady(ctx, created.ID, contentType, sizeBytes, shaHex)
		stage.MarkReadyMS = time.Since(start).Milliseconds()
	}
	if err != nil {
		var timeout net.Error
		switch {
		case errors.Is(ctx.Err(), context.DeadlineExceeded), errors.Is(err, context.DeadlineExceeded), errors.As(err, &timeout) && timeout.Timeout():
			stage.Category = "timeout"
		case errors.Is(ctx.Err(), context.Canceled), errors.Is(err, context.Canceled):
			stage.Category = "cancelled"
		}
		retry := stage.Phase == "object_upload"
		cleanupCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer stop()
		_, cleanupErr := s.deleteAsset(cleanupCtx, client, created, retry)
		stage.CleanupPending = retry || cleanupErr != nil
		return StagedAsset{}, stage
	}
	signedPath, exp := s.SignPath(ready.ID, time.Duration(cfg.SignedURLTTLSec)*time.Second)
	return StagedAsset{
		Asset:       ready,
		SignedPath:  signedPath,
		ExpiresUnix: exp,
	}, nil
}

func (s *Service) s3Client(ctx context.Context) (domain.S3Config, *ops.S3Client, error) {
	cfg, err := s.store.MediaS3Settings(ctx, true)
	if err != nil {
		return domain.S3Config{}, nil, err
	}
	client, err := ops.NewS3Client(cfg, s.egress)
	if err != nil {
		if errors.Is(err, domain.ErrMediaUnavailable) {
			return cfg, nil, err
		}
		return cfg, nil, fmt.Errorf("%w: %v", domain.ErrMediaUnavailable, err)
	}
	return cfg, client, nil
}

func (s *Service) computeSig(assetID string, expUnix int64) string {
	return hex.EncodeToString(s.computeSigBytes(assetID, expUnix))
}

func (s *Service) computeSigBytes(assetID string, expUnix int64) []byte {
	mac := hmac.New(sha256.New, s.signKey)
	_, _ = fmt.Fprintf(mac, "%s:%d", assetID, expUnix)
	return mac.Sum(nil)
}

func sanitizeContentType(preferred, fallback, filenameHint string) string {
	for _, cand := range []string{preferred, fallback} {
		cand = strings.TrimSpace(cand)
		if cand == "" {
			continue
		}
		mediaType, params, err := mime.ParseMediaType(cand)
		if err == nil && mediaType != "" {
			mt := strings.ToLower(mediaType)
			if mt == "text/plain" && strings.EqualFold(strings.TrimSpace(params["charset"]), "utf-8") {
				return "text/plain; charset=utf-8"
			}
			return mt
		}
	}
	if ext := strings.ToLower(path.Ext(strings.TrimSpace(filenameHint))); ext != "" {
		if mt := mime.TypeByExtension(ext); mt != "" {
			if mediaType, _, err := mime.ParseMediaType(mt); err == nil && mediaType != "" {
				return strings.ToLower(mediaType)
			}
		}
	}
	return "application/octet-stream"
}

func extensionForContentType(ct string) string {
	base := strings.ToLower(strings.TrimSpace(ct))
	if semi := strings.IndexByte(base, ';'); semi >= 0 {
		base = strings.TrimSpace(base[:semi])
	}
	switch base {
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	case "video/mp4":
		return ".mp4"
	case "video/webm":
		return ".webm"
	case "audio/mpeg", "audio/mp3":
		return ".mp3"
	case "audio/wav", "audio/x-wav":
		return ".wav"
	case "audio/ogg":
		return ".ogg"
	case "audio/flac":
		return ".flac"
	case "audio/midi", "audio/x-midi", "audio/mid":
		return ".mid"
	case "application/json":
		return ".json"
	case "text/plain":
		return ".txt"
	default:
		return ".bin"
	}
}

func mustForceAttachment(ct string) bool {
	ct = strings.ToLower(strings.TrimSpace(ct))
	return strings.Contains(ct, "html") ||
		strings.Contains(ct, "svg") ||
		strings.Contains(ct, "javascript") ||
		strings.Contains(ct, "xml")
}

// SameOriginURL compares normalized media origins, including effective ports.
func SameOriginURL(a, b string) bool {
	ua, errA := url.Parse(strings.TrimSpace(a))
	ub, errB := url.Parse(strings.TrimSpace(b))
	if errA != nil || errB != nil || ua.Host == "" || ub.Host == "" || ua.User != nil || ub.User != nil {
		return false
	}
	return canonicalOrigin(ua) == canonicalOrigin(ub)
}

func canonicalOrigin(u *url.URL) string {
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if port == "" || (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		return scheme + "://" + host
	}
	return scheme + "://" + net.JoinHostPort(host, port)
}
