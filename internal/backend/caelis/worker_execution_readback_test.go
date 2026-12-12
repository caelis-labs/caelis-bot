package caelis

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
)

func TestNativeWorkerStartReadbackAndRecovery(t *testing.T) {
	for _, test := range []struct {
		name, observedModel, observedEffort, observedTier string
		requestedEffort                                   string
		configuredEffort                                  string
		verifyFailure                                     bool
	}{
		{name: "selected execution", observedModel: "endpoint@local/codex/selected", observedEffort: "xhigh", observedTier: "fast"},
		{name: "different endpoint", observedModel: "elsewhere@local/codex/selected", observedEffort: "xhigh", observedTier: "fast", verifyFailure: true},
		{name: "different effort", observedModel: "endpoint@local/codex/selected", observedEffort: "high", observedTier: "fast", verifyFailure: true},
		{name: "different speed", observedModel: "endpoint@local/codex/selected", observedEffort: "xhigh", observedTier: "default", verifyFailure: true},
		{name: "fixed no reasoning", observedModel: "endpoint@local/codex/selected", observedTier: "fast", requestedEffort: "none", configuredEffort: "none"},
		{name: "unconfirmed optional reasoning", observedModel: "endpoint@local/codex/selected", observedTier: "fast", requestedEffort: "none", configuredEffort: "high", verifyFailure: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			var creates, prompts, status, receipts, presentation atomic.Int32
			execution := api.WorkExecutionSettings{Model: "endpoint@local/codex/selected", Effort: "xhigh", ServiceTier: "priority"}
			if test.requestedEffort != "" {
				execution.Effort = test.requestedEffort
			}
			execution.Profile = api.WorkerProfileID("caelis", execution.Model)
			input := api.WorkStart{ID: "fixture-task", Workspace: canonicalWorkspace(t), ExecutionOverride: &execution, TaskStart: api.TaskStart{
				RequestID: "fixture-original-request", Profile: execution.Profile, Prompt: "synthetic first prompt", Title: "Fixture"}}
			promptID := (worker{}).operationID("prompt", input.RequestID)
			s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/sessions"):
					creates.Add(1)
					var request wire.CreateSessionRequest
					if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request.Profile != nil ||
						value(request.Model) != execution.Model || value(request.ReasoningEffort) != execution.Effort || !value(request.FastMode) {
						t.Errorf("unexpected native create: %+v, %v", request, err)
					}
					writeFixture(w, wire.CommandResult{OperationId: r.Header.Get("Idempotency-Key"), Outcome: "committed", SessionId: pointer("native")})
				case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/native/state"):
					status.Add(1)
					writeFixture(w, wire.SessionState{SessionId: "native"})
				case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/native/presentation"):
					if presentation.Add(1) == 1 {
						http.Error(w, "synthetic read interruption", http.StatusServiceUnavailable)
						return
					}
					options := wire.PresentationConfigOptionList{
						{Id: "model", Type: "select", Category: pointer("model"), CurrentValue: test.observedModel},
						{Id: "service_tier", Type: "select", CurrentValue: test.observedTier},
					}
					if test.observedEffort != "" {
						options = append(options, wire.PresentationConfigOption{Id: "thought_level", Type: "select", Category: pointer("thought_level"), CurrentValue: test.observedEffort})
					}
					writeFixture(w, wire.PresentationSnapshot{Models: &wire.PresentationModelState{CurrentModelId: test.observedModel}, ConfigOptions: &options})
				case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/native/status") && test.configuredEffort != "":
					writeFixture(w, wire.StatusSnapshot{Session: wire.StatusSession{Id: pointer("native")}, ModelStatus: wire.StatusModel{ReasoningEffort: pointer(test.configuredEffort)}})
				case strings.Contains(r.URL.Path, "/completion/"):
					t.Error("Worker start requested catalog discovery")
					http.NotFound(w, r)
				case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/native/prompt"):
					if prompts.Add(1) != 1 || r.Header.Get("Idempotency-Key") != promptID {
						t.Error("first prompt was replayed or changed")
					}
					drop(w)
				case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/operations/"+promptID):
					switch receipts.Add(1) {
					case 1:
						http.NotFound(w, r)
					case 2:
						writeFixture(w, wire.CommandResult{OperationId: promptID, Outcome: "unknown"})
					default:
						writeFixture(w, wire.CommandResult{OperationId: promptID, Outcome: "committed"})
					}
				default:
					http.NotFound(w, r) // Model display lookup is optional.
				}
			})
			ctx := authorizedWorkerCall(t.Context(), s)
			task, err := s.StartWork(ctx, input)
			if err == nil || task.Outcome != "unknown" || prompts.Load() != 0 {
				t.Fatal("read interruption sent a prompt", task, err)
			}
			reopen := func() worker {
				t.Helper()
				loaded, err := loadBinding(s.path)
				worker := loaded.Workers[input.ID]
				if err != nil || worker.Binding.SessionId != "native" || worker.Binding.PrincipalId != "owner" {
					t.Fatal("original binding was not durable", worker.Binding, err)
				}
				s.state = loaded
				return worker
			}
			task, err = s.advanceWorker(ctx, reopen())
			if test.verifyFailure {
				var rejection *api.WorkMessageRejection
				if !errors.As(err, &rejection) || rejection.Code != "profile_unavailable" || task.Outcome != "rejected" || prompts.Load() != 0 || reopen().Start != nil {
					t.Fatal("mismatched execution was not rejected", task, err)
				}
			} else {
				if err == nil || task.Outcome != "unknown" || prompts.Load() != 1 || task.Execution == nil || *task.Execution != execution {
					t.Fatal("the first prompt did not use the persisted selection", task, err)
				}
				pending := reopen()
				original := s.state.Operations[promptID]
				for _, read := range []string{"404", "unknown"} {
					task, err = s.advanceWorker(ctx, pending)
					pending = reopen()
					journal := s.state.Operations[promptID]
					if !errors.Is(err, errWorkerStartReceiptPending) || task.Outcome != "unknown" ||
						pending.Start == nil || pending.PromptID != promptID || journal.Outcome != "unknown" ||
						journal.Digest != original.Digest || journal.Path != original.Path || prompts.Load() != 1 {
						t.Fatalf("%s changed or replayed the original start: task=%+v err=%v", read, task, err)
					}
				}
				task, err = s.advanceWorker(ctx, pending)
				if err != nil || task.Outcome != "accepted" || prompts.Load() != 1 || receipts.Load() != 3 || reopen().Start != nil {
					t.Fatal("original first-prompt receipt not recovered", task, err)
				}
			}
			if creates.Load() != 1 || status.Load() != 1 || presentation.Load() != 2 {
				t.Fatal("create, binding or model readback was repeated unexpectedly", creates.Load(), status.Load(), presentation.Load())
			}
			op, err := s.ReadWorkOperation(ctx, api.WorkOperationQuery{TaskID: input.ID, RequestID: input.RequestID, Kind: "start", Fingerprint: api.WorkFingerprint(input)})
			if err != nil || op.Outcome != task.Outcome {
				t.Fatal("original product receipt has a different outcome", op, err)
			}
		})
	}
}

func TestNativeACPWorkerReadsControllerPlacementBeforeFirstPrompt(t *testing.T) {
	const selected = "acp:fixture:profile"
	for _, test := range []struct {
		name, model, effort, optionID, speed, requested string
		accepted                                        bool
	}{
		{"exact", selected, "high", "service-tier", "priority", "priority", true},
		{"standard", selected, "high", "service_tier", "default", "", true},
		{"wrong profile", "acp:fixture:other", "high", "service_tier", "priority", "priority", false},
		{"wrong effort", selected, "low", "service_tier", "priority", "priority", false},
		{"followed model wrong effort", selected, "low", "service_tier", "priority", "priority", false},
		{"runtime default exact", selected, "high", "service_tier", "priority", "priority", true},
		{"wrong speed", selected, "high", "service_tier", "default", "priority", false},
		{"unexpected fast", selected, "high", "service_tier", "fast", "", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			var prompts atomic.Int32
			work := api.WorkExecutionSettings{Model: selected, Effort: "high", ServiceTier: test.requested, Profile: api.WorkerProfileID("caelis", selected)}
			s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/sessions"):
					var create wire.CreateSessionRequest
					if err := json.NewDecoder(r.Body).Decode(&create); err != nil || value(create.Model) != selected || value(create.ReasoningEffort) != "high" {
						t.Errorf("unexpected create: %+v %v", create, err)
					}
					writeFixture(w, wire.CommandResult{OperationId: r.Header.Get("Idempotency-Key"), Outcome: "committed", SessionId: pointer("native")})
				case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/native/state"):
					writeFixture(w, wire.SessionState{SessionId: "native", Controller: wire.ControllerBinding{Kind: wire.ControllerKindAcp,
						Placement: &wire.Placement{Kind: wire.PlacementKindAgent, Agent: pointer("fixture"), ProfileId: &test.model, ReasoningEffort: &test.effort, SessionConfigValues: map[string]any{test.optionID: test.speed}}}})
				case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/native/status"):
					writeFixture(w, wire.StatusSnapshot{Session: wire.StatusSession{Id: pointer("native")}, ModelStatus: wire.StatusModel{}})
				case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/native/presentation"):
					writeFixture(w, wire.PresentationSnapshot{}) // A pinned Host can have no provider models.
				case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/native/prompt"):
					prompts.Add(1)
					writeFixture(w, wire.CommandResult{OperationId: r.Header.Get("Idempotency-Key"), Outcome: "committed"})
				default:
					http.NotFound(w, r)
				}
			})
			s.workExecution = work
			input := api.WorkStart{ID: "fixture-task", Workspace: canonicalWorkspace(t), TaskStart: api.TaskStart{
				RequestID: "fixture-acp-start", Prompt: "synthetic", Title: "Fixture"}}
			switch test.name {
			case "exact", "wrong effort", "followed model wrong effort", "runtime default exact":
				s.workExecution.Effort = "low"
				input.Effort = "high"
				if test.name == "followed model wrong effort" {
					// Conversation and remote defaults can resolve a model without a profile ID.
					input.ExecutionOverride = &api.WorkExecutionSettings{Model: selected, Effort: "low", ServiceTier: test.requested}
				} else if test.name == "runtime default exact" {
					s.workExecution = api.WorkExecutionSettings{}
				}
				s.settings = setupFixture(t, func(w http.ResponseWriter, r *http.Request) {
					if runtimeFixtureHandshake(w, r) {
						return
					}
					if !strings.HasSuffix(r.URL.Path, "/completion/slash-arguments") {
						t.Error(r.URL.Path)
						http.NotFound(w, r)
						return
					}
					writeFixture(w, []wire.SlashArgCandidate{{Value: selected, ModelSelection: &wire.ModelSelection{
						Current: pointer(true), Fast: pointer(true), Efforts: []string{"high", "low"}, Effort: "low"}}})
				})
			}
			ctx := authorizedWorkerCall(t.Context(), s)
			v, err := s.StartWork(ctx, input)
			if test.accepted {
				if err != nil || prompts.Load() != 1 || v.Outcome != "accepted" || v.Execution == nil || *v.Execution != work {
					t.Fatalf("selected ACP placement did not reach first prompt: %+v %v", v, err)
				}
			} else if err == nil || prompts.Load() != 0 || v.Outcome != "rejected" {
				t.Fatalf("mismatched ACP placement was not refused: %+v %v, prompts=%d", v, err, prompts.Load())
			}
			if input.Effort != "" {
				op, err := s.ReadWorkOperation(ctx, api.WorkOperationQuery{TaskID: input.ID, RequestID: input.RequestID, Kind: "start", Fingerprint: api.WorkFingerprint(input)})
				if err != nil || op.Outcome != v.Outcome {
					t.Fatalf("original effort receipt differs: %+v %v", op, err)
				}
			}
		})
	}
}

func TestNativePartialCreateRejectsOnlyAProvenProfileMismatch(t *testing.T) {
	const selector = "acp:fixture:removed"
	for _, test := range []struct {
		name, placed, want string
		createReceipt      bool
	}{
		{"different model in committed session", "acp:fixture:other", "rejected", true},
		{"matching model without a settled create", selector, "unknown", true},
		{"no original session address", "acp:fixture:other", "unknown", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			var prompts, creates atomic.Int32
			s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/sessions"):
					creates.Add(1)
					result := wire.CommandResult{OperationId: r.Header.Get("Idempotency-Key"), Outcome: "unknown"}
					if test.createReceipt {
						result.SessionId = pointer("original")
					}
					writeFixture(w, result)
				case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/original/state"):
					writeFixture(w, wire.SessionState{SessionId: "original", Controller: wire.ControllerBinding{Kind: wire.ControllerKindAcp,
						Placement: &wire.Placement{Kind: wire.PlacementKindAgent, ProfileId: &test.placed}}})
				case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/original/prompt"):
					prompts.Add(1)
					writeFixture(w, wire.CommandResult{OperationId: r.Header.Get("Idempotency-Key"), Outcome: "committed"})
				default:
					http.NotFound(w, r)
				}
			})
			s.workExecution = api.WorkExecutionSettings{Model: selector, Profile: api.WorkerProfileID("caelis", selector)}
			call := authorizedWorkerCall(t.Context(), s)
			in := api.WorkStart{ID: "fixture-task", Workspace: canonicalWorkspace(t), TaskStart: api.TaskStart{RequestID: "fixture-partial-create", Title: "Fixture", Prompt: "synthetic"}}
			task, err := s.StartWork(call, in)
			if err == nil || task.Outcome != test.want || prompts.Load() != 0 || creates.Load() != 1 {
				t.Fatalf("partial create outcome=%s (%v); create calls=%d, prompt calls=%d", task.Outcome, err, creates.Load(), prompts.Load())
			}
			if test.want == "rejected" {
				var refused *api.WorkMessageRejection
				if !errors.As(err, &refused) || refused.Code != "profile_unavailable" {
					t.Fatalf("unusable refusal: %v", err)
				}
			}
		})
	}
}
