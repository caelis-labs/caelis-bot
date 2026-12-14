package machines

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/bot"
	"github.com/caelis-labs/caelis-bot/internal/sshtransport"
	"github.com/caelis-labs/caelis-bot/internal/textchannel"
	"github.com/caelis-labs/caelis-bot/internal/workerpeer"
	"github.com/caelis-labs/caelis-bot/internal/workerread"
)

func TestPeerResultConfirmationDoesNotOpenSSHTunnel(t *testing.T) {
	service, err := Open(t.TempDir(), &dualPeerLocal{})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	target := api.SSHTarget{Host: "fixture.invalid", Port: 9317}
	address, err := sshtransport.Address(target)
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.readyPeerConnection(t.Context(), workerpeer.Connection{Address: address, Peer: "original-peer"})
	if err == nil || service.ssh.Status(target).State != "idle" {
		t.Fatal("best-effort confirmation opened or waited for an SSH tunnel")
	}
}

type resultPeerOwner struct {
	*dualPeerNative
	message api.TaskConversationMessage
	prior   *api.TaskConversationMessage
	marked  chan string
}

func (o *resultPeerOwner) ReadWork(ctx context.Context, id string) (api.Task, error) {
	task, err := o.dualPeerNative.ReadWork(ctx, id)
	if read := workerread.FromContext(ctx); err == nil && read != nil {
		read.Snapshot = id
	}
	return task, err
}

func (o *resultPeerOwner) ReadWorkConversation(ctx context.Context, id string) ([]api.TaskConversationMessage, error) {
	if _, err := o.dualPeerNative.ReadWork(ctx, id); err != nil {
		return nil, err
	}
	messages := []api.TaskConversationMessage{o.message}
	if o.prior != nil {
		messages = append([]api.TaskConversationMessage{*o.prior}, messages...)
	}
	if h := workerread.History(ctx); h != nil {
		h.Items = []api.Item{{HistoryID: o.message.ID, Kind: "assistant", Status: "completed", TurnKey: "turn-one", Text: o.message.Text, WorkerPhase: "final_answer"}}
	}
	if read := workerread.FromContext(ctx); read != nil && read.Snapshot == id {
		required := workerread.Delivered(messages)
		read.Collection = &workerread.Collection{Key: "original-binding-and-revision", Required: required}
		read.Confirm = func(proof workerread.Proof) {
			if required.CoveredBy(proof) {
				o.marked <- id
			}
		}
	}
	return messages, nil
}

type peerSummaryInteractions struct {
	api.WorkerInteractionPort
	*textchannel.Store
}

func TestBotTasksRemoteStatusPreservesOriginalInteractions(t *testing.T) {
	target, _ := r2ObservationTarget(t, false)
	service, manager, _, machine, _ := dualPeerConnect(t, target)
	defer service.Close()
	task, err := manager.StartTask(t.Context(), api.TaskStart{Machine: machine, RequestID: "peer-observe-task", Prompt: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	resident, err := bot.NewForRuntime(filepath.Join(t.TempDir(), "bot.json"), "codex", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := resident.ConfigureTasks(manager, nil); err != nil {
		t.Fatal(err)
	}
	controller, err := textchannel.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	resident.ConfigureWorkerInteractions(&peerSummaryInteractions{Store: controller})
	observe := func(pending int) map[string]any {
		t.Helper()
		q := map[string]string{"type": "read", "task": task.ID, "view": "status"}
		request, _ := json.Marshal(map[string]any{"request": q})
		out := resident.CallTool(t.Context(), "bot_tasks", request)
		if out.IsError || out.OnDelivery != nil || len(out.Content[0]["text"]) > 1024 || strings.Contains(out.Content[0]["text"], "native details") {
			t.Fatal("remote summary failed or included native payloads")
		}
		data := out.StructuredContent["data"].(map[string]any)
		view := data["task"].(map[string]any)
		if view["machine"] != machine || data["pendingApprovals"] != pending || view["awaitingInput"] != nil || view["inputPending"] != nil {
			t.Fatal("remote owner or interaction state lost")
		}
		return data
	}
	if observe(1)["finishToken"] != nil {
		t.Fatal("model finish leaked")
	}
	owner := target.ownerFor(service, "codex")
	state := owner.WorkStates()[0]
	publish := func() {
		owner.mu.Lock()
		defer owner.mu.Unlock()
		owner.states[task.ID] = state
	}
	state.Activity, state.Task.Status, state.AsyncQuestions = "idle", "failed", nil
	publish()
	observe(1)
	state.Task.Status = "completed"
	publish()
	out := resident.CallTool(t.Context(), "bot_tasks", json.RawMessage(`{"request":{"type":"read","task":"`+task.ID+`"}}`))
	if out.IsError || out.StructuredContent["data"].(map[string]any)["verified"] != false || out.OnDelivery != nil {
		t.Fatal("old peer lacks final-message evidence", out)
	}
	state.AsyncQuestions = []api.Item{{ID: "later", Kind: "assistant", TurnKey: "later-turn", AsyncCallID: "different-call", AsyncQuestions: []api.AsyncQuestion{{Title: "new question"}}}}
	publish()
	checkMissing := func() {
		t.Helper()
		data := observe(0)
		if data["asyncQuestionItems"] != 1 || data["pendingQuestions"] != nil || data["unconfirmedAnswers"] != nil || data["finishToken"] != nil {
			t.Fatal("unregistered peer question appeared settled")
		}
	}
	checkMissing()
	if cached := service.WorkStates(); len(cached) != 1 || len(cached[0].AsyncQuestions) != 0 {
		t.Fatal("fixture did not exercise an observation ahead of the cache")
	}
	if _, err := controller.AsyncWorkCard(scopeState(state).AsyncQuestions[0], state.Runtime, task.ID); err != nil {
		t.Fatal(err)
	}
	data := observe(0)
	if data["pendingQuestions"] != 1 || data["unconfirmedAnswers"] != 0 {
		t.Fatal("registered remote field missing from summary")
	}
	// The previous observation is clean. The only new approval evidence
	// lives on B, outside the states response and A's retained cache.
	setApproval := func(status string) {
		owner.mu.Lock()
		defer owner.mu.Unlock()
		owner.completedApproval = status
	}
	setApproval("unknown")
	if blocked := observe(0); blocked["unconfirmedApprovals"] != 1 || blocked["finishToken"] != nil {
		t.Fatal("unconfirmed remote approval authorized a new finish")
	}
	setApproval("resolved")
	if observe(0)["pendingQuestions"] != 1 {
		t.Fatal("native terminal closed a pending question")
	}
}

func TestBotTasksReadRemoteResultConfirmsOnlyDeliveredOutput(t *testing.T) {
	for _, mode := range []string{"verified", "complete", "chunked", "folded", "pages", "failed-delivery", "unrelated", "lost-history-response", "lost-confirmation", "old-peer"} {
		t.Run(mode, func(t *testing.T) {
			message := api.TaskConversationMessage{ID: "original-output", Role: "assistant", Text: "fixture result"}
			if mode == "chunked" || mode == "folded" {
				message.Text = strings.Repeat("完整的远端结果", 1000)
			}
			owner := &resultPeerOwner{dualPeerNative: newDualNative("source", "codex"), message: message, marked: make(chan string, 4)}
			if mode == "pages" {
				owner.prior = &api.TaskConversationMessage{ID: "prior-output", Role: "assistant", Text: "previous result"}
			}
			peer, err := workerpeer.Open(t.TempDir(), func(_ context.Context, _, _, _ string) (workerpeer.Owner, string, *api.WorkExecutionSettings, error) {
				return owner, "codex", &api.WorkExecutionSettings{Model: "B-codex"}, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			defer peer.Close(context.Background())
			confirmed := make(chan workerpeer.Request, 8)
			finished := make(chan struct{}, 8)
			httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != workerpeer.Prefix+"call" {
					peer.ServeHTTP(w, r)
					return
				}
				body, _ := io.ReadAll(r.Body)
				var in workerpeer.Request
				_ = json.Unmarshal(body, &in)
				if mode == "old-peer" {
					in.WantResultReceipt, in.ResultReceipt = false, ""
					body, _ = json.Marshal(in)
				}
				r.Body = io.NopCloser(bytes.NewReader(body))
				switch {
				case in.Action == workerpeer.ResultReceived:
					confirmed <- in
					defer func() { finished <- struct{}{} }()
					if mode == "lost-confirmation" {
						http.Error(w, "fixture unavailable", http.StatusServiceUnavailable)
						return
					}
				case in.Action == "messages" && mode == "lost-history-response":
					peer.ServeHTTP(httptest.NewRecorder(), r)
					http.Error(w, "fixture disconnected after reading", http.StatusServiceUnavailable)
					return
				}
				peer.ServeHTTP(w, r)
			}))
			defer httpServer.Close()
			service, manager, _, machine, _ := dualPeerConnect(t, &dualPeerTarget{peer: peer, http: httpServer})
			defer service.Close()
			task, err := manager.StartTask(t.Context(), api.TaskStart{Machine: machine, RequestID: "peer-result-task", Title: "Peer result", Prompt: "fixture"})
			if err != nil {
				t.Fatal(err)
			}
			resident, err := bot.NewForRuntime(filepath.Join(t.TempDir(), "bot.json"), "codex", nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := resident.ConfigureTasks(manager, nil); err != nil {
				t.Fatal(err)
			}
			if mode == "verified" {
				owner.mu.Lock()
				v := owner.states[task.ID]
				v.Task.Status, v.Activity = "completed", "idle"
				owner.states[task.ID] = v
				owner.mu.Unlock()
			}
			call := func(action, cursor string) api.ToolResult {
				args := map[string]string{"type": action}
				if action != "list" {
					args["task"] = task.ID
				}
				if action == "read" && mode == "folded" {
					args["view"] = "preview"
				} else if action == "status" {
					args["type"], args["view"] = "read", "status"
				} else if action == "read" && mode != "verified" {
					args["view"] = "history"
					args["messageId"] = message.ID
				}
				if cursor != "" {
					args["cursor"] = cursor
				}
				raw, _ := json.Marshal(map[string]any{"request": args})
				out := resident.CallTool(t.Context(), "bot_tasks", raw)
				if out.OnDelivery != nil {
					out.OnDelivery(mode != "failed-delivery")
				}
				return out
			}
			if mode == "unrelated" {
				if _, err := manager.ReadTaskConversation(t.Context(), task.ID); err != nil {
					t.Fatal(err)
				}
				for _, action := range []string{"list", "status"} {
					if out := call(action, ""); out.IsError {
						t.Fatalf("unrelated %s failed: %+v", action, out)
					}
				}
			} else {
				out := call("read", "")
				if out.IsError != (mode == "lost-history-response") {
					t.Fatalf("unexpected retrieval response: %+v", out)
				}
				if mode == "pages" {
					prior := resident.CallTool(t.Context(), "bot_tasks", json.RawMessage(`{"request":{"type":"read","task":"`+task.ID+`","view":"history","messageId":"prior-output"}}`))
					if prior.IsError || prior.OnDelivery == nil {
						t.Fatal("prior result not available")
					}
					prior.OnDelivery(true)
				}
				if mode == "chunked" {
					data := out.StructuredContent["data"].(map[string]any)
					for data["complete"] == false {
						select {
						case <-confirmed:
							t.Fatal("a partial chunk confirmed delivery")
						default:
						}
						out = call("read", data["nextCursor"].(string))
						if out.IsError {
							t.Fatal("valid chunk failed")
						}
						data = out.StructuredContent["data"].(map[string]any)
					}
				}
			}

			if mode == "verified" || mode == "complete" || mode == "chunked" || mode == "lost-confirmation" || mode == "pages" {
				wantCount := 1
				if mode == "pages" {
					wantCount = 2
				}
				select {
				case in := <-confirmed:
					if in.ID != task.ID || in.Runtime != "codex" || in.ResultReceipt == "" || len(in.DeliveredResults) != wantCount {
						t.Fatal("delivery was not scoped to the original peer task")
					}
				case <-time.After(3 * time.Second):
					t.Fatal("delivery confirmation was not attempted")
				}
				select {
				case <-finished:
				case <-time.After(3 * time.Second):
					t.Fatal("delivery confirmation did not return")
				}
			}
			wantMark := mode == "verified" || mode == "complete" || mode == "chunked" || mode == "pages"
			select {
			case id := <-owner.marked:
				if !wantMark || id != task.ID {
					t.Fatal("execution owner marked an unreceived result")
				}
			default:
				if wantMark {
					t.Fatal("execution owner did not receive the delivered result")
				}
			}
			select {
			case <-confirmed:
				t.Fatal("unexpected or repeated confirmation")
			case <-time.After(30 * time.Millisecond):
			}
		})
	}
}
