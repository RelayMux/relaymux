package compute

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

type testPlatform struct {
	*FakeDriver
	driver                         domain.ComputeDriverType
	acquire, release, deleteVolume atomic.Int32
	failPreflight, timeout         bool
}

func (p *testPlatform) Type() domain.ComputeDriverType { return p.driver }
func (p *testPlatform) Preflight(_ context.Context, _ DriverContext, b domain.WorkloadBuild) error {
	if p.failPreflight || b.Target.GPU != "L4" {
		return domain.ErrUnsupportedAction
	}
	return nil
}

func (p *testPlatform) Acquire(_ context.Context, _ DriverContext, _ string, _ domain.DeploymentTarget) (LeaseObservation, error) {
	p.acquire.Add(1)
	if p.timeout {
		return LeaseObservation{}, context.DeadlineExceeded
	}
	return LeaseObservation{"active", "gpu", "vol", 41}, nil
}
func (p *testPlatform) ObserveLease(context.Context, DriverContext, domain.ResourceLease) (LeaseObservation, error) {
	return LeaseObservation{"active", "gpu", "vol", 41}, nil
}
func (p *testPlatform) Release(context.Context, DriverContext, domain.ResourceLease) (LeaseObservation, error) {
	p.release.Add(1)
	return LeaseObservation{"released", "gpu", "vol", 99}, nil
}
func (p *testPlatform) DeleteVolume(context.Context, DriverContext, domain.ResourceLease) (LeaseObservation, error) {
	p.deleteVolume.Add(1)
	return LeaseObservation{"deleted", "gpu", "vol", 100}, nil
}

func testBuild(t *testing.T, st *store.Store, conn domain.ComputeConnection, mode domain.ComputeMode) domain.WorkloadBuild {
	t.Helper()
	allowed := false
	b := domain.WorkloadBuild{
		Runtime: domain.Runtime{Engine: "python", Version: "3.12", Dependencies: map[string]string{"numpy": "2.2.0"}},
		Blueprint: domain.WorkloadBlueprint{Name: "music", Version: "1.0", Modality: domain.ModalityAudio, PluginID: "fake-async-music", EntryPoint: "synthesize", Inputs: map[string]string{"prompt": "string"}, Outputs: map[string]string{"audio": "mp3"}, MinVRAMMiB: 8192, Requires: []string{"media"},
			Policy: domain.PublicationPolicy{ModelID: "music", Endpoint: "/v1/audio/music", CommercialUseAllowed: &allowed, AccessMode: domain.AccessWhitelistOnly, TimeoutSec: 60}},
		Target:   domain.DeploymentTarget{Driver: conn.Driver, ConnectionID: conn.ID, Mode: mode, GPU: "L4", Region: "region-1", VRAMMiB: 24000, Capabilities: []string{"media"}},
		Artifact: domain.ComputeArtifact{Name: "music", Version: "1.0", Modality: domain.ModalityAudio, Driver: conn.Driver, ProtocolPluginID: "fake-async-music", ArtifactSHA256: strings.Repeat("b", 64), RuntimeSpecJSON: "{}", Enabled: true},
	}
	_, _, digest, err := b.Digests()
	if err != nil {
		t.Fatal(err)
	}
	b.Artifact.ID = "build-" + digest
	if err = st.RegisterBuild(t.Context(), domain.Actor{UserID: "test"}, b); err != nil {
		t.Fatal(err)
	}
	return b
}

func TestM9PreflightLeaseRecoveryAndSharedUsers(t *testing.T) {
	ctx := t.Context()
	a := domain.Actor{UserID: "test"}
	fake := NewFakeDriver("", "")
	st, pool, svc, conn, _ := setupComputeTestEnv(t, fake)
	drv := &testPlatform{FakeDriver: fake, driver: conn.Driver, failPreflight: true, timeout: true}
	svc.registry.Register(drv)
	b := testBuild(t, st, conn, domain.Dedicated)
	if _, err := svc.AcquireLease(ctx, a, b.Artifact.ID, "rent"); !errors.Is(err, domain.ErrUnsupportedAction) || drv.acquire.Load() != 0 {
		t.Fatalf("preflight: %v", err)
	}
	drv.failPreflight = false
	l, err := svc.AcquireLease(ctx, a, b.Artifact.ID, "rent")
	if !errors.Is(err, ErrUncertainOutcome) {
		t.Fatal(err)
	}
	svc = NewService(st, pool, nil, nil, WithEnabled(true), WithDrivers(drv))
	if _, err = svc.AcquireLease(ctx, a, b.Artifact.ID, "rent"); !errors.Is(err, domain.ErrReconcileRequired) {
		t.Fatal(err)
	}
	l, err = svc.OperateLease(ctx, a, l.ID, "observe")
	if err != nil || l.State != "active" {
		t.Fatal(l, err)
	}
	if _, err = svc.AcquireLease(ctx, a, b.Artifact.ID, "rent"); err != nil || drv.acquire.Load() != 1 {
		t.Fatal(err)
	}
	var deps []domain.ComputeDeployment
	for i, name := range []string{"first", "second"} {
		d, err := st.CreateComputeDeployment(ctx, a, domain.ComputeDeployment{Slug: name, AppName: name, Series: "series", Revision: i + 1, ConnectionID: conn.ID, ArtifactID: b.Artifact.ID, Driver: conn.Driver, LeaseID: l.ID})
		if err != nil {
			t.Fatal(err)
		}
		_, d, err = svc.Deploy(ctx, a, d.ID, name)
		if err != nil {
			t.Fatal(err)
		}
		deps = append(deps, d)
	}
	revs, err := st.ListComputeRevisions(ctx, deps[0].ID)
	if err != nil || len(revs) != 2 {
		t.Fatal(revs, err)
	}
	for _, d := range deps {
		if _, err = svc.OperateLease(ctx, a, l.ID, "release"); !errors.Is(err, domain.ErrConflict) || drv.release.Load() != 0 {
			t.Fatalf("shared instance released: %v", err)
		}
		if _, _, err = svc.DrainAndStop(ctx, a, d.ID, ""); err != nil {
			t.Fatal(err)
		}
	}
	if drv.release.Load() != 0 || drv.deleteVolume.Load() != 0 {
		t.Fatal("service stop tore down storage or lease")
	}
	for _, action := range []string{"release", "release", "delete_volume", "delete_volume"} {
		l, err = svc.OperateLease(ctx, a, l.ID, action)
		if err != nil {
			t.Fatal(err)
		}
		if action == "release" && drv.deleteVolume.Load() != 0 {
			t.Fatal("implicit delete")
		}
	}
	if drv.release.Load() != 1 || drv.deleteVolume.Load() != 1 || l.CostMicro != 100 {
		t.Fatal(l)
	}
}

func TestM9PortablePolicyAndDigests(t *testing.T) {
	ctx := t.Context()
	a := domain.Actor{UserID: "test"}
	st, _, svc, conn, _ := setupComputeTestEnv(t, NewFakeDriver("", ""))
	other, err := st.CreateComputeConnection(ctx, a, domain.ComputeConnection{Name: "other", Driver: "testcloud", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	var bp, rt, build string
	for _, c := range []domain.ComputeConnection{conn, other} {
		drv := &testPlatform{FakeDriver: NewFakeDriver("", ""), driver: c.Driver}
		svc.registry.Register(drv)
		b := testBuild(t, st, c, domain.Serverless)
		x, y, z, err := b.Digests()
		if err != nil || bp != "" && (x != bp || y != rt || z == build) {
			t.Fatal("build and blueprint identity", err)
		}
		bp, rt, build = x, y, z
		d, err := st.CreateComputeDeployment(ctx, a, domain.ComputeDeployment{Slug: c.Name, AppName: c.Name, ConnectionID: c.ID, Driver: c.Driver, ArtifactID: b.Artifact.ID})
		if err != nil {
			t.Fatal(err)
		}
		_, d, err = svc.Deploy(ctx, a, d.ID, "")
		if err != nil {
			t.Fatal(err)
		}
		d.HealthStatus = "healthy"
		d.LifecycleState = domain.ComputeStateHealthy
		if _, err = st.UpdateComputeDeployment(ctx, a, "test", d); err != nil {
			t.Fatal(err)
		}
		req := PublishRequest{ModelID: "restricted-" + c.Name, FixedMicro: 1000, CostSpecJSON: `{"v":1,"currency":"USD","items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":200}]}]}`, AccessMode: domain.AccessPublic}
		if _, err = svc.Publish(ctx, a, d.ID, req); !errors.Is(err, domain.ErrInvalidConfig) {
			t.Fatal("public accepted", err)
		}
		req.AccessMode = domain.AccessWhitelistOnly
		if _, err = svc.Publish(ctx, a, d.ID, req); !errors.Is(err, domain.ErrInvalidConfig) {
			t.Fatal("paid accepted", err)
		}
		req.BillingMode = domain.BillingItems
		req.FixedMicro = 0
		req.AllowLossyFailover = true
		req.RetailSpecJSON = `{"v":1,"items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":0}]}]}`
		pub, err := svc.Publish(ctx, a, d.ID, req)
		if err != nil {
			t.Fatal(err)
		}
		changed := pub.Model
		changed.AccessMode = domain.AccessPublic
		if err = svc.ValidateModel(ctx, changed); !errors.Is(err, domain.ErrInvalidConfig) {
			t.Fatal("public model edit allowed", err)
		}
		changed = pub.Model
		changed.FixedMicro = 1
		if err = svc.ValidateModel(ctx, changed); !errors.Is(err, domain.ErrInvalidConfig) {
			t.Fatal("commercial model edit allowed", err)
		}
		unsafe := b
		unsafe.Artifact.RuntimeSpecJSON = `{"docker_args":["--privileged"]}`
		if err = unsafe.Validate(); !errors.Is(err, domain.ErrInvalidConfig) {
			t.Fatal("untrusted launch options accepted", err)
		}
		b.Target.Capabilities = nil
		if err = b.Validate(); !errors.Is(err, domain.ErrUnsupportedAction) {
			t.Fatal("missing capability accepted")
		}
		b.Target.VRAMMiB = 1
		if err = b.Validate(); !errors.Is(err, domain.ErrUnsupportedAction) {
			t.Fatal("insufficient memory accepted")
		}
	}
}

func TestM9ConcurrentMutationAndSyncFence(t *testing.T) {
	ctx := t.Context()
	a := domain.Actor{UserID: "test"}
	st, svc, fake, p := publishedFake(t)
	if _, _, err := svc.DrainAndStop(ctx, a, p.Deployment.ID, "initial"); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("idempotency key reused across actions", err)
	}
	pinned, err := st.PinRouteCall(ctx, "stream", p.Route.ID, time.Now().Add(time.Minute))
	if err != nil || !pinned {
		t.Fatal(err)
	}
	svc.drainMaxWait = time.Millisecond
	svc.drainPoll = time.Millisecond
	if _, _, err = svc.DrainAndStop(ctx, a, p.Deployment.ID, "drain"); !errors.Is(err, domain.ErrRouteDraining) || fake.StopCalls != 0 {
		t.Fatal("interrupted stream", err)
	}
	if _, err = st.PinRouteCall(ctx, "late", p.Route.ID, time.Now().Add(time.Minute)); !errors.Is(err, domain.ErrRouteDraining) {
		t.Fatal("late admission", err)
	}
	if err = st.UnpinRouteCall(ctx, "stream"); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for _, key := range []string{"stop1", "stop2", "stop1", "stop3"} {
		wg.Go(func() { _, _, _ = svc.DrainAndStop(ctx, a, p.Deployment.ID, key) })
	}
	wg.Wait()
	if fake.StopCalls != 1 {
		t.Fatal("stopped", fake.StopCalls)
	}
}

func TestM9StopTimeoutReconcileBeforeRetry(t *testing.T) {
	st, svc, fake, p := publishedFake(t)
	ctx := t.Context()
	a := domain.Actor{UserID: "test"}
	fake.StopErr = context.DeadlineExceeded
	j, _, err := svc.DrainAndStop(ctx, a, p.Deployment.ID, "lost")
	if !errors.Is(err, ErrUncertainOutcome) || j.Status != domain.ComputeJobNeedsReconcile {
		t.Fatal(j.Status, err)
	}
	svc = NewService(st, nil, nil, nil, WithEnabled(true), WithDrivers(fake))
	if _, _, err = svc.DrainAndStop(ctx, a, p.Deployment.ID, "retry"); !errors.Is(err, domain.ErrReconcileRequired) {
		t.Fatal(err)
	}
	if _, _, err = svc.Reconcile(ctx, a, p.Deployment.ID, ""); err != nil {
		t.Fatal(err)
	}
	fake.StopErr = nil
	if _, d, err := svc.DrainAndStop(ctx, a, p.Deployment.ID, "after"); err != nil || d.LifecycleState != domain.ComputeStateStopped {
		t.Fatal(err)
	}
}

func TestM9RetireUnusedLeaseBinding(t *testing.T) {
	for _, state := range []string{"draft", "failed"} {
		t.Run(state, func(t *testing.T) {
			ctx, a := t.Context(), domain.Actor{UserID: "test"}
			fake := NewFakeDriver("", "")
			st, _, svc, conn, _ := setupComputeTestEnv(t, fake)
			drv := &testPlatform{FakeDriver: fake, driver: conn.Driver}
			svc.registry.Register(drv)
			b := testBuild(t, st, conn, domain.Dedicated)
			lease, err := svc.AcquireLease(ctx, a, b.Artifact.ID, "rent")
			if err != nil {
				t.Fatal(err)
			}
			d, err := st.CreateComputeDeployment(ctx, a, domain.ComputeDeployment{Slug: "unused", AppName: "unused", ConnectionID: conn.ID, ArtifactID: b.Artifact.ID, Driver: conn.Driver, LeaseID: lease.ID})
			if err != nil {
				t.Fatal(err)
			}
			if state == "failed" {
				fake.DeployErr = errors.New("rejected")
				if _, _, err = svc.Deploy(ctx, a, d.ID, "deploy"); !errors.Is(err, fake.DeployErr) {
					t.Fatal(err)
				}
			}
			if _, err = svc.OperateLease(ctx, a, lease.ID, "release"); !errors.Is(err, domain.ErrConflict) {
				t.Fatal("active binding", err)
			}
			var done domain.ComputeDeployment
			if state == "failed" {
				fake.ObserveErr = context.DeadlineExceeded
				var j domain.ComputeJob
				j, _, err = svc.DrainAndStop(ctx, a, d.ID, "retire")
				if !errors.Is(err, ErrUncertainOutcome) || j.Status != domain.ComputeJobNeedsReconcile {
					t.Fatal("missing proof of absence", j.Status, err)
				}
				if _, err = svc.OperateLease(ctx, a, lease.ID, "release"); !errors.Is(err, domain.ErrConflict) {
					t.Fatal("unconfirmed binding", err)
				}
				fake.ObserveErr = nil
				fake.apps[d.AppName] = &FakeRemoteApp{RemoteAppID: "other", State: RemoteStateRunning}
				if _, _, err = svc.Reconcile(ctx, a, d.ID, "foreign"); !errors.Is(err, ErrUncertainOutcome) {
					t.Fatal("adopted unknown live service", err)
				}
				delete(fake.apps, d.AppName)
				_, done, err = svc.Reconcile(ctx, a, d.ID, "observe")
			} else {
				_, done, err = svc.DrainAndStop(ctx, a, d.ID, "retire")
			}
			if err != nil || done.LifecycleState != domain.ComputeStateStopped || fake.StopCalls != 0 || drv.release.Load() != 0 || drv.deleteVolume.Load() != 0 {
				t.Fatal("unexpected remote mutation", err)
			}
			if _, err = svc.OperateLease(ctx, a, lease.ID, "release"); err != nil || drv.release.Load() != 1 {
				t.Fatal(err)
			}
		})
	}
}
