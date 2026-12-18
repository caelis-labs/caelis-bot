package app

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/tasks"
	"github.com/caelis-labs/caelis-bot/internal/textchannel"
)

func TestWorkerAsyncQuestionReachesGuardianAndAnswersOriginalWork(t *testing.T) {
	e := &workerApprovalEngine{testEngine: newTestEngine(), snapshot: api.Snapshot{CanSend: true}}
	a, root := fixtureApp(t, e, Host{})
	startNoticeResident(t, a)
	owner := &workerFixture{runtime: "codex", states: map[string]api.WorkState{}}
	pool := workPool(root, "codex", map[string]*workerFixture{"codex": owner})
	manager, err := tasks.Open(filepath.Join(root, "task-questions.json"), filepath.Join(root, "Tasks"), "codex", pool, owner, a.Backend.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	wireTestWorkers(t, a, pool)
	a.tasks = manager
	work, err := manager.StartTask(t.Context(), api.TaskStart{RequestID: "worker-start-123", Title: "问问题", Prompt: "请提问", Workspace: root})
	if err != nil {
		t.Fatal(err)
	}
	state := owner.states[work.ID]
	item := api.Item{ID: "worker-question:native", TurnKey: "worker-turn", Kind: "assistant", Status: "completed", AsyncCallID: "native-worker-call", AsyncQuestions: []api.AsyncQuestion{{Title: "请选择", Options: []string{"甲", "乙"}}}}
	state.AsyncQuestions = []api.Item{item}
	owner.states[work.ID] = state
	a.observeWorkerQuestions(t.Context())
	a.observeWorkerQuestions(t.Context())
	questions := a.WorkerQuestions()
	if len(questions) != 1 || questions[0].ID != "Q1" || questions[0].TaskID != work.ID || questions[0].Options[1] != "乙" || len(e.reports) != 1 || !strings.Contains(e.reports[0].Text, "Q1") {
		t.Fatalf("Worker question did not reach Bot once: %+v reports=%+v", questions, e.reports)
	}
	for _, v := range a.Backend.ChatSnapshot(0, "", "").Snapshot.Items {
		if v.ID == item.ID || strings.Contains(v.Text, "[Q1]") {
			t.Fatal("raw Worker question bypassed Bot into user chat", v)
		}
	}
	feedback := a.textControl.Handle(t.Context(), textchannel.Inbound{Channel: "telegram", Conversation: "paired", ID: "tg-worker-answer", Text: "/answer Q1 2"}, api.Snapshot{Connection: "offline"})
	if !strings.Contains(feedback, "已提交") || owner.sends != 1 || !strings.Contains(owner.lastPrompt, `"answer":"乙"`) || !strings.Contains(owner.lastPrompt, `"questionItemId":"[\"request_user_input_async\",\"native-worker-call\",0]"`) {
		t.Fatalf("original Worker did not receive exact answer: %q sends=%d prompt=%q", feedback, owner.sends, owner.lastPrompt)
	}
	if r, _ := a.AnswerWorkerQuestion(t.Context(), questions[0].ID+"@"+questions[0].Binding, "甲", "bot-contender"); r.Outcome != "rejected" || owner.sends != 1 {
		t.Fatal("Bot claimed the Telegram reply", r)
	}
	duplicate := a.textControl.Handle(t.Context(), textchannel.Inbound{Channel: "weixin", Conversation: "paired", ID: "wx-stale-answer", Text: "/answer Q1 2"}, api.Snapshot{Connection: "offline"})
	if !strings.Contains(duplicate, "已提交") || owner.sends != 1 {
		t.Fatal("duplicate Worker answer dispatched", duplicate, owner.sends)
	}
	for _, v := range a.Backend.ChatSnapshot(0, "", "").Snapshot.Items {
		if v.ID == item.ID || strings.Contains(v.Text, "[Q1]") {
			t.Fatal("answered Worker question leaked into user chat", v)
		}
	}
}

func TestChangedWorkerQuestionGenerationGetsNewPrivateNotice(t *testing.T) {
	e := &workerApprovalEngine{testEngine: newTestEngine(), snapshot: api.Snapshot{CanSend: true}}
	a, root := fixtureApp(t, e, Host{})
	startNoticeResident(t, a)
	owner := &workerFixture{runtime: "codex", states: map[string]api.WorkState{}}
	pool := workPool(root, "codex", map[string]*workerFixture{"codex": owner})
	wireTestWorkers(t, a, pool)
	item := api.Item{ID: "worker-question:changed", TurnKey: "worker-turn", Kind: "assistant", AsyncCallID: "native-call", AsyncQuestions: []api.AsyncQuestion{{Title: "选择", Options: []string{"甲", "乙"}}}}
	owner.states["work-one"] = api.WorkState{Task: api.Task{ID: "work-one", Title: "任务"}, AsyncQuestions: []api.Item{item}}
	a.observeWorkerQuestions(t.Context())
	item.AsyncQuestions[0].Options[1] = "丙"
	owner.states["work-one"] = api.WorkState{Task: api.Task{ID: "work-one", Title: "任务"}, AsyncQuestions: []api.Item{item}}
	a.observeWorkerQuestions(t.Context())
	if next := a.WorkerQuestions(); len(next) != 1 || next[0].ID != "Q2" || len(e.reports) != 2 || !strings.Contains(e.reports[1].Text, "Q2") {
		t.Fatalf("changed Worker question did not get its own report: %+v reports=%+v", next, e.reports)
	}
}

func TestWorkerQuestionNoticeSurvivesTaskRename(t *testing.T) {
	e := &workerApprovalEngine{testEngine: newTestEngine(), snapshot: api.Snapshot{CanSend: true}}
	var reported []error
	a, root := fixtureApp(t, e, Host{ReportError: func(err error) { reported = append(reported, err) }})
	startNoticeResident(t, a)
	owner := &workerFixture{runtime: "codex", states: map[string]api.WorkState{}}
	wireTestWorkers(t, a, workPool(root, "codex", map[string]*workerFixture{"codex": owner}))
	item := api.Item{ID: "worker-question:original", TurnKey: "worker-turn", Kind: "assistant", AsyncCallID: "original-call", AsyncQuestions: []api.AsyncQuestion{{Title: "Choose", Options: []string{"A", "B"}}}}
	for _, title := range []string{"", "First title", "Renamed task"} {
		owner.states["work-one"] = api.WorkState{Task: api.Task{ID: "work-one", Title: title}, AsyncQuestions: []api.Item{item}}
		a.observeWorkerQuestions(t.Context())
	}
	if len(reported) != 0 || len(e.reports) != 1 {
		t.Fatal("title changed delivery identity", reported, e.reports)
	}
	if got := a.WorkerQuestions(); len(got) != 1 || got[0].TaskTitle != "Renamed task" {
		t.Fatal("original question lost current title", got)
	}
}

func TestWorkerQuestionPredispatchRejectionKeepsFieldAnswerable(t *testing.T) {
	e := &workerApprovalEngine{testEngine: newTestEngine(), snapshot: api.Snapshot{CanSend: true}}
	a, root := fixtureApp(t, e, Host{})
	startNoticeResident(t, a)
	owner := &workerFixture{runtime: "codex", states: map[string]api.WorkState{}}
	pool := workPool(root, "codex", map[string]*workerFixture{"codex": owner})
	manager, err := tasks.Open(filepath.Join(root, "task-questions.json"), filepath.Join(root, "Tasks"), "codex", pool, owner, a.Backend.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	wireTestWorkers(t, a, pool)
	a.tasks = manager
	work, err := manager.StartTask(t.Context(), api.TaskStart{RequestID: "worker-start-456", Title: "问问题", Prompt: "请提问", Workspace: root})
	if err != nil {
		t.Fatal(err)
	}
	state := owner.states[work.ID]
	item := api.Item{ID: "worker-question:preflight", TurnKey: "worker-turn", Kind: "assistant", Status: "completed", AsyncCallID: "native-worker-call", AsyncQuestions: []api.AsyncQuestion{{Title: "请选择", Options: []string{"甲", "乙"}}}}
	state.AsyncQuestions = []api.Item{item}
	state.Task.Status = "unknown"
	owner.states[work.ID] = state
	a.observeWorkerQuestions(t.Context())
	first := a.textControl.Handle(t.Context(), textchannel.Inbound{Channel: "telegram", Conversation: "paired", ID: "preflight-one", Text: "/answer Q1 1"}, api.Snapshot{})
	if !strings.Contains(first, "未提交") || owner.sends != 0 || a.textControl.AsyncButtonQuestions(item.ID)[0].State != "" {
		t.Fatalf("predispatch rejection fenced original field: %q, sends=%d", first, owner.sends)
	}
	state.Task.Status = "working"
	owner.states[work.ID] = state
	second := a.textControl.Handle(t.Context(), textchannel.Inbound{Channel: "telegram", Conversation: "paired", ID: "preflight-two", Text: "/answer Q1 2"}, api.Snapshot{})
	if !strings.Contains(second, "已提交") || owner.sends != 1 {
		t.Fatalf("same field could not retry after recovery: %q, sends=%d", second, owner.sends)
	}
}

func TestPresentedWorkerQuestionUsesOneDurableStateInChat(t *testing.T) {
	e := &workerApprovalEngine{testEngine: newTestEngine(), snapshot: api.Snapshot{CanSend: true}}
	a, root := fixtureApp(t, e, Host{})
	startNoticeResident(t, a)
	owner := &workerFixture{runtime: "codex", states: map[string]api.WorkState{}}
	wireTestWorkers(t, a, workPool(root, "codex", map[string]*workerFixture{"codex": owner}))
	item := api.Item{ID: "worker-question:presented", TurnKey: "run", Kind: "assistant", AsyncCallID: "native-original", AsyncQuestions: []api.AsyncQuestion{{Title: "Choose", Options: []string{"One", "Two"}}}}
	owner.states["work"] = api.WorkState{Runtime: "codex", Task: api.Task{ID: "work", Title: "Source task", Status: "working"}, AsyncQuestions: []api.Item{item}}
	a.observeWorkerQuestions(t.Context())
	receipt, err := a.PresentWorkerQuestion(t.Context(), "Q1", nil)
	if err != nil || receipt.Outcome != "accepted" {
		t.Fatal(receipt, err)
	}
	snapshot := a.Backend.ChatSnapshot(0, "", "").Snapshot
	var card api.QuestionCard
	for _, i := range snapshot.Items {
		if i.ID == item.ID {
			card = i.QuestionCards[0]
		}
	}
	if card.TaskTitle != "Source task" || card.State != "" || card.Binding == "" {
		t.Fatal(card)
	}
	_ = a.Backend.DismissQuestion(t.Context(), card.ShortID, card.Binding, "dismiss-original")
	updated := a.Backend.ChatSnapshot(snapshot.Revision, snapshot.BotStatus, snapshot.ProcessEpoch)
	if !updated.Changed {
		t.Fatal("lifecycle revision did not invalidate cache")
	}
	for _, i := range updated.Snapshot.Items {
		if i.ID == item.ID && i.QuestionCards[0].State != "dismissed" {
			t.Fatal("cached question remained pending", i)
		}
	}
	if a.WorkerQuestions()[0].State != "dismissed" || owner.sends != 0 {
		t.Fatal("Worker state split or close sent an answer")
	}
	// Re-observing the original native item cannot revive it.
	a.observeWorkerQuestions(t.Context())
	if a.WorkerQuestions()[0].State != "dismissed" {
		t.Fatal("native replay revived question")
	}
}

func TestWorkerAnswerUsesOriginalTaskWhenResidentAdmissionIsIdle(t *testing.T) {
	e := &workerApprovalEngine{testEngine: newTestEngine(), snapshot: api.Snapshot{CanSend: true}}
	a, root := fixtureApp(t, e, Host{})
	startNoticeResident(t, a)
	owner := &workerFixture{runtime: "codex", states: map[string]api.WorkState{}}
	pool := workPool(root, "codex", map[string]*workerFixture{"codex": owner})
	wireTestWorkers(t, a, pool)
	manager, err := tasks.Open(filepath.Join(root, "idle-questions.json"), filepath.Join(root, "Tasks"), "codex", pool, owner, a.Backend.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	a.tasks = manager
	work, err := manager.StartTask(t.Context(), api.TaskStart{RequestID: "idle-original-start", Title: "Original", Prompt: "Original", Workspace: root})
	if err != nil {
		t.Fatal(err)
	}
	state := owner.states[work.ID]
	item := api.Item{ID: "original-idle-question", TurnKey: "original-turn", Kind: "assistant", AsyncCallID: "original-call", AsyncQuestions: []api.AsyncQuestion{{Title: "Machine?"}}}
	state.AsyncQuestions = []api.Item{item}
	owner.states[work.ID] = state
	a.observeWorkerQuestions(t.Context())
	owner.reject = true // No resident activation may authorize new work.
	feedback := a.textControl.Handle(t.Context(), textchannel.Inbound{Channel: "desktop", Conversation: "local", ID: "idle-user-answer", Text: "/answer Q1 Wall"}, api.Snapshot{})
	if !strings.Contains(feedback, "已提交") || owner.sends != 1 || !strings.Contains(owner.lastPrompt, `"answer":"Wall"`) {
		t.Fatal("idle resident blocked original answer", feedback, owner.sends)
	}
	if _, err = manager.StartTask(t.Context(), api.TaskStart{RequestID: "idle-unauthorized-start", Title: "New", Prompt: "New", Workspace: root}); err == nil {
		t.Fatal("new work bypassed activation")
	}
}
