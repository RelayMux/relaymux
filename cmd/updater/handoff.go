package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"
)

const (
	releasePrefix   = "ghcr.io/relaymux/relaymux:"
	stateFile       = "upgrade-job.json"
	transactionFile = "upgrade-transaction.json"
	handoffLabel    = "io.relaymux.updater.handoff"
)

func (u *updater) health(w http.ResponseWriter, r *http.Request) {
	if err := u.call(r.Context(), "GET", "/_ping", nil, nil); err != nil {
		http.Error(w, "Docker unavailable", http.StatusServiceUnavailable)
		return
	}
	_, err := u.readJob()
	if err != nil {
		http.Error(w, "updater state unavailable", http.StatusServiceUnavailable)
		return
	}
	durable := filepath.IsAbs(u.pinDir)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"status": "ok", "preserves_compute": durable, "grouped_upgrade": durable, "self_upgrade": durable,
	})
}

func (u *updater) probeHTTP() error {
	client := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{Proxy: nil}}
	res, err := client.Get("http://127.0.0.1:8090/health")
	if err != nil {
		return err
	}
	defer res.Body.Close()
	var health struct {
		Status  string `json:"status"`
		Grouped bool   `json:"grouped_upgrade"`
	}
	if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&health) != nil ||
		health.Status != "ok" || !health.Grouped {
		return errors.New("replacement updater is not ready")
	}
	return nil
}

func persist(dir, name string, data []byte, mode os.FileMode) error {
	f, err := os.CreateTemp(dir, ".upgrade-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, writeErr := f.Write(data)
	if err := errors.Join(writeErr, f.Chmod(mode), f.Sync(), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(dir, name))
}

func saveJSON(dir, name string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return persist(dir, name, data, 0600)
}

func readJSON(dir, name string, value any) error {
	f, err := os.Open(filepath.Join(dir, name))
	if err != nil {
		return err
	}
	defer f.Close()
	return json.NewDecoder(io.LimitReader(f, 32<<10)).Decode(value)
}

func (u *updater) readJob() (job, error) {
	var j job
	if u.pinDir == "" {
		return j, nil
	}
	err := readJSON(u.pinDir, stateFile, &j)
	if errors.Is(err, os.ErrNotExist) {
		return j, nil
	}
	return j, err
}

func (u *updater) writeJob(j job) error {
	return saveJSON(u.pinDir, stateFile, j)
}

func (u *updater) resumePreparation() {
	u.mu.Lock()
	j, err := u.readJob()
	if err != nil || j.Stage != "downloading" || u.preparing || !jobPattern.MatchString(j.ID) {
		u.mu.Unlock()
		return
	}
	u.preparing = true
	u.mu.Unlock()
	u.prepareHandoff(j)
}

func (u *updater) pull(ctx context.Context, ref string) (dockerImage, error) {
	if err := u.call(ctx, "POST", "/images/create?fromImage="+url.QueryEscape(ref), nil, nil); err != nil {
		return dockerImage{}, err
	}
	return u.inspectImage(ctx, ref)
}

func (u *updater) workerName(id string) string {
	return u.project + "-updater-job-" + id
}

func (u *updater) worker(ctx context.Context, id string) (container, error) {
	name := u.workerName(id)
	c, err := u.inspectContainer(ctx, name)
	if err == nil {
		labels := configValue[map[string]string](c.Config, "Labels")
		if c.Name != "/"+name || labels[upgradeLabel] != id || labels[handoffLabel] != u.project {
			err = errors.New("worker name belongs to another container")
		}
	}
	return c, err
}

func (u *updater) prepareHandoff(j job) {
	defer func() {
		u.mu.Lock()
		u.preparing = false
		u.mu.Unlock()
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if err := u.startHandoff(ctx, j); err != nil {
		j.FailedStage, j.Stage, j.Rollback = j.Stage, "failed", "not_needed"
		j.Error = "could not start the target release updater"
		if err := u.writeJob(j); err != nil {
			log.Print("could not save updater preparation failure")
		}
	}
}

func (u *updater) startHandoff(ctx context.Context, j job) error {
	release := releasePrefix + j.TargetVersion
	if !jobPattern.MatchString(j.ID) || !gatewayRelease(release) || !filepath.IsAbs(u.pinDir) {
		return errors.New("invalid handoff target")
	}
	if _, err := u.target(ctx); err != nil {
		return err
	}
	worker, err := u.worker(ctx, j.ID)
	if err == nil {
		return u.call(ctx, "POST", "/containers/"+worker.ID+"/start", nil, nil)
	}
	if !missing(err) {
		return err
	}
	helper, err := u.service(ctx, updaterRole)
	if err != nil {
		return err
	}
	mounts, err := u.workerMounts(helper)
	if err != nil {
		return err
	}
	image, err := u.pull(ctx, release+"-updater")
	if err != nil {
		return err
	}
	if image.Config.Labels[handoffLabel] != "1" {
		return errors.New("target updater does not support the handoff protocol")
	}
	config := map[string]any{
		"Image": image.ID, "Entrypoint": []string{updaterBinary}, "Cmd": []string{"handoff", j.ID}, "User": "0:0",
		"Labels": map[string]string{upgradeLabel: j.ID, handoffLabel: u.project},
		"Env": []string{"RELAYMUX_UPDATER_PROJECT=" + u.project, "RELAYMUX_UPDATER_SECRET=" + string(u.secret),
			"RELAYMUX_UPDATER_PIN_DIR=" + u.pinDir},
		"HostConfig": map[string]any{"ReadonlyRootfs": true, "CapDrop": []string{"ALL"},
			"SecurityOpt": []string{"no-new-privileges"}, "NetworkMode": "none", "Mounts": mounts,
			"RestartPolicy": map[string]string{"Name": "unless-stopped"}},
	}
	id, err := u.create(ctx, u.workerName(j.ID), config)
	if err != nil {
		return err
	}
	if err := u.call(ctx, "POST", "/containers/"+id+"/start", nil, nil); err != nil {
		checkCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		// Docker may have accepted start even when the client lost its response.
		if check, probeErr := u.worker(checkCtx, j.ID); probeErr == nil && check.State.Running {
			return nil
		}
		return errors.Join(err, u.remove(checkCtx, "/containers/"+id+"?force=true"))
	}
	return nil
}

func (u *updater) workerMounts(c container) ([]map[string]any, error) {
	if !secureService(c, "0", "0:0") || !c.State.Running {
		return nil, errors.New("updater container is outside the hardened Compose layout")
	}
	var mounts []map[string]any
	for _, m := range c.Mounts {
		switch {
		case m.Destination == dockerSocket && m.Type == "bind" && m.Source == dockerSocket && !m.RW:
			mounts = append(mounts, map[string]any{"Type": "bind", "Source": m.Source, "Target": m.Destination, "ReadOnly": true})
		case m.Destination == u.pinDir && m.Type == "bind" && m.RW:
			mounts = append(mounts, map[string]any{"Type": "bind", "Source": m.Source, "Target": m.Destination})
		case m.Destination == u.pinDir && m.Type == "volume" && m.RW && m.Name != "":
			mounts = append(mounts, volumeMount(m.Name, m.Destination, false))
		}
	}
	if len(mounts) != 2 {
		return nil, errors.New("updater needs Docker and writable state mounts")
	}
	return mounts, nil
}
