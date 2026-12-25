package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/acp"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestSourceQuotaCacheCoalescingExpiryAndIsolation(t *testing.T) {
	cache := newSourceQuotaCache()
	defer cache.Close()

	var mu sync.Mutex
	now := time.Date(2026, 12, 18, 1, 0, 0, 0, time.UTC)
	cache.now = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		mu.Lock()
		now = now.Add(d)
		mu.Unlock()
	}

	var identity atomic.Value
	identity.Store("acct-a")
	started := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32

	fetch := func(ctx context.Context) (*api.ModelSourceQuota, error) {
		n := calls.Add(1)
		if n == 1 {
			close(started)
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return &api.ModelSourceQuota{
			Source:     "antigravity",
			ObservedAt: cache.now().UTC().Format(time.RFC3339),
			Groups: []api.QuotaGroup{{
				Name: "Gemini Models",
				Windows: []api.QuotaWindow{{
					ID:               "gemini-5h",
					Window:           "5h",
					WindowMinutes:    300,
					RemainingPercent: 80 - int(n),
					ResetAt:          "2026-12-18T01:01:00Z", // 1 minute ahead (< 2m TTL)
				}},
			}},
		}, nil
	}

	// 8 concurrent callers coalesce into a single fetch.
	results := make([]*api.ModelSourceQuota, 8)
	var wg sync.WaitGroup
	for i := range results {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx] = cache.Read(t.Context(), "antigravity", func() string { return identity.Load().(string) }, time.Second, time.Second, false, fetch)
		}(i)
	}
	<-started
	close(release)
	wg.Wait()

	if calls.Load() != 1 {
		t.Fatalf("concurrent reads were not coalesced: calls=%d", calls.Load())
	}
	for i, got := range results {
		if got == nil || len(got.Groups) != 1 || got.Groups[0].Windows[0].RemainingPercent != 79 {
			t.Fatalf("caller %d got unexpected quota: %+v", i, got)
		}
	}

	// Within TTL & before resetAt, cache hit avoids another fetch.
	advance(30 * time.Second)
	cached := cache.Read(t.Context(), "antigravity", func() string { return identity.Load().(string) }, time.Second, time.Second, false, fetch)
	if calls.Load() != 1 || cached == nil || cached.Groups[0].Windows[0].RemainingPercent != 79 {
		t.Fatalf("expected cache hit, calls=%d got=%+v", calls.Load(), cached)
	}

	// Mutating returned copy must not corrupt cached data.
	cached.Groups[0].Windows[0].RemainingPercent = 1
	again := cache.Read(t.Context(), "antigravity", func() string { return identity.Load().(string) }, time.Second, time.Second, false, fetch)
	if again == nil || again.Groups[0].Windows[0].RemainingPercent != 79 {
		t.Fatalf("cache was mutated by caller: %+v", again)
	}

	// Advancing past resetAt expires the snapshot even before 2m TTL; failed refetch must not return stale data.
	advance(31 * time.Second) // now = 01:01:01Z > resetAt 01:01:00Z
	stale := cache.Read(t.Context(), "antigravity", func() string { return identity.Load().(string) }, time.Second, time.Second, false, func(context.Context) (*api.ModelSourceQuota, error) {
		return nil, errors.New("cli failed")
	})
	if stale != nil {
		t.Fatalf("stale/expired quota was misreported after failed refresh: %+v", stale)
	}

	// Negative error cache avoids hammering the failing CLI within negTTL.
	var retryCalls atomic.Int32
	_ = cache.Read(t.Context(), "antigravity", func() string { return identity.Load().(string) }, time.Second, time.Second, false, func(context.Context) (*api.ModelSourceQuota, error) {
		retryCalls.Add(1)
		return nil, errors.New("still failing")
	})
	if retryCalls.Load() != 0 {
		t.Fatalf("negative backoff did not suppress immediate retry: calls=%d", retryCalls.Load())
	}

	// Switching account identity bypasses old cache immediately and isolates scopes.
	identity.Store("acct-b")
	acctB := cache.Read(t.Context(), "antigravity", func() string { return identity.Load().(string) }, time.Second, time.Second, false, func(context.Context) (*api.ModelSourceQuota, error) {
		return &api.ModelSourceQuota{
			Source:     "antigravity",
			ObservedAt: cache.now().UTC().Format(time.RFC3339),
			Groups: []api.QuotaGroup{{
				Name:    "Gemini Models",
				Windows: []api.QuotaWindow{{Window: "5h", WindowMinutes: 300, RemainingPercent: 55}},
			}},
		}, nil
	})
	if acctB == nil || acctB.Groups[0].Windows[0].RemainingPercent != 55 {
		t.Fatalf("account B did not get fresh quota: %+v", acctB)
	}

	// Mid-flight identity change discards the in-flight response so account B cannot leak into account C.
	midStarted := make(chan struct{})
	midRelease := make(chan struct{})
	identity.Store("acct-c")
	midDone := make(chan *api.ModelSourceQuota, 1)
	go func() {
		midDone <- cache.Read(t.Context(), "antigravity", func() string { return identity.Load().(string) }, time.Second, time.Second, true, func(ctx context.Context) (*api.ModelSourceQuota, error) {
			close(midStarted)
			<-midRelease
			return &api.ModelSourceQuota{
				Source:     "antigravity",
				ObservedAt: cache.now().UTC().Format(time.RFC3339),
				Groups: []api.QuotaGroup{{
					Name:    "Gemini Models",
					Windows: []api.QuotaWindow{{Window: "5h", WindowMinutes: 300, RemainingPercent: 99}},
				}},
			}, nil
		})
	}()
	<-midStarted
	identity.Store("acct-d")
	close(midRelease)
	if leaked := <-midDone; leaked != nil {
		t.Fatalf("mid-flight account switch leaked previous account quota: %+v", leaked)
	}
}

func TestModelsListIncludesStructuredQuotaAndDoesNotBlockOrBreakSelection(t *testing.T) {
	a, _ := fixtureApp(t, newTestEngine(), Host{})
	defer a.Close()

	var codexQuotaCalls, agyQuotaCalls atomic.Int32
	// Resident restoration reads the adapter map concurrently after Start.
	// Install the adapter once and switch only the simulated provider state.
	var codexAccountType atomic.Value
	codexAccountType.Store("chatgpt")
	var codexQuotaFailure atomic.Bool
	codexAdapter := a.setup.catalogAdapters["codex"]
	codexAdapter.inspect = func(context.Context, api.RuntimeSettings) (api.SetupState, error) {
		m := api.ModelOption{Model: "gpt-5.4", Name: "GPT-5.4", Default: true}
		return api.SetupState{State: "ready", AccountType: codexAccountType.Load().(string), Models: []api.SetupChoice{{Value: m.Model, Label: m.Name, Parameters: &m}}}, nil
	}
	codexAdapter.quotaIdentity = func(api.RuntimeSettings) string { return "codex-acct-1:" + codexAccountType.Load().(string) }
	codexAdapter.quota = func(context.Context, api.RuntimeSettings) (*api.ModelSourceQuota, error) {
		codexQuotaCalls.Add(1)
		if codexQuotaFailure.Load() {
			return nil, errors.New("quota endpoint exploded")
		}
		return &api.ModelSourceQuota{
			Source:     "codex",
			Credits:    &api.QuotaCredits{Balance: "0"},
			ObservedAt: time.Now().UTC().Format(time.RFC3339),
			Groups: []api.QuotaGroup{{
				ID:   "codex",
				Name: "Codex",
				Windows: []api.QuotaWindow{
					{ID: "codex:primary", Window: "5h", WindowMinutes: 300, RemainingPercent: 84, ResetAt: time.Now().Add(3 * time.Hour).UTC().Format(time.RFC3339)},
					{ID: "codex:secondary", Window: "weekly", WindowMinutes: 10080, RemainingPercent: 61, ResetAt: time.Now().Add(48 * time.Hour).UTC().Format(time.RFC3339)},
				},
			}},
		}, nil
	}
	a.setup.catalogAdapters["codex"] = codexAdapter

	caelisAdapter := a.setup.catalogAdapters["caelis"]
	caelisAdapter.inspect = func(context.Context, api.RuntimeSettings) (api.SetupState, error) {
		m := api.ModelOption{Model: "caelis-m", Name: "Caelis M"}
		return api.SetupState{State: "ready", Models: []api.SetupChoice{{Value: m.Model, Label: m.Name, Parameters: &m}}}, nil
	}
	a.setup.catalogAdapters["caelis"] = caelisAdapter

	// Antigravity: slow hung quota must NOT block models list beyond listQuotaBudget, nor break profiles/selection.
	configureCatalogFixture(t, a, acp.Antigravity, "gemini-4-neon", nil)
	agyAdapter := a.setup.catalogAdapters[acp.Antigravity]
	agyQuotaBlock := make(chan struct{})
	defer close(agyQuotaBlock)
	var agyShouldHang atomic.Bool
	agyShouldHang.Store(true)
	agyAdapter.quotaTimeout = 2 * time.Second
	agyAdapter.quotaIdentity = func(api.RuntimeSettings) string { return "agy-acct-1" }
	agyAdapter.quota = func(ctx context.Context, _ api.RuntimeSettings) (*api.ModelSourceQuota, error) {
		agyQuotaCalls.Add(1)
		if agyShouldHang.Load() {
			select {
			case <-agyQuotaBlock:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return &api.ModelSourceQuota{
			Source:     acp.Antigravity,
			ObservedAt: time.Now().UTC().Format(time.RFC3339),
			Groups: []api.QuotaGroup{
				{
					Name: "Gemini Models",
					Windows: []api.QuotaWindow{
						{ID: "gemini-5h", Window: "5h", WindowMinutes: 300, RemainingPercent: 99, ResetAt: time.Now().Add(4 * time.Hour).UTC().Format(time.RFC3339)},
						{ID: "gemini-weekly", Window: "weekly", WindowMinutes: 10080, RemainingPercent: 66, ResetAt: time.Now().Add(48 * time.Hour).UTC().Format(time.RFC3339)},
					},
				},
				{
					Name: "Claude and GPT models",
					Windows: []api.QuotaWindow{
						{ID: "3p-5h", Window: "5h", WindowMinutes: 300, RemainingPercent: 100},
						{ID: "3p-weekly", Window: "weekly", WindowMinutes: 10080, RemainingPercent: 100},
					},
				},
			},
		}, nil
	}
	a.setup.catalogAdapters[acp.Antigravity] = agyAdapter

	if err := a.Start(); err != nil {
		t.Fatal(err)
	}

	// Overview models list returns quickly even while Antigravity quota hangs, still includes Codex quota & all native profiles.
	started := time.Now()
	tool := a.companion.CallTool(t.Context(), "models", json.RawMessage(`{"request":{"type":"list"}}`))
	elapsed := time.Since(started)
	if tool.IsError {
		t.Fatalf("models list failed due to slow quota: %+v", tool)
	}
	if elapsed > 1*time.Second {
		t.Fatalf("models list blocked on hung quota: %v", elapsed)
	}
	raw, _ := json.Marshal(tool.StructuredContent)
	var out struct {
		OK      bool                     `json:"ok"`
		Data    []api.ModelProfile       `json:"data"`
		Sources []api.ModelProfileSource `json:"sources"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || !out.OK {
		t.Fatalf("invalid models list output: %s (%v)", raw, err)
	}
	bySource := map[string]api.ModelProfileSource{}
	for _, s := range out.Sources {
		bySource[s.Source] = s
	}
	if bySource["caelis"].Quota != nil {
		t.Fatalf("caelis unexpectedly has quota: %+v", bySource["caelis"].Quota)
	}
	if bySource["codex"].Quota == nil || bySource["codex"].Quota.Credits == nil || bySource["codex"].Quota.Credits.Balance != "0" || len(bySource["codex"].Quota.Groups) != 1 || bySource["codex"].Quota.Groups[0].Windows[0].RemainingPercent != 84 {
		t.Fatalf("codex quota missing or wrong: %+v", bySource["codex"].Quota)
	}
	if bySource["antigravity"].Quota != nil {
		t.Fatalf("hung antigravity quota should be omitted, got %+v", bySource["antigravity"].Quota)
	}

	// Unblock hung Antigravity flight, switch to healthy mode, invalidate & refresh scoped Antigravity source.
	agyShouldHang.Store(false)
	a.setup.quotas.Invalidate(acp.Antigravity)
	scoped := a.companion.CallTool(t.Context(), "models", json.RawMessage(`{"request":{"type":"list","source":"antigravity","refresh":true}}`))
	if scoped.IsError {
		t.Fatalf("scoped antigravity models list failed: %+v", scoped)
	}
	raw, _ = json.Marshal(scoped.StructuredContent)
	out.Data, out.Sources = nil, nil
	if err := json.Unmarshal(raw, &out); err != nil || len(out.Sources) != 1 || out.Sources[0].Quota == nil || len(out.Sources[0].Quota.Groups) != 1 {
		t.Fatalf("scoped antigravity quota missing: %s (%v)", raw, err)
	}
	if out.Sources[0].Quota.Groups[0].Name != "Gemini Models" || strings.Contains(string(raw), "Claude") {
		t.Fatalf("unexpected antigravity groups: %+v", out.Sources[0].Quota.Groups)
	}

	// Settings ModelSourceQuota endpoint returns cached Antigravity quota and empty (no error) for caelis / unknown.
	q, err := a.Backend.ModelSourceQuota(t.Context(), acp.Antigravity)
	if err != nil || len(q.Groups) != 1 || q.Groups[0].Windows[0].RemainingPercent != 99 {
		t.Fatalf("Backend.ModelSourceQuota(antigravity) = %+v, %v", q, err)
	}
	emptyCaelis, err := a.Backend.ModelSourceQuota(t.Context(), "caelis")
	if err != nil || len(emptyCaelis.Groups) != 0 {
		t.Fatalf("Backend.ModelSourceQuota(caelis) = %+v, %v", emptyCaelis, err)
	}
	emptyUnknown, err := a.Backend.ModelSourceQuota(t.Context(), "unknown")
	if err != nil || len(emptyUnknown.Groups) != 0 {
		t.Fatalf("Backend.ModelSourceQuota(unknown) = %+v, %v", emptyUnknown, err)
	}

	// Switching Codex to apiKey omits quota and invalidates prior ChatGPT quota without affecting model listing or selection.
	codexAccountType.Store("apiKey")
	apiKeyList := a.companion.CallTool(t.Context(), "models", json.RawMessage(`{"request":{"type":"list","source":"codex"}}`))
	if apiKeyList.IsError {
		t.Fatalf("codex apiKey models list failed: %+v", apiKeyList)
	}
	raw, _ = json.Marshal(apiKeyList.StructuredContent)
	out.Data, out.Sources = nil, nil
	if err := json.Unmarshal(raw, &out); err != nil || len(out.Data) != 1 || len(out.Sources) != 1 || out.Sources[0].Quota != nil {
		t.Fatalf("apiKey account should still list models and omit subscription quota: %s (%v)", raw, err)
	}

	// Model selection still works cleanly even if quota probe errors.
	codexQuotaFailure.Store(true)
	a.setup.quotas.Invalidate("codex")
	models, err := a.Backend.SetupModels(t.Context(), "codex")
	if err != nil || len(models) != 1 || models[0].Model != "gpt-5.4" {
		t.Fatalf("SetupModels affected by quota failure: %+v, %v", models, err)
	}
}

func TestLiveAppModelSourceQuotas(t *testing.T) {
	if os.Getenv("CAELIS_BOT_TEST_LIVE_QUOTA") != "1" {
		t.Skip("set CAELIS_BOT_TEST_LIVE_QUOTA=1 to verify live Settings and models list quota reads")
	}
	t.Setenv("CODEX_HOME", liveDirectory(t, "CAELIS_BOT_TEST_CODEX_HOME"))
	t.Setenv("GEMINI_HOME", liveDirectory(t, "CAELIS_BOT_TEST_GEMINI_HOME"))
	binary := requiredTestPath(t, "CAELIS_BOT_TEST_CODEX_BINARY")
	a, _ := fixtureApp(t, newTestEngine(), Host{})
	defer a.Close()
	for _, p := range []api.RuntimeSettings{{Runtime: "codex", CLIPath: binary}, {Runtime: acp.Antigravity, CLIPath: requiredTestPath(t, "CAELIS_BOT_TEST_AGY")}} {
		if err := a.setup.saveProfile(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.Start(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()

	idBefore := a.setup.codex.QuotaIdentity(binary)
	tCodex := time.Now()
	codexFirst, err := a.Backend.ModelSourceQuota(ctx, "codex")
	idAfter := a.setup.codex.QuotaIdentity(binary)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("live Settings ModelSourceQuota(codex): groups=%d elapsed=%v idChanged=%v", len(codexFirst.Groups), time.Since(tCodex), idBefore != idAfter)
	if idBefore != idAfter {
		t.Fatal("cold Codex ModelSourceQuota unexpectedly changed identity")
	}
	for _, g := range codexFirst.Groups {
		for _, w := range g.Windows {
			t.Logf("  codex group=%q window=%q remaining=%d%% resetAt=%q", g.Name, w.Window, w.RemainingPercent, w.ResetAt)
		}
	}

	agyFirst, err := a.Backend.ModelSourceQuota(ctx, acp.Antigravity)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("live Settings ModelSourceQuota(antigravity): groups=%d", len(agyFirst.Groups))
	for _, g := range agyFirst.Groups {
		for _, w := range g.Windows {
			t.Logf("  antigravity group=%q window=%q remaining=%d%% resetAt=%q", g.Name, w.Window, w.RemainingPercent, w.ResetAt)
		}
	}

	// Second read must hit cache immediately.
	t0 := time.Now()
	agyCached, err := a.Backend.ModelSourceQuota(ctx, acp.Antigravity)
	if err != nil || len(agyCached.Groups) != len(agyFirst.Groups) || time.Since(t0) > 200*time.Millisecond {
		t.Fatalf("expected fast cache hit: groups=%d elapsed=%v err=%v", len(agyCached.Groups), time.Since(t0), err)
	}

	// Bot models list returns structured quota for both sources while keeping existing payload shape.
	tool := a.companion.CallTool(ctx, "models", json.RawMessage(`{"request":{"type":"list"}}`))
	if tool.IsError {
		t.Fatalf("live models list failed: %+v", tool)
	}
	raw, _ := json.Marshal(tool.StructuredContent)
	var out struct {
		OK      bool                     `json:"ok"`
		Sources []api.ModelProfileSource `json:"sources"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || !out.OK {
		t.Fatalf("invalid live models list response: %s (%v)", raw, err)
	}
	for _, s := range out.Sources {
		groups := 0
		if s.Quota != nil {
			groups = len(s.Quota.Groups)
		}
		t.Logf("live models list source=%q status=%q count=%d quotaGroups=%d", s.Source, s.Status, s.Count, groups)
	}
}

func TestQuotaInvalidationFencesLateSuccessAndPreservesCreditsOnly(t *testing.T) {
	c := newSourceQuotaCache()
	defer c.Close()
	started, release := make(chan struct{}), make(chan struct{})
	old := make(chan *api.ModelSourceQuota, 1)
	identity := func() string { return "same-home" }
	read := func(balance string) *api.ModelSourceQuota {
		return c.Read(t.Context(), "codex", identity, time.Second, 0, false, func(context.Context) (*api.ModelSourceQuota, error) {
			if balance == "1" {
				close(started)
				<-release
			}
			return &api.ModelSourceQuota{Source: "codex", Credits: &api.QuotaCredits{Balance: balance}}, nil
		})
	}
	go func() { old <- read("1") }()
	<-started
	c.Invalidate("codex")
	fresh := read("0")
	close(release)
	if <-old != nil || fresh == nil || fresh.Credits == nil || fresh.Credits.Balance != "0" {
		t.Fatal("invalidated read published or lost the new zero balance")
	}
	fresh.Credits.Balance = "99"
	if cached := read("2"); cached == nil || cached.Credits == nil || cached.Credits.Balance != "0" {
		t.Fatal("late response or caller mutation overwrote the cache")
	}
}
