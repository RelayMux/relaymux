package compute

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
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
	exchange := m.exchange
	if exchange == nil {
		exchange = m.exchangeSocket
	}
	body, err := exchange(ctx, []byte(`{"action":"health"}`))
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

func (s *Service) modalOnboardingDriver() (*ModalDriver, error) {
	if s != nil && s.Enabled() {
		d, _ := s.registry.Get(domain.ComputeDriverModal)
		if driver, ok := d.(*ModalDriver); ok {
			return driver, nil
		}
	}
	return nil, controlFailure("launcher", errors.New("Modal compute launcher is not configured"))
}

func (s *Service) CheckModalLauncherReadiness(ctx context.Context, gatewayVersion string) (LauncherReadiness, error) {
	driver, err := s.modalOnboardingDriver()
	if err != nil {
		return LauncherReadiness{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	reply, err := driver.LauncherHandshake(ctx, gatewayVersion)
	if err != nil {
		return reply, controlFailure("launcher", err)
	}
	return reply, nil
}

func (s *Service) DiscoverModalTarget(ctx context.Context, input ConnectionDiscoveryInput) (ConnectionTargetDiscovery, error) {
	input.WorkspaceID, input.EnvironmentName = "", ""
	reply, err := s.queryModal(ctx, "discover_target", input)
	if err != nil {
		return ConnectionTargetDiscovery{}, err
	}
	if reply.WorkspaceID == "" || reply.WorkspaceName == "" || reply.Environments == nil {
		return ConnectionTargetDiscovery{}, errors.New("incomplete Modal workspace discovery")
	}
	conns, err := s.store.ListComputeConnections(ctx)
	if err != nil {
		return ConnectionTargetDiscovery{}, err
	}
	bindings := make(map[string]domain.ComputeConnection)
	for _, conn := range conns {
		if conn.Driver == domain.ComputeDriverModal && conn.WorkspaceID == reply.WorkspaceID {
			bindings[conn.EnvironmentName] = conn
		}
	}
	out := ConnectionTargetDiscovery{
		WorkspaceID: reply.WorkspaceID, WorkspaceName: reply.WorkspaceName,
		Environments: make([]ConnectionEnvironment, 0, len(reply.Environments)),
	}
	for _, name := range reply.Environments {
		conn := bindings[name]
		out.Environments = append(out.Environments, ConnectionEnvironment{
			Name: name, BoundConnectionID: conn.ID, BoundConnectionName: conn.Name,
		})
	}
	return out, nil
}

func (s *Service) ListModalSecrets(ctx context.Context, input ConnectionDiscoveryInput) ([]string, error) {
	if strings.TrimSpace(input.WorkspaceID) == "" || strings.TrimSpace(input.EnvironmentName) == "" {
		return nil, controlFailure("environment", errors.New("Modal workspace and environment are required"))
	}
	reply, err := s.queryModal(ctx, "list_secrets", input)
	if err != nil {
		return nil, err
	}
	if reply.SecretNames == nil {
		return nil, errors.New("incomplete Modal Secret list")
	}
	return reply.SecretNames, nil
}

func (s *Service) queryModal(ctx context.Context, action string, input ConnectionDiscoveryInput) (runnerResponse, error) {
	driver, err := s.modalOnboardingDriver()
	if err != nil {
		return runnerResponse{}, err
	}
	creds := modalCredPayload{TokenID: strings.TrimSpace(input.TokenID), TokenSecret: strings.TrimSpace(input.TokenSecret)}
	if creds.TokenID == "" || creds.TokenSecret == "" {
		return runnerResponse{}, controlFailure("auth", errors.New("Modal token ID and secret are required"))
	}
	hasProxy := input.ProxyID != nil && strings.TrimSpace(*input.ProxyID) != ""
	if input.EgressMode != domain.EgressDirect && input.EgressMode != domain.EgressProxyRequired ||
		hasProxy != (input.EgressMode == domain.EgressProxyRequired) {
		return runnerResponse{}, controlFailure("proxy", errors.New("select direct egress or an available Modal proxy"))
	}
	if hasProxy {
		if err := s.store.CheckModalOnboardingProxy(ctx, *input.ProxyID); err != nil {
			return runnerResponse{}, err
		}
	}
	dctx := DriverContext{
		Connection: domain.ComputeConnection{
			ID: "onboard-" + rand.Text(), Driver: domain.ComputeDriverModal,
			ProxyID: input.ProxyID, EgressMode: input.EgressMode,
			WorkspaceID: input.WorkspaceID, EnvironmentName: input.EnvironmentName,
		},
		Secrets: []string{creds.TokenID, creds.TokenSecret},
	}
	if err := s.resolveComputeProxy(ctx, &dctx); err != nil {
		return runnerResponse{}, err
	}
	if dctx.ProxyRecord != nil && dctx.ProxyRecord.Protocol != "http" && dctx.ProxyRecord.Protocol != "socks5h" {
		return runnerResponse{}, controlFailure("proxy", errors.New("Modal control plane requires an http or socks5h proxy"))
	}
	return driver.queryModal(ctx, action, dctx, creds)
}

func (m *ModalDriver) queryModal(ctx context.Context, action string, dctx DriverContext, creds modalCredPayload) (runnerResponse, error) {
	resp, err := m.invokeRunner(ctx, m.baseRequest(action, creds, dctx), dctx.Secrets, false)
	if err != nil {
		return runnerResponse{}, controlFailure(resp.ErrorCategory, err)
	}
	return resp, nil
}
