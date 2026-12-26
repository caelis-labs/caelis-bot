package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

// Switching schedules plugin projection and a ready observer. Either may
// briefly own admission. Never retry an attempted checkpoint, or count a
// busy admission gate as proof that a retained owner blocked the update.
func prepareAfterSwitch(t *testing.T, prepare func() error) error {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		err := prepare()
		if err != errUpdateAdmissionBusy {
			return err
		}
		if time.Now().After(deadline) {
			t.Fatal("runtime admission did not settle after selection")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestBusyRuntimeRejectsUpdateBeforeCheckpoint(t *testing.T) {
	e := &updateEngine{testEngine: newTestEngine()}
	a, _ := fixtureApp(t, e, Host{})
	a.pluginAdmission.Lock()
	err := a.PrepareUpdate()
	a.pluginAdmission.Unlock()
	if err != errUpdateAdmissionBusy || a.updatePrepared || e.prepared != 0 {
		t.Fatal("update crossed plugin admission", err)
	}
	if err := a.PrepareUpdate(); err != nil || e.prepared == 0 {
		t.Fatal("released admission did not allow checkpoint", err)
	}
	a.CancelUpdate()
}

func TestUpdatePausesRetainedResidentAndResumesOriginalRoute(t *testing.T) {
	a, engines := routingApp(t)
	if err := a.Backend.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	original := a.companion
	if err := a.activateRuntime(t.Context(), api.RuntimeSettings{Runtime: "caelis"}, false); err != nil {
		t.Fatal(err)
	}
	if err := prepareAfterSwitch(t, a.PrepareUpdate); err != nil {
		t.Fatal(err)
	}
	in := api.Submission{ID: "old-resident-during-handoff", Text: "fixture"}
	if receipt, err := original.SubmitUser(t.Context(), in, nil); err != nil || receipt.Outcome != "rejected" {
		t.Fatal("retained resident admitted input after the update fence", receipt, err)
	}
	a.CancelUpdate()
	in.ID = "new-input-after-cancel"
	if receipt, err := original.SubmitUser(t.Context(), in, nil); err != nil || receipt.Outcome != "accepted" {
		t.Fatal("retained resident remained paused after cancellation", receipt, err)
	}
	if e := engines["codex"]; len(e.inputs) != 1 || e.inputs[0].id != in.ID || len(engines["caelis"].inputs) != 0 {
		t.Fatal("cancellation replayed or rerouted the original input")
	}
	if err := prepareAfterSwitch(t, a.PrepareIdleUpdate); err == nil || err.Error() != "work pending" {
		t.Fatal("idle update did not detect work on the previous resident", err)
	}
}

func TestIdleUpdateRejectsPendingDecisionOnRetainedResident(t *testing.T) {
	a, engines := routingApp(t)
	if err := a.activateRuntime(t.Context(), api.RuntimeSettings{Runtime: "caelis"}, false); err != nil {
		t.Fatal(err)
	}
	previous := engines["codex"]
	previous.mu.Lock()
	previous.view.Approvals = []api.Approval{{ID: "unresolved", Status: "pending"}}
	previous.mu.Unlock()
	if err := prepareAfterSwitch(t, a.PrepareIdleUpdate); err == nil || err.Error() != "decision pending" {
		t.Fatal("idle update did not detect a decision on the previous resident", err)
	}
	if err := prepareAfterSwitch(t, a.PrepareUpdate); err == nil || err.Error() != "decision pending" {
		t.Fatal("explicit handoff did not detect a decision on a legacy owner without detach", err)
	}
	previous.mu.Lock()
	previous.view.Approvals[0].Status = "resolved"
	previous.mu.Unlock()
	if err := prepareAfterSwitch(t, a.PrepareIdleUpdate); err != nil {
		t.Fatal("resolved decision kept the previous resident paused", err)
	}
	a.CancelUpdate()
}

func TestIdleUpdateWaitsForOriginalConversationQuestion(t *testing.T) {
	item := api.Item{ID: "question", TurnKey: "turn", Kind: "assistant", AsyncCallID: "call",
		AsyncQuestions: []api.AsyncQuestion{{Title: "Continue?"}}}
	e := &updateEngine{testEngine: newTestEngine(), snapshot: api.Snapshot{
		Connection: "ready", Phase: "idle", Items: []api.Item{item},
	}}
	a, _ := fixtureApp(t, e, Host{})
	if _, err := a.textControl.AsyncCard(item, "owner"); err != nil {
		t.Fatal(err)
	}
	cards := a.textControl.ActiveChatQuestions()
	if len(cards) != 1 {
		t.Fatal("missing original question")
	}
	// An adapter can unload the item. Its unresolved card still lives in
	// the interaction queue and needs no second native event.
	e.snapshot.Items = nil
	if err := a.PrepareIdleUpdate(); err == nil || a.updatePrepared || e.prepared != 0 {
		t.Fatal("scheduled update ignored an unanswered conversation question", err)
	}
	if err := a.PrepareManualUpdate(); err != nil {
		t.Fatal("explicit handoff could not checkpoint an open question", err)
	}
	a.CancelUpdate()
	q := cards[0]
	a.textControl.DismissQuestion(t.Context(), "dismiss", q.ShortID, q.Binding)
	if len(a.textControl.ActiveChatQuestions()) != 0 {
		t.Fatal("dismissed question is still active")
	}
	e.snapshot.Items = []api.Item{item}
	if err := a.PrepareIdleUpdate(); err != nil {
		t.Fatal("historical native question blocked scheduled update", err)
	}
	a.CancelUpdate()
}

func TestUpdateFreezesStartupUntilCancelled(t *testing.T) {
	a, _, engines := newSwitchFixture(t, true, nil)
	if err := a.PrepareUpdate(); err != nil {
		t.Fatal(err)
	}
	if err := a.Start(); err == nil || a.started || a.tasks != nil || (*engines)[0].tools != nil {
		t.Fatal("startup published an owner after the update fence")
	}
	a.CancelUpdate()
	if err := a.Start(); err != nil || !a.started || a.tasks == nil {
		t.Fatal("cancel did not restore startup", err)
	}
}

func TestCancelUpdateRestoresDeferredSessionWithoutSelectingIt(t *testing.T) {
	a, _ := newRoutingApp(t)
	// Stage the one-shot startup restore separately from the initial Start.
	a.Backend.RequireSetup(true)
	if err := a.Start(); err != nil {
		t.Fatal(err)
	}
	a.Backend.RequireSetup(false)
	dir, err := providerDirectory(a.root, "caelis")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "application.json"), []byte(`{"version":2,"createID":"original"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := a.PrepareUpdate(); err != nil {
		t.Fatal(err)
	}
	a.restoreResident(a.runtimeCtx, "caelis")
	if len(a.residentEngines()) != 1 {
		t.Fatal("startup restored a resident while paused")
	}
	a.CancelUpdate()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if snapshot, ok := a.residentSnapshot("caelis-session"); ok && snapshot.Connection == "ready" {
			if a.Backend.RuntimeSettings().Runtime != "codex" {
				t.Fatal("restore changed the selected conversation")
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("cancel lost the one-shot startup restore")
}

type updateEngine struct {
	*testEngine
	snapshot   api.Snapshot
	detached   int
	prepareErr error
	prepared   int
}

func (e *updateEngine) Snapshot() api.Snapshot                { return e.snapshot }
func (e *updateEngine) DetachForUpdate(context.Context) error { e.detached++; return nil }
func (e *updateEngine) PrepareDetachForUpdate(context.Context) error {
	e.prepared++
	return e.prepareErr
}

func TestUpdatePreparationFailureRestoresAdmission(t *testing.T) {
	e := &updateEngine{testEngine: newTestEngine(), prepareErr: errors.New("disk full")}
	a, _ := fixtureApp(t, e, Host{})
	if err := a.PrepareUpdate(); err == nil || err.Error() != "disk full" {
		t.Fatal("persistence failure was hidden", err)
	}
	if e.detached != 0 || a.updatePrepared {
		t.Fatal("failed preparation detached owner or committed restart")
	}
	e.prepareErr = nil
	if err := a.PrepareUpdate(); err != nil {
		t.Fatal("admission did not recover", err)
	}
	a.CancelUpdate()
}

type legacyUpdateEngine struct {
	*testEngine
	snapshot api.Snapshot
}

func (e *legacyUpdateEngine) Snapshot() api.Snapshot { return e.snapshot }

func TestUpdateAdmitsUnresolvedConversationAndFreezesAdmission(t *testing.T) {
	e := &updateEngine{testEngine: newTestEngine()}
	a, _ := fixtureApp(t, e, Host{})
	for _, snapshot := range []api.Snapshot{
		{CanInterrupt: true}, {Phase: "unknown"}, {Phase: "sending"},
		{Approvals: []api.Approval{{Status: "pending"}}},
		{Approvals: []api.Approval{{Status: "resolved"}}},
	} {
		e.snapshot = snapshot
		if err := a.PrepareUpdate(); err != nil {
			t.Fatal("explicit update was blocked by conversation state", snapshot, err)
		}
		if e.closed != 0 {
			t.Fatal("update cancelled backend work")
		}
		assertRestartSubmissionRejected(t, t.Context(), a, api.Submission{ID: "must-not-run"})
		a.CancelUpdate()
	}
	e.snapshot = api.Snapshot{}
	if err := a.PrepareUpdate(); err != nil {
		t.Fatal(err)
	}
	assertRestartSubmissionRejected(t, t.Context(), a, api.Submission{ID: "must-not-run"})
	a.CancelUpdate()
}

func TestUpdateCloseDetachesWithoutInterruptingOriginalOwner(t *testing.T) {
	e := &updateEngine{testEngine: newTestEngine(), snapshot: api.Snapshot{CanInterrupt: true, Approvals: []api.Approval{{Status: "pending"}}}}
	a, _ := fixtureApp(t, e, Host{})
	if err := a.PrepareUpdate(); err != nil {
		t.Fatal(err)
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	if e.detached != 1 || e.closed != 0 {
		t.Fatal("update used ordinary close instead of detach", e.detached, e.closed)
	}
}

func TestUpdateFailsBeforeClosingActiveLegacyOwner(t *testing.T) {
	e := &legacyUpdateEngine{testEngine: newTestEngine()}
	a, _ := fixtureApp(t, e, Host{})
	for _, snapshot := range []api.Snapshot{
		{CanInterrupt: true}, {Phase: "working"}, {Phase: "starting"}, {LoginPending: true},
		{Items: []api.Item{{QuestionCards: []api.QuestionCard{{State: "pending"}}}}},
	} {
		e.snapshot = snapshot
		if err := a.PrepareUpdate(); err == nil {
			t.Fatal("active owner without a safe detach was admitted", snapshot)
		}
	}
	if e.closed != 0 {
		t.Fatal("active owner was closed")
	}
	e.snapshot = api.Snapshot{}
	if err := a.PrepareUpdate(); err != nil {
		t.Fatal("failed preparation left admission frozen", err)
	}
	a.CancelUpdate()
}

func TestResolvedApprovalDoesNotBlockConversationChange(t *testing.T) {
	e := &updateEngine{testEngine: newTestEngine(), snapshot: api.Snapshot{Approvals: []api.Approval{{Status: "resolved"}}}}
	a, _ := fixtureApp(t, e, Host{})
	if err := a.guardConversationChange(); err != nil {
		t.Fatal("resolved approval was treated as pending", err)
	}
	e.snapshot.Approvals = []api.Approval{{Status: "pending"}}
	if err := a.guardConversationChange(); err == nil {
		t.Fatal("pending approval was ignored")
	}
}

func TestIdleUpdateIgnoresOnlyHistoricalACPDecisionOnRetainedResident(t *testing.T) {
	a, engines := routingApp(t)
	for _, runtime := range []string{"antigravity", "codex"} {
		if err := a.activateRuntime(t.Context(), api.RuntimeSettings{Runtime: runtime}, false); err != nil {
			t.Fatal(err)
		}
	}
	previous := engines["antigravity"]
	previous.mu.Lock()
	previous.view.Approvals = []api.Approval{{ID: "original", Status: "unknown"}}
	previous.mu.Unlock()
	if err := prepareAfterSwitch(t, a.PrepareIdleUpdate); err == nil || err.Error() != "decision pending" {
		t.Fatal("active unknown approval did not block", err)
	}
	previous.mu.Lock()
	previous.view.Approvals[0].HistoryOnly = true
	previous.mu.Unlock()
	if err := prepareAfterSwitch(t, a.PrepareIdleUpdate); err != nil {
		t.Fatal("closed ACP history blocked update", err)
	}
	a.CancelUpdate()
}
