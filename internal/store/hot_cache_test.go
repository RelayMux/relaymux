package store

import (
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"modernc.org/sqlite"
)

func TestM10TaskLaneParity(t *testing.T) {
	exercise := func(t *testing.T, s *Store) {
		ctx := t.Context()
		user, err := s.CreateUser(ctx, domain.User{Email: "lanes@example.test", PasswordHash: "fixture", Role: domain.RoleUser, Status: "active"})
		if err != nil {
			t.Fatal(err)
		}
		key, err := s.CreateAPIKey(ctx, domain.APIKey{UserID: user.ID, KeyPrefix: "fixture", KeyHash: "fixture"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.AdjustUserBalance(ctx, user.ID, 5000, "topup", "fixture", "lanes"); err != nil {
			t.Fatal(err)
		}
		provider, err := s.CreateProvider(ctx, domain.Provider{Name: "lanes", BaseURL: "https://example.test", ProtocolType: domain.ProtocolOpenAIChat, Enabled: true})
		if err != nil {
			t.Fatal(err)
		}
		model, err := s.UpsertModel(ctx, domain.Model{ID: "lanes", Modality: domain.ModalityVideo, Enabled: true})
		if err != nil {
			t.Fatal(err)
		}
		route, err := s.CreateRoute(ctx, domain.ModelRoute{ModelID: model.ID, ProviderID: provider.ID, UpstreamModel: "lanes", Enabled: true})
		if err != nil {
			t.Fatal(err)
		}
		now := time.Now().UTC()
		create := func(id string) domain.AsyncTask {
			t.Helper()
			task, _, err := s.AdmitAsyncTask(ctx, AdmitTaskRequest{
				Task: domain.AsyncTask{UserID: user.ID, APIKeyID: key.ID, ModelID: model.ID, ProviderID: provider.ID, RouteID: route.ID,
					Modality: domain.ModalityVideo, Endpoint: "/v1/videos", TimeoutAt: now.Add(time.Minute)},
				Hold: HoldRequest{RequestID: id, UserID: user.ID, APIKeyID: key.ID, ModelID: model.ID, HoldMicro: 100, ForceWallet: true, Now: now},
			})
			if err != nil {
				t.Fatal(err)
			}
			return task
		}
		queued, polling := create("queued"), create("polling")
		if ok, err := s.TransitionTaskSubmitting(ctx, polling.ID, now.Add(time.Minute)); err != nil || !ok {
			t.Fatalf("submit transition: %v", err)
		}
		if ok, err := s.TransitionTaskInProgress(ctx, polling.ID, "fixture", now); err != nil || !ok {
			t.Fatalf("poll transition: %v", err)
		}
		for lane, want := range map[bool]string{true: queued.ID, false: polling.ID} {
			got, err := s.LeaseTaskLane(ctx, now, 30*time.Second, 10, lane)
			if err != nil || len(got) != 1 || got[0].ID != want || got[0].LeaseUntil == nil {
				t.Fatalf("queued lane %v: %+v %v", lane, got, err)
			}
			if got, err := s.LeaseTaskLane(ctx, now, 30*time.Second, 10, lane); err != nil || len(got) != 0 {
				t.Fatalf("queued lane %v leased twice: %+v %v", lane, got, err)
			}
		}
	}
	t.Run("sqlite", func(t *testing.T) { exercise(t, upgradeCommerce(t, DriverSQLite, ":memory:")) })
	if dsn := os.Getenv("RELAYMUX_TEST_POSTGRES_DSN"); dsn != "" {
		t.Run("postgres", func(t *testing.T) { exercise(t, upgradeCommerce(t, DriverPostgres, dsn)) })
	}
}

func TestM10HotConfigCoverageAndInvalidation(t *testing.T) {
	ctx := t.Context()
	s, err := Open(ctx, Config{Driver: DriverSQLite, DSN: ":memory:", SecretKey: "m10-hot-fixture"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	actor := domain.Actor{UserID: "test"}
	model, err := s.UpsertModel(ctx, domain.Model{ID: "m10-fixture", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	proxy, err := s.CreateProxy(ctx, domain.EgressProxy{Name: "proxy", Protocol: "http", Host: "proxy.example.test", Port: 8080, Password: "proxy-fixture", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	provider, err := s.CreateProvider(ctx, domain.Provider{Name: "provider", BaseURL: "https://provider.example.test",
		ProtocolType: domain.ProtocolOpenAIChat, APIKey: "provider-fixture", ProxyID: &proxy.ID,
		ExtraHeaders: map[string]string{"X-Custom": "original"}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	route, err := s.CreateRoute(ctx, domain.ModelRoute{ModelID: model.ID, ProviderID: provider.ID, UpstreamModel: "test", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	commerce, err := s.SaveCommerceSettings(ctx, actor, domain.CommerceSettings{BaseCurrency: domain.USD})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	fx, err := s.RecordFX(ctx, actor, domain.FXQuote{RatePPM: 7_000_000, Source: "fixture", QuotedAt: now, FetchedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	gr := domain.DefaultGuardrailsSettings()
	gr.ExternalAPIKey, gr.ExternalURL, gr.ExemptModels = "moderator-fixture", "https://guard.example.test", []string{"original"}
	if _, err := s.SaveGuardrailsSettingsWithSecret(ctx, actor, gr, false); err != nil {
		t.Fatal(err)
	}
	template := domain.GuardrailRule{Kind: "keyword", Name: "first", Pattern: "first", Scope: "both", Action: "enforce", Enabled: true}
	rule, err := s.CreateGuardrailRule(ctx, actor, template)
	if err != nil {
		t.Fatal(err)
	}

	var selects atomic.Int64
	conn, err := s.SQLDB().Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	err = conn.Raw(func(raw any) error {
		return raw.(sqlite.AuthorizerRegisterer).RegisterAuthorizer(func(action sqlite.AuthorizerActionCode, _, _, _, _ string) sqlite.AuthorizerReturnCode {
			if action == sqlite.AuthSelect {
				selects.Add(1)
			}
			return sqlite.AuthorizerOK
		})
	})
	_ = conn.Close()
	if err != nil {
		t.Fatal(err)
	}
	for name, read := range map[string]func() error{
		"model":      func() error { _, e := s.GetModel(ctx, model.ID); return e },
		"routes":     func() error { _, e := s.ListRoutesForModel(ctx, model.ID, true); return e },
		"provider":   func() error { _, e := s.GetProvider(ctx, provider.ID, true); return e },
		"proxy":      func() error { _, e := s.GetProxy(ctx, proxy.ID, true); return e },
		"commerce":   func() error { _, e := s.CommerceSettings(ctx); return e },
		"fx":         func() error { _, e := s.LatestFX(ctx); return e },
		"guardrails": func() error { _, e := s.GuardrailsSettingsWithSecret(ctx, true); return e },
		"rules":      func() error { _, e := s.ListGuardrailRules(ctx, true); return e },
	} {
		if err := read(); err != nil {
			t.Fatalf("%s warmup: %v", name, err)
		}
		before := selects.Load()
		if err := read(); err != nil || selects.Load() != before {
			t.Errorf("%s reread hit storage: %v", name, err)
		}
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 20 {
				rows, err := s.ListRoutesForModel(ctx, model.ID, true)
				if err != nil || len(rows) != 1 || rows[0].Provider.ExtraHeaders["X-Custom"] != "original" ||
					rows[0].Provider.APIKey != "provider-fixture" || *rows[0].Provider.ProxyID != proxy.ID {
					t.Errorf("route snapshots shared writable data: %+v %v", rows, err)
					return
				}
				rows[0].Provider.ExtraHeaders["X-Custom"] = "caller mutation"
				*rows[0].Provider.ProxyID = "caller mutation"
				rows[0].Route.Enabled = false
			}
		})
	}
	wg.Wait()
	cfg, err := s.GuardrailsSettingsWithSecret(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ExemptModels[0] = "mutated"
	list, err := s.ListGuardrailRules(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	list[0].Pattern = "mutated"
	if clean, _ := s.GuardrailsSettingsWithSecret(ctx, false); clean.ExternalAPIKey != "" || clean.ExemptModels[0] != "original" {
		t.Fatal("redacted guardrails cache retained plaintext or shared the exemption slice")
	}
	if clean, _ := s.ListGuardrailRules(ctx, true); clean[0].Pattern != "first" {
		t.Fatal("caller modified the cached keyword list")
	}
	if clean, _ := s.GetProvider(ctx, provider.ID, false); clean.APIKey != "" || !clean.HasAPIKey {
		t.Fatal("provider cache crossed the secret visibility boundary")
	}
	if clean, _ := s.GetProxy(ctx, proxy.ID, false); clean.Password != "" || !clean.HasPassword {
		t.Fatal("proxy cache crossed the secret visibility boundary")
	}
	if clean, _ := s.ListRoutesForModel(ctx, model.ID, false); clean[0].Provider.APIKey != "" {
		t.Fatal("route join cache crossed the secret visibility boundary")
	}

	if err := s.RecordProviderHealth(ctx, provider.ID, "circuit_open", "fixture", &now); err != nil {
		t.Fatal(err)
	}
	rows, err := s.ListRoutesForModel(ctx, model.ID, true)
	if err != nil || rows[0].Provider.HealthStatus != "circuit_open" {
		t.Fatalf("provider health left join stale: %+v %v", rows, err)
	}
	if err := s.ResetProviderCircuit(ctx, provider.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateProviderPricingSync(ctx, provider.ID, `{"fixture":true}`); err != nil {
		t.Fatal(err)
	}
	if current, err := s.GetProvider(ctx, provider.ID, true); err != nil || current.CircuitOpenUntil != nil || current.PricingSyncJSON != `{"fixture":true}` {
		t.Fatalf("provider reset/pricing metadata stale: %+v %v", current, err)
	}
	if _, err := s.ApplySyncedRoutes(ctx, actor, provider.ID, []RouteCostPatch{{RouteID: route.ID, CostRevision: route.CostRevision, CostSpecJSON: `{"test":1}`}}, ""); err != nil {
		t.Fatal(err)
	}
	rows, err = s.ListRoutesForModel(ctx, model.ID, true)
	if err != nil || rows[0].Route.CostSpecJSON != `{"test":1}` {
		t.Fatalf("price sync left route stale: %+v %v", rows, err)
	}
	if _, err := s.BeginRouteDrain(ctx, actor, route.ID); err != nil {
		t.Fatal(err)
	}
	rows, err = s.ListRoutesForModel(ctx, model.ID, true)
	if err != nil || rows[0].Route.Enabled || rows[0].Route.DrainState != domain.RouteDrainDraining {
		t.Fatalf("drain left route stale: %+v %v", rows, err)
	}
	if err := s.CompleteRouteDrain(ctx, actor, route.ID); err != nil {
		t.Fatal(err)
	}
	rows, err = s.ListRoutesForModel(ctx, model.ID, false)
	if err != nil || rows[0].Route.DrainState != domain.RouteDrainDrained {
		t.Fatalf("completed drain left route stale: %+v %v", rows, err)
	}

	next := 500
	floor := int64(250)
	if _, err := s.SaveSettingsAtomic(ctx, actor, domain.SettingsAtomicPatch{
		Commerce:   &domain.CommerceSettingsPatch{Revision: &commerce.Revision, MarginFloorBPS: &floor},
		Guardrails: &domain.GuardrailsSettingsPatch{CacheTTLSec: &next},
	}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.CommerceSettings(ctx); got.MarginFloorBPS != floor {
		t.Fatal("atomic commerce update stale")
	}
	if got, _ := s.GuardrailsSettingsWithSecret(ctx, true); got.CacheTTLSec != next {
		t.Fatal("atomic guardrails update stale")
	}
	fx.RatePPM, fx.QuotedAt, fx.FetchedAt = 7_100_000, now.Add(time.Second), now.Add(time.Second)
	if _, err := s.RecordFX(ctx, actor, fx); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.LatestFX(ctx); got.RatePPM != fx.RatePPM {
		t.Fatal("FX settlement input stale")
	}
	if err := s.DeleteGuardrailRule(ctx, actor, rule.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.ListGuardrailRules(ctx, true); len(got) != 0 {
		t.Fatal("deleted keyword remained in hot config")
	}
}

func TestM10SensitivityAndConcurrentInvalidation(t *testing.T) {
	ctx := t.Context()
	s, err := Open(ctx, Config{Driver: DriverSQLite, DSN: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	actor := domain.Actor{UserID: "test"}
	u, err := s.CreateUser(ctx, domain.User{Email: "hot-financial@example.test", PasswordHash: "fixture", Role: domain.RoleUser, Status: "active"})
	if err != nil {
		t.Fatal(err)
	}
	key, err := s.CreateAPIKey(ctx, domain.APIKey{UserID: u.ID, KeyPrefix: "fixture", KeyHash: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AdjustUserBalance(ctx, u.ID, 1000, "topup", "test", "m10-balance"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.HoldBalance(ctx, HoldRequest{RequestID: "m10-hold", UserID: u.ID, APIKeyID: key.ID, HoldMicro: 100, ForceWallet: true}); err != nil {
		t.Fatal(err)
	}
	if hold, err := s.GetHold(ctx, "m10-hold"); err != nil || hold.Status != "held" {
		t.Fatalf("hold: %+v %v", hold, err)
	}
	if held, err := s.GetUserByID(ctx, u.ID); err != nil || held.HeldMicro != 100 {
		t.Fatalf("reservation not visible: %+v %v", held, err)
	}
	if _, err := s.ReleaseHold(ctx, "m10-hold", "test"); err != nil {
		t.Fatal(err)
	}
	if got, err := s.GetHold(ctx, "m10-hold"); err != nil || got.Status != "released" {
		t.Fatalf("release not visible: %+v %v", got, err)
	}
	if err := s.RevokeAPIKey(ctx, key.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := s.GetAPIKeyByHash(ctx, key.KeyHash); err != nil || got.Status != domain.APIKeyStatusRevoked {
		t.Fatalf("revocation not visible: %+v %v", got, err)
	}
	if _, _, err := s.SetUserStatus(ctx, actor, u.ID, "disabled"); err != nil {
		t.Fatal(err)
	}
	if got, err := s.GetUserByID(ctx, u.ID); err != nil || got.Status != "disabled" || got.HeldMicro != 0 || got.BalanceMicro != 1000 {
		t.Fatalf("stale account or wallet data: %+v %v", got, err)
	}

	started, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		_, _ = readHotConfig(ctx, s.hot, hotModel, hotKey{id: "race"}, nil, func() (string, error) {
			close(started)
			<-release
			return "old", nil
		})
	}()
	<-started
	s.invalidateHot(hotModel)
	close(release)
	<-done
	got, err := readHotConfig(ctx, s.hot, hotModel, hotKey{id: "race"}, nil, func() (string, error) { return "new", nil })
	if err != nil || got != "new" {
		t.Fatal("in-flight read repopulated invalidated config")
	}
	if got, err := s.GetModel(ctx, "missing"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unexpected missing model: %+v %v", got, err)
	}
}

func TestM10HotConfigRepeatedReads(t *testing.T) {
	ctx := t.Context()
	s, err := Open(ctx, Config{Driver: DriverSQLite, DSN: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	m, err := s.UpsertModel(ctx, domain.Model{ID: "hot-model", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	var reads atomic.Int64
	conn, err := s.SQLDB().Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	err = conn.Raw(func(raw any) error {
		return raw.(sqlite.AuthorizerRegisterer).RegisterAuthorizer(func(action sqlite.AuthorizerActionCode, _, _, _, _ string) sqlite.AuthorizerReturnCode {
			if action == sqlite.AuthSelect {
				reads.Add(1)
			}
			return sqlite.AuthorizerOK
		})
	})
	_ = conn.Close()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetModel(ctx, m.ID); err != nil {
		t.Fatal(err)
	}
	before := reads.Load()
	for range 20 {
		if _, err := s.GetModel(ctx, m.ID); err != nil {
			t.Fatal(err)
		}
	}
	if got := reads.Load() - before; got != 0 {
		t.Errorf("20 repeated model reads used %d SELECTs", got)
	}
	m.DisplayName = "Updated"
	if _, err := s.UpsertModel(ctx, m); err != nil {
		t.Fatal(err)
	}
	if got, err := s.GetModel(ctx, m.ID); err != nil || got.DisplayName != m.DisplayName {
		t.Fatalf("model remained stale after mutation: %+v %v", got, err)
	}
}
