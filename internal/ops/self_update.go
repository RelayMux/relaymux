package ops

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

const (
	pendingMarker    = ".upgrade-pending"
	resultFile       = ".upgrade-result.json"
	previousBinary   = "relaymux.prev"
	previousMetadata = ".prev-meta.json"
	upgradeWatch     = ".upgrade-watch"
)

type previousRelease struct {
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
	Size    int64  `json:"size"`
}

// Apply reserves the upgrade slot and runs authorization/audit before starting background work.
func (u *UpdaterService) Apply(ctx context.Context, target string, skipBackup bool, before func() error) (UpdateJob, error) {
	if !validReleaseVersion(target) {
		return UpdateJob{}, domain.ErrInvalidConfig
	}
	if j := u.Job(ctx); j.active() || j.Rollback == "failed" {
		return UpdateJob{}, domain.ErrConflict
	}
	mode := u.deployMode(ctx)
	if mode == modeDev {
		return UpdateJob{}, domain.ErrUnsupportedAction
	}
	release, err := u.latest(ctx, false)
	if err != nil {
		return UpdateJob{}, domain.ErrUpstreamUnavailable
	}
	if strings.TrimPrefix(release.Tag, "v") != strings.TrimPrefix(target, "v") || !newerVersion(target, u.cfg.Version) {
		return UpdateJob{}, fmt.Errorf("%w: target must be the latest newer release", domain.ErrInvalidConfig)
	}
	target = strings.TrimPrefix(release.Tag, "v")
	if (mode == modeDocker || mode == modeManual) && !imageTagPattern.MatchString(target) {
		return UpdateJob{}, fmt.Errorf("%w: version has no supported container tag", domain.ErrInvalidConfig)
	}
	job, err := u.reserve(target, "backing_up", before)
	if err != nil {
		return UpdateJob{}, err
	}
	go u.runApply(job, mode, release, skipBackup)
	return job, nil
}

func (u *UpdaterService) reserve(target, stage string, before func() error) (UpdateJob, error) {
	u.jobMu.Lock()
	defer u.jobMu.Unlock()
	if u.job.active() {
		return UpdateJob{}, domain.ErrConflict
	}
	if u.mode == modeBinary {
		if _, err := os.Stat(filepath.Join(filepath.Dir(u.cfg.execPath), pendingMarker)); !errors.Is(err, os.ErrNotExist) {
			if err != nil {
				return UpdateJob{}, err
			}
			return UpdateJob{}, domain.ErrConflict
		}
	}
	if before != nil {
		if err := before(); err != nil {
			return UpdateJob{}, err
		}
	}
	u.job = UpdateJob{ID: newUpdateID(), TargetVersion: target, Stage: stage, StartedAt: time.Now().UTC()}
	return u.job, nil
}

func (u *UpdaterService) moveJob(stage, message string) UpdateJob {
	u.jobMu.Lock()
	defer u.jobMu.Unlock()
	u.job.Stage, u.job.Error = stage, message
	return u.job
}

func (u *UpdaterService) failJob(err error) {
	u.jobMu.Lock()
	stage := u.job.Stage
	u.job.FailedStage = stage
	u.job.Error = "upgrade failed during " + stage
	u.job.Stage = "failed"
	u.jobMu.Unlock()
	u.logger.Error("RelayMux update failed", "stage", stage, "error_type", fmt.Sprintf("%T", err))
}

func (u *UpdaterService) runApply(job UpdateJob, mode string, release updateRelease, skipBackup bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()
	if !skipBackup {
		if err := u.backupForUpgrade(ctx); err != nil {
			u.failJob(err)
			return
		}
	}
	switch mode {
	case modeBinary:
		if err := u.updateBinary(ctx, release); err != nil {
			u.failJob(err)
		}
	case modeDocker:
		u.moveJob("restarting", "")
		time.Sleep(300 * time.Millisecond)
		body := map[string]string{"id": job.ID, "image": imagePrefix + job.TargetVersion}
		if err := u.sidecarRequest(ctx, "/update", body, nil); err != nil {
			u.failJob(err)
		}
	default:
		u.moveJob("completed", "")
	}
}

func (u *UpdaterService) backupForUpgrade(ctx context.Context) error {
	cfg, err := u.backup.store.BackupS3Settings(ctx, false)
	if err != nil {
		return err
	}
	if u.backup.store.Driver() == store.DriverSQLite {
		version := strings.TrimPrefix(u.cfg.Version, "v")
		name := fmt.Sprintf("pre-upgrade-%s-%s.db", version, time.Now().UTC().Format("20060102T150405.000000000Z"))
		if _, _, err := u.backup.BackupSQLiteLocal(ctx, filepath.Join(u.cfg.dataDir, "backups", name)); err != nil {
			return err
		}
	} else if !cfg.Enabled {
		return errors.New("upgrade requires a configured PostgreSQL backup or explicit skip_backup")
	}
	if cfg.Enabled {
		_, err = u.backup.RunBackup(ctx, "pre-upgrade")
	}
	return err
}

func (u *UpdaterService) updateBinary(ctx context.Context, release updateRelease) error {
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		return domain.ErrUnsupportedAction
	}
	binName := "relaymux-linux-" + runtime.GOARCH
	binURL, err := release.asset(binName)
	if err != nil {
		return err
	}
	sumURL, err := release.asset("checksums.txt")
	if err != nil {
		return err
	}
	u.moveJob("downloading", "")
	dir := filepath.Dir(u.cfg.execPath)
	staged, err := u.stageDownload(ctx, dir, binURL, 256<<20)
	if err != nil {
		return err
	}
	defer os.Remove(staged)
	sums, err := u.stageDownload(ctx, dir, sumURL, 128<<10)
	if err != nil {
		return err
	}
	defer os.Remove(sums)

	u.moveJob("verifying", "")
	data, err := os.ReadFile(sums)
	if err != nil {
		return err
	}
	want, err := expectedChecksum(string(data), binName)
	if err != nil {
		return err
	}
	digest, _, err := hashUpdateFile(staged)
	if err != nil {
		return err
	}
	if digest != want {
		return errors.New("SHA-256 checksum mismatch")
	}
	u.moveJob("preflight", "")
	if err := checkExecutableVersion(ctx, staged, release.Tag); err != nil {
		return err
	}

	return u.swapAndRestart(staged)
}

func (r updateRelease) asset(name string) (string, error) {
	var result string
	found := false
	for _, asset := range r.Assets {
		if asset.Name == name {
			if found {
				return "", fmt.Errorf("duplicate release asset %q", name)
			}
			found = true
			result = asset.URL
		}
	}
	if result == "" {
		return "", fmt.Errorf("release asset %q missing", name)
	}
	return result, nil
}

func (u *UpdaterService) stageDownload(ctx context.Context, dir, target string, limit int64) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	res, err := u.fetchReleaseURL(ctx, target)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	tmp, err := os.CreateTemp(dir, ".relaymux-release-*")
	if err != nil {
		return "", err
	}
	n, writeErr := io.Copy(tmp, io.LimitReader(res.Body, limit+1))
	syncErr := tmp.Sync()
	closeErr := tmp.Close()
	if err := errors.Join(writeErr, syncErr, closeErr); err != nil {
		_ = os.Remove(tmp.Name())
		return "", err
	}
	if n == 0 || n > limit {
		_ = os.Remove(tmp.Name())
		return "", errors.New("release asset outside size limits")
	}
	return tmp.Name(), nil
}

func expectedChecksum(manifest, name string) (string, error) {
	var digest string
	for _, line := range strings.Split(manifest, "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 || strings.TrimPrefix(fields[1], "*") != name {
			continue
		}
		sum, err := hex.DecodeString(fields[0])
		if err != nil || len(sum) != sha256.Size || digest != "" {
			return "", errors.New("invalid or duplicate SHA-256 checksum")
		}
		digest = hex.EncodeToString(sum)
	}
	if digest == "" {
		return "", errors.New("SHA-256 checksum not found")
	}
	return digest, nil
}

func hashUpdateFile(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	hash := sha256.New()
	n, err := io.Copy(hash, f)
	return hex.EncodeToString(hash.Sum(nil)), n, err
}

func checkExecutableVersion(ctx context.Context, path, version string) error {
	if err := os.Chmod(path, 0o755); err != nil {
		return err
	}
	checkCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(checkCtx, path, "version")
	cmd.Env = []string{}
	cmd.WaitDelay = time.Second
	var output preflightOutput
	cmd.Stdout = &output
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("binary version preflight: %w", err)
	}
	fields := strings.Fields(string(output))
	if len(output) > 4096 || len(fields) < 2 || fields[0] != "relaymux" ||
		strings.TrimPrefix(fields[1], "v") != strings.TrimPrefix(version, "v") {
		return errors.New("binary version preflight failed")
	}
	return nil
}

type preflightOutput []byte

func (out *preflightOutput) Write(p []byte) (int, error) {
	*out = append(*out, p[:min(len(p), 4097-len(*out))]...)
	return len(p), nil
}

func (u *UpdaterService) previous() (previousRelease, error) {
	var meta previousRelease
	dir := filepath.Dir(u.cfg.execPath)
	if err := readUpdateFile(filepath.Join(dir, previousMetadata), &meta); err != nil {
		return meta, err
	}
	info, err := os.Lstat(filepath.Join(dir, previousBinary))
	if err != nil {
		return meta, err
	}
	digest, decodeErr := hex.DecodeString(meta.SHA256)
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() != meta.Size ||
		info.Mode().Perm()&0o111 == 0 || !validReleaseVersion(meta.Version) ||
		decodeErr != nil || len(digest) != sha256.Size {
		return meta, errors.New("invalid previous binary metadata")
	}
	return meta, nil
}

func (u *UpdaterService) hasPrevious() bool {
	_, err := u.previous()
	return err == nil
}

// Rollback verifies and stages the retained binary before replacing the current release.
func (u *UpdaterService) Rollback(ctx context.Context, before func() error) (UpdateJob, error) {
	if err := ctx.Err(); err != nil {
		return UpdateJob{}, err
	}
	if u.mode != modeBinary {
		return UpdateJob{}, domain.ErrUnsupportedAction
	}
	if u.Job(ctx).active() {
		return UpdateJob{}, domain.ErrConflict
	}
	meta, err := u.previous()
	if err != nil {
		return UpdateJob{}, domain.ErrNotFound
	}
	job, err := u.reserve(meta.Version, "verifying", before)
	if err != nil {
		return UpdateJob{}, err
	}
	go func() {
		dir := filepath.Dir(u.cfg.execPath)
		staged, digest, _, err := stageExecutableCopy(filepath.Join(dir, previousBinary), dir)
		if err != nil {
			u.failJob(err)
			return
		}
		defer os.Remove(staged)
		if digest != meta.SHA256 {
			u.failJob(errors.New("retained binary checksum mismatch"))
			return
		}
		u.moveJob("preflight", "")
		if err := checkExecutableVersion(context.Background(), staged, meta.Version); err != nil {
			u.failJob(err)
			return
		}
		if err := u.swapAndRestart(staged); err != nil {
			u.failJob(err)
		}
	}()
	return job, nil
}

func stageExecutableCopy(source, dir string) (string, string, int64, error) {
	f, err := os.Open(source)
	if err != nil {
		return "", "", 0, err
	}
	defer f.Close()
	tmp, err := os.CreateTemp(dir, ".relaymux-previous-*")
	if err != nil {
		return "", "", 0, err
	}
	hash := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(tmp, hash), f)
	err = errors.Join(copyErr, tmp.Chmod(0o755), tmp.Sync(), tmp.Close())
	if err != nil {
		_ = os.Remove(tmp.Name())
		return "", "", 0, err
	}
	return tmp.Name(), hex.EncodeToString(hash.Sum(nil)), n, nil
}

func (u *UpdaterService) swapAndRestart(staged string) error {
	u.moveJob("swapping", "")
	dir := filepath.Dir(u.cfg.execPath)
	prev, digest, size, err := stageExecutableCopy(u.cfg.execPath, dir)
	if err != nil {
		return err
	}
	defer os.Remove(prev)
	if err := os.Rename(prev, filepath.Join(dir, previousBinary)); err != nil {
		return err
	}
	if err := writeUpdateFile(dir, previousMetadata, previousRelease{Version: u.cfg.Version, SHA256: digest, Size: size}); err != nil {
		return err
	}
	job := u.moveJob("restarting", "")
	if err := os.Remove(filepath.Join(dir, upgradeWatch)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := writeUpdateFile(dir, pendingMarker, job); err != nil {
		return err
	}
	if err := syncUpdateDirectory(dir); err != nil {
		return errors.Join(err, os.Remove(filepath.Join(dir, pendingMarker)))
	}
	if err := os.Rename(staged, u.cfg.execPath); err != nil {
		removeErr := os.Remove(filepath.Join(dir, pendingMarker))
		return errors.Join(err, removeErr)
	}
	err = syncUpdateDirectory(dir)
	if err == nil {
		time.Sleep(300 * time.Millisecond)
		err = u.cfg.restart()
	}
	if err != nil {
		// Keep the original process and executable aligned if the restart could not be signaled.
		rollbackErr := os.Rename(filepath.Join(dir, previousBinary), u.cfg.execPath)
		if rollbackErr == nil {
			_ = os.Remove(filepath.Join(dir, pendingMarker))
		}
		return errors.Join(err, rollbackErr)
	}
	return nil
}

func syncUpdateDirectory(dir string) error {
	if runtime.GOOS != "linux" {
		return nil
	}
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

func writeUpdateFile(dir, name string, value any) error {
	f, err := os.CreateTemp(dir, ".relaymux-state-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := errors.Join(json.NewEncoder(f).Encode(value), f.Sync(), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(dir, name))
}

func readUpdateFile(path string, dst any) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return json.NewDecoder(io.LimitReader(f, 32<<10)).Decode(dst)
}

// ClearUpgradePendingMarker records success only when the expected version is healthy.
func ClearUpgradePendingMarker(version string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil {
		return err
	}
	return clearUpgradeMarker(filepath.Dir(exe), version)
}

func clearUpgradeMarker(dir, version string) error {
	var job UpdateJob
	marker := filepath.Join(dir, pendingMarker)
	err := readUpdateFile(marker, &job)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if strings.TrimPrefix(job.TargetVersion, "v") != strings.TrimPrefix(version, "v") {
		return nil
	}
	job.Stage, job.Error = "completed", ""
	if err := writeUpdateFile(dir, resultFile, job); err != nil {
		return err
	}
	return os.Remove(marker)
}
