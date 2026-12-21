package compute

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

func publishedFake(t *testing.T) (*store.Store, *Service, *FakeDriver, PublishResult) {
	t.Helper()
	ctx := t.Context()
	actor := domain.Actor{UserID: "test"}
	fake := NewFakeDriver("", "")
	st, _, svc, conn, art := setupComputeTestEnv(t, fake)
	dep, err := st.CreateComputeDeployment(ctx, actor, domain.ComputeDeployment{Slug: "old", ConnectionID: conn.ID, ArtifactID: art.ID, Driver: fake.Type(), AppName: "old"})
	if err != nil {
		t.Fatal(err)
	}
	_, dep, err = svc.Deploy(ctx, actor, dep.ID, "initial")
	if err != nil {
		t.Fatal(err)
	}
	dep.HealthStatus = "healthy"
	dep.LifecycleState = domain.ComputeStateHealthy
	if _, err = st.UpdateComputeDeployment(ctx, actor, "test", dep); err != nil {
		t.Fatal(err)
	}
	pub, err := svc.Publish(ctx, actor, dep.ID, PublishRequest{ModelID: "music", FixedMicro: 1000, CostSpecJSON: `{"v":1,"currency":"USD","items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":200}]}]}`})
	if err != nil {
		t.Fatal(err)
	}
	return st, svc, fake, pub
}

func seedActive(t *testing.T, st *store.Store, p PublishResult) {
	t.Helper()
	_, err := st.SQLDB().Exec(`
 INSERT INTO users(id,email,password_hash) VALUES('u','test@example.invalid','fixture');
 INSERT INTO api_keys(id,user_id,key_prefix,key_hash) VALUES('k','u','fixture','fixture');
 INSERT INTO holds(request_id,user_id,api_key_id,model_id,hold_micro) VALUES('q','u','k','music',0);
 INSERT INTO async_tasks(id,request_id,user_id,api_key_id,model_id,provider_id,route_id,plugin_id,modality,status,timeout_at,created_at,updated_at)
 VALUES('task','q','u','k','music',?,?,'fixture','audio','in_progress',?,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`, p.Provider.ID, p.Route.ID, time.Now().UTC().Add(2*time.Minute).Format(time.RFC3339Nano))
	if err != nil {
		t.Fatal(err)
	}
}

func TestDrainDeadlineDoesNotStopActiveRevision(t *testing.T) {
	st, svc, fake, p := publishedFake(t)
	seedActive(t, st, p)
	svc.drainMaxWait, svc.drainPoll = 10*time.Millisecond, time.Millisecond
	if os.Getenv("RELAYMUX_TEST_DEFAULT_DRAIN") == "1" {
		svc.drainMaxWait, svc.drainPoll = defaultDrainMaxWait, defaultDrainPoll
	}
	start := time.Now()
	job, dep, err := svc.DrainAndStop(t.Context(), domain.Actor{UserID: "test"}, p.Deployment.ID, "deadline")
	n, countErr := st.CountActiveRouteTasks(t.Context(), p.Route.ID)
	route, readErr := st.GetRoute(t.Context(), p.Route.ID)
	if countErr != nil || readErr != nil || n != 1 || err == nil || fake.StopCalls != 0 || dep.LifecycleState != domain.ComputeStateDraining || job.Status == domain.ComputeJobSucceeded || route.DrainState != domain.RouteDrainDraining {
		t.Fatalf("elapsed=%v active=%d Stop=%d deployment=%s job=%s route=%s error=%v", time.Since(start), n, fake.StopCalls, dep.LifecycleState, job.Status, route.DrainState, errors.Join(countErr, readErr, err))
	}
}

type negativeStop struct{ *FakeDriver }

func (d negativeStop) Stop(context.Context, DriverContext, domain.ComputeDeployment) (StopResult, error) {
	return StopResult{}, nil
}

func TestStopMustBeConfirmed(t *testing.T) {
	_, svc, fake, p := publishedFake(t)
	svc.registry.Register(negativeStop{fake})
	job, dep, err := svc.DrainAndStop(t.Context(), domain.Actor{UserID: "test"}, p.Deployment.ID, "unknown")
	if !errors.Is(err, ErrUncertainOutcome) || job.Status != domain.ComputeJobNeedsReconcile || dep.LifecycleState == domain.ComputeStateStopped {
		t.Fatalf("job=%s state=%s err=%v", job.Status, dep.LifecycleState, err)
	}
	_, _, err = svc.DrainAndStop(t.Context(), domain.Actor{UserID: "test"}, p.Deployment.ID, "blind")
	if !errors.Is(err, domain.ErrReconcileRequired) {
		t.Fatalf("blind retry: %v", err)
	}
}

func TestDrainStorageFaultBlocksStop(t *testing.T) {
	st, svc, fake, p := publishedFake(t)
	_, err := st.SQLDB().Exec(`CREATE TRIGGER fail_drain BEFORE UPDATE ON model_routes WHEN NEW.drain_state='drained' BEGIN SELECT RAISE(ABORT,'fault'); END`)
	if err != nil {
		t.Fatal(err)
	}
	job, dep, err := svc.DrainAndStop(t.Context(), domain.Actor{UserID: "test"}, p.Deployment.ID, "fault")
	if err == nil || fake.StopCalls != 0 || dep.LifecycleState == domain.ComputeStateStopped || job.Status == domain.ComputeJobSucceeded {
		t.Fatalf("Stop=%d job=%s state=%s err=%v", fake.StopCalls, job.Status, dep.LifecycleState, err)
	}
}

func TestM9ActiveCountFailureBlocksStop(t *testing.T) {
	st, svc, fake, p := publishedFake(t)
	seedActive(t, st, p)
	svc.drainPoll = time.Millisecond
	injected := false
	svc.nowFn = func() time.Time {
		// Only remove the table once the initial count succeeded, exercising the poll error path.
		if !injected {
			route, err := st.GetRoute(t.Context(), p.Route.ID)
			if err != nil {
				t.Fatal(err)
			}
			if route.DrainState == domain.RouteDrainDraining {
				if _, err = st.SQLDB().Exec("ALTER TABLE async_tasks RENAME TO unavailable"); err != nil {
					t.Fatal(err)
				}
				injected = true
			}
		}
		return time.Now().UTC()
	}
	j, d, err := svc.DrainAndStop(t.Context(), domain.Actor{UserID: "test"}, p.Deployment.ID, "query")
	if !injected || err == nil || fake.StopCalls != 0 || d.LifecycleState != domain.ComputeStateDraining || j.Status != domain.ComputeJobFailed {
		t.Fatal("drain query error ignored", err)
	}
}

type acknowledgedOnly struct{ *FakeDriver }

func (d acknowledgedOnly) Stop(context.Context, DriverContext, domain.ComputeDeployment) (StopResult, error) {
	return StopResult{Stopped: true}, nil
}

type stoppingDriver struct {
	*FakeDriver
	observations int
}

func (d *stoppingDriver) Observe(context.Context, DriverContext, domain.ComputeDeployment) (ObserveResult, error) {
	d.observations++
	switch d.observations {
	case 1:
		return ObserveResult{}, errors.New("temporary observation failure")
	case 2:
		return ObserveResult{State: RemoteStateUnknown}, nil
	case 3:
		return ObserveResult{State: RemoteStateRunning}, nil
	default:
		return ObserveResult{State: RemoteStateStopped}, nil
	}
}

func TestDrainConfirmsStopAfterTransientObservations(t *testing.T) {
	st, svc, fake, p := publishedFake(t)
	driver := &stoppingDriver{FakeDriver: fake}
	svc.registry.Register(driver)
	WithStopConfirmationTiming(time.Second, time.Millisecond)(svc)
	j, d, err := svc.DrainAndStop(t.Context(), domain.Actor{UserID: "test"}, p.Deployment.ID, "transitional")
	if err != nil || j.Status != domain.ComputeJobSucceeded || d.LifecycleState != domain.ComputeStateStopped {
		t.Fatalf("job=%s state=%s observations=%d err=%v", j.Status, d.LifecycleState, driver.observations, err)
	}
	persisted, err := st.GetComputeDeployment(t.Context(), p.Deployment.ID, false)
	if err != nil || persisted.LifecycleState != domain.ComputeStateStopped || fake.StopCalls != 1 || driver.observations != 4 {
		t.Fatalf("persisted=%s stops=%d observations=%d err=%v", persisted.LifecycleState, fake.StopCalls, driver.observations, err)
	}
}

func TestM9StopAcknowledgementNeedsObservation(t *testing.T) {
	st, svc, fake, p := publishedFake(t)
	svc.registry.Register(acknowledgedOnly{fake})
	WithStopConfirmationTiming(30*time.Millisecond, time.Millisecond)(svc)
	j, d, err := svc.DrainAndStop(t.Context(), domain.Actor{UserID: "test"}, p.Deployment.ID, "ack")
	if !errors.Is(err, ErrUncertainOutcome) || j.Status != domain.ComputeJobNeedsReconcile || d.LifecycleState == domain.ComputeStateStopped {
		t.Fatalf("running app treated as stopped: %s %v", j.Status, err)
	}
	persisted, err := st.GetComputeJob(t.Context(), j.ID)
	if err != nil || persisted.Status != domain.ComputeJobNeedsReconcile {
		t.Fatalf("persisted job=%s err=%v", persisted.Status, err)
	}
}
