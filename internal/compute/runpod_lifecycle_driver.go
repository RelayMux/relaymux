package compute

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
)

func podBase(id string) string { return "https://" + id + "-8000.proxy.runpod.net" }

// Never use an opaque management ID as a host or follow an arbitrary URL
// with an inference credential. Require the API to confirm any prefixed ID.
func endpointURL(r rpResource) (string, error) {
	label := strings.TrimPrefix(r.ID, "ep_")
	base := "https://" + label + ".api.runpod.ai"
	advertised := strings.TrimSuffix(r.RequestURLs.Base, "/")
	if r.Type != "LOAD_BALANCER" || !rpLabel.MatchString(label) || (advertised != "" && advertised != base) || (label != r.ID && advertised == "") {
		return "", ErrUncertainOutcome
	}
	return base, nil
}

func (d *RunpodDriver) control(ctx context.Context, dc DriverContext, dep domain.ComputeDeployment, method string, body any) error {
	l := dc.Lease
	if l == nil || l.ID != dep.LeaseID || l.State != "active" || !rpID.MatchString(l.RemoteID) {
		return domain.ErrConflict
	}
	r, err := d.find(ctx, dc, "pods", l.RemoteID, owner(dc, l.ID))
	if err != nil {
		return errors.Join(ErrUncertainOutcome, err)
	}
	if r.Image == l.Target.Image && (r.Status == "EXITED" || r.Status == "TERMINATED") {
		if method == "GET" {
			return rpAbsent
		}
		if method == "DELETE" {
			return nil
		}
	}
	if r.Status != "RUNNING" || r.Image != l.Target.Image || !r.matchesGPU(l.Target) || !rpLabel.MatchString(l.RemoteID) {
		return fmt.Errorf("%w: pod is not ready", domain.ErrConflict)
	}
	var result struct{ Revision, State string }
	id := owner(dc, dep.ID)
	err = d.call(ctx, dc, method, podBase(l.RemoteID)+"/control/"+id, rpToken(dc, "control", l.ID), body, &result)
	// A proxy 404 is not proof that the service was removed.
	if err != nil {
		return errors.Join(ErrUncertainOutcome, err)
	}
	if result.Revision != id {
		return ErrUncertainOutcome
	}
	if result.State == "absent" {
		if method == "GET" {
			return rpAbsent
		}
		if method == "DELETE" {
			return nil
		}
	}
	if result.State != "active" || method == "DELETE" {
		return ErrUncertainOutcome
	}
	return nil
}

func (d *RunpodDriver) Deploy(ctx context.Context, dc DriverContext, s DeploySpec) (DeployResult, error) {
	if s.Build == nil || !s.Build.Target.Durable() {
		return DeployResult{}, domain.ErrInvalidConfig
	}
	k, err := keys(dc)
	if err != nil {
		return DeployResult{}, err
	}
	enc, err := workerConfig(*s.Build)
	if err != nil {
		return DeployResult{}, err
	}
	dep := s.Deployment
	if s.Build.Target.Mode == domain.Dedicated {
		dc.Lease = s.Lease
		secret := rpToken(dc, "inference", dep.ID)
		if err = d.control(ctx, dc, dep, "PUT", map[string]string{"plan": enc, "secret": secret}); err != nil {
			return DeployResult{}, err
		}
		id := owner(dc, dep.ID)
		return DeployResult{BaseURL: podBase(s.Lease.RemoteID) + "/r/" + id, RemoteAppID: id, InferenceSecret: secret}, nil
	}
	cfg, err := s.Build.Config()
	if err != nil || !s.Build.Target.Durable() {
		return DeployResult{}, domain.ErrInvalidConfig
	}
	r, err := d.create(ctx, dc, "serverless", dep.ID, s.Build.Target, map[string]string{"RM_PLAN": enc}, cfg)
	if err != nil {
		return DeployResult{}, err
	}
	observed, err := d.find(ctx, dc, "serverless", r.ID, owner(dc, dep.ID))
	if err != nil || !observed.matches(*s.Build) {
		return DeployResult{RemoteAppID: r.ID}, errors.Join(ErrUncertainOutcome, err)
	}
	base, err := endpointURL(observed)
	if err != nil {
		return DeployResult{RemoteAppID: r.ID}, err
	}
	return DeployResult{RemoteAppID: r.ID, BaseURL: base, InferenceSecret: k.Invoke}, nil
}

func (d *RunpodDriver) Observe(ctx context.Context, dc DriverContext, dep domain.ComputeDeployment) (ObserveResult, error) {
	if dep.LeaseID != "" {
		err := d.control(ctx, dc, dep, "GET", nil)
		if err == rpAbsent && dc.restore && dc.Build != nil && dc.Build.Target.Durable() && dep.RemoteAppID == owner(dc, dep.ID) &&
			dep.BaseURL == podBase(dc.Lease.RemoteID)+"/r/"+dep.RemoteAppID && dep.InferenceSecret == rpToken(dc, "inference", dep.ID) {
			plan, e := workerConfig(*dc.Build)
			if e != nil {
				return ObserveResult{State: RemoteStateUnknown}, e
			}
			err = d.control(ctx, dc, dep, "PUT", map[string]string{"plan": plan, "secret": dep.InferenceSecret})
		}
		if err == rpAbsent {
			return ObserveResult{State: RemoteStateNotFound}, nil
		}
		if err != nil {
			return ObserveResult{State: RemoteStateUnknown}, err
		}
		id := owner(dc, dep.ID)
		return ObserveResult{State: RemoteStateRunning, RemoteAppID: id, BaseURL: podBase(dc.Lease.RemoteID) + "/r/" + id, InferenceSecret: rpToken(dc, "inference", dep.ID)}, nil
	}
	r, err := d.find(ctx, dc, "serverless", dep.RemoteAppID, owner(dc, dep.ID))
	if errors.Is(err, rpAbsent) {
		return ObserveResult{State: RemoteStateNotFound}, nil
	}
	if dc.Build != nil && dc.Build.Target.Durable() && !r.matches(*dc.Build) {
		return ObserveResult{State: RemoteStateUnknown}, ErrUncertainOutcome
	}
	base, urlErr := endpointURL(r)
	if err != nil || urlErr != nil {
		return ObserveResult{State: RemoteStateUnknown}, errors.Join(ErrUncertainOutcome, err)
	}
	k, err := keys(dc)
	return ObserveResult{State: RemoteStateRunning, RemoteAppID: r.ID, BaseURL: base, InferenceSecret: k.Invoke}, err
}

func (d *RunpodDriver) Stop(ctx context.Context, dc DriverContext, dep domain.ComputeDeployment) (StopResult, error) {
	var err error
	if dep.LeaseID != "" {
		err = d.control(ctx, dc, dep, "DELETE", nil)
	} else {
		err = d.remove(ctx, dc, "serverless", dep.RemoteAppID, owner(dc, dep.ID))
	}
	return StopResult{Stopped: err == nil}, err
}

func (d *RunpodDriver) Acquire(ctx context.Context, dc DriverContext, id string, t domain.DeploymentTarget) (LeaseObservation, error) {
	if t.Mode != domain.Dedicated {
		return LeaseObservation{}, domain.ErrUnsupportedAction
	}
	r, err := d.create(ctx, dc, "pods", id, t, map[string]string{"RM_CONTROL": rpToken(dc, "control", id)}, domain.DeploymentConfig{})
	if err != nil {
		return LeaseObservation{}, err
	}
	return LeaseObservation{State: "active", RemoteID: r.ID}, nil
}

func (d *RunpodDriver) ObserveLease(ctx context.Context, dc DriverContext, l domain.ResourceLease) (LeaseObservation, error) {
	r, err := d.find(ctx, dc, "pods", l.RemoteID, owner(dc, l.ID))
	if (errors.Is(err, rpAbsent) || err == nil && r.Status == "TERMINATED") && l.PendingAction == "release" {
		return LeaseObservation{State: "released", RemoteID: l.RemoteID, CostMicro: l.CostMicro}, nil
	}
	if err != nil || r.Image != l.Target.Image || r.Status != "RUNNING" || !r.matchesGPU(l.Target) {
		return LeaseObservation{}, ErrUncertainOutcome
	}
	return LeaseObservation{State: "active", RemoteID: r.ID, CostMicro: l.CostMicro}, nil
}

func (d *RunpodDriver) Release(ctx context.Context, dc DriverContext, l domain.ResourceLease) (LeaseObservation, error) {
	err := d.remove(ctx, dc, "pods", l.RemoteID, owner(dc, l.ID))
	if err != nil {
		return LeaseObservation{}, err
	}
	return d.ObserveLease(ctx, dc, l)
}

// The initial profile uses container disk only. It never deletes an external volume.
func (d *RunpodDriver) DeleteVolume(context.Context, DriverContext, domain.ResourceLease) (LeaseObservation, error) {
	return LeaseObservation{}, domain.ErrUnsupportedAction
}

func (d *RunpodDriver) BilledMicro(ctx context.Context, dc DriverContext, l domain.ResourceLease) (int64, error) {
	if !rpID.MatchString(l.RemoteID) {
		return 0, domain.ErrInvalidConfig
	}
	k, err := keys(dc)
	if err != nil {
		return 0, err
	}
	var reply struct {
		Metadata struct {
			Totals struct{ TotalAmount json.Number }
		}
	}
	if err = d.call(ctx, dc, "GET", "billing/pods?podId="+l.RemoteID, k.API, nil, &reply); err != nil {
		return 0, err
	}
	q, ok := new(big.Rat).SetString(reply.Metadata.Totals.TotalAmount.String())
	if !ok || q.Sign() < 0 {
		return 0, ErrUncertainOutcome
	}
	q.Mul(q, big.NewRat(1000000, 1))
	// Round a partial procurement micro-unit up. This never affects retail charges.
	n := new(big.Int).Quo(q.Num(), q.Denom())
	if !q.IsInt() {
		n.Add(n, big.NewInt(1))
	}
	if !n.IsInt64() {
		return 0, domain.ErrInvalidConfig
	}
	return n.Int64(), nil
}

func (r rpResource) matches(b domain.WorkloadBuild) bool {
	cfg, err := b.Config()
	return err == nil && r.Image == b.Target.Image && r.matchesGPU(b.Target) && r.FlashBoot == cfg.FlashBoot && r.Workers.Min == cfg.MinWorkers && r.Workers.Max == cfg.MaxWorkers && r.Workers.IdleTimeout == cfg.IdleSeconds && r.Workers.InitTimeout == 600 && r.Timeout == 300000
}

func (r rpResource) matchesGPU(t domain.DeploymentTarget) bool {
	// Older REST responses for the default profile omit the gpu descriptor.
	if r.GPU.Count == 0 && r.GPU.ID == "" && len(r.GPU.Pools) == 0 {
		return t.GPU == "ADA_24" || t.GPU == "RTX4090"
	}
	if r.GPU.Count != 1 {
		return false
	}
	if t.Mode == domain.Dedicated {
		return r.GPU.ID == podGPUIDs[t.GPU]
	}
	return slices.Equal(r.GPU.Pools, []string{t.GPU})
}
