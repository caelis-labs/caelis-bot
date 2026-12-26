package app

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

type workerApprovalEngine struct {
	*testEngine
	snapshot      api.Snapshot
	decisions     []api.Decision
	reports       []api.Submission
	reportOutcome string
}

type serviceApprovalEngine struct {
	*workerApprovalEngine
	workDecisions []api.WorkDecision
}

func (e *serviceApprovalEngine) DecideWork(_ context.Context, in api.WorkDecision) error {
	e.workDecisions = append(e.workDecisions, in)
	return nil
}
func (e *serviceApprovalEngine) WorkApprovalURL(context.Context, string, string) (string, error) {
	return "", nil
}
func TestBotWorkerDecisionUsesSharedContractForActiveAndRetainedOwner(t *testing.T) {
	for _, retained := range []bool{false, true} {
		t.Run(map[bool]string{false: "active", true: "retained"}[retained], func(t *testing.T) {
			target := &serviceApprovalEngine{workerApprovalEngine: &workerApprovalEngine{testEngine: newTestEngine(), snapshot: api.Snapshot{Connection: "ready", Approvals: []api.Approval{{ID: "native-form", NativeID: "raw-native", TaskID: "owned-task", Owner: "task", Status: "pending", Choices: []api.Choice{{ID: "submit"}}, Questions: []api.Question{{ID: "secret", Secret: true}}}}}}}
			var a *Application
			if retained {
				current := &workerApprovalEngine{testEngine: newTestEngine()}
				a, _ = fixtureApp(t, current, Host{})
				a.localWork.owners["codex"] = target
			} else {
				a, _ = fixtureApp(t, target, Host{})
			}
			cards := a.WorkerApprovals()
			if len(cards) != 1 || len(cards[0].Questions) != 1 || cards[0].Questions[0].ID != "secret" || cards[0].UserOnlyReason != "" {
				t.Fatalf("Bot did not receive the original Runtime form: %+v", cards)
			}
			d := api.Decision{ID: "native-form", Choice: "submit", Answers: map[string][]string{"secret": {"fixture-only"}}}
			if _, err := a.DecideWorkerApproval(t.Context(), d); err != nil {
				t.Fatal(err)
			}
			if len(target.decisions) != 0 || len(target.workDecisions) != 1 {
				t.Fatal("shared native contract was bypassed")
			}
			in := target.workDecisions[0]
			if in.TaskID != "owned-task" || in.RequestID != api.WorkDecisionRequestID("owned-task", d) || in.Decision.Answers["secret"][0] != "fixture-only" {
				t.Fatal("full original user intent lost")
			}
		})
	}
}

func (e *workerApprovalEngine) WorkTerminal(context.Context, string) (api.TerminalTarget, error) {
	return api.TerminalTarget{}, nil
}

func TestRetainedWorkerApprovalStaysWithOriginalBot(t *testing.T) {
	current := &workerApprovalEngine{testEngine: newTestEngine(), snapshot: api.Snapshot{Connection: "offline"}}
	a, _ := fixtureApp(t, current, Host{})
	humanIngress := 0
	a.Backend.SetUserActivityObserver(func() func() { humanIngress++; return func() {} })
	worker := api.Approval{ID: "old-worker-request", Owner: "task", Status: "pending", Choices: []api.Choice{{ID: "allowOnce", Scope: "once"}}}
	old := &workerApprovalEngine{testEngine: newTestEngine(), snapshot: api.Snapshot{Connection: "ready", Approvals: []api.Approval{worker, {ID: "old-bot-request", Owner: "conversation", Status: "pending"}}}}
	a.localWork.mu.Lock()
	a.localWork.owners["codex"] = old
	a.localWork.mu.Unlock()
	if got := a.WorkerApprovals(); len(got) != 1 || got[0].ID != worker.ID {
		t.Fatal(got)
	}
	originalView := a.Backend.ChatSnapshot(0, "", "").Snapshot
	if got := originalView.Approvals; originalView.Connection != "offline" || len(got) != 0 {
		t.Fatal("Worker approval leaked into the user snapshot", got)
	}
	old.snapshot.Connection = "offline"
	whenLost := a.Backend.ChatSnapshot(originalView.Revision, originalView.BotStatus, originalView.ProcessEpoch)
	if got := whenLost.Snapshot.Approvals; !whenLost.Changed || len(got) != 0 {
		t.Fatal("Worker approval became visible in the user snapshot", got)
	}
	if cards := a.WorkerApprovals(); len(cards) != 0 {
		t.Fatal("unavailable approval remained actionable for resident")
	}
	if _, err := a.DecideWorkerApproval(t.Context(), api.Decision{ID: worker.ID, Choice: "allowOnce"}); err == nil || len(old.decisions) != 0 {
		t.Fatal("unavailable approval dispatched a decision")
	}
	old.snapshot.Connection = "ready"
	reconnected := a.Backend.ChatSnapshot(whenLost.Snapshot.Revision, whenLost.Snapshot.BotStatus, whenLost.Snapshot.ProcessEpoch)
	if got := reconnected.Snapshot.Approvals; !reconnected.Changed || len(got) != 0 {
		t.Fatal("Worker approval appeared in the user snapshot after reconnect", got)
	}
	if _, err := a.DecideWorkerApproval(t.Context(), api.Decision{ID: worker.ID, Choice: "allowOnce"}); err != nil {
		t.Fatal(err)
	}
	if len(current.decisions) != 0 || len(old.decisions) != 1 || old.decisions[0].ID != worker.ID {
		t.Fatal("decision moved to new Runtime")
	}
	if humanIngress != 0 {
		t.Fatal("Agent Worker decision invalidated the resident handoff")
	}
	if err := a.Backend.Decide(t.Context(), api.Decision{ID: worker.ID, Choice: "allowOnce"}); len(old.decisions) != 1 || humanIngress != 1 {
		t.Fatal("direct human decision changed the Worker approval owner", err)
	}
}

func TestConversationGuardDoesNotTreatWorkerApprovalAsConversationWork(t *testing.T) {
	e := &workerApprovalEngine{testEngine: newTestEngine(), snapshot: api.Snapshot{Approvals: []api.Approval{{ID: "worker", Owner: "task", Status: "pending"}}}}
	a, _ := fixtureApp(t, e, Host{})
	startNoticeResident(t, a)
	if err := a.guardConversationChange(); err != nil {
		t.Fatal(err)
	}
	e.snapshot.Approvals = append(e.snapshot.Approvals, api.Approval{ID: "bot", Owner: "conversation", Status: "pending"})
	if err := a.guardConversationChange(); err == nil {
		t.Fatal("pending original conversation authority ignored")
	}
}

func (e *workerApprovalEngine) Snapshot() api.Snapshot { return e.snapshot }
func (e *workerApprovalEngine) Decide(_ context.Context, decision api.Decision) error {
	e.decisions = append(e.decisions, decision)
	for i := range e.snapshot.Approvals {
		if e.snapshot.Approvals[i].ID == decision.ID {
			e.snapshot.Approvals[i].Status = "sent"
		}
	}
	return nil
}
func (e *workerApprovalEngine) SubmitSystem(_ context.Context, input api.SystemMessage) (api.Receipt, error) {
	e.reports = append(e.reports, input.NativeInput())
	if e.reportOutcome != "" {
		return api.Receipt{ID: input.ID, Outcome: e.reportOutcome}, nil
	}
	return api.Receipt{ID: input.ID, Outcome: "accepted"}, nil
}

func TestWorkerApprovalGuardianKeepsOriginalChoiceAndBotSelfBoundary(t *testing.T) {
	worker := api.Approval{ID: "worker-original", Owner: "task", Status: "pending", Title: "cua_repl", Target: "Obsidian", Description: "Read only", Sections: []api.ApprovalSection{{Text: "App: Obsidian"}}, Choices: []api.Choice{{ID: "allowOnce", Label: "Allow", Scope: "once"}}, Questions: []api.Question{{ID: "reason", Title: "Reason", Type: "string", Required: true}}}
	self := api.Approval{ID: "bot-own", Owner: "conversation", Status: "pending", Choices: []api.Choice{{ID: "allowOnce"}}}
	e := &workerApprovalEngine{testEngine: newTestEngine(), snapshot: api.Snapshot{Connection: "ready", CanSend: true, Approvals: []api.Approval{worker, self}}}
	a, _ := fixtureApp(t, e, Host{})
	if err := a.PreparePersonal(); err != nil {
		t.Fatal(err)
	}
	if got := a.Backend.ChatSnapshot(0, "", "").Snapshot.Approvals; len(got) != 1 || got[0].ID != self.ID {
		t.Fatalf("Worker approval leaked into the user snapshot: %+v", got)
	}
	visible := a.Backend.ChatSnapshot(0, "", "").Snapshot.Approvals
	if slices.ContainsFunc(visible, func(card api.Approval) bool { return card.Owner == "task" }) {
		t.Fatalf("Worker approval leaked after the notice: %+v", visible)
	}
	listed := a.WorkerApprovals()
	if len(listed) != 1 || listed[0].ID != worker.ID || listed[0].Choices[0].ID != "allowOnce" || listed[0].Choices[0].Scope != "once" || listed[0].Sections[0].Text != "App: Obsidian" || len(listed[0].Questions) != 1 {
		t.Fatalf("guardian catalog lost authority or leaked payload: %+v", listed)
	}
	listed[0].Sections[0].Text = "changed"
	if e.snapshot.Approvals[0].Sections[0].Text != "App: Obsidian" {
		t.Fatal("guardian catalog mutated native approval")
	}
	if _, err := a.DecideWorkerApproval(t.Context(), api.Decision{ID: "bot-own", Choice: "allowOnce"}); err == nil {
		t.Fatal("Bot approved its own request")
	}
	if _, err := a.DecideWorkerApproval(t.Context(), api.Decision{ID: worker.ID, Choice: "made-up"}); err == nil {
		t.Fatal("Bot invented an option")
	}
	decision := api.Decision{ID: worker.ID, Choice: "allowOnce", Answers: map[string][]string{"reason": {"User requested a read-only view"}}}
	result, err := a.DecideWorkerApproval(t.Context(), decision)
	if err != nil || result.Status != "sent" || len(e.decisions) != 1 || e.decisions[0].ID != worker.ID || e.decisions[0].Answers["reason"][0] != decision.Answers["reason"][0] {
		t.Fatalf("original Worker decision missing: %+v %+v %v", result, e.decisions, err)
	}
	if got, err := a.DecideWorkerApproval(t.Context(), decision); err != nil || got.Status != "sent" || len(e.decisions) != 1 {
		t.Fatal("sent Worker decision repeated", got, err, e.decisions)
	}
}

func TestResidentWorkerApprovalTriagePreservesOriginalChoices(t *testing.T) {
	choices := []api.Choice{{ID: "host-allow", Scope: "allow_once"}, {ID: "host-reject", Scope: "reject_once"}}
	requests := []api.Approval{
		{ID: "authorized-read", Owner: "task", Status: "pending", Action: "read", Target: "assigned fixture", Choices: choices},
		{ID: "unneeded-delete", Owner: "task", Status: "pending", Action: "delete", Target: "unrelated fixture", Choices: choices},
		{ID: "needed-risk", Owner: "task", Status: "pending", Action: "execute", Target: "necessary privileged fixture operation", Choices: choices},
		{ID: "ambiguous", Owner: "task", Status: "pending", Action: "permission", Title: "Allow access?", Choices: choices},
		{ID: "user-only", Owner: "task", Status: "pending", URL: "https://example.test/login", Choices: choices},
	}
	e := &workerApprovalEngine{testEngine: newTestEngine(), snapshot: api.Snapshot{CanSend: true, Approvals: requests}}
	a, _ := fixtureApp(t, e, Host{})
	startNoticeResident(t, a)
	a.companion.ConfigureWorkerInteractions(a)
	a.observeWorkerApprovalNotice(t.Context(), a.allApprovalSnapshot())
	bad := a.companion.CallTool(t.Context(), "interactions", json.RawMessage(`{"request":{"type":"decide","approval":"authorized-read","choice":"not-offered"}}`))
	if !bad.IsError || bad.StructuredContent["outcome"] != "rejected" || !strings.Contains(bad.Content[0]["text"], "not offered") || len(e.decisions) != 0 {
		t.Errorf("unoffered choice was dispatched or reported as uncertain: %v", bad.StructuredContent["error"])
	}
	hidden := a.companion.CallTool(t.Context(), "interactions", json.RawMessage(`{"request":{"type":"decide","approval":"user-only","choice":"host-allow"}}`))
	if hidden.IsError || hidden.StructuredContent["outcome"] != "sent" {
		t.Error("Runtime-provided Worker option was not available to Bot")
	}
	for _, selection := range [][2]string{{"authorized-read", "host-allow"}, {"unneeded-delete", "host-reject"}} {
		// The test supplies the resident's judgment. The fixture only observes
		// original approval dispatch and never applies the described action.
		input, err := json.Marshal(map[string]any{"request": map[string]string{
			"type": "decide", "approval": selection[0], "choice": selection[1],
		}})
		if err != nil {
			t.Fatal(err)
		}
		result := a.companion.CallTool(t.Context(), "interactions", input)
		if result.IsError || result.StructuredContent["outcome"] != "sent" {
			t.Fatalf("native decision delivery failed: %+v", result)
		}
	}
	for _, id := range []string{"needed-risk", "ambiguous"} {
		if !slices.ContainsFunc(a.WorkerApprovals(), func(card api.Approval) bool {
			return card.ID == id && card.Status == "pending"
		}) {
			t.Fatalf("original approval card unavailable for %s", id)
		}
	}
	if len(e.decisions) != 3 || e.decisions[0].ID != "user-only" || e.decisions[0].Choice != "host-allow" ||
		e.decisions[1].ID != "authorized-read" || e.decisions[1].Choice != "host-allow" || e.decisions[2].ID != "unneeded-delete" || e.decisions[2].Choice != "host-reject" {
		t.Fatalf("approval dispatch crossed the original decisions: %+v", e.decisions)
	}
}

func TestTitleOnlyWorkerPermissionKeepsOriginalRuntimeChoice(t *testing.T) {
	for _, decisionBy := range []string{"bot"} {
		t.Run(decisionBy, func(t *testing.T) {
			card := api.Approval{ID: "original", TaskID: "worker", Owner: "task", Status: "pending", Action: "permission", Title: "Read the assigned file?", Choices: []api.Choice{{ID: "native-once", Scope: "allow_once"}}}
			e := &workerApprovalEngine{testEngine: newTestEngine(), snapshot: api.Snapshot{CanSend: true, Approvals: []api.Approval{card}}}
			a, _ := fixtureApp(t, e, Host{})
			startNoticeResident(t, a)
			a.observeWorkerApprovalNotice(t.Context(), e.snapshot)
			if a.companion.SystemReceipt(api.WorkerInteractionMessageID("approval", card.ID)).Outcome != "accepted" {
				t.Fatal("notice was not accepted")
			}
			for _, cards := range [][]api.Approval{a.WorkerApprovals(), a.allApprovalSnapshot().Approvals} {
				if len(cards) != 1 || cards[0].ID != card.ID || cards[0].Choices[0].ID != "native-once" {
					t.Fatalf("original approval lost: %+v", cards)
				}
			}
			d := api.Decision{ID: card.ID, Choice: "native-once"}
			var err error
			_, err = a.DecideWorkerApproval(t.Context(), d)
			if err != nil || len(e.decisions) != 1 || e.decisions[0].ID != card.ID {
				t.Fatalf("native decision: %+v, %v", e.decisions, err)
			}
		})
	}
}

func TestWorkerApprovalPayloadsRemainOnBotPort(t *testing.T) {
	e := &workerApprovalEngine{testEngine: newTestEngine(), snapshot: api.Snapshot{Connection: "ready", Approvals: []api.Approval{
		{ID: "secret", Owner: "task", Status: "pending", Choices: []api.Choice{{ID: "answer"}}, Questions: []api.Question{{ID: "token", Secret: true}}},
		{ID: "url", Owner: "task", Status: "pending", URL: "https://example.test/login", Choices: []api.Choice{{ID: "accept"}}},
		{ID: "opaque-diff", Owner: "task", Status: "pending", UserOnlyReason: "opaque_request", Details: "private diff", Choices: []api.Choice{{ID: "accept"}}},
		{ID: "rule", Owner: "task", Status: "pending", Choices: []api.Choice{{ID: "rule", Details: "private policy"}}},
	}}}
	a, _ := fixtureApp(t, e, Host{})
	if err := a.PreparePersonal(); err != nil {
		t.Fatal(err)
	}
	e.snapshot.CanSend = true
	if len(a.WorkerApprovals()) != 4 || slices.ContainsFunc(a.channelSnapshot().Approvals, func(card api.Approval) bool { return card.Owner == "task" }) || slices.ContainsFunc(a.Backend.ChatSnapshot(0, "", "").Snapshot.Approvals, func(card api.Approval) bool { return card.Owner == "task" }) {
		t.Fatal("Worker approval was not kept Bot-only")
	}
	for _, card := range a.WorkerApprovals() {
		if card.Status != "pending" || len(card.Choices) != 1 {
			t.Fatalf("Runtime projection was cleaned before reaching Bot %+v", card)
		}
		if err := a.Backend.Decide(t.Context(), api.Decision{ID: card.ID, Choice: card.Choices[0].ID}); err == nil {
			t.Fatal("user decision port accepted a Worker request")
		}
	}
	for _, id := range []string{"secret", "url", "opaque-diff", "rule"} {
		index := slices.IndexFunc(a.WorkerApprovals(), func(card api.Approval) bool { return card.ID == id })
		if index < 0 || len(a.WorkerApprovals()[index].Choices) == 0 {
			t.Fatal("Runtime option disappeared", id)
		}
		if _, err := a.DecideWorkerApproval(t.Context(), api.Decision{ID: id, Choice: a.WorkerApprovals()[index].Choices[0].ID}); err != nil {
			t.Fatal("Bot could not submit the Runtime-provided option", id, err)
		}
	}
	if len(e.decisions) != 4 {
		t.Fatalf("Bot decisions did not preserve Runtime options: %+v", e.decisions)
	}
}

func TestWorkerApprovalNoticesUseOneOriginalReportEach(t *testing.T) {
	e := &workerApprovalEngine{testEngine: newTestEngine(), snapshot: api.Snapshot{CanSend: true, Approvals: []api.Approval{
		{ID: "worker-one", Owner: "task", Status: "pending", Choices: []api.Choice{{ID: "allow"}}},
		{ID: "worker-two", Owner: "task", Status: "pending", Choices: []api.Choice{{ID: "deny"}}},
		{ID: "bot-own", Owner: "conversation", Status: "pending", Choices: []api.Choice{{ID: "allow"}}},
	}}}
	a, _ := fixtureApp(t, e, Host{})
	startNoticeResident(t, a)
	a.observeWorkerApprovalNotice(t.Context(), e.snapshot)
	a.observeWorkerApprovalNotice(t.Context(), e.snapshot)
	if len(e.reports) != 2 || e.reports[0].ID == e.reports[1].ID {
		t.Fatalf("Worker notices were lost, duplicated, or included Bot self approval: %+v", e.reports)
	}
}

func TestWorkerApprovalNoticeSurvivesTaskRename(t *testing.T) {
	e := &workerApprovalEngine{testEngine: newTestEngine(), snapshot: api.Snapshot{CanSend: true, Approvals: []api.Approval{{ID: "original-approval", TaskID: "task-one", Owner: "task", Status: "pending", Choices: []api.Choice{{ID: "allow"}}}}}}
	var reported []error
	a, _ := fixtureApp(t, e, Host{ReportError: func(err error) { reported = append(reported, err) }})
	startNoticeResident(t, a)
	for _, title := range []string{"", "First title", "Renamed task"} {
		e.snapshot.Approvals[0].TaskTitle = title
		a.observeWorkerApprovalNotice(t.Context(), e.snapshot)
	}
	if len(reported) != 0 || len(e.reports) != 1 {
		t.Fatal("title changed delivery identity", reported, e.reports)
	}
	if got := a.WorkerApprovals(); len(got) != 1 || got[0].TaskTitle != "Renamed task" {
		t.Fatal("original interaction lost current title", got)
	}
}

func TestUnacceptedNoticeRetainsOriginalBotRequest(t *testing.T) {
	for _, outcome := range []string{"rejected", "unknown"} {
		t.Run(outcome, func(t *testing.T) {
			e := &workerApprovalEngine{testEngine: newTestEngine(), reportOutcome: outcome, snapshot: api.Snapshot{CanSend: true, Approvals: []api.Approval{{ID: "worker-original", Owner: "task", Status: "pending", Choices: []api.Choice{{ID: "allow"}}}}}}
			a, _ := fixtureApp(t, e, Host{})
			startNoticeResident(t, a)
			a.observeWorkerApprovalNotice(t.Context(), e.snapshot)
			if got := a.WorkerApprovals(); len(got) != 1 || got[0].ID != "worker-original" || len(a.Backend.Snapshot().Approvals) != 0 {
				t.Fatalf("unaccepted Guardian notice changed original Bot ownership: %+v", got)
			}
			if outcome == "unknown" {
				a.observeWorkerApprovalNotice(t.Context(), e.snapshot)
				if len(e.reports) != 1 {
					t.Fatalf("unknown report was replayed: %+v", e.reports)
				}
			}
		})
	}
}

func (e *workerApprovalEngine) Revision() uint64 { return e.snapshot.Revision }

func TestRetainedApprovalChangesReachChatWithoutResidentRevision(t *testing.T) {
	current := &workerApprovalEngine{testEngine: newTestEngine(), snapshot: api.Snapshot{Revision: 10}}
	a, _ := fixtureApp(t, current, Host{})
	old := &workerApprovalEngine{testEngine: newTestEngine()}
	a.localWork.owners["codex"] = old
	first := a.Backend.ChatSnapshot(0, "", "")
	old.snapshot.Approvals = []api.Approval{{ID: "retained", Owner: "task", Status: "pending"}}
	next := a.Backend.ChatSnapshot(first.Snapshot.Revision, first.Snapshot.BotStatus, first.Snapshot.ProcessEpoch)
	if !next.Changed || slices.ContainsFunc(next.Snapshot.Approvals, func(card api.Approval) bool { return card.Owner == "task" }) {
		t.Fatal("retained Worker approval leaked into user chat", next)
	}
	if a.Backend.ChatSnapshot(next.Snapshot.Revision, next.Snapshot.BotStatus, next.Snapshot.ProcessEpoch).Changed {
		t.Fatal("unchanged retained approvals keep waking chat")
	}
	old.snapshot.Approvals = nil
	if !a.Backend.ChatSnapshot(next.Snapshot.Revision, next.Snapshot.BotStatus, next.Snapshot.ProcessEpoch).Changed {
		t.Fatal("retained approval revision was not reconciled")
	}
}

func startNoticeResident(t *testing.T, a *Application) {
	t.Helper()
	if err := a.PreparePersonal(); err != nil {
		t.Fatal(err)
	}
	a.companion.Start(a.currentEngine())
}

func TestCodexAndCaelisDetailsApprovalsSurviveResidentDecisionChain(t *testing.T) {
	codexFile := api.Approval{
		ID: "codex-file", TaskID: "codex-task", Owner: "task", Status: "pending",
		TitleKey: "chat.approveFiles", FileChange: true,
		Details: "【修改】README.md\n+bridge regression\n",
		Choices: []api.Choice{{ID: "accept", LabelKey: "chat.allowOnce"}, {ID: "decline", LabelKey: "chat.decline"}},
	}
	caelisSubject := api.Approval{
		ID: "caelis-subject", TaskID: "caelis-task", Owner: "task", Status: "pending",
		Title: "Use the protected fixture", Action: "Write fixture output", Target: "fixture/output",
		Details:           "{\n  \"subject\": {\"operation\": {\"state\": \"known\", \"text\": \"Write fixture output\"}}\n}",
		ChannelDisclosure: &api.ApprovalDisclosure{Tool: "FixtureTool", Effect: "write"},
		Choices:           []api.Choice{{ID: "native-allow", Label: "Allow once", Scope: "allow_once"}, {ID: "native-reject", Label: "Reject once", Scope: "reject_once"}},
	}
	e := &workerApprovalEngine{testEngine: newTestEngine(), snapshot: api.Snapshot{CanSend: true, Approvals: []api.Approval{codexFile, caelisSubject}}}
	a, _ := fixtureApp(t, e, Host{})
	startNoticeResident(t, a)
	a.companion.ConfigureWorkerInteractions(a)
	a.observeWorkerApprovalNotice(t.Context(), e.snapshot)

	for _, tc := range []struct {
		id, wantAction, wantDetail, choice string
	}{
		{"codex-file", "", "bridge regression", "decline"},
		{"caelis-subject", "Write fixture output", "Write fixture output", "native-reject"},
	} {
		read := a.companion.CallTool(t.Context(), "interactions", json.RawMessage(`{"request":{"type":"read","kind":"approval","id":"`+tc.id+`"}}`))
		got, ok := read.StructuredContent["data"].(api.Approval)
		if read.IsError || !ok || got.Action != tc.wantAction || !strings.Contains(got.Details, tc.wantDetail) {
			t.Fatalf("%s lost original payload or action: %+v", tc.id, read)
		}
		decide := a.companion.CallTool(t.Context(), "interactions", json.RawMessage(`{"request":{"type":"decide","approval":"`+tc.id+`","choice":"`+tc.choice+`"}}`))
		if decide.IsError {
			t.Fatalf("%s decide failed: %+v", tc.id, decide)
		}
	}
	if len(e.decisions) != 2 || e.decisions[0].ID != "codex-file" || e.decisions[0].Choice != "decline" ||
		e.decisions[1].ID != "caelis-subject" || e.decisions[1].Choice != "native-reject" {
		t.Fatalf("unexpected decisions: %+v", e.decisions)
	}
}

func TestWorkerApprovalEventBindsOriginalAction(t *testing.T) {
	card := api.Approval{ID: "approval-id", TaskID: "task", TurnKey: "turn", Target: "private-target", Action: "permission", Choices: []api.Choice{{ID: "ok", Scope: "once"}}}
	message := func() api.Submission {
		event := approvalEvent(card)
		return (api.SystemMessage{ID: api.WorkerInteractionMessageID("approval", card.ID), Source: api.SystemWorkerApproval, Interaction: &event}).NativeInput()
	}
	original := message()
	card.Title, card.TitleKey, card.SeenAt = "localized", "another", 42
	if next := message(); original.SystemFingerprint != next.SystemFingerprint || strings.Contains(next.Text, card.Target) {
		t.Fatal("private card or presentation affected the notice")
	}
	card.Choices[0].Scope = "session"
	if next := message(); next.Text != original.Text || next.SystemFingerprint == original.SystemFingerprint {
		t.Fatal("missed decision scope change")
	}
}

func TestApprovalReceiptCannotConfirmDifferentTaskOrChoice(t *testing.T) {
	card := api.Approval{ID: "original", TaskID: "one", Owner: "task", Status: "pending", Action: "read", Target: "fixture", Choices: []api.Choice{{ID: "allow", Scope: "once"}}}
	e := &workerApprovalEngine{testEngine: newTestEngine(), snapshot: api.Snapshot{CanSend: true, Approvals: []api.Approval{card}}}
	a, _ := fixtureApp(t, e, Host{})
	startNoticeResident(t, a)
	a.observeWorkerApprovalNotice(t.Context(), e.snapshot)
	accepted := func(v api.Approval) bool {
		return a.companion.AcceptedSystemMessage(workerInteractionMessage("approval", approvalEvent(v)))
	}
	if !accepted(card) {
		t.Fatal("missing accepted proof")
	}
	changed := card
	changed.TaskID = "two"
	if accepted(changed) {
		t.Fatal("other task inherited notice")
	}
	changed = card
	changed.Choices = []api.Choice{{ID: "decline", Scope: "deny"}}
	if accepted(changed) {
		t.Fatal("changed choices inherited notice")
	}
}

func TestRetainedConversationDecisionRoutesToOriginalOwner(t *testing.T) {
	originalApproval := api.Approval{
		ID: "old-conversation-approval", Owner: "conversation", Status: "pending",
		Title: "Approve original request?", Action: "write", Target: "original/path",
		Details: "native payload",
		Choices: []api.Choice{{ID: "allow-once", Scope: "once"}, {ID: "deny-once", Scope: "deny"}},
	}
	workerApproval := api.Approval{
		ID: "old-worker-approval", Owner: "task", TaskID: "worker-task", Status: "pending",
		Choices: []api.Choice{{ID: "allow-once", Scope: "once"}},
	}
	old := &workerApprovalEngine{
		testEngine: newTestEngine(),
		snapshot: api.Snapshot{
			Connection: "ready",
			Approvals:  []api.Approval{originalApproval, workerApproval},
		},
	}
	current := &workerApprovalEngine{
		testEngine: newTestEngine(),
		snapshot:   api.Snapshot{Connection: "ready"},
	}
	a, _ := fixtureApp(t, old, Host{})
	if err := a.Backend.CommitRuntime(t.Context(), backend.RuntimeBinding{Engine: current}, false, func() error {
		a.localWork.SwitchResident("codex", current)
		a.setEngine(current)
		return nil
	}, nil, nil); err != nil {
		t.Fatal(err)
	}

	visible := a.Backend.ChatSnapshot(0, "", "").Snapshot.Approvals
	if len(visible) != 1 || visible[0].ID != originalApproval.ID {
		t.Fatalf("expected retained conversation approval only in chat snapshot: %+v", visible)
	}
	if err := a.Backend.Decide(t.Context(), api.Decision{ID: workerApproval.ID, Choice: "allow-once"}); err == nil || len(old.decisions) != 0 || len(current.decisions) != 0 {
		t.Fatalf("conversation decide bypassed Bot-only Worker approval guard: err=%v old=%+v current=%+v", err, old.decisions, current.decisions)
	}
	if err := a.Backend.Decide(t.Context(), api.Decision{ID: originalApproval.ID, Choice: "allow-once"}); err != nil {
		t.Fatalf("retained conversation decision failed: %v", err)
	}
	if len(current.decisions) != 0 || len(old.decisions) != 1 || old.decisions[0].ID != originalApproval.ID || old.decisions[0].Choice != "allow-once" {
		t.Fatalf("retained conversation decision routed wrong owner: old=%+v current=%+v", old.decisions, current.decisions)
	}
}

func TestWorkerApprovalReadRetainsDispositionsAndDoesNotRedispatch(t *testing.T) {
	resolved := api.Approval{
		ID: "resolved-worker", TaskID: "task-a", Owner: "task", Status: "resolved", HistoryOnly: true,
		Details:    "retained detail payload",
		Choices:    []api.Choice{{ID: "native-allow", Scope: "once"}, {ID: "native-deny", Scope: "deny"}},
		Resolution: &api.ApprovalResolution{Outcome: "allowed", Scope: "once", ChoiceID: "native-allow"},
	}
	uncertain := api.Approval{
		ID: "unknown-worker", TaskID: "task-b", Owner: "task", Status: "unknown",
		Details: "uncertain payload",
		Choices: []api.Choice{{ID: "native-allow", Scope: "once"}},
	}
	pendingOffline := api.Approval{
		ID: "offline-pending", TaskID: "task-c", Owner: "task", Status: "pending",
		Choices: []api.Choice{{ID: "native-allow", Scope: "once"}},
	}
	old := &workerApprovalEngine{
		testEngine: newTestEngine(),
		snapshot: api.Snapshot{
			Connection: "offline",
			Approvals:  []api.Approval{resolved, uncertain, pendingOffline},
		},
	}
	current := &workerApprovalEngine{
		testEngine: newTestEngine(),
		snapshot:   api.Snapshot{Connection: "ready", CanSend: true},
	}
	a, _ := fixtureApp(t, current, Host{})
	a.localWork.mu.Lock()
	a.localWork.owners["codex"] = old
	a.localWork.mu.Unlock()
	startNoticeResident(t, a)
	a.companion.ConfigureWorkerInteractions(a)

	listed := a.companion.CallTool(t.Context(), "interactions", json.RawMessage(`{"request":{"type":"list"}}`))
	if listed.IsError {
		t.Fatalf("list failed: %+v", listed)
	}
	data := listed.StructuredContent["data"].(map[string]any)
	if got := data["approvals"].([]api.Approval); len(got) != 0 {
		t.Fatalf("non-live approvals leaked into pending list: %+v", got)
	}

	readResolved := a.companion.CallTool(t.Context(), "interactions", json.RawMessage(`{"request":{"type":"read","kind":"approval","id":"resolved-worker"}}`))
	gotResolved, ok := readResolved.StructuredContent["data"].(api.Approval)
	if readResolved.IsError || !ok || gotResolved.Status != "resolved" || !gotResolved.HistoryOnly ||
		gotResolved.Resolution == nil || gotResolved.Resolution.ChoiceID != "native-allow" ||
		gotResolved.Details != resolved.Details || len(gotResolved.Choices) != 2 {
		t.Fatalf("resolved Worker approval omitted or mutated: %+v", readResolved)
	}

	readUnknown := a.companion.CallTool(t.Context(), "interactions", json.RawMessage(`{"request":{"type":"read","kind":"approval","id":"unknown-worker"}}`))
	gotUnknown, ok := readUnknown.StructuredContent["data"].(api.Approval)
	if readUnknown.IsError || !ok || gotUnknown.Status != "unknown" || gotUnknown.Details != uncertain.Details {
		t.Fatalf("unknown Worker approval omitted or mutated: %+v", readUnknown)
	}

	readOffline := a.companion.CallTool(t.Context(), "interactions", json.RawMessage(`{"request":{"type":"read","kind":"approval","id":"offline-pending"}}`))
	if !readOffline.IsError {
		t.Fatalf("offline pending approval should remain unavailable: %+v", readOffline)
	}

	for _, id := range []string{"resolved-worker", "unknown-worker"} {
		res := a.companion.CallTool(t.Context(), "interactions", json.RawMessage(`{"request":{"type":"decide","approval":"`+id+`","choice":"native-allow"}}`))
		got, ok := res.StructuredContent["data"].(api.Approval)
		if !ok || got.ID != id {
			t.Fatalf("decide on %s did not return retained receipt: %+v", id, res)
		}
	}
	if len(old.decisions) != 0 || len(current.decisions) != 0 {
		t.Fatalf("non-pending Worker approval redispatched: old=%+v current=%+v", old.decisions, current.decisions)
	}
}
