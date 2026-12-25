package main

import (
	"context"
	"errors"
	"strings"
)

func (u *updater) applyGroup(ctx context.Context, tx *transaction, j *job, workerImage string) error {
	if err := u.setStage(j, "preparing_layout"); err != nil {
		return err
	}
	gateway, err := u.target(ctx)
	if err != nil {
		return errors.New("could not verify the running gateway")
	}
	current, err := u.inspectImage(ctx, gateway.Image)
	if err != nil {
		return errors.New("could not verify the running gateway image")
	}
	enabled := modalEnabled(gateway, current.compute())
	computeImage := enabled || current.compute()
	ref := releasePrefix + j.TargetVersion
	if computeImage {
		ref += "-compute"
	}
	target, err := u.pull(ctx, ref)
	if err != nil || target.compute() != computeImage {
		return errors.New("could not pull the matching gateway release variant")
	}
	if err := gateway.keepAnonymousVolumes(); err != nil {
		return errors.New("could not preserve gateway volumes")
	}
	helper, err := u.service(ctx, updaterRole)
	if err != nil {
		return errors.New("could not verify the existing updater")
	}
	if _, err := u.workerMounts(helper); err != nil {
		return err
	}
	var launcher container
	var control, jobs string
	if enabled {
		control, jobs, launcher, err = u.prepareLauncher(ctx, tx, gateway)
		if err != nil {
			return err
		}
	}
	gatewayBody := replacement(gateway, target.ID, tx.ID)
	if enabled {
		gatewayBody["Env"] = enableCompute(gateway)
	}
	if err := u.setStage(j, "swapping"); err != nil {
		return err
	}
	if err := u.retire(ctx, tx, gatewayRole, gateway); err != nil {
		return errors.New("could not stop and reserve the previous gateway")
	}
	if enabled {
		if err := u.startLauncher(ctx, tx, j, launcher, target.ID, control, jobs); err != nil {
			return err
		}
	}
	if helper.Image != workerImage {
		if err := u.setStage(j, "updating_updater"); err != nil {
			return err
		}
		nextID, err := u.swap(ctx, tx, updaterRole, helper, replacement(helper, workerImage, tx.ID))
		if err != nil || u.waitProbe(ctx, nextID, []string{updaterBinary, "probe"}) != nil {
			return errors.New("replacement updater did not pass its readiness probe")
		}
	}
	if err := u.setStage(j, "restarting"); err != nil {
		return err
	}
	gatewayID, err := u.activate(ctx, gatewayRole, gatewayBody)
	if err != nil || u.gatewayProbe(ctx, gatewayID, j.TargetVersion) != nil {
		return errors.New("gateway did not pass the target release health check")
	}
	if enabled {
		if err := u.setStage(j, "checking_launcher"); err != nil {
			return err
		}
		cmd := []string{"/usr/local/bin/relaymux", "launcher-handshake"}
		if err := u.waitProbe(ctx, gatewayID, cmd); err != nil {
			return errors.New("gateway could not verify the release and runner over launcher.sock")
		}
	}
	if err := u.setStage(j, "finalizing"); err != nil {
		return err
	}
	return u.pinGroup(*j, ref, control, jobs)
}

func enableCompute(gateway container) []string {
	env := configValue[[]string](gateway.Config, "Env")
	for i, item := range env {
		if strings.HasPrefix(item, "RELAYMUX_COMPUTE_ENABLED=") {
			env[i] = "RELAYMUX_COMPUTE_ENABLED=true"
			return env
		}
	}
	return append(env, "RELAYMUX_COMPUTE_ENABLED=true")
}

func (u *updater) prepareLauncher(ctx context.Context, tx *transaction, gateway container) (string, string, container, error) {
	var launcher container
	control, jobs := u.project+"_relaymux_control", u.project+"_relaymux_jobs"
	if path, _ := envValue(gateway, "RELAYMUX_COMPUTE_LAUNCHER_SOCKET"); path != "" && path != controlPath+"/launcher.sock" {
		return "", "", launcher, errors.New("gateway is configured to use a different launcher socket")
	}
	launcher, err := u.service(ctx, launcherRole)
	if err != nil && !missing(err) {
		return "", "", launcher, errors.New("could not verify the existing launcher")
	}
	if err == nil && (!secureService(launcher, "0:65532") || !launcherMounts(launcher, control, jobs)) {
		return "", "", launcher, errors.New("launcher does not match the hardened Compose layout")
	}
	if err := gatewayMount(gateway, control); err != nil {
		return "", "", launcher, err
	}
	if err := u.ensureVolume(ctx, tx, "relaymux_control"); err != nil {
		return "", "", launcher, err
	}
	if err := u.ensureVolume(ctx, tx, "relaymux_jobs"); err != nil {
		return "", "", launcher, err
	}
	return control, jobs, launcher, nil
}

func (u *updater) startLauncher(ctx context.Context, tx *transaction, j *job, launcher container, image, control, jobs string) error {
	if err := u.setStage(j, "starting_launcher"); err != nil {
		return err
	}
	id, err := u.swap(ctx, tx, launcherRole, launcher, u.launcherConfig(image, control, jobs, tx.ID))
	if err != nil || u.launcherProbe(ctx, id) != nil {
		return errors.New("compute launcher did not start and become ready")
	}
	running, err := u.inspectContainer(ctx, id)
	if err != nil || !running.State.Running || running.Image != image {
		return errors.New("running compute launcher does not match the gateway release image")
	}
	return nil
}

type dockerVolume struct {
	Name, Driver string
	Labels       map[string]string
}

func (u *updater) ensureVolume(ctx context.Context, tx *transaction, key string) error {
	name := u.project + "_" + key
	var found dockerVolume
	err := u.call(ctx, "GET", "/volumes/"+name, nil, &found)
	if missing(err) {
		tx.Volumes = append(tx.Volumes, name)
		if err := u.saveTransaction(tx); err != nil {
			return errors.New("could not persist the volume rollback record")
		}
		err = u.call(ctx, "POST", "/volumes/create", map[string]any{"Name": name, "Driver": "local",
			"Labels": map[string]string{"com.docker.compose.project": u.project, "com.docker.compose.volume": key,
				upgradeLabel: tx.ID}}, &found)
	}
	if err != nil || found.Name != name || found.Driver != "local" ||
		found.Labels["com.docker.compose.project"] != u.project || found.Labels["com.docker.compose.volume"] != key {
		return errors.New("could not acquire the project launcher volume")
	}
	return nil
}

func (u *updater) removeCreatedVolume(ctx context.Context, name, id string) error {
	if name != u.project+"_relaymux_control" && name != u.project+"_relaymux_jobs" {
		return errors.New("invalid launcher volume in rollback record")
	}
	var found dockerVolume
	err := u.call(ctx, "GET", "/volumes/"+name, nil, &found)
	if missing(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if found.Labels[upgradeLabel] != id {
		return nil
	}
	return u.remove(ctx, "/volumes/"+name)
}
