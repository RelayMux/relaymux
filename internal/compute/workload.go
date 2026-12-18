package compute

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/ops"
)

// Preflight must use read-only observations and a trusted artifact allowlist.
// The target is a requirement, never evidence of the remote capabilities.
type WorkloadDriver interface {
	Driver
	Preflight(context.Context, DriverContext, domain.WorkloadBuild) error
}

func (s *Service) publicationPolicy(ctx context.Context, d domain.ComputeDeployment, a domain.ComputeArtifact) (domain.PublicationPolicy, error) {
	if !a.Enabled || a.Driver != d.Driver {
		return domain.PublicationPolicy{}, domain.ErrInvalidConfig
	}
	b, err := s.store.WorkloadBuild(ctx, a)
	if errors.Is(err, domain.ErrNotFound) && !strings.HasPrefix(a.ID, "build-") {
		return legacyPolicy(a)
	}
	if err != nil {
		return domain.PublicationPolicy{}, err
	}
	if b.Target.ConnectionID != d.ConnectionID {
		return domain.PublicationPolicy{}, domain.ErrInvalidConfig
	}
	if b.Target.Image != "" && !b.Target.Durable() && d.PublishedRouteID == nil {
		return domain.PublicationPolicy{}, domain.ErrInvalidConfig
	}
	if b.Target.Durable() {
		if _, err = ops.ExecutionStorage(ctx, s.store, s.egress, b.Target.DeliveryRoot); err != nil {
			return domain.PublicationPolicy{}, err
		}
	}
	return b.Blueprint.Policy, nil
}

func checkBuild(ctx context.Context, dc DriverContext, drv Driver, b domain.WorkloadBuild) error {
	if err := b.Validate(); err != nil {
		return err
	}
	caps := drv.Capabilities()
	adapter, ok := drv.(WorkloadDriver)
	if !ok || b.Target.ConnectionID != dc.Connection.ID || b.Target.Driver != drv.Type() || !caps.Deploy || !caps.Observe || !caps.Stop || !caps.HealthCheck || caps.RequiresRunner && !caps.RunnerAvailable {
		return domain.ErrUnsupportedAction
	}
	return adapter.Preflight(ctx, dc, b)
}

func (s *Service) prepareDeployment(ctx context.Context, d domain.ComputeDeployment, a domain.ComputeArtifact, dc DriverContext, drv Driver) (DeploySpec, error) {
	spec := DeploySpec{Deployment: d, Artifact: a}
	if d.Driver != drv.Type() || a.Driver != d.Driver {
		return spec, domain.ErrInvalidConfig
	}
	b, err := s.store.WorkloadBuild(ctx, a)
	if errors.Is(err, domain.ErrNotFound) && !strings.HasPrefix(a.ID, "build-") {
		_, err = legacyPolicy(a)
		return spec, err
	}
	if err != nil {
		return spec, err
	}
	if err = s.checkAllocation(ctx, b); err != nil {
		return spec, err
	}
	spec.Build = &b
	if b.Target.Mode == domain.Dedicated {
		l, err := s.store.GetResourceLease(ctx, d.LeaseID)
		if err != nil {
			return spec, err
		}
		if l.State != "active" || l.PendingAction != "" || l.ConnectionID != d.ConnectionID || !reflect.DeepEqual(l.Target, b.Target) {
			return spec, domain.ErrConflict
		}
		spec.Lease = &l
		dc.Lease = &l
	}
	if err = checkBuild(ctx, dc, drv, b); err != nil {
		return spec, err
	}
	return spec, nil
}

type LeaseObservation struct {
	State, RemoteID, VolumeID string
	CostMicro                 int64
}

type LeaseDriver interface {
	WorkloadDriver
	Acquire(context.Context, DriverContext, string, domain.DeploymentTarget) (LeaseObservation, error)
	ObserveLease(context.Context, DriverContext, domain.ResourceLease) (LeaseObservation, error)
	Release(context.Context, DriverContext, domain.ResourceLease) (LeaseObservation, error)
	DeleteVolume(context.Context, DriverContext, domain.ResourceLease) (LeaseObservation, error)
}

func (s *Service) AcquireLease(ctx context.Context, a domain.Actor, artifactID, key string) (domain.ResourceLease, error) {
	var l domain.ResourceLease
	if !s.enabled {
		return l, domain.ErrComputeDisabled
	}
	if strings.TrimSpace(key) == "" {
		return l, domain.ErrInvalidConfig
	}
	art, err := s.store.GetComputeArtifact(ctx, artifactID)
	if err != nil {
		return l, err
	}
	b, err := s.store.WorkloadBuild(ctx, art)
	if err != nil {
		return l, err
	}
	if b.Target.Mode != domain.Dedicated {
		return l, domain.ErrUnsupportedAction
	}
	_, dc, drv, err := s.resolveDriverContext(ctx, b.Target.ConnectionID)
	if err != nil {
		return l, err
	}
	ld, ok := drv.(LeaseDriver)
	if !ok {
		return l, domain.ErrUnsupportedAction
	}
	id, err := domain.ContentDigest([]string{dc.Connection.ID, strings.TrimSpace(key)})
	if err != nil {
		return l, err
	}
	l = domain.ResourceLease{ID: id, ConnectionID: dc.Connection.ID, Target: b.Target, PendingAction: "acquire", State: "acquiring"}
	// A replay retrieves the original result even if renting the last GPU exhausted stock.
	previous := func(old domain.ResourceLease) (domain.ResourceLease, error) {
		if !reflect.DeepEqual(old.Target, l.Target) {
			return l, domain.ErrConflict
		}
		if old.PendingAction != "" {
			return old, domain.ErrReconcileRequired
		}
		return old, nil
	}
	if old, err := s.store.GetResourceLease(ctx, id); err == nil {
		return previous(old)
	} else if !errors.Is(err, domain.ErrNotFound) {
		return l, err
	}
	if err = s.checkAllocation(ctx, b); err != nil {
		return l, err
	}
	if err = checkBuild(ctx, dc, drv, b); err != nil {
		return l, err
	}
	claimed, err := s.store.ClaimLeaseAction(ctx, a, l, l.PendingAction)
	if err != nil {
		return l, err
	}
	if !claimed {
		old, err := s.store.GetResourceLease(ctx, id)
		if err != nil {
			return l, err
		}
		return previous(old)
	}
	obs, err := ld.Acquire(ctx, dc, id, b.Target)
	return s.confirmLease(ctx, a, l, obs, err)
}

// OperateLease accepts one explicit action. No inference or service stop calls it.
func (s *Service) OperateLease(ctx context.Context, a domain.Actor, id, action string) (domain.ResourceLease, error) {
	if !s.enabled {
		return domain.ResourceLease{}, domain.ErrComputeDisabled
	}
	l, err := s.store.GetResourceLease(ctx, id)
	if err != nil {
		return l, err
	}
	_, dc, drv, err := s.resolveDriverContext(ctx, l.ConnectionID)
	if err != nil {
		return l, err
	}
	ld, ok := drv.(LeaseDriver)
	if !ok {
		return l, domain.ErrUnsupportedAction
	}
	if action == "billing" {
		bills, ok := drv.(interface {
			BilledMicro(context.Context, DriverContext, domain.ResourceLease) (int64, error)
		})
		if !ok {
			return l, domain.ErrUnsupportedAction
		}
		l.CostMicro, err = bills.BilledMicro(ctx, dc, l)
		if err != nil {
			return l, err
		}
		return l, s.store.RecordLeaseBill(ctx, a, l)
	}
	if action == "observe" {
		if l.PendingAction == "" {
			return l, nil
		}
		obs, err := ld.ObserveLease(ctx, dc, l)
		return s.confirmLease(ctx, a, l, obs, err)
	}
	if l.PendingAction != "" {
		return l, domain.ErrReconcileRequired
	}
	if action != "release" && action != "delete_volume" {
		return l, domain.ErrUnsupportedAction
	}
	if action == "release" && (l.State == "released" || l.State == "deleted") || action == "delete_volume" && l.State == "deleted" {
		return l, nil
	}
	claimed, err := s.store.ClaimLeaseAction(ctx, a, l, action)
	if err != nil {
		return l, err
	}
	if !claimed {
		return l, domain.ErrConflict
	}
	l.PendingAction = action
	var obs LeaseObservation
	if action == "release" {
		obs, err = ld.Release(ctx, dc, l)
	} else {
		obs, err = ld.DeleteVolume(ctx, dc, l)
	}
	return s.confirmLease(ctx, a, l, obs, err)
}

func (s *Service) confirmLease(ctx context.Context, a domain.Actor, l domain.ResourceLease, obs LeaseObservation, cause error) (domain.ResourceLease, error) {
	want := map[string]string{"acquire": "active", "release": "released", "delete_volume": "deleted"}[l.PendingAction]
	wrongResource := obs.RemoteID == "" || l.RemoteID != "" && l.RemoteID != obs.RemoteID
	wrongVolume := l.VolumeID != "" && l.VolumeID != obs.VolumeID
	if cause != nil || obs.State != want || wrongResource || wrongVolume || obs.CostMicro < l.CostMicro {
		return l, fmt.Errorf("%w: observe lease before retrying %s", ErrUncertainOutcome, l.PendingAction)
	}
	l.RemoteID, l.VolumeID, l.State, l.CostMicro = obs.RemoteID, obs.VolumeID, obs.State, obs.CostMicro
	if err := s.store.ConfirmLeaseAction(ctx, a, l); err != nil {
		return l, errors.Join(ErrUncertainOutcome, err)
	}
	l.PendingAction = ""
	return l, nil
}

func (s *Service) SupportsDriver(driver domain.ComputeDriverType) bool {
	if _, ok := s.registry.Get(driver); ok {
		return true
	}
	// Disabled compute still supports preparing encrypted connections for shipped artifacts.
	for _, a := range BuiltinArtifacts() {
		if a.Driver == driver {
			return true
		}
	}
	return false
}

func (s *Service) checkAllocation(ctx context.Context, b domain.WorkloadBuild) error {
	if err := s.checkImage(b); err != nil {
		return err
	}
	if b.Target.Image != "" {
		if !b.Target.Durable() {
			return domain.ErrInvalidConfig
		}
		_, err := ops.ExecutionStorage(ctx, s.store, s.egress, b.Target.DeliveryRoot)
		return err
	}
	return nil
}
