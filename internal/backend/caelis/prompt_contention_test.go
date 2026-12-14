package caelis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
)

// A passive GET can stall for the whole observation budget. Human input
// should reach its only POST while that server is still withholding the GET.
func TestPromptBypassesBlockedObservation(t *testing.T) {
	for _, path := range []string{"/initialize", "/sessions/main/state", "/sessions/worker/state", "/operations/original-receipt", "/sessions/main/configuration"} {
		t.Run(path, func(t *testing.T) {
			started, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			var posts atomic.Int32
			s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == "GET" && r.URL.Path == "/api/control/v1"+path:
					once.Do(func() { close(started) })
					select {
					case <-r.Context().Done():
					case <-release:
					}
				case r.URL.Path == "/api/control/v1/initialize":
					writeFixture(w, wire.ServerInfo{ProtocolVersion: 1, ApiVersion: "v1", EnvelopeVersion: "caelis.control.envelope/v1", StoreId: pointer("store"), InstanceId: pointer("instance"), Capabilities: required})
				case r.Method == "POST" && r.URL.Path == "/api/control/v1/sessions/main/prompt":
					posts.Add(1)
					writeFixture(w, wire.CommandResult{OperationId: "human", Outcome: "committed"})
				default:
					http.NotFound(w, r)
				}
			})
			s.state.StoreID = "store"
			if path == "/operations/original-receipt" || path == "/sessions/main/configuration" {
				s.streams["main"] = true
				record := typedRecord{ReceiptID: "original-receipt", Path: "/sessions/main/configuration", Outcome: "unknown", Body: json.RawMessage("{}")}
				if path == "/sessions/main/configuration" {
					record.Outcome = "committed"
					delete(s.state.Configurations, "main")
				}
				s.state.Typed["prior"] = record
			}
			if path == "/sessions/worker/state" {
				s.streams["main"] = true
				s.state.Workers["working"] = worker{Binding: wire.SessionBinding{SessionId: "worker"}}
				s.state.Views["worker"] = &view{State: wire.SessionState{SessionId: "worker"}, ApprovalDirty: true}
			}
			ctx, cancel := context.WithCancel(t.Context())
			s.wg.Add(1)
			go s.pollLoop(ctx)
			defer func() { cancel(); close(release); s.wg.Wait() }()
			select {
			case <-started:
			case <-time.After(4 * time.Second):
				t.Fatal("poll not started")
			}
			input, stop := context.WithTimeout(t.Context(), 2*time.Second)
			defer stop()
			done := make(chan api.Receipt, 1)
			go func() { r, _ := s.Submit(input, api.Submission{ID: "human", Text: "message"}, nil); done <- r }()
			select {
			case v := <-done:
				if v.Outcome != "accepted" || posts.Load() != 1 {
					t.Fatalf("outcome=%q posts=%d", v.Outcome, posts.Load())
				}
			case <-input.Done():
				cancel()
				<-done
				t.Fatal("prompt still waiting for passive GET")
			}
			if path == "/operations/original-receipt" || path == "/sessions/main/configuration" {
				s.mu.Lock()
				retryable := s.configurationRecoveryPendingLocked() && s.configurationRetryAt.IsZero() && s.state.Typed["prior"].ReceiptID == "original-receipt"
				s.mu.Unlock()
				if !retryable {
					t.Fatal("yield consumed the configuration receipt or charged a failure")
				}
			}
		})
	}
}

func TestCancelledPromptDoesNotDisproveExistingIntent(t *testing.T) {
	s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("cancelled wait dispatched %s", r.Method)
	})
	s.state.Operations["prior"] = journal{Path: "/sessions/main/prompt", Outcome: "unknown"}
	s.step.Lock()
	defer s.step.Unlock()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for id, outcome := range map[string]string{"prior": "unknown", "new": "rejected"} {
		got, err := s.Submit(ctx, api.Submission{ID: id, Text: "message"}, nil)
		if !errors.Is(err, context.Canceled) || got.Outcome != outcome {
			t.Fatalf("%s: got %s err=%v", id, got.Outcome, err)
		}
	}
}

func TestUnchangedPollSkipsBindingWriter(t *testing.T) {
	var gets atomic.Int32
	head := nativeWorkHead("turn")
	s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
		gets.Add(1)
		switch r.URL.Path {
		case "/api/control/v1/sessions/main/state":
			writeFixture(w, wire.SessionState{SessionId: "main"})
		case "/api/control/v1/sessions/work/state":
			writeFixture(w, head)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	})
	addServiceWorker(s, "working", "work", head)
	if err := s.saveLocked(); err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	stop := errors.New("stop synthetic write")
	go func() {
		done <- localstate.Write(s.path, localstate.PrepareWrite(func() (any, error) {
			close(entered)
			<-release
			return nil, stop
		}))
	}()
	<-entered
	mainErr := s.refreshMain(t.Context(), s.client, "main")
	workerErr := s.refreshWorkers(t.Context(), s.client)
	close(release)
	if err := <-done; !errors.Is(err, stop) {
		t.Fatal(err)
	}
	if mainErr != nil || workerErr != nil || gets.Load() != 2 {
		t.Fatalf("main=%v worker=%v reads=%d", mainErr, workerErr, gets.Load())
	}
	s.state.Views["main"].ApprovalDirty = true
	if err := s.saveLocked(); err != nil {
		t.Fatal(err)
	}
	if err := s.refreshMain(t.Context(), s.client, "main"); err != nil {
		t.Fatal(err)
	}
	var state struct{ Views map[string]*view }
	raw, err := privateRead(s.path, 64<<20)
	if err != nil || json.Unmarshal(raw, &state) != nil || state.Views["main"] == nil || state.Views["main"].ApprovalDirty {
		t.Fatal("approval refresh was not checkpointed")
	}
}

// A previous disk writer can outlive one local admission budget. Only the
// original user operation may reach Control, once its own journal is durable.
func TestPromptAfterSlowBindingWriter(t *testing.T) {
	var posts atomic.Int32
	s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/api/control/v1/sessions/main/prompt" {
			t.Errorf("unexpected native request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		posts.Add(1)
		writeFixture(w, wire.CommandResult{OperationId: "delayed", Outcome: "committed"})
	})
	entered, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	stop := errors.New("abandon unrelated snapshot")
	go func() {
		done <- localstate.Write(s.path, localstate.PrepareWrite(func() (any, error) {
			close(entered)
			<-release
			return nil, stop
		}))
	}()
	<-entered
	input := api.Submission{ID: "delayed", Text: "send only once"}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	time.AfterFunc(2200*time.Millisecond, func() { close(release) })
	got, err := s.Submit(ctx, input, nil)
	if writerErr := <-done; !errors.Is(writerErr, stop) {
		t.Fatal(writerErr)
	}
	if err != nil || got.Outcome != "accepted" {
		t.Fatalf("initial receipt %q, err=%v", got.Outcome, err)
	}
	got, err = s.Submit(ctx, input, nil)
	if err != nil || got.Outcome != "accepted" || posts.Load() != 1 {
		t.Fatalf("repeat receipt %q, err=%v, POSTs=%d", got.Outcome, err, posts.Load())
	}
}

// Exercise the entire native adapter, including local journal replacement,
// the published snapshot and receipt correlation, without a remote model.
func BenchmarkResidentPrompt(b *testing.B) {
	for _, sample := range []struct{ turns, workers int }{{16, 0}, {256, 0}, {1024, 0}, {16, 8}, {16, 24}, {16, 64}} {
		n := sample.turns
		name := fmt.Sprintf("turns=%d", n)
		if sample.workers != 0 {
			name = fmt.Sprintf("workers=%d", sample.workers)
		}
		b.Run(name, func(b *testing.B) {
			var submitted atomic.Int64
			var posts atomic.Int64
			s := fixtureSession(b, func(w http.ResponseWriter, r *http.Request) {
				var prompt wire.PromptRequest
				if r.Method != "POST" || r.URL.Path != "/api/control/v1/sessions/main/prompt" || json.NewDecoder(r.Body).Decode(&prompt) != nil {
					http.NotFound(w, r)
					return
				}
				posts.Add(1)
				submitted.Store(time.Now().UnixNano())
				writeFixture(w, wire.CommandResult{OperationId: value(prompt.OperationId), Outcome: "committed", Target: &wire.CommandTarget{TurnId: prompt.OperationId}})
			})
			s.state.StoreID = "store"
			for i := 0; i < sample.workers; i++ {
				sid := fmt.Sprintf("worker-%d", i)
				s.state.Workers[sid] = worker{Binding: wire.SessionBinding{SessionId: sid}, Activity: "idle", Task: api.Task{ID: sid, Status: "completed"}}
				w := &view{State: wire.SessionState{SessionId: sid}, Seen: map[string]bool{}}
				for j := 0; j < 600; j++ {
					w.Seen[fmt.Sprintf("%s-%s-%d", sid, strings.Repeat("a", 144), j)] = true
				}
				for j := 0; j < 150; j++ {
					w.Items = append(w.Items, api.Item{Kind: "assistant", ID: fmt.Sprintf("%s-%d", sid, j), TurnKey: sid, Text: strings.Repeat("item", 300), Status: "completed"})
				}
				s.state.Views[sid] = w
			}
			v := s.state.Views["main"]
			v.InputScopes = map[string]inputScope{}
			for i := 0; i < n; i++ {
				id := fmt.Sprintf("original-%d", i)
				s.state.Operations[id] = journal{Path: "/sessions/main/prompt", Outcome: "committed", TurnID: id}
				v.InputScopes[id] = inputScope{InstanceID: "instance", SessionID: "main", TurnID: id}
				v.Items = append(v.Items, api.Item{Kind: "user", ID: id, TurnKey: id, Text: "message", Status: "completed"}, api.Item{Kind: "assistant", ID: "reply-" + id, TurnKey: id, Text: strings.Repeat("测试", 640), Status: "completed"})
			}
			s.bumpLocked()
			if err := s.saveLocked(); err != nil {
				b.Fatal(err)
			}
			var admission int64
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				start := time.Now()
				id := fmt.Sprintf("new-%d", i)
				receipt, err := s.Submit(b.Context(), api.Submission{ID: id, Text: "next message"}, nil)
				if err != nil || receipt.Outcome != "accepted" || posts.Load() != int64(i+1) {
					b.Fatalf("receipt=%+v posts=%d error=%v", receipt, posts.Load(), err)
				}
				admission += submitted.Load() - start.UnixNano()
			}
			b.StopTimer()
			b.ReportMetric(float64(admission)/float64(b.N)/1e6, "ms/post")
			snapshot := s.Snapshot()
			if len(snapshot.InputSources) != n || len(snapshot.Items) != 2*n || snapshot.Items[0].RequestID != "original-0" {
				b.Fatal("lost resident history")
			}
		})
	}
}

func TestPromptDuringStalledWorker(t *testing.T) {
	for _, kind := range []string{"read", "create", "recovery"} {
		t.Run(kind, func(t *testing.T) {
			started, release := make(chan struct{}), make(chan struct{})
			var stalls, posts atomic.Int32
			s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/control/v1/initialize":
					writeFixture(w, wire.ServerInfo{ProtocolVersion: 1, ApiVersion: "v1", EnvelopeVersion: "caelis.control.envelope/v1", StoreId: pointer("store"), InstanceId: pointer("instance"), Capabilities: required})
				case "/api/control/v1/sessions/slow/state", "/api/control/v1/sessions":
					if stalls.Add(1) == 1 {
						close(started)
					}
					select {
					case <-release:
					case <-r.Context().Done():
						return
					}
					if r.Method == "POST" {
						writeFixture(w, wire.CommandResult{OperationId: r.Header.Get("Idempotency-Key"), Outcome: "rejected"})
						return
					}
					writeFixture(w, wire.SessionState{SessionId: "slow", Run: wire.RunState{Active: pointer(false)}})
				case "/api/control/v1/sessions/other/state":
					writeFixture(w, wire.SessionState{SessionId: "other", Run: wire.RunState{Active: pointer(false)}})
				case "/api/control/v1/sessions/main/prompt":
					posts.Add(1)
					writeFixture(w, wire.CommandResult{OperationId: "human", Outcome: "committed", Target: &wire.CommandTarget{TurnId: pointer("human-turn")}})
				default:
					http.NotFound(w, r)
				}
			})
			s.state.StoreID = "store"
			add := func(id string) {
				s.state.Workers[id] = worker{Task: api.Task{ID: id}, Binding: wire.SessionBinding{SessionId: id}}
				s.state.Views[id] = &view{State: wire.SessionState{SessionId: id}}
			}
			add("other")
			if kind == "read" {
				add("slow")
			}
			done := make(chan struct{})
			call, cancel := context.WithTimeout(authorizedWorkerCall(t.Context(), s), 12*time.Second)
			defer cancel()
			input := api.WorkStart{ID: "slow", Workspace: canonicalWorkspace(t), TaskStart: api.TaskStart{RequestID: "original", Title: "wait", Prompt: "read"}}
			if kind == "recovery" {
				s.state.Workers["slow"] = worker{Native: true, Task: api.Task{ID: "slow", Workspace: input.Workspace, Status: "unknown"}, HostStart: &workIntent{input.ID, input.RequestID, "start", api.WorkFingerprint(input)}, Start: &workerStart{Prompt: input.Prompt}}
				s.streams["main"] = true
				s.streams["other"] = true
				s.wg.Add(1)
			}
			go func() {
				defer close(done)
				if kind == "recovery" {
					s.pollLoop(call)
				} else if kind == "read" {
					_, _ = s.ReadWork(call, "slow")
				} else {
					_, _ = s.StartWork(call, input)
				}
			}()
			defer func() { close(release); cancel(); <-done }()
			select {
			case <-started:
			case <-done:
				t.Fatal("worker exited before its request")
			case <-time.After(5 * time.Second):
				t.Fatal("worker never reached transport")
			}
			ctx, cancelPrompt := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancelPrompt()
			receipt, err := s.Submit(ctx, api.Submission{ID: "human", Text: "message"}, nil)
			if err != nil || receipt.Outcome != "accepted" || posts.Load() != 1 {
				t.Fatalf("prompt waiting on %s: receipt=%+v posts=%d err=%v", kind, receipt, posts.Load(), err)
			}
			if task, err := s.ReadWork(ctx, "other"); err != nil || task.ID != "other" {
				t.Fatalf("unrelated worker blocked: %q %v", task.ID, err)
			}
			if s.step.TryLock() {
				s.step.Unlock()
				t.Fatal("binding replacement raced a live Worker")
			}
			wait, stop := context.WithTimeout(t.Context(), 75*time.Millisecond)
			defer stop()
			if _, err := s.ReadWork(wait, "slow"); !errors.Is(err, context.DeadlineExceeded) || stalls.Load() != 1 {
				t.Fatalf("same worker escaped ordering: stalls=%d err=%v", stalls.Load(), err)
			}
			persisted, err := loadBinding(s.path)
			if err != nil || persisted.LastReceipt.ID != "human" || persisted.Operations["human"].TurnID != "human-turn" {
				t.Fatalf("receipt not durable: %+v %v", persisted.LastReceipt, err)
			}
		})
	}
}

func TestProjectionPreservesWireBoundaryAndOwnership(t *testing.T) {
	opener := &api.ChatImageSource{Name: "local"}
	original := []api.Item{
		{ID: "plain", Kind: "assistant", HistoryID: "history", WorkerPhase: "done", RequestID: "request", SeenAt: 12, TurnKey: "turn", Status: "completed", InteractionAfter: "a", BeforeItem: "b", Artifacts: []api.Artifact{{ID: "first"}}, Text: "中文", Details: "detail", ChatText: "chat", ChatOwner: "private", ChatHistoryOnly: true, AsyncCallID: "private", AsyncExpiresAt: 5, ImageOutput: opener},
		{ID: "rich", Kind: "user", Text: "quoted", Artifacts: []api.Artifact{{ID: "file"}}, Links: []api.ChatLink{{Destination: "target", Source: opener, Image: &api.MediaImage{ID: "picture"}}}, RemoteCommand: pointer(false)},
	}
	want := clone(original)
	copyChatSources(want, original)
	got := projectItems(original)
	if !reflect.DeepEqual(got, want) || got[1].Links[0].Source != opener {
		t.Fatal("projected host fields changed")
	}
	got[0].Artifacts[0].ID = "new"
	got[1].Artifacts[0].ID = "updated"
	got[1].Links[0].Image.ID = "updated"
	*got[1].RemoteCommand = true
	if original[0].Artifacts[0].ID != "first" || original[1].Artifacts[0].ID != "file" || original[1].Links[0].Image.ID != "picture" || *original[1].RemoteCommand {
		t.Fatal("projected values alias the live view")
	}
}
func TestPendingInputsKeepOnlyOriginalVisibility(t *testing.T) {
	s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) { t.Error("unexpected request") })
	s.state.StoreID = "store"
	path := "/sessions/main/prompt"
	s.state.Operations["committed"] = journal{Path: path, TurnID: "proven", Outcome: "committed"}
	s.state.Operations["pending1"] = journal{Path: path, Outcome: "unknown", PendingInput: &pendingInput{VisibleIDs: []string{"prior", "one-only"}}}
	s.state.Operations["pending2"] = journal{Path: path, Outcome: "unknown", PendingInput: &pendingInput{VisibleIDs: []string{"prior"}}}
	s.state.Views["main"].Items = []api.Item{
		{ID: "prior", Kind: "user"},
		{ID: "one-only", Kind: "user"},
		{ID: "hidden", Kind: "user"},
		{ID: "accepted", Kind: "user", TurnKey: "proven"},
		{ID: "native", Kind: "user", TurnKey: "proven", RequestID: "steer"},
		{ID: "answer", Kind: "assistant"},
	}
	out := s.Snapshot()
	if out.CanSend || len(out.Items) != 4 || out.Items[0].ID != "prior" || out.Items[1].RequestID != "committed" || out.Items[2].RequestID != "steer" || out.Items[3].ID != "answer" {
		t.Fatalf("visibility %+v", out.Items)
	}
	input := s.submissionStateLocked()
	if input.CanSend != out.CanSend || input.CanSteer != out.CanSteer || input.ChatOwner != out.ChatOwner || input.RuntimeOwner != out.RuntimeOwner || input.Items != nil {
		t.Fatal("admission and presentation disagree")
	}
}

func TestExhaustedPollKeepsOtherWorkerEvidenceAndRetry(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var observed atomic.Bool
	s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/control/v1/initialize":
			writeFixture(w, wire.ServerInfo{ProtocolVersion: 1, ApiVersion: "v1", EnvelopeVersion: "caelis.control.envelope/v1", StoreId: pointer("store"), InstanceId: pointer("instance"), Capabilities: required})
		case "/api/control/v1/sessions/main/state":
			observed.Store(true)
			cancel() // The shared pass expires during the first state read.
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
			http.NotFound(w, r)
		}
	})
	s.state.StoreID = "store"
	s.state.Workers["other"] = worker{Binding: wire.SessionBinding{SessionId: "other"}, Activity: "idle"}
	s.state.Views["other"] = &view{State: wire.SessionState{SessionId: "other"}, ApprovalDirty: true}
	now := time.Now()
	selected := s.takeObservationsLocked(now)
	if !selected["main"] || !selected["worker:other"] {
		t.Fatal("missing poll targets")
	}
	err := s.refreshSelected(context.WithValue(ctx, pollingKey{}, selected), selected)
	if !observed.Load() || (err != nil && !errors.Is(err, errObservationYielded)) {
		t.Fatalf("first observation: %v", err)
	}
	next := s.takeObservationsLocked(now)
	if got := s.state.Workers["other"].Activity; got != "idle" || !next["worker:other"] || next["main"] {
		t.Fatalf("one stalled session affected its peer: activity=%q next=%v", got, next)
	}
}
