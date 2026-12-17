package caelis

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
	"github.com/caelis-labs/caelis-bot/internal/bot"
	"github.com/caelis-labs/caelis-bot/internal/notebook"
	"github.com/caelis-labs/caelis-bot/internal/replyroute"
)

func TestIdleRenewalWaitsForSyncedCaelisOwner(t *testing.T) {
	s, creates, call := continuityFixture(t, nil, func(w http.ResponseWriter, req *http.Request) {
		if req.Method != "GET" || req.URL.Path != "/api/control/v1/sessions/main/state" {
			t.Errorf("unexpected request %s %s", req.Method, req.URL.Path)
			http.NotFound(w, req)
			return
		}
		writeFixture(w, wire.SessionState{SessionId: "main", Run: wire.RunState{TurnId: pointer("turn"), Status: pointer("completed")}})
	})
	s.state.StoreID = "store"
	v := s.state.Views[call.Session]
	v.CommandCaughtUp = false
	v.Items = []api.Item{{ID: "input", RequestID: "prior", TurnKey: call.Turn, Kind: "user", Text: "hello", Status: "completed", SeenAt: time.Now().Add(-14 * 24 * time.Hour).UnixMicro()}}
	root := t.TempDir()
	service := backend.NewService(s, nil, nil, nil, nil)
	service.ConfigureChat(filepath.Join(root, "chat.sqlite"))
	defer service.Shutdown()
	prior := s.Snapshot()
	service.ObserveChat(prior)
	if a, err := service.BotConversationActivity(t.Context(), "", prior.ChatOwner, time.Time{}); err != nil || a.First.IsZero() {
		t.Fatal("no recorded original input", a, err)
	}
	r, err := bot.NewForRuntime(filepath.Join(root, "bot.json"), "caelis", nil)
	if err != nil {
		t.Fatal(err)
	}
	r.ConfigureIdleConversation(service.BotConversationActivity)
	r.BindEngine(s)
	if err := r.Tick(t.Context()); err != nil || creates.Load() != 0 {
		t.Fatal("renewal overtook command feed sync", err)
	}
	v.CommandCaughtUp = true
	if err := r.Tick(t.Context()); err != nil || creates.Load() != 1 || s.ConversationState().Session != "next" {
		t.Fatal("synced resident did not renew", err, creates.Load())
	}
	if a, err := service.BotConversationActivity(t.Context(), "", s.Snapshot().ChatOwner, time.Time{}); err != nil || !a.First.IsZero() {
		t.Fatal("replacement inherited conversation activity", a, err)
	}
}

func TestNativeIdleResidentRenewal(t *testing.T) {
	if os.Getenv("CAELIS_BOT_TEST_BINARY") == "" {
		t.Skip("set CAELIS_BOT_TEST_BINARY for isolated external Host acceptance")
	}
	for _, channel := range []string{"desktop", "telegram"} {
		t.Run(channel, func(t *testing.T) { testNativeIdleResidentRenewal(t, channel) })
	}
}

func testNativeIdleResidentRenewal(t *testing.T, channel string) {
	t.Helper()
	var service *backend.Service
	var routes *replyroute.Store
	ctx, s, resident, model := nativeResidentFixture(t, func(r *bot.Runtime, s *Session, root string) {
		var err error
		routes, err = replyroute.Open(root)
		if err != nil {
			t.Fatal(err)
		}
		r.ConfigureReplyRoutes(routes)
		service = backend.NewService(s, func([]string) ([]api.InputFile, error) { return nil, nil }, nil, nil, nil)
		service.ConfigureChat(filepath.Join(root, "chat.sqlite"))
		t.Cleanup(func() { _ = service.Shutdown() })
		service.SetReplyRoutes(routes)
		service.SetUserSubmitter(r.SubmitUser)
		r.ConfigureIdleConversation(service.BotConversationActivity)
	})
	root := filepath.Dir(s.tools.NotebookDirectory)
	requestID := channel + ":synthetic:1"
	if err := os.WriteFile(filepath.Join(s.tools.NotebookDirectory, "MEMORY.md"), []byte("CORE_NATIVE_SHARED_MEMORY"), 0600); err != nil {
		t.Fatal(err)
	}
	model.set("CASE_IDLE_OLD", modelStep{Reply: "CORE_NATIVE_HISTORY_FOUND"})
	ctx = replyroute.FromLocal(ctx)
	if channel == "telegram" {
		ctx = replyroute.WithSource(ctx, replyroute.Endpoint{Channel: channel, Binding: "synthetic-pair"})
	}
	// Seed the original admission without starting the scheduler's human clock.
	old := api.Submission{ID: "case_idle_old", Text: "CASE_IDLE_OLD"}
	initial := s.Snapshot()
	probe := &idlePromptProbe{Session: s}
	firstReceipt, err := routes.Submit(ctx, probe, old, nil)
	if err != nil || firstReceipt.Outcome != "accepted" {
		evidence := probe.evidence(ctx, old.ID)
		model.mu.Lock()
		requests := model.sequence
		model.mu.Unlock()
		t.Fatalf("initial prompt can_send=%t route=%s %s model_requests=%d case_calls=%d",
			initial.CanSend, productOutcome(wire.Outcome(firstReceipt.Outcome)), evidence, requests, len(model.seen(old.Text)))
	}
	waitTurn(t, ctx, s, initial.CurrentTurn)
	if calls := len(model.seen(old.Text)); calls != 1 {
		t.Fatalf("initial prompt model calls=%d, want 1", calls)
	}
	t.Logf("initial prompt can_send=%t route=accepted case_calls=1", initial.CanSend)
	original := s.ConversationState()
	prior := s.Snapshot()
	if firstReceipt.ID != old.ID || firstReceipt.Replayed || original.ChatOwner == "" ||
		original.ChatOwner != prior.ChatOwner || original.ChatOwner != firstReceipt.ChatOwner {
		t.Fatal("initial native receipt lost its request identity or durable owner")
	}
	// Keep the native input and its original owner, aging only the human activity.
	now := time.Now()
	aged := now.AddDate(0, 0, -4).UnixMicro()
	prior.Items = slices.Clone(prior.Items)
	for i := range prior.Items {
		if prior.Items[i].Kind == "user" {
			prior.Items[i].SeenAt = aged
		} else {
			prior.Items[i].SeenAt = now.UnixMicro()
		}
	}
	service.ObserveChat(prior)
	history := filepath.Join(s.tools.NotebookDirectory, notebook.HistoryDirectory, filepath.FromSlash(now.Format("2006/01/02")+".log"))
	service.StartBotHistoryArchive(root)
	waitAcceptance(t, ctx, func() bool {
		body, _ := os.ReadFile(history)
		return strings.Contains(string(body), "CORE_NATIVE_HISTORY_FOUND")
	})
	wake := api.SystemMessage{ID: "idle-history-synthetic-wake", Source: api.SystemWorkerResult, Text: "CASE_IDLE_BACKGROUND"}
	if receipt, err := resident.SubmitSystem(ctx, wake); err != nil || receipt.Outcome != "accepted" {
		t.Fatal("native system input did not reach the original resident")
	}
	waitTurn(t, ctx, s, original.Turn)
	if s.ConversationState().Session != original.Session {
		t.Fatal("background input replaced the resident")
	}
	// The App ingress regression exercises the handler that writes this receipt.
	service.ObserveChat(api.Snapshot{Items: []api.Item{
		{ID: "control-input:desktop-status", RequestID: "desktop-status", Kind: "user", Text: "/status", Status: "accepted"},
	}})
	admissions := 0
	submit := func(ctx context.Context, in api.Submission) (api.Receipt, error) {
		if channel == "telegram" {
			service.ObserveChat(api.Snapshot{Items: []api.Item{
				{ID: "channel-input:" + in.ID, RequestID: in.ID, Kind: "user", Text: in.Text, Status: "received"},
			}})
		}
		if admissions == 0 {
			// ObserveChat queues writes. Commit the fixture receipts before the
			// bounded foreground read and prove neither counts as human activity.
			a, err := service.BotConversationActivity(ctx, in.ID, original.ChatOwner, time.Time{})
			if err != nil || a.Duplicate || a.First.UnixMicro() != aged || a.LastUser.UnixMicro() != aged {
				t.Fatal("fixture receipts did not preserve the original four-day inactivity window")
			}
		}
		if channel == "telegram" {
			return backend.SubmitRemote(ctx, service, in, nil)
		}
		return service.Submit(ctx, in)
	}
	args, _ := json.Marshal(map[string]string{"path": history})
	model.set("CASE_IDLE_NEW", modelStep{Name: "js_exec", Args: map[string]any{
		"code": "await tools.search({name:'Read'}); return await tools.call('Read'," + string(args) + ");",
	}})
	before := s.Snapshot().CurrentTurn
	input := api.Submission{ID: requestID, Text: "CASE_IDLE_NEW"}
	// The original seed bypassed Service. Only the replacement input should
	// reach its admission observer, even though Read needs another model call.
	backend.ObserveSubmissions(service, func(in api.Submission, _ []api.InputFile, receipt api.Receipt) {
		if in.ID != requestID || receipt.ID != requestID {
			t.Error("unexpected foreground admission")
		}
		admissions++
	})
	replacement, err := submit(ctx, input)
	if err != nil || replacement.ID != requestID || replacement.Replayed || replacement.Outcome != "accepted" {
		t.Fatal("native foreground input did not reach the replacement resident")
	}
	waitTurn(t, ctx, s, before)
	next := s.ConversationState()
	s.mu.Lock()
	oldPath := s.state.Operations[old.ID].Path
	wakePath := s.state.Operations[wake.ID].Path
	newPath := s.state.Operations[requestID].Path
	s.mu.Unlock()
	if next.Session == original.Session || next.ChatOwner == "" || next.ChatOwner == original.ChatOwner {
		t.Fatal("foreground input did not renew the original session and owner")
	}
	if replacement.ChatOwner != next.ChatOwner || newPath != "/sessions/"+idPath(next.Session)+"/prompt" ||
		oldPath != "/sessions/"+idPath(original.Session)+"/prompt" || wakePath != oldPath {
		t.Fatal("native receipts did not preserve distinct owners after renewal")
	}
	calls := model.seen("CASE_IDLE_NEW")
	if len(calls) == 0 {
		t.Fatal("replacement did not reach the synthetic model")
	}
	first, _ := json.Marshal(calls[0])
	result := fmt.Sprint(dtwLastToolOutput(calls))
	if !strings.Contains(string(first), "CORE_NATIVE_SHARED_MEMORY") {
		t.Fatal("replacement did not load MEMORY.md")
	}
	if strings.Contains(string(first), "CORE_NATIVE_HISTORY_FOUND") || strings.Contains(string(first), "CASE_IDLE_OLD") {
		t.Fatal("replacement received old chat in its initial model input")
	}
	if !strings.Contains(result, "CORE_NATIVE_HISTORY_FOUND") {
		t.Fatal("native Read did not retrieve the SQLite projection")
	}
	if receipt, err := submit(ctx, input); err != nil || !receipt.Replayed || receipt.ID != replacement.ID ||
		receipt.Outcome != "accepted" || receipt.ChatOwner != next.ChatOwner || s.ConversationState().Session != next.Session {
		t.Fatal("retry did not retain the replacement receipt")
	}
	if receipt, err := submit(ctx, old); err != nil || !receipt.Replayed || receipt.ID != firstReceipt.ID ||
		receipt.Outcome != "accepted" || receipt.ChatOwner != original.ChatOwner || s.ConversationState().Session != next.Session {
		t.Fatal("old request lost its original admission after renewal")
	}
	if admissions != 1 || len(model.seen(old.Text)) != 1 || len(model.seen(input.Text)) != len(calls) {
		t.Fatal("a foreground retry repeated an admission or model request")
	}
	t.Logf("original and replacement receipts matched on retry, service admissions=%d replacement model calls including Read=%d", admissions, len(calls))
	fresh := api.SystemMessage{ID: "idle-history-after-rotation", Source: api.SystemWorkerResult, Text: "CASE_IDLE_FRESH_BACKGROUND"}
	if receipt, err := resident.SubmitSystem(ctx, fresh); err != nil || receipt.Outcome != "accepted" {
		t.Fatal("post-rotation Worker result did not reach the resident")
	}
	waitTurn(t, ctx, s, next.Turn)
	if receipt, err := resident.SubmitSystem(ctx, wake); err != nil || receipt.Outcome != "accepted" {
		t.Fatal("pre-rotation Worker notice lost its receipt")
	}
	s.mu.Lock()
	retainedPath := s.state.Operations[wake.ID].Path
	freshPath := s.state.Operations[fresh.ID].Path
	s.mu.Unlock()
	if retainedPath != oldPath || freshPath != newPath || len(model.seen(wake.Text)) != 1 || len(model.seen(fresh.Text)) != 1 {
		t.Fatal("Worker notices replayed or crossed resident ownership")
	}
	t.Logf("%s ingress after four days of inactivity and a desktop control receipt used the next native Session once. Worker notices retained their original receipts and native Read retrieved projected history.", channel)
}

func TestNativeRetainedBackgroundGrant(t *testing.T) {
	ctx, s, _, model := nativeResidentFixture(t, nil)
	const authorization = "CASE_GRANT_AUTHORIZATION"
	model.set(authorization, modelStep{Reply: "Synthetic original authorization"})
	submitAcceptance(t, ctx, s, authorization)
	exerciseRetainedBackgroundGrant(t, ctx, s, model, strings.ToLower(authorization))
}

func exerciseRetainedBackgroundGrant(t *testing.T, ctx context.Context, s *Session, model *acceptanceModel, authorization string) {
	t.Helper()
	sid := s.ConversationState().Session
	// Pre-MCP schedules retain the authorization of their original user
	// operation. Seed the real Core grant before exercising that old path.
	grant, err := s.createGrant(ctx, sid, "fixture-reminder", authorization)
	if err != nil {
		t.Fatal("seed legacy Core grant", err)
	}
	s.mu.Lock()
	s.state.Grants["fixture-reminder"] = grantRecord{Grant: grant, Fingerprint: "original-user-schedule"}
	err = s.saveLocked()
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	before := s.Snapshot().CurrentTurn
	in := api.Submission{ID: "wake-fixture", Text: "CASE_BACKGROUND", Scheduled: true}
	r, e := s.SubmitSystem(ctx, api.SystemMessage{Source: api.SystemReminder, ID: in.ID, Text: in.Text, OriginRequests: in.OriginRequests, Grants: []string{"fixture-reminder"}})
	if e != nil || r.Outcome != "accepted" {
		t.Fatal(r, e)
	}
	waitTurn(t, ctx, s, before)
	s.mu.Lock()
	wake := s.state.Operations[in.ID]
	s.mu.Unlock()
	if wake.Path != "/sessions/"+idPath(sid)+"/prompt" || wake.Source.Kind != "authorized_background" || value(wake.Source.GrantId) != grant.Id {
		t.Fatal("wake did not exercise its original Core grant", wake.Path, wake.Source.Kind)
	}
	r, e = s.SubmitSystem(ctx, api.SystemMessage{Source: api.SystemReminder, ID: in.ID, Text: in.Text, OriginRequests: in.OriginRequests, Grants: []string{"fixture-reminder"}})
	if e != nil || r.Outcome != "accepted" || len(model.seen("CASE_BACKGROUND")) != 1 {
		t.Fatal("background duplicated", e)
	}
	for _, item := range s.Snapshot().Items {
		if item.Kind == "user" && strings.Contains(item.Text, "CASE_BACKGROUND") {
			t.Fatal("scheduled prompt exposed by canonical feed")
		}
	}
	if !s.Snapshot().Scheduled {
		t.Fatal("native feed lost scheduled origin")
	}
	model.set("CASE_BACKGROUND_SKIP", modelStep{Reply: api.SilentReminder})
	before = s.Snapshot().CurrentTurn
	skipped, e := s.SubmitSystem(ctx, api.SystemMessage{Source: api.SystemReminder, ID: "wake-silent-fixture", Text: "CASE_BACKGROUND_SKIP", Grants: []string{"fixture-reminder"}})
	if e != nil || skipped.Outcome != "accepted" {
		t.Fatal(skipped, e)
	}
	waitTurn(t, ctx, s, before)
	quiet := s.Snapshot()
	if !quiet.Quiet {
		t.Fatal("silent final was not quiet")
	}
	for _, item := range quiet.Items {
		if item.TurnKey == quiet.CurrentTurn {
			t.Fatal("silent final appeared in transcript")
		}
	}
	if e = s.RevokeBackground(ctx, "fixture-reminder"); e != nil {
		t.Fatal(e)
	}
	var revoked wire.SessionBackgroundGrant
	path := "/sessions/" + idPath(sid) + "/background-grants/" + idPath(grant.Id)
	if e = s.client.json(ctx, "GET", path, nil, &revoked, "", ""); e != nil || !revoked.Revoked || revoked.Id != grant.Id ||
		revoked.SessionId != sid || revoked.AuthorizationOperationId != authorization {
		t.Fatal("original native grant was not revoked", e)
	}
	r, _ = s.SubmitSystem(ctx, api.SystemMessage{Source: api.SystemReminder, ID: "wake-revoked", Text: "CASE_REVOKED", Grants: []string{"fixture-reminder"}})
	if r.Outcome != "rejected" || len(model.seen("CASE_REVOKED")) != 0 {
		t.Fatal("revoked grant activated")
	}
	t.Log("real legacy grant accepted its original wake once; native revocation read back and further wake rejected")
}

func TestNativeIdleReplyReplay(t *testing.T) {
	ctx, fixture, model, selector := nativeResidentHost(t)
	vault, err := notebook.OpenVault(filepath.Join(fixture.Root, "Notebook"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = vault.Close() })
	open := func() (*Session, *backend.Service) {
		t.Helper()
		s := New(Options{Directory: filepath.Join(fixture.Root, "bot"), Settings: fixture.settings,
			Execution: api.ExecutionSettings{Model: selector, Effort: "low", ApprovalMode: "workspace-write"}})
		service := backend.NewService(s, nil, nil, nil, nil)
		service.ConfigureChat(filepath.Join(fixture.Root, "chat.sqlite"))
		t.Cleanup(func() { _ = service.Shutdown() })
		if err := s.ConfigureBotTools(&api.ToolConnection{NotebookDirectory: vault.Path(), Instructions: "Fixture Bot."}); err != nil {
			t.Fatal(err)
		}
		if err := s.Connect(ctx); err != nil {
			t.Fatal(err)
		}
		waitAcceptance(t, ctx, func() bool { return s.ResidentRenewalReady() && s.Snapshot().CanSend })
		return s, service
	}
	restart := func() (*Session, *backend.Service) {
		t.Helper()
		fixture.stopForeground(t)
		fixture.start(t, ctx)
		return open()
	}
	s, service := open()
	const live, offline = "CASE_LIVE_REPLY", "CASE_OFFLINE_REPLY"
	model.set(live, modelStep{Reply: "observed answer"})
	submitAcceptance(t, ctx, s, live)
	first := s.Snapshot()
	if len(first.Items) != 2 || first.Items[1].WorkerPhase != "final_answer" {
		t.Fatal("live lifecycle did not confirm the reply")
	}
	cutoff := time.Now().Add(-time.Hour)
	check := func(recent, ambiguous int) {
		t.Helper()
		snap := s.Snapshot()
		service.ObserveChat(snap)
		a, err := service.BotConversationActivity(ctx, "", first.ChatOwner, cutoff)
		if err != nil || snap.ChatOwner != first.ChatOwner || a.Recent != recent || a.AmbiguousRecent != ambiguous {
			t.Fatal("unexpected native reply evidence", a, err)
		}
		t.Logf("recent=%d ambiguous=%d", a.Recent, a.AmbiguousRecent)
	}
	check(2, 0)
	if err := service.Shutdown(); err != nil {
		t.Fatal(err)
	}
	s, service = restart()
	replayed := s.Snapshot()
	if replayed.RuntimeOwner == first.RuntimeOwner || len(replayed.Items) != 2 ||
		replayed.Items[1].ID != first.Items[1].ID || replayed.Items[1].WorkerPhase != "final_answer" {
		t.Fatal("replacement lost the confirmed native reply")
	}
	check(2, 0)

	// Disconnect the Bot while the model is blocked. Let the original Host
	// finish without a Bot observer, then discard its transient event spool.
	entered, release := make(chan struct{}, 1), make(chan struct{})
	model.set(offline, modelStep{Entered: entered, Block: release, Reply: "offline answer"})
	input := api.Submission{ID: "offline-input", Text: offline}
	if r, err := s.Submit(ctx, input, nil); err != nil || r.Outcome != "accepted" {
		t.Fatal("offline input not admitted", r.Outcome, err)
	}
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	waitAcceptance(t, ctx, func() bool {
		snap := s.Snapshot()
		return len(snap.Items) == 3 && snap.Items[2].RequestID == input.ID && snap.CanInterrupt
	})
	check(3, 0)
	if err := service.Shutdown(); err != nil {
		t.Fatal(err)
	}
	close(release)
	waitAcceptance(t, ctx, func() bool {
		var state wire.SessionState
		if err := s.client.json(ctx, "GET", "/sessions/"+idPath(s.state.Session.SessionId)+"/state", nil, &state, "", ""); err != nil {
			t.Fatal(err)
		}
		return !nativeRunActive(state)
	})
	s, service = restart()
	latest := s.Snapshot()
	if !latest.HasEarlier || len(latest.Items) != 2 || latest.Items[1].Text != "offline answer" || latest.Items[1].WorkerPhase != "" {
		t.Fatal("missing or overclassified offline reply")
	}
	check(3, 1)
	if err := s.LoadEarlier(ctx); err != nil || len(s.Snapshot().Items) != 4 {
		t.Fatal("original turn not recovered on earlier page", err)
	}
	check(3, 1)
	if len(model.seen(live)) != 1 || len(model.seen(offline)) != 1 {
		t.Fatal("replayed a native prompt")
	}
}
