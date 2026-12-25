package main

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

const (
	gatewayRole    = "relaymux"
	launcherRole   = "compute-launcher"
	updaterRole    = "updater"
	controlPath    = "/run/relaymux-runner"
	jobsPath       = "/run/relaymux-jobs"
	dockerSocket   = "/var/run/docker.sock"
	upgradeLabel   = "io.relaymux.upgrade.job"
	updaterBinary  = "/usr/local/bin/relaymux-updater"
	launcherPython = "/opt/relaymux/venv/bin/python3"
	launcherScript = "/opt/relaymux/tasks/task_launcher.py"
)

func (u *updater) serviceName(role string) string {
	return u.project + "-" + role + "-1"
}

func (u *updater) labels(role string) map[string]string {
	return map[string]string{"com.docker.compose.project": u.project, "com.docker.compose.service": role,
		"com.docker.compose.container-number": "1", "com.docker.compose.oneoff": "False"}
}

func (u *updater) owned(c container, role string) bool {
	labels := configValue[map[string]string](c.Config, "Labels")
	return labels["com.docker.compose.project"] == u.project && labels["com.docker.compose.service"] == role
}

func (u *updater) service(ctx context.Context, role string) (container, error) {
	c, err := u.inspectContainer(ctx, u.serviceName(role))
	if err == nil && (!u.owned(c, role) || c.Name != "/"+u.serviceName(role)) {
		err = errors.New("container name is occupied outside the upgrade group")
	}
	return c, err
}

func secureService(c container, users ...string) bool {
	security := configValue[[]string](c.HostConfig, "SecurityOpt")
	return slices.Contains(users, configValue[string](c.Config, "User")) &&
		configValue[bool](c.HostConfig, "ReadonlyRootfs") && !configValue[bool](c.HostConfig, "Privileged") &&
		slices.Contains(configValue[[]string](c.HostConfig, "CapDrop"), "ALL") &&
		(slices.Contains(security, "no-new-privileges") || slices.Contains(security, "no-new-privileges:true") ||
			slices.Contains(security, "no-new-privileges=true"))
}

func envValue(c container, key string) (string, bool) {
	for _, item := range configValue[[]string](c.Config, "Env") {
		k, v, _ := strings.Cut(item, "=")
		if k == key {
			return strings.TrimSpace(v), true
		}
	}
	return "", false
}

func modalEnabled(c container, variant bool) bool {
	if flag, set := envValue(c, "RELAYMUX_COMPUTE_ENABLED"); set && flag != "" {
		return strings.EqualFold(flag, "true") || flag == "1"
	}
	return variant
}

func replacement(c container, image, jobID string) map[string]any {
	body := make(map[string]any, len(c.Config)+2)
	for key, val := range c.Config {
		body[key] = val
	}
	labels := configValue[map[string]string](c.Config, "Labels")
	labels["com.docker.compose.image"], labels[upgradeLabel] = image, jobID
	body["Labels"], body["Image"] = labels, image
	body["HostConfig"] = c.HostConfig
	body["NetworkingConfig"] = map[string]any{"EndpointsConfig": c.NetworkSettings.Networks}
	return body
}

func volumeMount(name, target string, readOnly bool) map[string]any {
	return map[string]any{"Type": "volume", "Source": name, "Target": target, "ReadOnly": readOnly}
}

func gatewayMount(c container, control string) error {
	for _, mount := range c.Mounts {
		if mount.Destination == controlPath {
			if mount.Type == "volume" && mount.Name == control && !mount.RW {
				return nil
			}
			return errors.New("gateway launcher mount conflicts with the Compose control volume")
		}
	}
	mounts := configValue[[]map[string]any](c.HostConfig, "Mounts")
	mounts = append(mounts, volumeMount(control, controlPath, true))
	data, err := json.Marshal(mounts)
	if err != nil {
		return err
	}
	c.HostConfig["Mounts"] = data
	return nil
}

func launcherMounts(c container, control, jobs string) bool {
	found := map[string]bool{}
	for _, mount := range c.Mounts {
		switch mount.Destination {
		case dockerSocket:
			found[dockerSocket] = mount.Type == "bind" && mount.Source == dockerSocket && !mount.RW
		case controlPath:
			found[controlPath] = mount.Type == "volume" && mount.Name == control && mount.RW
		case jobsPath:
			found[jobsPath] = mount.Type == "volume" && mount.Name == jobs && mount.RW
		case "/data":
			// The compute image declares /data. Compose overlays it with tmpfs.
		default:
			return false
		}
	}
	return found[dockerSocket] && found[controlPath] && found[jobsPath]
}

func (u *updater) launcherConfig(image, control, jobs, jobID string) map[string]any {
	labels := u.labels(launcherRole)
	labels[upgradeLabel], labels["com.docker.compose.image"] = jobID, image
	return map[string]any{
		"Image": image, "Entrypoint": []string{launcherPython, "-B", launcherScript}, "Cmd": []string{},
		"User": "0:65532", "Labels": labels, "Healthcheck": map[string]any{
			"Test": []string{"CMD", launcherPython, "-B", launcherScript, "health"}, "Interval": int64(10e9),
		},
		"HostConfig": map[string]any{
			"ReadonlyRootfs": true, "CapDrop": []string{"ALL"}, "SecurityOpt": []string{"no-new-privileges"},
			"NetworkMode": "bridge", "RestartPolicy": map[string]string{"Name": "unless-stopped"},
			"Mounts": []map[string]any{
				{"Type": "bind", "Source": dockerSocket, "Target": dockerSocket, "ReadOnly": true},
				volumeMount(control, controlPath, false), volumeMount(jobs, jobsPath, false),
			},
			"Tmpfs": map[string]string{"/data": "rw,noexec,nosuid,nodev"},
		},
	}
}

func (u *updater) launcherProbe(ctx context.Context, id string) error {
	return u.waitProbe(ctx, id, []string{launcherPython, "-B", launcherScript, "health"})
}
