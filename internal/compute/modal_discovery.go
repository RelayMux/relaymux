package compute

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
)

type computeControlError struct {
	category string
	error
}

func (e *computeControlError) Unwrap() error { return e.error }

func controlFailure(category string, err error) error {
	var control *computeControlError
	if errors.As(err, &control) {
		return err
	}
	switch category {
	case "launcher", "proxy", "auth", "environment":
	default:
		category = "unknown"
	}
	return &computeControlError{category: category, error: err}
}

func ControlErrorCategory(err error) string {
	var control *computeControlError
	switch {
	case errors.As(err, &control):
		return control.category
	case errors.Is(err, domain.ErrEgressBlocked):
		return "proxy"
	default:
		return "unknown"
	}
}

type ConnectionDiscoveryInput struct {
	TokenID         string            `json:"token_id"`
	TokenSecret     string            `json:"token_secret"`
	EgressMode      domain.EgressMode `json:"egress_mode"`
	ProxyID         *string           `json:"proxy_id"`
	WorkspaceID     string            `json:"workspace_id"`
	EnvironmentName string            `json:"environment_name"`
}

type ConnectionEnvironment struct {
	Name                string `json:"name"`
	BoundConnectionID   string `json:"bound_connection_id,omitempty"`
	BoundConnectionName string `json:"bound_connection_name,omitempty"`
}

type ConnectionTargetDiscovery struct {
	WorkspaceID   string                  `json:"workspace_id"`
	WorkspaceName string                  `json:"workspace_name"`
	Environments  []ConnectionEnvironment `json:"environments"`
}

func (s *Service) resolveComputeProxy(ctx context.Context, dctx *DriverContext) error {
	conn := dctx.Connection
	if conn.ProxyID != nil && strings.TrimSpace(*conn.ProxyID) != "" {
		proxyRec, pErr := s.store.GetProxy(ctx, *conn.ProxyID, true)
		if pErr != nil {
			return fmt.Errorf("%w: bound egress proxy unavailable", domain.ErrEgressBlocked)
		}
		if !proxyRec.Enabled {
			return fmt.Errorf("%w: bound egress proxy is disabled", domain.ErrEgressBlocked)
		}
		info, bErr := egress.BuildProxyURL(proxyRec)
		if bErr != nil {
			return fmt.Errorf("%w: invalid bound egress proxy", domain.ErrEgressBlocked)
		}
		dctx.ProxyRecord = &proxyRec
		dctx.ProxyURL = info.NormalizedURL
		dctx.Secrets = append(dctx.Secrets, info.Secrets...)
	} else if conn.EgressMode == domain.EgressProxyRequired {
		return fmt.Errorf("%w: proxy_required connection has no egress proxy configured", domain.ErrEgressBlocked)
	}
	return nil
}
