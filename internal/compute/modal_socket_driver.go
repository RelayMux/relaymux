package compute

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
)

const maxTaskFrame = 2 << 20

var errTaskNotDispatched = errors.New("compute task was not dispatched")

func (m *ModalDriver) exchangeSocket(ctx context.Context, data []byte) ([]byte, error) {
	if len(data) > maxTaskFrame {
		return nil, fmt.Errorf("%w: request exceeds %d bytes", errTaskNotDispatched, maxTaskFrame)
	}
	var dialer net.Dialer
	c, err := dialer.DialContext(ctx, "unix", m.cfg.SocketPath)
	if err != nil {
		return nil, fmt.Errorf("%w: launcher unavailable: %w", errTaskNotDispatched, err)
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
	if t, ok := ctx.Deadline(); ok {
		if err := c.SetDeadline(t); err != nil {
			return nil, err
		}
	}
	var size [4]byte
	binary.BigEndian.PutUint32(size[:], uint32(len(data)))
	if _, err = c.Write(size[:]); err != nil {
		return nil, err
	}
	if _, err = c.Write(data); err != nil {
		return nil, err
	}
	if _, err = io.ReadFull(c, size[:]); err != nil {
		return nil, fmt.Errorf("lost launcher reply: %w", err)
	}
	n := binary.BigEndian.Uint32(size[:])
	if n == 0 || n > maxTaskFrame {
		return nil, fmt.Errorf("invalid launcher frame size %d", n)
	}
	body := make([]byte, n)
	_, err = io.ReadFull(c, body)
	return body, err
}

const launcherProtocolVersion = 1

type LauncherReadiness struct {
	OK              bool   `json:"ok"`
	Status          string `json:"status"`
	LauncherVersion string `json:"launcher_version"`
	ProtocolVersion int    `json:"protocol_version"`
	RunnerSHA256    string `json:"runner_sha256"`
}

// LauncherHandshake reads local readiness without credentials or task dispatch.
// expectedVersion is the gateway's release when matching the two binaries.
func (m *ModalDriver) LauncherHandshake(ctx context.Context, expectedVersion string) (LauncherReadiness, error) {
	var reply LauncherReadiness
	body, err := m.exchangeSocket(ctx, []byte(`{"action":"health"}`))
	if err != nil {
		return reply, err
	}
	if err := json.Unmarshal(body, &reply); err != nil {
		return LauncherReadiness{}, errors.New("invalid launcher readiness response")
	}
	if !reply.OK || reply.Status != "ready" || reply.ProtocolVersion != launcherProtocolVersion ||
		reply.LauncherVersion == "" || reply.RunnerSHA256 != EmbeddedModalRunnerSHA256() {
		return reply, errors.New("launcher readiness or protocol mismatch")
	}
	if expectedVersion != "" && strings.TrimPrefix(reply.LauncherVersion, "v") != strings.TrimPrefix(expectedVersion, "v") {
		return reply, errors.New("gateway and launcher release versions differ")
	}
	return reply, nil
}
