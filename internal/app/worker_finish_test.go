package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/bot"
	"github.com/caelis-labs/caelis-bot/internal/tasks"
	"github.com/caelis-labs/caelis-bot/internal/textchannel"
)

type summaryOwner struct {
	*answerReceiptOwner
	resident     *bot.Runtime
	approvals    []api.Approval
	receipt      string
	revision     string
	messages     []api.TaskConversationMessage
	messageReads int
	duringRead   func()
	readErr      error
}

func (w *summaryOwner) ObserveWork(_ context.Context, id string) (api.WorkObservation, error) {
	return api.WorkObservation{State: w.states[id], Revision: w.revision, Approvals: w.approvals}, nil
}

func (w *summaryOwner) ReadWorkOperation(_ context.Context, q api.WorkOperationQuery) (api.WorkOperation, error) {
	return api.WorkOperation{WorkOperationQuery: q, Outcome: w.receipt}, nil
}

func (w *summaryOwner) ReadWorkConversation(context.Context, string) ([]api.TaskConversationMessage, error) {
	w.messageReads++
	if w.duringRead != nil {
		w.duringRead()
		w.duringRead = nil
	}
	return w.messages, w.readErr
}

func newSummaryWorker(t *testing.T) (*Application, *summaryOwner, string, func(map[string]any) api.ToolResult) {
	t.Helper()
	a, root := fixtureApp(t, newTestEngine(), Host{})
	base := &workerFixture{runtime: "codex", states: map[string]api.WorkState{}}
	owner := &summaryOwner{answerReceiptOwner: &answerReceiptOwner{workerFixture: base}, revision: "1",
		messages: []api.TaskConversationMessage{{ID: "first", Role: "user", Text: "fixture"}, {ID: "last", Role: "assistant", Text: "done"}}}
	pool := workPool(root, "codex", map[string]*workerFixture{"codex": base})
	pool.resident = owner
	wireTestWorkers(t, a, pool)
	m, err := tasks.Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), "codex", pool, owner, a.Backend.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	a.tasks = m
	a.configureInteractionLifecycle(m)
	resident, err := bot.NewForRuntime(filepath.Join(root, "bot.json"), "codex", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := resident.ConfigureTasks(m, nil); err != nil {
		t.Fatal(err)
	}
	resident.ConfigureWorkerInteractions(a)
	owner.resident = resident
	work, err := m.StartTask(t.Context(), api.TaskStart{RequestID: "summary-start", Prompt: "fixture", Workspace: root})
	if err != nil {
		t.Fatal(err)
	}
	state := base.states[work.ID]
	state.Runtime, state.Activity, state.Task.Status, state.Task.Result = "codex", "idle", "completed", "done"
	base.states[work.ID] = state
	return a, owner, work.ID, func(q map[string]any) api.ToolResult {
		q["task"] = work.ID
		request, _ := json.Marshal(map[string]any{"request": q})
		return resident.CallTool(t.Context(), "bot_tasks", request)
	}
}

func TestProductSummaryBindsOrderedHistoryAcrossPages(t *testing.T) {
	for _, change := range []string{"backfill", "same-prefix-tail", "message-id", "execution-during-read", "tail-after-last-page", "execution-during-summary", "history-unavailable"} {
		t.Run(change, func(t *testing.T) {
			a, owner, id, call := newSummaryWorker(t)
			state := owner.states[id]
			state.Task.Result = strings.Repeat("x", 6000)
			owner.states[id] = state
			owner.messages[1].Text = state.Task.Result + " original tail"
			first := call(map[string]any{"type": "read", "view": "full", "limit": 1})
			fp, _ := first.StructuredContent["resultFingerprint"].(string)
			if first.IsError || fp == "" || first.StructuredContent["data"].(map[string]any)["nextOffset"] != 1 {
				t.Fatal("missing identified first page")
			}
			page := func() api.ToolResult {
				return call(map[string]any{"type": "read", "view": "full", "limit": 1, "offset": 1, "resultFingerprint": fp})
			}
			switchExecution := func() {
				state.ExecutionKey = "turn-b"
				owner.states[id] = state
			}
			switch change {
			case "backfill":
				owner.messages = append([]api.TaskConversationMessage{{ID: "late", Role: "assistant", Text: "earlier"}}, owner.messages...)
			case "same-prefix-tail":
				owner.messages[1].Text = state.Task.Result + " changed tail"
			case "message-id":
				owner.messages[0].ID = "new-identity"
			case "execution-during-read":
				owner.duringRead = switchExecution // Even byte-identical results cannot cross executions.
			}
			second := page()
			switch change {
			case "tail-after-last-page", "execution-during-summary", "history-unavailable":
				if second.IsError || second.StructuredContent["resultFingerprint"] != fp {
					t.Fatal("stable second page lost its binding")
				}
				switch change {
				case "tail-after-last-page":
					owner.messages[1].Text = state.Task.Result + " revised after verification"
				case "execution-during-summary":
					owner.duringRead = switchExecution
				case "history-unavailable":
					owner.readErr = errors.New("fixture history unavailable")
				}
			default:
				if !second.IsError || !strings.Contains(second.Content[0]["text"], "observation_changed") || second.OnDelivery != nil {
					t.Fatal("mixed histories on a bound continuation")
				}
			}
			if owner.messageReads != 2 {
				t.Fatal("extra history read per page")
			}
			out := call(map[string]any{"type": "observe", "view": "summary", "resultFingerprint": fp})
			if out.IsError || out.StructuredContent["data"].(map[string]any)["finishToken"] != "" || out.OnDelivery != nil || a.workerStates()[0].TaskEnded || owner.messageReads != 3 {
				t.Fatal("unverified result allowed finish or summary repeated history reads")
			}
		})
	}
}

func TestProductSummaryRequiresRegisteredFieldsAndCurrentResult(t *testing.T) {
	a, owner, id, call := newSummaryWorker(t)
	m := a.tasks
	read := func() string {
		t.Helper()
		out := call(map[string]any{"type": "read", "view": "full"})
		fp, _ := out.StructuredContent["resultFingerprint"].(string)
		if out.IsError || fp == "" {
			t.Fatal("missing full result fingerprint")
		}
		return fp
	}
	observe := func(fp string) map[string]any {
		t.Helper()
		out := call(map[string]any{"type": "observe", "view": "summary", "resultFingerprint": fp})
		if out.IsError {
			t.Fatal("summary failed")
		}
		data := out.StructuredContent["data"].(map[string]any)
		view := data["task"].(map[string]any)
		if view["awaitingInput"] != nil || view["inputPending"] != nil {
			t.Fatal("summary inferred input state from absent workbench or mutation evidence")
		}
		return data
	}
	state := owner.states[id]
	item := api.Item{ID: "first-question", Kind: "assistant", TurnKey: "turn", AsyncCallID: "call", AsyncQuestions: []api.AsyncQuestion{{Title: "First?", Options: []string{"OK"}}, {Title: "Second?", Options: []string{"OK"}}}}
	state.AsyncQuestions = []api.Item{item}
	owner.states[id] = state
	checkUnregistered := func(id string) string {
		t.Helper()
		fp := read()
		data := observe(fp)
		if data["pendingQuestions"] != nil || data["unconfirmedAnswers"] != nil || data["finishToken"] != "" || len(a.textControl.AsyncButtonQuestions(id)) != 0 || a.workerStates()[0].TaskEnded {
			t.Fatal("unregistered question treated as settled or modified by observation")
		}
		return fp
	}
	fp := checkUnregistered(item.ID)
	if !a.reconcileWorkerQuestions(a.workerStates()) {
		t.Fatal("question registration failed")
	}
	for i, q := range a.textControl.AsyncButtonQuestions(item.ID) {
		if data := observe(fp); data["pendingQuestions"] != 2-i || data["unconfirmedAnswers"] != 0 || data["task"].(map[string]any)["statusCurrent"] != true {
			t.Fatal("pending count did not follow individual fields")
		}
		receipt, err := a.AnswerWorkerQuestion(t.Context(), q.ShortID+"@"+q.Fingerprint, "1", "fixture-answer-"+q.ShortID)
		if err != nil || receipt.Outcome != "accepted" {
			t.Fatal("fixture answer failed", err)
		}
	}
	settled := observe(fp)
	if settled["pendingQuestions"] != 0 || settled["finishToken"] != api.TaskFinishToken(state) {
		t.Fatal("retained answers were counted as pending")
	}
	later := api.Item{ID: "later-question", Kind: "assistant", TurnKey: "turn", AsyncCallID: "later-call", AsyncQuestions: []api.AsyncQuestion{{Title: "Still needed?"}}}
	state.AsyncQuestions = []api.Item{item, later}
	owner.states[id] = state
	fp = checkUnregistered(later.ID)
	if !call(map[string]any{"type": "finish", "token": settled["finishToken"]}).IsError || a.workerStates()[0].TaskEnded {
		t.Fatal("old finish closed a newly observed question")
	}
	if !a.reconcileWorkerQuestions(a.workerStates()) || observe(fp)["pendingQuestions"] != 1 || a.textControl.AsyncButtonQuestions(later.ID)[0].State != "" {
		t.Fatal("necessary question did not remain open")
	}
	// The caller inspected the temporary question and deemed it obsolete.
	// Only the adapter counter advanced before cleanup.
	owner.revision = "2"
	if call(map[string]any{"type": "finish", "token": observe(fp)["finishToken"]}).IsError || a.textControl.AsyncButtonQuestions(later.ID)[0].Reason != "task_completed" {
		t.Fatal("explicit cleanup did not reach the finish observer")
	}

	first := call(map[string]any{"type": "read", "view": "full", "limit": 1})
	if first.IsError || first.StructuredContent["resultFingerprint"] != fp || first.StructuredContent["data"].(map[string]any)["nextOffset"] != 1 {
		t.Fatal("expected an identified first page")
	}
	state.ExecutionKey = "next-execution"
	owner.states[id] = state
	page := call(map[string]any{"type": "read", "view": "full", "limit": 1, "offset": 1, "resultFingerprint": first.StructuredContent["resultFingerprint"]})
	if !page.IsError || !strings.Contains(page.Content[0]["text"], "observation_changed") || page.OnDelivery != nil || observe(fp)["finishToken"] != "" {
		t.Fatal("mixed two completed executions across pages")
	}
	later.ID, later.TurnKey, later.AsyncCallID = "still-open", "next-turn", "next-call"
	state.AsyncQuestions = []api.Item{later}
	owner.states[id] = state
	if !a.reconcileWorkerQuestions(a.workerStates()) {
		t.Fatal("failed to register the continuation question")
	}
	fp = read()
	prior := observe(fp)
	if prior["finishToken"] != api.TaskFinishToken(state) || prior["pendingQuestions"] != 1 {
		t.Fatal("expected a valid token before the follow-up")
	}
	owner.outcome = "unknown"
	in := api.TaskMessage{ID: id, RequestID: "uncertain-followup", Prompt: "continue"}
	if _, err := m.SendTask(api.WithWorkerUserMessage(t.Context(), in), in); err != nil || m.WorkerPendingFollowup(id) != in.RequestID {
		t.Fatal("fixture did not retain an unresolved follow-up", err)
	}
	if data := observe(fp); data["task"].(map[string]any)["statusCurrent"] != false || data["finishToken"] != "" {
		t.Fatal("unconfirmed follow-up treated as current completion")
	}
	finish := call(map[string]any{"type": "finish", "token": prior["finishToken"]})
	cards := a.textControl.AsyncButtonQuestions(later.ID)
	if !finish.IsError || !strings.Contains(finish.Content[0]["text"], "task_finish_unconfirmed") || a.workerStates()[0].TaskEnded || len(cards) != 1 || cards[0].State != "" || cards[0].Reason != "" || m.WorkerPendingFollowup(id) != in.RequestID {
		t.Fatal("a prior token closed the task or changed the pending question or follow-up receipt")
	}
	if out := call(map[string]any{"type": "read", "view": "full"}); out.IsError || out.StructuredContent["resultFingerprint"] != nil {
		t.Fatal("unconfirmed follow-up should leave history readable without proof of completion")
	}
}

func TestProductFinishClosesQuestionAndPersistsAcrossRestart(t *testing.T) {
	e := &workerApprovalEngine{testEngine: newTestEngine(), snapshot: api.Snapshot{CanSend: true}}
	a, root := fixtureApp(t, e, Host{})
	startNoticeResident(t, a)
	owner := &workerFixture{runtime: "codex", states: map[string]api.WorkState{}}
	pool := workPool(root, "codex", map[string]*workerFixture{"codex": owner})
	wireTestWorkers(t, a, pool)
	open := func() *tasks.Manager {
		m, err := tasks.Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), "codex", pool, owner, a.Backend.Snapshot)
		if err != nil {
			t.Fatal(err)
		}
		m.SetFinishedObserver(a.reconcileFinishedQuestions)
		a.tasks = m
		a.Backend.ConfigureWorkerTaskView(m)
		a.Backend.ConfigureWorkerQuestions(a.textControl.WorkerQuestionCards, a.textControl.WorkerPendingInputTasks)
		return m
	}
	m := open()
	work, err := m.StartTask(t.Context(), api.TaskStart{RequestID: "finish-start", Title: "Redacted work", Prompt: "Original prompt unchanged", Workspace: root})
	if err != nil {
		t.Fatal(err)
	}
	state := owner.states[work.ID]
	state.Runtime = "codex"
	state.ExecutionKey = "native-generation-one"
	state.Activity = "idle"
	state.Task.Status = "completed"
	state.AsyncQuestions = []api.Item{{ID: "question", TurnKey: "native-question-turn", Kind: "assistant", AsyncCallID: "call", AsyncQuestions: []api.AsyncQuestion{{Title: "Original question?", Options: []string{"Original option"}}}}}
	owner.states[work.ID] = state
	a.observeWorkerQuestions(t.Context())
	if len(a.WorkerQuestions()) != 1 || a.WorkerQuestions()[0].State != "" {
		t.Fatal("completed turn lost valid pending question")
	}
	if list := a.Backend.WorkerTasks(); len(list) != 1 || !list[0].AwaitingInput || list[0].Status != "completed" {
		t.Fatal("workbench did not retain the completed turn with pending input", list)
	}
	finishedSnapshot := state
	finishedSnapshot.TaskEnded = true
	token := api.TaskFinishToken(state)
	if _, err := m.FinishTask(t.Context(), work.ID, "stale-token"); err == nil {
		t.Fatal("stale inspection finished task")
	}
	if _, err := m.FinishTask(t.Context(), work.ID, token); err != nil {
		t.Fatal(err)
	}
	if got := a.WorkerQuestions()[0]; got.State != "expired" || got.Reason != "task_completed" {
		t.Fatal("product finish did not close card", got)
	}
	if list := a.Backend.WorkerTasks(); len(list) != 1 || list[0].AwaitingInput {
		t.Fatal("workbench kept finished input pending", list)
	}
	m = open()
	a.observeWorkerQuestions(t.Context())
	if !a.workerStates()[0].TaskEnded || a.WorkerQuestions()[0].State != "expired" {
		t.Fatal("restart lost explicit finish")
	}
	// New native execution can produce a new question. The previous card stays closed.
	state.ExecutionKey = "native-generation-two"
	state.TurnKey = "new-turn"
	state.Task.Status = "working"
	state.Activity = "active"
	oldQuestion := state.AsyncQuestions[0]
	state.AsyncQuestions = append([]api.Item(nil), state.AsyncQuestions...)
	state.AsyncQuestions[0].ID = "new-question"
	state.AsyncQuestions[0].TurnKey = "new-turn"
	state.AsyncQuestions[0].AsyncCallID = "new-call"
	state.AsyncQuestions = append(state.AsyncQuestions, oldQuestion)
	owner.states[work.ID] = state
	a.observeWorkerQuestions(t.Context())
	a.observeWorkerQuestions(t.Context())
	// The original finish callback may arrive after terminal continuation admitted Q2.
	if err := a.reconcileFinishedQuestions(finishedSnapshot); err != nil {
		t.Fatal(err)
	}
	pending := 0
	for _, q := range a.WorkerQuestions() {
		if q.State == "" {
			pending++
		}
	}
	if pending != 1 || a.workerStates()[0].TaskEnded {
		t.Fatal("finish leaked into new execution")
	}
	if _, err := m.FinishTask(t.Context(), work.ID, token); err == nil {
		t.Fatal("old token finished later generation")
	}
	if len(e.reports) != 2 || !strings.Contains(e.reports[1].Text, "Q2") {
		t.Fatal("new question not notified exactly once", e.reports)
	}
	// Reopen both persisted controller and Manager. The original closed question
	// stays closed; the accepted private wakeup must not be resent.
	a.textControl, err = textchannel.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	a.textControl.SetAsyncWorkAnswerer(a.answerWorkerQuestion)
	a.Backend.SetQuestionLifecycle(a.textControl.ProjectQuestions, a.textControl.Revision, a.textControl.DismissQuestion)
	wireTestWorkers(t, a, pool)
	m = open()
	a.observeWorkerQuestions(t.Context())
	if len(e.reports) != 2 {
		t.Fatal("restart repeated question notice")
	}
	var current api.WorkerQuestion
	for _, q := range a.WorkerQuestions() {
		if q.State == "" {
			current = q
		} else if q.ID == "Q1" && q.State != "expired" {
			t.Fatal("closed original question revived")
		}
	}
	if current.ID != "Q2" {
		t.Fatal("current question missing after restart", current)
	}
	if receipt, err := a.PresentWorkerQuestion(t.Context(), current.ID, nil); err != nil || receipt.Outcome != "accepted" {
		t.Fatal(receipt, err)
	}
	found := false
	for _, item := range a.Backend.ChatSnapshot(0, "", "").Snapshot.Items {
		for _, card := range item.QuestionCards {
			if card.ShortID == current.ID && card.State == "" {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("new question did not reach Bot chat card")
	}
	if _, err := a.AnswerWorkerQuestion(t.Context(), current.ID+"@"+current.Binding, "1", "original-answer-operation"); err != nil {
		t.Fatal(err)
	}
	if owner.sends != 1 || !strings.Contains(owner.lastPrompt, `[\"request_user_input_async\",\"new-call\",0]`) {
		t.Fatal("answer lost original call binding", owner.lastPrompt)
	}
	if _, err := a.AnswerWorkerQuestion(t.Context(), current.ID+"@"+current.Binding, "1", "original-answer-operation"); err != nil {
		t.Fatal(err)
	}
	if owner.sends != 1 {
		t.Fatal("same answer operation replayed")
	}
}

// Exercise the production-shaped old ledger and real Manager finish boundary,
// rather than manually constructing TaskEnded=true in a controller unit test.
func TestRedactedQ23Q24MigrationThroughProductFinish(t *testing.T) {
	raw, err := os.ReadFile("../textchannel/testdata/v0183-control-redacted.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Control    map[string]json.RawMessage
		Tasks      []struct{ Question, Runtime, ID, Status, Execution, ReportState, QuestionTurn string }
		Provenance struct{ CapturedUTC string }
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	captured, _ := time.Parse(time.RFC3339Nano, f.Provenance.CapturedUTC)
	shift := time.Now().Unix() - captured.Unix()
	type source struct {
		ItemID, TurnKey, CallID, Owner, WorkID, Fingerprint, Title, State, ReplyID string
		Options                                                                    []string
		Index                                                                      int
		IssuedAt                                                                   int64 `json:"issuedAt"`
		ExpiresAt, ClosedAt                                                        int64
	}
	var sources map[string]source
	_ = json.Unmarshal(f.Control["asyncQuestions"], &sources)
	for _, key := range []string{"asyncQuestions", "asyncClosed"} {
		var records map[string]map[string]any
		_ = json.Unmarshal(f.Control[key], &records)
		for _, q := range records {
			for _, stamp := range []string{"issuedAt", "ExpiresAt", "ClosedAt"} {
				if v, ok := q[stamp].(float64); ok && v > 0 {
					q[stamp] = int64(v) + shift
				}
			}
		}
		f.Control[key], _ = json.Marshal(records)
	}
	e := newTestEngine()
	a, root := fixtureApp(t, e, Host{})
	startNoticeResident(t, a)
	controlBytes, _ := json.Marshal(f.Control)
	if err := os.WriteFile(filepath.Join(root, "text-channel-control.json"), controlBytes, 0600); err != nil {
		t.Fatal(err)
	}
	a.textControl, err = textchannel.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	owner := &workerFixture{runtime: "codex", states: map[string]api.WorkState{}}
	for _, task := range f.Tasks {
		q := sources[task.Question]
		owner.states[task.ID] = api.WorkState{Runtime: task.Runtime, ExecutionKey: task.Execution, Activity: "idle", PreviousReportState: task.ReportState, Task: api.Task{ID: task.ID, Title: "Redacted task", Status: task.Status, Outcome: "accepted", Result: "Redacted final result"}, AsyncQuestions: []api.Item{{ID: q.ItemID, TurnKey: q.TurnKey, Kind: "assistant", AsyncCallID: q.CallID, AsyncExpiresAt: q.ExpiresAt + shift, AsyncQuestions: []api.AsyncQuestion{{Title: q.Title, Options: q.Options}}}}}
	}
	pool := workPool(root, "codex", map[string]*workerFixture{"codex": owner})
	wireTestWorkers(t, a, pool)
	m, err := tasks.Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), "codex", pool, owner, a.Backend.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	a.tasks = m
	a.configureInteractionLifecycle(m)
	_ = m.ListTasks()
	a.observeWorkerQuestions(t.Context())
	for _, id := range []string{"Q23", "Q24"} {
		found := false
		for _, q := range a.WorkerQuestions() {
			if q.ID == id && q.State == "" {
				found = true
			}
		}
		if !found {
			t.Fatal("completed old task was prematurely guessed finished", id)
		}
	}
	for _, task := range f.Tasks {
		if task.Question != "Q23" && task.Question != "Q24" {
			continue
		}
		state := owner.states[task.ID]
		if _, err := m.FinishTask(t.Context(), task.ID, api.TaskFinishToken(state)); err != nil {
			t.Fatal(err)
		}
	}
	for _, q := range a.WorkerQuestions() {
		if q.State == "" {
			t.Fatal("explicitly finished migrated question remained actionable", q.ID)
		}
	}
	a.textControl, err = textchannel.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	a.observeWorkerQuestions(t.Context())
	for _, q := range a.WorkerQuestions() {
		if q.State == "" {
			t.Fatal("restart revived migrated question")
		}
	}
}
