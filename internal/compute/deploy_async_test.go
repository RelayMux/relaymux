package compute

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

type blockingAsyncDriver struct {
	*FakeDriver
	deployStarted chan struct{}
	deployRelease chan struct{}
	deployOnce    sync.Once
	deployCount   atomic.Int32
	stopStarted   chan struct{}
	stopRelease   chan struct{}
	stopOnce      sync.Once
}

func newBlockingAsyncDriver(baseURL, secret string) *blockingAsyncDriver {
	return &blockingAsyncDriver{
		FakeDriver:    NewFakeDriver(baseURL, secret),
		deployStarted: make(chan struct{}),
		deployRelease: make(chan struct{}),
		stopStarted:   make(chan struct{}),
		stopRelease:   make(chan struct{}),
	}
}

func (d *blockingAsyncDriver) Deploy(ctx context.Context, dctx DriverContext, spec DeploySpec) (DeployResult, error) {
	d.deployCount.Add(1)
	d.deployOnce.Do(func() { close(d.deployStarted) })
	select {
	case <-d.deployRelease:
		return d.FakeDriver.Deploy(ctx, dctx, spec)
	case <-ctx.Done():
		return DeployResult{}, ctx.Err()
	}
}

func (d *blockingAsyncDriver) Stop(ctx context.Context, dctx DriverContext, dep domain.ComputeDeployment) (StopResult, error) {
	d.stopOnce.Do(func() { close(d.stopStarted) })
	select {
	case <-d.stopRelease:
		return d.FakeDriver.Stop(ctx, dctx, dep)
	case <-ctx.Done():
		return StopResult{}, ctx.Err()
	}
}

func TestStartDeploySurvivesCallerContextCancelAndIdempotentReplay(t *testing.T) {
	drv := newBlockingAsyncDriver("https://async-worker.fake.test", "wk-async.ws-secret")
	st, _, svc, conn, art := setupComputeTestEnv(t, drv.FakeDriver)
	svc.registry.Register(drv)
	t.Cleanup(svc.Close)

	actor := domain.Actor{UserID: "usr_admin", IP: "127.0.0.1"}
	dep, err := st.CreateComputeDeployment(context.Background(), actor, domain.ComputeDeployment{
		Slug: "async-ace", ConnectionID: conn.ID, ArtifactID: art.ID,
		Driver: domain.ComputeDriverFake, AppName: "rm-async-ace",
	})
	if err != nil {
		t.Fatal(err)
	}

	reqCtx, cancelReq := context.WithCancel(context.Background())
	job, startedDep, err := svc.StartDeploy(reqCtx, actor, dep.ID, "async-idem-1")
	if err != nil {
		t.Fatalf("StartDeploy failed: %v", err)
	}
	if job.Status != domain.ComputeJobRunning || startedDep.LifecycleState != domain.ComputeStateDeploying {
		t.Fatalf("expected running/deploying, got job=%s dep=%s", job.Status, startedDep.LifecycleState)
	}

	select {
	case <-drv.deployStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("background deploy did not start")
	}

	// Simulate immediate browser reload / HTTP 499 cancelling the caller's request context.
	cancelReq()
	time.Sleep(30 * time.Millisecond)

	// Replaying the same idempotency key returns the in-flight job without duplicate dispatch.
	replayJob, _, err := svc.StartDeploy(context.Background(), actor, dep.ID, "async-idem-1")
	if err != nil || replayJob.ID != job.ID || replayJob.Status != domain.ComputeJobRunning {
		t.Fatalf("idempotent replay failed: job=%+v err=%v", replayJob, err)
	}
	if drv.deployCount.Load() != 1 {
		t.Fatalf("expected single deploy dispatch, got %d", drv.deployCount.Load())
	}

	// A different idempotency key is rejected while running.
	if _, _, err := svc.StartDeploy(context.Background(), actor, dep.ID, "async-idem-2"); !errors.Is(err, domain.ErrReconcileRequired) {
		t.Fatalf("expected ErrReconcileRequired on concurrent blind retry, got %v", err)
	}

	// Reconcile refuses to interfere while the active lease is valid.
	if _, _, err := svc.Reconcile(context.Background(), actor, dep.ID, "rec-while-running"); !errors.Is(err, domain.ErrReconcileRequired) {
		t.Fatalf("expected ErrReconcileRequired while deploy is still running, got %v", err)
	}

	// Allow the remote driver to finish cleanly despite the canceled HTTP request context.
	close(drv.deployRelease)

	deadline := time.Now().Add(3 * time.Second)
	for {
		curJob, err := st.GetComputeJob(context.Background(), job.ID)
		if err != nil {
			t.Fatal(err)
		}
		if curJob.Status == domain.ComputeJobSucceeded {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for background deploy; last status=%s err=%s", curJob.Status, curJob.ErrorMessage)
		}
		time.Sleep(15 * time.Millisecond)
	}

	finalDep, err := st.GetComputeDeployment(context.Background(), dep.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if finalDep.LifecycleState != domain.ComputeStateDeployed || finalDep.BaseURL != "https://async-worker.fake.test" {
		t.Fatalf("expected deployed state with base_url, got %+v", finalDep)
	}

	// Replay after completion returns the succeeded job without invoking the driver again.
	doneJob, doneDep, err := svc.StartDeploy(context.Background(), actor, dep.ID, "async-idem-1")
	if err != nil || doneJob.Status != domain.ComputeJobSucceeded || doneDep.LifecycleState != domain.ComputeStateDeployed || drv.deployCount.Load() != 1 {
		t.Fatalf("post-completion replay mismatch: job=%+v dep=%+v calls=%d err=%v", doneJob, doneDep, drv.deployCount.Load(), err)
	}
}

func TestStartDeployShutdownMarksNeedsReconcileCleanly(t *testing.T) {
	drv := newBlockingAsyncDriver("https://shutdown-worker.fake.test", "wk-sd.ws-secret")
	st, _, svc, conn, art := setupComputeTestEnv(t, drv.FakeDriver)
	svc.registry.Register(drv)

	actor := domain.Actor{UserID: "usr_admin", IP: "127.0.0.1"}
	dep, err := st.CreateComputeDeployment(context.Background(), actor, domain.ComputeDeployment{
		Slug: "shutdown-ace", ConnectionID: conn.ID, ArtifactID: art.ID,
		Driver: domain.ComputeDriverFake, AppName: "rm-shutdown-ace",
	})
	if err != nil {
		t.Fatal(err)
	}

	job, _, err := svc.StartDeploy(context.Background(), actor, dep.ID, "shutdown-deploy-1")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-drv.deployStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("background deploy did not start")
	}

	shutCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := svc.Shutdown(shutCtx); err != nil {
		t.Fatalf("Shutdown failed: %v", err)
	}

	persistedJob, err := st.GetComputeJob(context.Background(), job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if persistedJob.Status != domain.ComputeJobNeedsReconcile {
		t.Fatalf("expected needs_reconcile on shutdown cancel, got %s", persistedJob.Status)
	}
	persistedDep, err := st.GetComputeDeployment(context.Background(), dep.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if persistedDep.LifecycleState != domain.ComputeStateDeploying || persistedDep.LastError == "" {
		t.Fatalf("expected deploying with last_error after shutdown, got %+v", persistedDep)
	}

	// Starting a brand-new deploy after shutdown is cleanly rejected without leaving a running job.
	dep2, err := st.CreateComputeDeployment(context.Background(), actor, domain.ComputeDeployment{
		Slug: "after-shutdown", ConnectionID: conn.ID, ArtifactID: art.ID,
		Driver: domain.ComputeDriverFake, AppName: "rm-after-shutdown",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.StartDeploy(context.Background(), actor, dep2.ID, "after-shutdown-1"); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled after shutdown, got %v", err)
	}
	dep2After, _ := st.GetComputeDeployment(context.Background(), dep2.ID, false)
	if dep2After.LifecycleState != domain.ComputeStateDraft {
		t.Fatalf("expected draft restored after rejected post-shutdown deploy, got %s", dep2After.LifecycleState)
	}
}

func TestStartDrainAndStopFencesImmediatelyAndSurvivesCallerCancel(t *testing.T) {
	st, svc, fake, pub := publishedFake(t)
	drv := newBlockingAsyncDriver("", "")
	drv.FakeDriver = fake
	svc.registry.Register(drv)
	t.Cleanup(svc.Close)

	actor := domain.Actor{UserID: "usr_admin", IP: "127.0.0.1"}
	reqCtx, cancelReq := context.WithCancel(context.Background())

	job, dep, err := svc.StartDrainAndStop(reqCtx, actor, pub.Deployment.ID, "async-stop-1")
	if err != nil {
		t.Fatalf("StartDrainAndStop failed: %v", err)
	}
	if job.Status != domain.ComputeJobRunning || dep.LifecycleState != domain.ComputeStateDraining {
		t.Fatalf("expected running/draining immediately, got job=%s dep=%s", job.Status, dep.LifecycleState)
	}
	route, err := st.GetRoute(context.Background(), pub.Route.ID)
	if err != nil || route.DrainState != domain.RouteDrainDraining {
		t.Fatalf("expected transactional drain fence active before 202 return, got route=%+v err=%v", route, err)
	}

	select {
	case <-drv.stopStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("background stop did not start")
	}

	cancelReq()
	time.Sleep(25 * time.Millisecond)
	close(drv.stopRelease)

	deadline := time.Now().Add(3 * time.Second)
	for {
		curJob, err := st.GetComputeJob(context.Background(), job.ID)
		if err != nil {
			t.Fatal(err)
		}
		if curJob.Status == domain.ComputeJobSucceeded {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for async drain-stop; status=%s err=%s", curJob.Status, curJob.ErrorMessage)
		}
		time.Sleep(15 * time.Millisecond)
	}

	finalDep, err := st.GetComputeDeployment(context.Background(), pub.Deployment.ID, false)
	if err != nil || finalDep.LifecycleState != domain.ComputeStateStopped {
		t.Fatalf("expected stopped deployment, got %+v err=%v", finalDep, err)
	}
}
