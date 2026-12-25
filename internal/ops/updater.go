package ops

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/store"
)

const (
	modeDev        = "dev"
	modeBinary     = "binary_systemd"
	modeDocker     = "docker_updater"
	modeManual     = "docker_manual"
	imagePrefix    = "ghcr.io/relaymux/relaymux:"
	updateCacheTTL = 30 * time.Minute
)

var (
	repoPattern     = regexp.MustCompile("^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$")
	versionPattern  = regexp.MustCompile("^v?(0|[1-9][0-9]*)\\.(0|[1-9][0-9]*)\\.(0|[1-9][0-9]*)(-[0-9A-Za-z-]+(\\.[0-9A-Za-z-]+)*)?(\\+[0-9A-Za-z-]+(\\.[0-9A-Za-z-]+)*)?$")
	imageTagPattern = regexp.MustCompile("^v?[0-9]+\\.[0-9]+\\.[0-9]+(-[a-zA-Z0-9.]+)?$")
)

type UpdateConfig struct {
	Version, Commit, Repo, APIBase, ProxyID string
	UpdaterEndpoint, UpdaterSecret          string
	AllowSelfUpdate                         bool
	computeImage                            bool
	AllowLoopbackHTTP                       bool
	execPath, dataDir                       string
	releaseTimeout                          time.Duration
	restart                                 func() error
}

func UpdateConfigFromEnv(version, commit string) UpdateConfig {
	return UpdateConfig{
		Version: version, Commit: commit,
		Repo: os.Getenv("RELAYMUX_UPDATE_REPO"), APIBase: os.Getenv("RELAYMUX_UPDATE_API_BASE"),
		ProxyID:         strings.TrimSpace(os.Getenv("RELAYMUX_UPDATE_PROXY_ID")),
		UpdaterEndpoint: os.Getenv("RELAYMUX_UPDATER_ENDPOINT"), UpdaterSecret: os.Getenv("RELAYMUX_UPDATER_SECRET"),
		AllowSelfUpdate: os.Getenv("RELAYMUX_ALLOW_SELF_UPDATE") == "1",
		computeImage:    os.Getenv("RELAYMUX_IMAGE_VARIANT") == "compute",
	}
}

// AllowLoopbackUpdateBase requires an explicit loopback CIDR covering the HTTP release host.
func AllowLoopbackUpdateBase(apiBase string, allowedCIDRs []netip.Prefix) bool {
	base, err := url.Parse(apiBase)
	if err != nil || base.Scheme != "http" {
		return false
	}
	host := base.Hostname()
	addr, _ := netip.ParseAddr(host)
	addr = addr.Unmap()
	for _, prefix := range allowedCIDRs {
		if !prefix.Masked().Addr().IsLoopback() {
			continue
		}
		if strings.EqualFold(host, "localhost") {
			if prefix.Contains(netip.AddrFrom4([4]byte{127, 0, 0, 1})) || prefix.Contains(netip.IPv6Loopback()) {
				return true
			}
		} else if addr.IsLoopback() && prefix.Contains(addr) {
			return true
		}
	}
	return false
}

type UpdateJob struct {
	ID            string    `json:"id"`
	TargetVersion string    `json:"target_version"`
	Stage         string    `json:"stage"`
	StartedAt     time.Time `json:"started_at"`
	Error         string    `json:"error,omitempty"`
	FailedStage   string    `json:"failed_stage,omitempty"`
	Rollback      string    `json:"rollback_status,omitempty"`
}

func (j UpdateJob) active() bool {
	return j.ID != "" && j.Stage != "completed" && j.Stage != "failed"
}

type UpdateStatus struct {
	CurrentVersion     string     `json:"current_version"`
	CurrentCommit      string     `json:"current_commit"`
	LatestVersion      string     `json:"latest_version"`
	HasUpdate          bool       `json:"has_update"`
	ReleaseURL         string     `json:"release_url"`
	PublishedAt        *time.Time `json:"published_at"`
	ReleaseNotes       string     `json:"release_notes"`
	DeployMode         string     `json:"deploy_mode"`
	CanOneClickUpgrade bool       `json:"can_one_click_upgrade"`
	CanRollback        bool       `json:"can_rollback"`
	HasNewMigrations   bool       `json:"has_new_migrations"`
	ActiveJob          *UpdateJob `json:"active_job"`
	LastJob            *UpdateJob `json:"last_job,omitempty"`
	GroupedUpgrade     bool       `json:"grouped_upgrade,omitempty"`
	UpdaterSelfUpgrade bool       `json:"updater_self_upgrade,omitempty"`
	ManualCommand      string     `json:"manual_command,omitempty"`
	CheckError         string     `json:"check_error,omitempty"`
}

type releaseAsset struct {
	Name string `json:"name"`
	URL  string `json:"browser_download_url"`
}

type updateRelease struct {
	Tag         string         `json:"tag_name"`
	URL         string         `json:"html_url"`
	Notes       string         `json:"body"`
	PublishedAt *time.Time     `json:"published_at"`
	Assets      []releaseAsset `json:"assets"`
	Draft       bool           `json:"draft"`
}

type UpdaterService struct {
	cfg           UpdateConfig
	base, sidecar *url.URL
	backup        *BackupService
	logger        *slog.Logger
	mode          string
	sidecarClient *http.Client
	releaseMu     sync.Mutex
	release       updateRelease
	releaseAt     time.Time
	releaseErr    error
	jobMu         sync.Mutex
	job           UpdateJob
}

// NewUpdaterService configures the release source and the deployment-specific upgrade path.
func NewUpdaterService(cfg UpdateConfig, backup *BackupService, logger *slog.Logger) (*UpdaterService, error) {
	if cfg.Repo == "" {
		cfg.Repo = "RelayMux/relaymux"
	}
	if cfg.APIBase == "" {
		cfg.APIBase = "https://api.github.com"
	}
	base, err := url.Parse(cfg.APIBase)
	if err != nil || !repoPattern.MatchString(cfg.Repo) || strings.Contains(cfg.Repo, "..") ||
		base.Hostname() == "" || base.User != nil || base.RawQuery != "" || base.Fragment != "" ||
		(base.Scheme != "https" && !(cfg.AllowLoopbackHTTP && base.Scheme == "http" && isLoopback(base.Hostname()))) {
		return nil, fmt.Errorf("%w: invalid release repository or API base", domain.ErrInvalidConfig)
	}
	var sidecar *url.URL
	if cfg.UpdaterEndpoint != "" && cfg.UpdaterSecret != "" {
		sidecar, err = url.Parse(cfg.UpdaterEndpoint)
		if err != nil || sidecar.Hostname() == "" || sidecar.User != nil || sidecar.RawQuery != "" || sidecar.Fragment != "" ||
			(sidecar.Scheme != "http" && sidecar.Scheme != "https") || strings.Trim(sidecar.Path, "/") != "" {
			return nil, fmt.Errorf("%w: invalid updater endpoint", domain.ErrInvalidConfig)
		}
	}
	if cfg.execPath == "" {
		if exe, err := os.Executable(); err == nil {
			cfg.execPath, _ = filepath.EvalSymlinks(exe)
		}
	}
	if cfg.dataDir == "" {
		dsn, _, _ := strings.Cut(backup.store.DSN(), "?")
		if backup.store.Driver() == store.DriverSQLite && dsn != ":memory:" && !strings.HasPrefix(dsn, "file:") {
			cfg.dataDir = filepath.Dir(dsn)
		} else {
			cfg.dataDir = "."
		}
	}
	if cfg.releaseTimeout == 0 {
		cfg.releaseTimeout = 8 * time.Second
	}
	if cfg.restart == nil {
		cfg.restart = terminateForUpdate
	}
	if logger == nil {
		logger = slog.Default()
	}
	u := &UpdaterService{cfg: cfg, base: base, sidecar: sidecar, backup: backup, logger: logger}
	u.sidecarClient = &http.Client{Timeout: 4 * time.Second, Transport: &http.Transport{Proxy: nil},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	u.mode = u.detectMode()
	return u, nil
}

func (u *UpdaterService) detectMode() string {
	switch {
	case !validReleaseVersion(u.cfg.Version):
		return modeDev
	case containerMarker() || u.sidecar != nil:
		return modeManual
	case runtime.GOOS == "linux" && u.cfg.execPath != "":
		if f, err := os.CreateTemp(filepath.Dir(u.cfg.execPath), ".upgrade-probe-*"); err == nil {
			_ = f.Close()
			_ = os.Remove(f.Name())
			if u.cfg.AllowSelfUpdate || os.Getenv("INVOCATION_ID") != "" {
				return modeBinary
			}
			return modeDev
		}
		return modeManual
	default:
		return modeDev
	}
}

func containerMarker() bool {
	for _, path := range []string{"/.dockerenv", "/run/.containerenv"} {
		if _, err := os.Stat(path); err == nil {
			return true
		}
	}
	return false
}

func isLoopback(host string) bool {
	addr, _ := netip.ParseAddr(host)
	return strings.EqualFold(host, "localhost") || addr.Unmap().IsLoopback()
}

type updaterHealth struct {
	PreservesCompute bool `json:"preserves_compute"`
	Grouped          bool `json:"grouped_upgrade"`
	SelfUpgrade      bool `json:"self_upgrade"`
}

func (u *UpdaterService) deployMode(ctx context.Context) string {
	mode, _ := u.deployment(ctx)
	return mode
}

func (u *UpdaterService) deployment(ctx context.Context) (string, updaterHealth) {
	var health updaterHealth
	if u.mode == modeManual && u.sidecar != nil &&
		u.sidecarRequest(ctx, "/health", nil, &health) == nil &&
		health.Grouped && health.SelfUpgrade && (!u.cfg.computeImage || health.PreservesCompute) {
		return modeDocker, health
	}
	return u.mode, updaterHealth{}
}

// Status reports deployment capability and the cached release, using stale release data if refresh fails.
func (u *UpdaterService) Status(ctx context.Context, refresh bool) UpdateStatus {
	release, err := u.latest(ctx, refresh)
	mode, health := u.deployment(ctx)
	status := UpdateStatus{CurrentVersion: u.cfg.Version, CurrentCommit: u.cfg.Commit,
		LatestVersion: strings.TrimPrefix(release.Tag, "v"), ReleaseURL: release.URL,
		ReleaseNotes: release.Notes, PublishedAt: release.PublishedAt, DeployMode: mode}
	status.HasUpdate = newerVersion(release.Tag, u.cfg.Version)
	status.CanOneClickUpgrade = mode == modeBinary || mode == modeDocker
	status.GroupedUpgrade, status.UpdaterSelfUpgrade = health.Grouped, health.SelfUpgrade
	status.CanRollback = mode == modeBinary && u.hasPrevious()
	notes := strings.ToLower(release.Notes)
	status.HasNewMigrations = (strings.Contains(notes, "migration") || strings.Contains(notes, "数据库迁移")) &&
		!strings.Contains(notes, "no migrations") && !strings.Contains(notes, "zero-migration")
	if mode == modeManual && imageTagPattern.MatchString(status.LatestVersion) {
		setImage := "RELAYMUX_IMAGE=" + imagePrefix + status.LatestVersion
		if u.cfg.computeImage {
			setImage += "-compute"
		}
		status.ManualCommand = setImage + " docker compose pull relaymux && " + setImage + " docker compose up -d --no-build relaymux"
	}
	if err != nil {
		status.CheckError = "release check unavailable"
	}
	if job := u.Job(ctx); job.active() {
		status.ActiveJob = &job
	} else if job.Stage == "failed" {
		status.LastJob = &job
	}
	return status
}

func (u *UpdaterService) latest(ctx context.Context, refresh bool) (updateRelease, error) {
	u.releaseMu.Lock()
	defer u.releaseMu.Unlock()
	ttl := updateCacheTTL
	if u.releaseErr != nil {
		ttl = time.Minute
	}
	if !refresh && time.Since(u.releaseAt) < ttl {
		return u.release, u.releaseErr
	}
	ctx, cancel := context.WithTimeout(ctx, u.cfg.releaseTimeout)
	defer cancel()
	target := u.base.JoinPath("repos", u.cfg.Repo, "releases", "latest")
	res, err := u.fetchReleaseURL(ctx, target.String())
	if err == nil {
		defer res.Body.Close()
		var release updateRelease
		err = json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(&release)
		if err == nil && (!validReleaseVersion(release.Tag) || release.Draft) {
			err = errors.New("invalid release tag")
		}
		if err == nil {
			if link, parseErr := url.Parse(release.URL); parseErr != nil || !u.releaseURLAllowed(link) {
				release.URL = ""
			}
			u.release = release
		}
	}
	u.releaseAt, u.releaseErr = time.Now(), err
	return u.release, err
}

func (u *UpdaterService) releaseURLAllowed(target *url.URL) bool {
	host := strings.ToLower(target.Hostname())
	if target.User != nil || (target.Scheme != "https" &&
		!(u.cfg.AllowLoopbackHTTP && target.Scheme == "http" && target.Host == u.base.Host && isLoopback(host))) {
		return false
	}
	if strings.EqualFold(target.Host, u.base.Host) {
		return true
	}
	if target.Port() != "" && target.Port() != "443" {
		return false
	}
	switch host {
	case "github.com", "api.github.com", "objects.githubusercontent.com", "release-assets.githubusercontent.com":
		return true
	default:
		return false
	}
}

func (u *UpdaterService) fetchReleaseURL(ctx context.Context, raw string) (*http.Response, error) {
	opts := egress.RequestOptions{NoRedirect: true}
	if u.cfg.ProxyID != "" {
		proxy, err := u.backup.store.GetProxy(ctx, u.cfg.ProxyID, true)
		if err != nil {
			return nil, fmt.Errorf("resolve update proxy: %w", err)
		}
		opts.Mode, opts.ProxyRecord = domain.EgressProxyRequired, &proxy
	}
	target, err := url.Parse(raw)
	if err != nil {
		return nil, errors.New("invalid release URL")
	}
	for range 6 {
		if !u.releaseURLAllowed(target) {
			return nil, errors.New("release URL outside permitted HTTPS origins")
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
		if err != nil {
			return nil, errors.New("invalid release request")
		}
		res, err := u.backup.egress.Do(req, opts)
		if err != nil {
			return nil, fmt.Errorf("release request failed: %w", err)
		}
		switch res.StatusCode {
		case http.StatusOK:
			return res, nil
		case 301, 302, 303, 307, 308:
			target, err = res.Location()
			_ = res.Body.Close()
			if err != nil {
				return nil, errors.New("invalid release redirect")
			}
		default:
			_ = res.Body.Close()
			return nil, fmt.Errorf("release source returned HTTP %d", res.StatusCode)
		}
	}
	return nil, errors.New("too many release redirects")
}

func decimal(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}

func validReleaseVersion(version string) bool {
	if !versionPattern.MatchString(version) {
		return false
	}
	core, _, _ := strings.Cut(version, "+")
	_, pre, _ := strings.Cut(core, "-")
	for _, part := range strings.Split(pre, ".") {
		if decimal(part) && len(part) > 1 && part[0] == '0' {
			return false
		}
	}
	return true
}

func compareNumber(a, b string) int {
	if len(a) != len(b) {
		return len(a) - len(b)
	}
	return strings.Compare(a, b)
}

func newerVersion(candidate, current string) bool {
	if !validReleaseVersion(candidate) {
		return false
	}
	if !validReleaseVersion(current) {
		return true
	}
	a, _, _ := strings.Cut(strings.TrimPrefix(candidate, "v"), "+")
	b, _, _ := strings.Cut(strings.TrimPrefix(current, "v"), "+")
	aCore, aPre, _ := strings.Cut(a, "-")
	bCore, bPre, _ := strings.Cut(b, "-")
	bParts := strings.Split(bCore, ".")
	for i, part := range strings.Split(aCore, ".") {
		if order := compareNumber(part, bParts[i]); order != 0 {
			return order > 0
		}
	}
	if aPre == "" || bPre == "" {
		return aPre == "" && bPre != ""
	}
	ap, bp := strings.Split(aPre, "."), strings.Split(bPre, ".")
	for i := 0; i < min(len(ap), len(bp)); i++ {
		aNum, bNum := decimal(ap[i]), decimal(bp[i])
		if aNum != bNum {
			return !aNum
		}
		order := strings.Compare(ap[i], bp[i])
		if aNum {
			order = compareNumber(ap[i], bp[i])
		}
		if order != 0 {
			return order > 0
		}
	}
	return len(ap) > len(bp)
}

func newUpdateID() string {
	var id [12]byte
	_, _ = rand.Read(id[:])
	return hex.EncodeToString(id[:])
}

func (u *UpdaterService) sidecarRequest(ctx context.Context, path string, payload, response any) error {
	method := http.MethodGet
	var body []byte
	if payload != nil {
		method = http.MethodPost
		var err error
		body, err = json.Marshal(payload)
		if err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, u.sidecar.JoinPath(path).String(), bytes.NewReader(body))
	if err != nil {
		return err
	}
	if path != "/health" {
		stamp := time.Now().UTC().Format(time.RFC3339Nano)
		mac := hmac.New(sha256.New, []byte(u.cfg.UpdaterSecret))
		_, _ = fmt.Fprintf(mac, "%s\n%s\n%s\n", stamp, method, req.URL.Path)
		_, _ = mac.Write(body)
		req.Header.Set("X-Updater-Timestamp", stamp)
		req.Header.Set("X-Updater-Signature", hex.EncodeToString(mac.Sum(nil)))
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := u.sidecarClient.Do(req)
	if err != nil {
		return errors.New("isolated updater unavailable")
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusConflict {
		return domain.ErrConflict
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return fmt.Errorf("isolated updater returned HTTP %d", res.StatusCode)
	}
	if response == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(res.Body, 32<<10)).Decode(response)
}

func (u *UpdaterService) Job(ctx context.Context) UpdateJob {
	u.jobMu.Lock()
	job := u.job
	u.jobMu.Unlock()
	if u.sidecar != nil && (!job.active() || job.Stage == "restarting") {
		var remote UpdateJob
		if u.sidecarRequest(ctx, "/job", nil, &remote) == nil && remote.ID != "" &&
			(job.ID == remote.ID || !remote.StartedAt.Before(job.StartedAt)) {
			if !remote.active() && remote.ID == job.ID {
				u.jobMu.Lock()
				if u.job.ID == job.ID {
					u.job = remote
				}
				u.jobMu.Unlock()
			}
			return remote
		}
	}
	if job.ID == "" && u.mode == modeBinary {
		_ = readUpdateFile(filepath.Join(filepath.Dir(u.cfg.execPath), ".upgrade-result.json"), &job)
	}
	return job
}
