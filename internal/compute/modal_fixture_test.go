package compute

import (
	"bytes"
	"context"
	"encoding/json"
	"os/exec"
	"testing"
	"time"
)

type modalFixtureConfig struct {
	PythonBin        string
	RunnerPath       string
	ModalBin         string
	ProxyProbeHost   string
	EgressIPProbeURL string
	CommandTimeout   time.Duration
	ProxyProbePort   int
}

// Only offline tests may execute a fixture in the gateway process namespace.
func newFixtureModalDriver(t *testing.T, c modalFixtureConfig) *ModalDriver {
	t.Helper()
	drv := NewModalDriver(ModalDriverConfig{CommandTimeout: c.CommandTimeout, ProxyProbeHost: c.ProxyProbeHost, ProxyProbePort: c.ProxyProbePort, EgressIPProbeURL: c.EgressIPProbeURL})
	script := c.RunnerPath
	if script == "" {
		script = repoRunnerPath(t)
	}
	drv.exchange = func(ctx context.Context, body []byte) ([]byte, error) {
		var req map[string]any
		if err := json.Unmarshal(body, &req); err != nil {
			return nil, err
		}
		req["modal_bin"] = c.ModalBin
		body, err := json.Marshal(req)
		if err != nil {
			return nil, err
		}
		cmd := exec.CommandContext(ctx, c.PythonBin, script)
		cmd.Stdin = bytes.NewReader(body)
		return cmd.Output()
	}
	return drv
}
