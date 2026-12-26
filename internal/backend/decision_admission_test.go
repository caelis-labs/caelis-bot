package backend

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/textchannel"
)

type decisionReceiver struct {
	snapshotEngine
	decisions []api.Decision
	stops     int
}

func (e *decisionReceiver) Decide(ctx context.Context, d api.Decision) error {
	e.decisions = append(e.decisions, d)
	api.ReleaseDecisionAdmission(ctx)
	return nil
}

func (e *decisionReceiver) Interrupt(context.Context) error {
	e.stops++
	return nil
}

func (e *decisionReceiver) DecideRetainedApproval(ctx context.Context, d api.Decision) (bool, error) {
	return true, e.Decide(ctx, d)
}

func (e *decisionReceiver) RetainedApprovalState() ([]api.Approval, uint64) {
	return e.value.Approvals, 1
}

func TestDesktopApprovalBindingsExposeOnlyUserActions(t *testing.T) {
	service := reflect.TypeFor[*Renderer]()
	if service.NumMethod() != reflect.TypeFor[rendererMethods]().NumMethod() {
		t.Fatal("backend receiver exports operations outside the renderer contract")
	}
	for _, name := range []string{"DecideWorkerApproval", "ApprovalURL", "Shutdown", "CurrentRuntimeBinding", "ObserveChat"} {
		if _, ok := service.MethodByName(name); ok {
			t.Errorf("desktop binding exposes host-only %s", name)
		}
	}
	for _, name := range []string{"Decide", "OpenApprovalURL"} {
		if _, ok := service.MethodByName(name); !ok {
			t.Errorf("desktop binding lost user action %s", name)
		}
	}
}

func TestDecisionRequiresOneCurrentConversationRequest(t *testing.T) {
	pending := api.Approval{ID: "original", Owner: "conversation", Status: "pending"}
	history := pending
	history.HistoryOnly = true
	settled := pending
	settled.Status = "resolved"
	worker := pending
	worker.Owner = "task"
	unrecognized := pending
	unrecognized.Owner = "bot"
	for _, tc := range []struct {
		name              string
		current, retained []api.Approval
	}{
		{"missing during recovery", nil, nil},
		{"retained worker", nil, []api.Approval{worker}},
		{"unrecognized owner", []api.Approval{unrecognized}, nil},
		{"history only", []api.Approval{history}, nil},
		{"settled", nil, []api.Approval{settled}},
		{"two owners", []api.Approval{pending}, []api.Approval{pending}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			current, previous := &decisionReceiver{}, &decisionReceiver{}
			current.value.Approvals, previous.value.Approvals = tc.current, tc.retained
			s := NewService(current, nil, nil, nil, nil)
			s.ConfigureWorkerInteractions(previous)
			// A dispatch receiver may already observe a different request.
			// An absent card is never authority to try either runtime.
			err := s.Decide(t.Context(), api.Decision{ID: pending.ID, Choice: "allow"})
			if _, ok := errors.AsType[api.DecisionValidationError](err); !ok || len(current.decisions)+len(previous.decisions) != 0 {
				t.Fatal("decision reached a runtime without one pending conversation request", err)
			}
		})
	}
}

func TestRestartBlocksNewDecisionsButAllowsStop(t *testing.T) {
	for _, tc := range []struct {
		name             string
		worker, retained bool
	}{
		{"resident", false, false},
		{"retained", false, true},
		{"worker", true, false},
		{"retained_worker", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			current, previous := &decisionReceiver{}, &decisionReceiver{}
			s := NewService(current, nil, nil, nil, nil)
			target := current
			if tc.retained {
				target = previous
				s.ConfigureWorkerInteractions(previous)
			}
			card := api.Approval{ID: "original", Owner: "conversation", Status: "pending"}
			decide := s.Decide
			if tc.worker {
				card.Owner = "task"
				decide = func(ctx context.Context, d api.Decision) error { return DecideWorkerApproval(ctx, s, d) }
			}
			target.value.Approvals = []api.Approval{card}
			d := api.Decision{ID: card.ID, Choice: "answer", Answers: map[string][]string{"field": {"original-value"}}}
			if err := s.PrepareRestart(func() error { return nil }); err != nil {
				t.Fatal(err)
			}
			if _, ok := errors.AsType[api.DecisionValidationError](decide(t.Context(), d)); !ok || len(current.decisions)+len(previous.decisions) != 0 {
				t.Fatal("update did not reject the decision before native dispatch")
			}
			if err := s.Interrupt(t.Context()); err != nil || current.stops != 1 || previous.stops != 0 {
				t.Fatal("update blocked or rerouted user Stop", err)
			}
			s.CancelRestart()
			if tc.worker && s.Decide(t.Context(), d) == nil {
				t.Fatal("ordinary conversation acquired Worker approval authority")
			}
			if err := decide(t.Context(), d); err != nil || len(current.decisions)+len(previous.decisions) != 1 ||
				!reflect.DeepEqual(target.decisions, []api.Decision{d}) {
				t.Fatal("original owner did not receive exactly the original decision", err)
			}
		})
	}
}

func TestRestartRefusalLeavesOriginalTextApprovalAvailable(t *testing.T) {
	e := &decisionReceiver{}
	s := NewService(e, nil, nil, nil, nil)
	root := t.TempDir()
	control, err := textchannel.Open(root, s.Decide)
	if err != nil {
		t.Fatal(err)
	}
	card := api.Approval{ID: "original", TurnKey: "turn", Owner: "conversation", Status: "pending",
		Choices: []api.Choice{{ID: "decline", Label: "Decline"}}}
	e.value.Approvals = []api.Approval{card}
	_, id, err := control.Card(card)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.PrepareRestart(func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	in := textchannel.Inbound{Channel: "telegram", Conversation: "owner", ID: "before", Text: "/approve " + id + " 1"}
	control.Handle(t.Context(), in, e.Snapshot())
	s.CancelRestart()
	control, err = textchannel.Open(root, s.Decide)
	if err != nil {
		t.Fatal(err)
	}
	control.Handle(t.Context(), in, e.Snapshot()) // Redelivery cannot apply the refused input.
	if control.DecisionState(card.ID) != "" || len(e.decisions) != 0 {
		t.Fatal("a non-dispatched decision consumed the original approval")
	}
	in.ID = "after"
	control.Handle(t.Context(), in, e.Snapshot())
	if control.DecisionState(card.ID) != "submitted" || len(e.decisions) != 1 ||
		e.decisions[0].ID != card.ID || e.decisions[0].Choice != "decline" {
		t.Fatal("explicit decision after cancellation lost its original target")
	}
}

type approvalPageReceiver struct {
	submissions []api.WorkURLSubmission
}

func (*approvalPageReceiver) WorkerApprovalTaskID(string) (string, error) {
	return "original-task", nil
}

func (*approvalPageReceiver) ReadWorkURL(context.Context, string, string) (api.WorkURLPage, error) {
	return api.WorkURLPage{Revision: "original-revision"}, nil
}

func (f *approvalPageReceiver) SubmitWorkURL(_ context.Context, in api.WorkURLSubmission) (api.WorkOperation, error) {
	f.submissions = append(f.submissions, in)
	return api.WorkOperation{WorkOperationQuery: api.WorkOperationQuery{RequestID: in.RequestID}, Outcome: "accepted"}, nil
}

func (*approvalPageReceiver) ReadWorkURLSubmission(_ context.Context, task, id, request string) (api.WorkOperation, error) {
	op := api.WorkOperation{WorkOperationQuery: api.WorkOperationQuery{
		TaskID: task, RequestID: request, Kind: api.WorkURLSubmitKind,
	}, Outcome: "unknown"}
	if id == "previous-approval" && (request == "prior-request" || request == "accepted-request") {
		op.Fingerprint = api.WorkFingerprint(api.WorkURLSubmission{
			TaskID: task, ApprovalID: id, RequestID: request, Revision: "prior-revision",
		})
		if request == "accepted-request" {
			op.Outcome = "accepted"
		}
	}
	return op, nil
}

func TestRestartBlocksApprovalPageSubmissionAndKeepsReads(t *testing.T) {
	s := NewService(snapshotEngine{}, nil, nil, nil, nil)
	owner := &approvalPageReceiver{}
	s.ConfigureWorkerInteractions(owner)
	if err := s.PrepareRestart(func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	page, err := s.ApprovalPage(t.Context(), "original-approval")
	if err != nil || page.Revision != "original-revision" {
		t.Fatal("update blocked the original form", err)
	}
	prior, err := s.ApprovalPageOperation(t.Context(), "previous-approval", "prior-request")
	if err != nil || prior.Outcome != "unknown" || prior.RequestID != "prior-request" || prior.Fingerprint == "" {
		t.Fatal("update hid the original uncertain receipt", err)
	}
	repeated, err := s.SubmitApprovalPage(t.Context(), "previous-approval", "prior-request", "prior-revision", nil)
	if err != nil || repeated != prior || len(owner.submissions) != 0 {
		t.Fatal("a duplicate during update replaced the original uncertain receipt", repeated.Outcome, err)
	}
	accepted, err := s.SubmitApprovalPage(t.Context(), "previous-approval", "accepted-request", "prior-revision", nil)
	if err != nil || accepted.Outcome != "accepted" || len(owner.submissions) != 0 {
		t.Fatal("a duplicate during update lost the accepted receipt", accepted.Outcome, err)
	}
	conflict, err := s.SubmitApprovalPage(t.Context(), "previous-approval", "accepted-request", "changed-revision", nil)
	if err != nil || conflict.Outcome != "unknown" || len(owner.submissions) != 0 {
		t.Fatal("a different form inherited a previous result", conflict.Outcome, err)
	}
	want := api.WorkURLSubmission{TaskID: "original-task", ApprovalID: "original-approval", RequestID: "request",
		Revision: page.Revision, Values: map[string]string{"answer": "fixture"}}
	submit := func() (api.WorkURLReceipt, error) {
		return s.SubmitApprovalPage(t.Context(), want.ApprovalID, want.RequestID, want.Revision, want.Values)
	}
	if receipt, err := submit(); err != nil || receipt.Outcome != "rejected" || receipt.RequestID != want.RequestID || len(owner.submissions) != 0 {
		t.Fatal("update did not reject the form before dispatch", receipt.Outcome, err)
	}
	s.CancelRestart()
	if receipt, err := submit(); err != nil || receipt.Outcome != "accepted" || receipt.RequestID != want.RequestID ||
		!reflect.DeepEqual(owner.submissions, []api.WorkURLSubmission{want}) {
		t.Fatal("explicit submission after cancellation lost its original form", receipt.Outcome, err)
	}
}
