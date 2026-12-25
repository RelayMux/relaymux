package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type swapRecord struct {
	Role, OldID string
	WasRunning  bool
}

type transaction struct {
	ID      string
	Swaps   []swapRecord
	Volumes []string
}

func (u *updater) saveTransaction(tx *transaction) error {
	return saveJSON(u.pinDir, transactionFile, tx)
}

func (u *updater) runHandoff(id string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()
	j, err := u.readJob()
	if err != nil || !jobPattern.MatchString(id) || j.ID != id || !gatewayRelease(releasePrefix+j.TargetVersion) {
		return errors.New("could not read matching handoff job")
	}
	worker, err := u.worker(ctx, id)
	if err != nil {
		return err
	}
	tx := transaction{ID: id}
	present := true
	if err := readJSON(u.pinDir, transactionFile, &tx); errors.Is(err, os.ErrNotExist) {
		present = false
	} else if err != nil || tx.ID != id {
		return errors.New("could not read matching upgrade transaction")
	}
	switch {
	case u.pinCommitted(id):
		if err := u.finalize(ctx, &tx, j); err != nil {
			return err
		}
	case !j.active():
		if j.Rollback != "failed" {
			if err := u.clearTransaction(); err != nil {
				return err
			}
		}
	default:
		if present {
			if err := u.failTransaction(&tx, j, "upgrade worker was interrupted"); err != nil {
				return err
			}
		} else {
			if err := u.saveTransaction(&tx); err != nil {
				return err
			}
			if err := u.applyGroup(ctx, &tx, &j, worker.Image); err != nil {
				if err := u.failTransaction(&tx, j, err.Error()); err != nil {
					return err
				}
			} else if err := u.finalize(ctx, &tx, j); err != nil {
				return err
			}
		}
	}
	return u.remove(ctx, "/containers/"+worker.ID+"?force=true")
}

func (u *updater) setStage(j *job, stage string) error {
	j.Stage = stage
	if err := u.writeJob(*j); err != nil {
		return errors.New("could not persist the update stage")
	}
	return nil
}

func (u *updater) swap(ctx context.Context, tx *transaction, role string, old container, body map[string]any) (string, error) {
	if err := u.retire(ctx, tx, role, old); err != nil {
		return "", err
	}
	return u.activate(ctx, role, body)
}

func (u *updater) retire(ctx context.Context, tx *transaction, role string, old container) error {
	tx.Swaps = append(tx.Swaps, swapRecord{role, old.ID, old.State.Running})
	if err := u.saveTransaction(tx); err != nil {
		return errors.New("could not persist the container rollback record")
	}
	name := u.serviceName(role)
	if old.ID != "" {
		base := "/containers/" + old.ID
		if old.State.Running {
			if err := u.call(ctx, "POST", base+"/stop", nil, nil); err != nil {
				return err
			}
		}
		if err := u.call(ctx, "POST", base+"/rename?name="+name+"-previous-"+old.ID[:12], nil, nil); err != nil {
			return err
		}
	}
	return nil
}

func (u *updater) activate(ctx context.Context, role string, body map[string]any) (string, error) {
	id, err := u.create(ctx, u.serviceName(role), body)
	if err != nil {
		return "", err
	}
	return id, u.call(ctx, "POST", "/containers/"+id+"/start", nil, nil)
}

func (u *updater) failTransaction(tx *transaction, j job, reason string) error {
	if j.FailedStage == "" {
		j.FailedStage, j.Error = j.Stage, reason
	}
	j.Rollback = "not_needed"
	if len(tx.Swaps)+len(tx.Volumes) != 0 {
		if err := u.setStage(&j, "rolling_back"); err != nil {
			// Restoring the group takes priority over recording progress.
			j.Stage = j.FailedStage
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		j.Rollback = "succeeded"
		if err := u.rollback(ctx, tx); err != nil {
			j.Rollback = "failed"
		}
	}
	if err := u.setStage(&j, "failed"); err != nil || j.Rollback == "failed" {
		return err
	}
	return u.clearTransaction()
}

func (u *updater) rollback(ctx context.Context, tx *transaction) error {
	var restoreErr error
	for i := len(tx.Swaps) - 1; i >= 0; i-- {
		saved := tx.Swaps[i]
		current, err := u.service(ctx, saved.Role)
		switch {
		case err == nil && current.ID != saved.OldID:
			if configValue[map[string]string](current.Config, "Labels")[upgradeLabel] != tx.ID {
				restoreErr = errors.Join(restoreErr, errors.New("replacement no longer belongs to the upgrade"))
				continue
			}
			err = u.remove(ctx, "/containers/"+current.ID+"?force=true")
		case missing(err):
			err = nil
		}
		restoreErr = errors.Join(restoreErr, err)
	}
	for _, role := range []string{launcherRole, gatewayRole, updaterRole} {
		for _, saved := range tx.Swaps {
			if saved.Role == role && saved.OldID != "" {
				restoreErr = errors.Join(restoreErr, u.restoreService(ctx, saved))
			}
		}
	}
	for _, volume := range tx.Volumes {
		restoreErr = errors.Join(restoreErr, u.removeCreatedVolume(ctx, volume, tx.ID))
	}
	return restoreErr
}

func (u *updater) restoreService(ctx context.Context, saved swapRecord) error {
	if !idPattern.MatchString(saved.OldID) {
		return errors.New("invalid previous container ID")
	}
	old, err := u.inspectContainer(ctx, saved.OldID)
	if err != nil || !u.owned(old, saved.Role) {
		return errors.New("previous container unavailable for rollback")
	}
	base := "/containers/" + old.ID
	name := u.serviceName(saved.Role)
	if old.Name != "/"+name {
		if err := u.call(ctx, "POST", base+"/rename?name="+name, nil, nil); err != nil {
			return err
		}
	}
	if !saved.WasRunning {
		return nil
	}
	if err := u.call(ctx, "POST", base+"/start", nil, nil); err != nil {
		return err
	}
	switch saved.Role {
	case gatewayRole:
		return u.gatewayProbe(ctx, old.ID, "")
	case launcherRole:
		return u.launcherProbe(ctx, old.ID)
	default:
		return u.waitProbe(ctx, old.ID, []string{updaterBinary, "probe"})
	}
}

func (u *updater) finalize(ctx context.Context, tx *transaction, j job) error {
	for _, saved := range tx.Swaps {
		if saved.OldID == "" {
			continue
		}
		old, err := u.inspectContainer(ctx, saved.OldID)
		if missing(err) {
			continue
		}
		if err != nil || old.State.Running || !u.owned(old, saved.Role) ||
			old.Name != "/"+u.serviceName(saved.Role)+"-previous-"+saved.OldID[:12] {
			return errors.New("could not verify the previous container for cleanup")
		}
		if err := u.remove(ctx, "/containers/"+old.ID); err != nil {
			return err
		}
	}
	if err := u.setStage(&j, "completed"); err != nil {
		return err
	}
	return u.clearTransaction()
}

func (u *updater) clearTransaction() error {
	err := os.Remove(filepath.Join(u.pinDir, transactionFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func (u *updater) pinCommitted(id string) bool {
	data, err := os.ReadFile(filepath.Join(u.pinDir, "gateway-image.yml"))
	return err == nil && strings.HasPrefix(string(data), "# relaymux-upgrade "+id+"\n")
}

func (u *updater) pinGroup(j job, gateway, control, jobs string) error {
	pin := fmt.Sprintf("# relaymux-upgrade %s\nservices:\n  relaymux:\n    image: %s\n", j.ID, gateway)
	if control != "" {
		pin += fmt.Sprintf(`    environment:
      RELAYMUX_COMPUTE_ENABLED: "true"
    volumes:
      - relaymux_control:/run/relaymux-runner:ro
  compute-launcher: !override
    image: %s
    entrypoint: [/opt/relaymux/venv/bin/python3, -B, /opt/relaymux/tasks/task_launcher.py]
    command: []
    user: "0:65532"
    read_only: true
    cap_drop: [ALL]
    security_opt: [no-new-privileges:true]
    restart: unless-stopped
    network_mode: bridge
    healthcheck:
      test: [CMD, /opt/relaymux/venv/bin/python3, -B, /opt/relaymux/tasks/task_launcher.py, health]
      interval: 10s
    tmpfs:
      - /data
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock:ro
      - relaymux_control:/run/relaymux-runner
      - relaymux_jobs:/run/relaymux-jobs
`, gateway)
	}
	pin += "  updater:\n    image: " + releasePrefix + j.TargetVersion + "-updater\n"
	if control != "" {
		pin += fmt.Sprintf("volumes:\n  relaymux_control:\n    name: %s\n  relaymux_jobs:\n    name: %s\n", control, jobs)
	}
	if err := persist(u.pinDir, "gateway-image.yml", []byte(pin), 0644); err != nil {
		return errors.New("could not commit the Compose pin")
	}
	return nil
}
