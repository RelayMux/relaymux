package media

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/ops"
)

const (
	// MaxItemStageTime caps a single media item's staging lifetime strictly below stagingGrace.
	MaxItemStageTime           = 4 * time.Minute
	stagingGrace               = 5 * time.Minute // Longer than a live upload and its cleanup.
	defaultFetchHeaderTimeout  = 30 * time.Second
	defaultDownloadIdleTimeout = 30 * time.Second
	defaultUploadIdleTimeout   = 30 * time.Second
	defaultUploadCommitTimeout = 45 * time.Second
	maxUploadAttempts          = 2
)

// TransferTimeouts configures per-item media staging limits and progress-driven timeouts.
type TransferTimeouts struct {
	MaxItemStageTime    time.Duration
	FetchHeaderTimeout  time.Duration
	DownloadIdleTimeout time.Duration
	UploadIdleTimeout   time.Duration
	UploadCommitTimeout time.Duration
}

// Option customizes a media custody Service.
type Option func(*Service)

// WithTransferTimeouts overrides default progress-driven staging timeouts.
func WithTransferTimeouts(t TransferTimeouts) Option {
	return func(s *Service) {
		s.timeouts = t.normalized()
	}
}

func defaultTransferTimeouts() TransferTimeouts {
	return TransferTimeouts{
		MaxItemStageTime:    MaxItemStageTime,
		FetchHeaderTimeout:  defaultFetchHeaderTimeout,
		DownloadIdleTimeout: defaultDownloadIdleTimeout,
		UploadIdleTimeout:   defaultUploadIdleTimeout,
		UploadCommitTimeout: defaultUploadCommitTimeout,
	}
}

func (t TransferTimeouts) normalized() TransferTimeouts {
	if t.MaxItemStageTime <= 0 {
		t.MaxItemStageTime = MaxItemStageTime
	}
	if maxAllowed := stagingGrace - time.Second; t.MaxItemStageTime > maxAllowed {
		t.MaxItemStageTime = maxAllowed
	}
	if t.FetchHeaderTimeout <= 0 {
		t.FetchHeaderTimeout = defaultFetchHeaderTimeout
	}
	if t.DownloadIdleTimeout <= 0 {
		t.DownloadIdleTimeout = defaultDownloadIdleTimeout
	}
	if t.UploadIdleTimeout <= 0 {
		t.UploadIdleTimeout = defaultUploadIdleTimeout
	}
	if t.UploadCommitTimeout <= 0 {
		t.UploadCommitTimeout = defaultUploadCommitTimeout
	}
	return t
}

// StageError carries only safe diagnostics across the plugin boundary.
// Source URLs, credentials, headers, and response bodies never enter this error.
type StageError struct {
	AssetID        string
	Phase          string
	Category       string
	DownloadMS     int64
	UploadMS       int64
	MarkReadyMS    int64
	HTTPStatus     int
	Attempts       int
	CleanupPending bool
	Cause          error
}

func (e *StageError) Error() string { return "media staging failed during " + e.Phase }

// Unwrap keeps callers on domain.ErrMediaUnavailable while preserving safe sentinel causes.
func (e *StageError) Unwrap() []error {
	if e.Cause != nil && e.Cause != domain.ErrMediaUnavailable {
		return []error{domain.ErrMediaUnavailable, e.Cause}
	}
	return []error{domain.ErrMediaUnavailable}
}

func (e *StageError) Is(target error) bool {
	return target == context.DeadlineExceeded && e.Category == "timeout"
}

// idleProgressReader cancels an active download when no bytes arrive for idle duration.
type idleProgressReader struct {
	r        io.Reader
	idle     time.Duration
	onExpire func()
	mu       sync.Mutex
	timer    *time.Timer
	gen      uint64
	expired  bool
	stopped  bool
}

func newIdleProgressReader(r io.Reader, idle time.Duration, onExpire func()) *idleProgressReader {
	pr := &idleProgressReader{r: r, idle: idle, onExpire: onExpire}
	pr.mu.Lock()
	pr.armLocked(idle)
	pr.mu.Unlock()
	return pr
}

func (pr *idleProgressReader) Read(p []byte) (int, error) {
	pr.mu.Lock()
	if pr.stopped {
		pr.mu.Unlock()
		return 0, context.Canceled
	}
	r := pr.r
	pr.mu.Unlock()

	n, err := r.Read(p)
	if n > 0 {
		pr.mu.Lock()
		if !pr.stopped && !pr.expired {
			pr.armLocked(pr.idle)
		}
		pr.mu.Unlock()
	}
	return n, err
}

func (pr *idleProgressReader) armLocked(d time.Duration) {
	if pr.timer != nil {
		pr.timer.Stop()
	}
	pr.gen++
	gen := pr.gen
	if d <= 0 {
		return
	}
	pr.timer = time.AfterFunc(d, func() {
		pr.mu.Lock()
		if pr.stopped || pr.gen != gen {
			pr.mu.Unlock()
			return
		}
		pr.expired = true
		pr.mu.Unlock()
		if pr.onExpire != nil {
			pr.onExpire()
		}
	})
}

func (pr *idleProgressReader) stop() {
	pr.mu.Lock()
	pr.stopped = true
	if pr.timer != nil {
		pr.timer.Stop()
	}
	pr.mu.Unlock()
}

func (pr *idleProgressReader) wasExpired() bool {
	pr.mu.Lock()
	defer pr.mu.Unlock()
	return pr.expired
}

// uploadProgressReader resets an idle timer as request body bytes are written and switches
// to commitTimeout once io.EOF is reached (or immediately for zero-byte bodies).
// After stop() returns, Read will never touch the underlying reader again.
type uploadProgressReader struct {
	r             io.Reader
	idleTimeout   time.Duration
	commitTimeout time.Duration
	onExpire      func()
	mu            sync.Mutex
	timer         *time.Timer
	gen           uint64
	committed     bool
	expired       bool
	stopped       bool
}

func newUploadProgressReader(r io.Reader, size int64, idle, commit time.Duration, onExpire func()) *uploadProgressReader {
	ur := &uploadProgressReader{
		r:             r,
		idleTimeout:   idle,
		commitTimeout: commit,
		onExpire:      onExpire,
	}
	ur.mu.Lock()
	if size == 0 {
		ur.committed = true
		ur.armLocked(ur.commitTimeout)
	} else {
		ur.armLocked(ur.idleTimeout)
	}
	ur.mu.Unlock()
	return ur
}

func (ur *uploadProgressReader) Read(p []byte) (int, error) {
	ur.mu.Lock()
	defer ur.mu.Unlock()
	if ur.stopped {
		return 0, context.Canceled
	}
	if ur.r == nil {
		if !ur.committed && !ur.expired {
			ur.committed = true
			ur.armLocked(ur.commitTimeout)
		}
		return 0, io.EOF
	}
	n, err := ur.r.Read(p)
	if !ur.stopped && !ur.expired {
		if err == io.EOF {
			if !ur.committed {
				ur.committed = true
				ur.armLocked(ur.commitTimeout)
			}
		} else if n > 0 && !ur.committed {
			ur.armLocked(ur.idleTimeout)
		}
	}
	return n, err
}

func (ur *uploadProgressReader) armLocked(d time.Duration) {
	if ur.timer != nil {
		ur.timer.Stop()
	}
	ur.gen++
	gen := ur.gen
	if d <= 0 {
		return
	}
	ur.timer = time.AfterFunc(d, func() {
		ur.mu.Lock()
		if ur.stopped || ur.gen != gen {
			ur.mu.Unlock()
			return
		}
		ur.expired = true
		ur.mu.Unlock()
		if ur.onExpire != nil {
			ur.onExpire()
		}
	})
}

func (ur *uploadProgressReader) stop() {
	ur.mu.Lock()
	ur.stopped = true
	if ur.timer != nil {
		ur.timer.Stop()
	}
	ur.mu.Unlock()
}

func (ur *uploadProgressReader) wasExpired() bool {
	ur.mu.Lock()
	defer ur.mu.Unlock()
	return ur.expired
}

func (s *Service) fetchAndSpool(
	itemCtx context.Context,
	httpReq *http.Request,
	egressOpts egress.RequestOptions,
	method string,
	contentTypeHint string,
	filenameHint string,
	maxBytes int64,
) (tmpFile *os.File, tmpPath string, written int64, ct string, shaHex string, downloadMS int64, err error) {
	stage := &StageError{Phase: "upstream_fetch", Category: "upstream"}
	if method == http.MethodGet && egressOpts.ResponseHeaderTimeout <= 0 {
		egressOpts.ResponseHeaderTimeout = s.timeouts.FetchHeaderTimeout
	}

	attemptCtx, cancelAttempt := context.WithCancel(itemCtx)
	defer cancelAttempt()

	resp, doErr := s.egress.Do(httpReq.WithContext(attemptCtx), egressOpts)
	if doErr != nil {
		classifyStageError(itemCtx, stage, doErr, false)
		return nil, "", 0, "", "", 0, stage
	}
	defer func() { _ = resp.Body.Close() }()

	stage.HTTPStatus = resp.StatusCode
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		stage.Category = "upstream_http"
		stage.Cause = domain.ErrMediaUnavailable
		return nil, "", 0, "", "", 0, stage
	}
	if resp.ContentLength > maxBytes {
		stage.Category = "invalid_config"
		stage.Cause = domain.ErrInvalidConfig
		return nil, "", 0, "", "", 0, stage
	}
	if method == http.MethodPost {
		kind := sanitizeContentType(resp.Header.Get("Content-Type"), "", "")
		if strings.HasPrefix(kind, "audio/") {
			contentTypeHint = kind
		} else if kind != "application/octet-stream" {
			stage.Category = "invalid_content"
			stage.Cause = domain.ErrMediaUnavailable
			return nil, "", 0, "", "", 0, stage
		}
	}

	// Spool to a private temp file so large videos use O(1) memory while producing exact size + SHA-256 for SigV4.
	tmpFile, err = os.CreateTemp("", "relaymux-media-*")
	if err != nil {
		stage.Phase = "upstream_download"
		stage.Category = "storage"
		stage.Cause = domain.ErrMediaUnavailable
		return nil, "", 0, "", "", 0, stage
	}
	tmpPath = tmpFile.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = tmpFile.Close()
			_ = os.Remove(tmpPath)
		}
	}()

	stage.Phase = "upstream_download"
	hasher := sha256.New()
	pr := newIdleProgressReader(resp.Body, s.timeouts.DownloadIdleTimeout, cancelAttempt)
	start := time.Now()
	limited := io.LimitReader(pr, maxBytes+1)
	written, err = io.Copy(io.MultiWriter(tmpFile, hasher), limited)
	stage.DownloadMS = time.Since(start).Milliseconds()
	pr.stop()
	idleExpired := pr.wasExpired()
	if err != nil {
		classifyStageError(itemCtx, stage, err, idleExpired)
		return nil, "", 0, "", "", stage.DownloadMS, stage
	}
	if written > maxBytes {
		stage.Category = "invalid_config"
		stage.Cause = domain.ErrInvalidConfig
		return nil, "", 0, "", "", stage.DownloadMS, stage
	}
	if _, err := tmpFile.Seek(0, io.SeekStart); err != nil {
		stage.Category = "storage"
		stage.Cause = domain.ErrMediaUnavailable
		return nil, "", 0, "", "", stage.DownloadMS, stage
	}

	ct = sanitizeContentType(contentTypeHint, resp.Header.Get("Content-Type"), filenameHint)
	if ct == "application/octet-stream" && written > 0 {
		var sniff [512]byte
		n, _ := tmpFile.Read(sniff[:])
		if n > 0 {
			ct = sanitizeContentType(http.DetectContentType(sniff[:n]), "", "")
		}
		if _, err := tmpFile.Seek(0, io.SeekStart); err != nil {
			stage.Category = "storage"
			stage.Cause = domain.ErrMediaUnavailable
			return nil, "", 0, "", "", stage.DownloadMS, stage
		}
	}

	cleanupTmp = false
	return tmpFile, tmpPath, written, ct, hex.EncodeToString(hasher.Sum(nil)), stage.DownloadMS, nil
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
	downloadMS int64,
) (StagedAsset, error) {
	itemCtx, cancelItem := context.WithTimeout(ctx, s.timeouts.MaxItemStageTime)
	defer cancelItem()

	now := s.nowFn()
	ext := extensionForContentType(contentType)
	var taskPtr *string
	if t := strings.TrimSpace(taskID); t != "" {
		taskPtr = &t
	}
	expiresAt := now.Add(time.Duration(cfg.RetentionDays) * 24 * time.Hour)
	seeker, canSeek := body.(io.ReadSeeker)

	stage := &StageError{DownloadMS: downloadMS}
	for attempt := 1; attempt <= maxUploadAttempts; attempt++ {
		stage.Attempts = attempt
		// Workers can upload identical bytes during the same clock tick; retries also use a fresh key.
		relKey := path.Join("assets", now.Format("2006"), now.Format("01"), shaHex[:12]+"-"+rand.Text()+ext)
		storageKey := client.BuildKey(relKey)

		stage.Phase, stage.Category, stage.HTTPStatus = "db_create", "database", 0
		created, err := s.store.CreateMediaAsset(itemCtx, domain.MediaAsset{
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
			classifyStageError(itemCtx, stage, err, false)
			return StagedAsset{}, stage
		}

		stage.AssetID = created.ID
		stage.Phase, stage.Category, stage.HTTPStatus = "object_upload", "storage", 0

		attemptCtx, cancelAttempt := context.WithCancel(itemCtx)
		ur := newUploadProgressReader(body, sizeBytes, s.timeouts.UploadIdleTimeout, s.timeouts.UploadCommitTimeout, cancelAttempt)
		start := time.Now()
		err = client.PutObject(attemptCtx, storageKey, ur, sizeBytes, contentType, shaHex)
		stage.UploadMS += time.Since(start).Milliseconds()
		ur.stop()
		attemptTimedOut := ur.wasExpired()
		cancelAttempt()

		var ready domain.MediaAsset
		if err == nil {
			stage.Phase, stage.Category = "db_mark_ready", "database"
			start = time.Now()
			ready, err = s.store.MarkMediaAssetReady(itemCtx, created.ID, contentType, sizeBytes, shaHex)
			stage.MarkReadyMS = time.Since(start).Milliseconds()
		}
		if err == nil {
			signedPath, exp := s.SignPath(ready.ID, time.Duration(cfg.SignedURLTTLSec)*time.Second)
			return StagedAsset{
				Asset:       ready,
				SignedPath:  signedPath,
				ExpiresUnix: exp,
			}, nil
		}

		classifyStageError(itemCtx, stage, err, attemptTimedOut)
		isUploadFailure := stage.Phase == "object_upload"
		cleanupCtx, stopCleanup := context.WithTimeout(context.WithoutCancel(itemCtx), 5*time.Second)
		_, cleanupErr := s.deleteAsset(cleanupCtx, client, created, isUploadFailure)
		stopCleanup()
		stage.CleanupPending = isUploadFailure || cleanupErr != nil

		if isUploadFailure && attempt < maxUploadAttempts && canSeek && isRetryableUploadErr(itemCtx, err, attemptTimedOut) {
			if _, seekErr := seeker.Seek(0, io.SeekStart); seekErr == nil {
				continue
			}
		}
		return StagedAsset{}, stage
	}
	return StagedAsset{}, stage
}

func classifyStageError(parentCtx context.Context, stage *StageError, err error, attemptTimedOut bool) {
	var statusErr *ops.S3StatusError
	if errors.As(err, &statusErr) {
		stage.HTTPStatus = statusErr.StatusCode
	}
	var timeout net.Error
	switch {
	case errors.Is(err, domain.ErrEgressBlocked):
		stage.Category = "egress_blocked"
		stage.Cause = domain.ErrEgressBlocked
	case errors.Is(err, domain.ErrInvalidConfig):
		stage.Category = "invalid_config"
		stage.Cause = domain.ErrInvalidConfig
	case attemptTimedOut, errors.Is(parentCtx.Err(), context.DeadlineExceeded), errors.Is(err, context.DeadlineExceeded), errors.As(err, &timeout) && timeout.Timeout():
		stage.Category = "timeout"
		stage.Cause = domain.ErrMediaUnavailable
	case errors.Is(parentCtx.Err(), context.Canceled), errors.Is(err, context.Canceled):
		stage.Category = "cancelled"
		stage.Cause = domain.ErrMediaUnavailable
	case statusErr != nil:
		stage.Category = "storage"
		stage.Cause = domain.ErrMediaUnavailable
	case errors.As(err, &timeout), errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, syscall.ECONNRESET), errors.Is(err, syscall.EPIPE):
		stage.Category = "network"
		stage.Cause = domain.ErrMediaUnavailable
	default:
		stage.Cause = domain.ErrMediaUnavailable
	}
}

func isRetryableUploadErr(parentCtx context.Context, err error, attemptTimedOut bool) bool {
	if parentCtx.Err() != nil {
		return false
	}
	if errors.Is(err, domain.ErrEgressBlocked) || errors.Is(err, domain.ErrInvalidConfig) {
		return false
	}
	var statusErr *ops.S3StatusError
	if errors.As(err, &statusErr) {
		return statusErr.StatusCode >= 500 && statusErr.StatusCode <= 599
	}
	if attemptTimedOut || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	if errors.Is(err, context.Canceled) {
		return false
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE)
}
