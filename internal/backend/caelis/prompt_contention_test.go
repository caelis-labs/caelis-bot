package caelis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
	"github.com/caelis-labs/caelis-bot/internal/replyroute"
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
	benchmarkResidentPrompt(b, false)
}

// Include the reply destination journal, the published output boundary and
// post-dispatch input correlation used for desktop and remote submissions.
func BenchmarkRoutedResidentPrompt(b *testing.B) {
	benchmarkResidentPrompt(b, true)
}

func seedResidentTurns(s *Session, n int) {
	v := s.state.Views["main"]
	v.InputScopes = map[string]inputScope{}
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("original-%d", i)
		s.state.Operations[id] = journal{Path: "/sessions/main/prompt", Outcome: "committed", TurnID: id}
		v.InputScopes[id] = inputScope{InstanceID: "instance", SessionID: "main", TurnID: id}
		v.Items = append(v.Items, api.Item{Kind: "user", ID: id, TurnKey: id, Text: "message", Status: "completed"}, api.Item{Kind: "assistant", ID: "reply-" + id, TurnKey: id, Text: strings.Repeat("测试", 640), Status: "completed"})
	}
}

// Include the seen set, cursor and one new event per sample. The submit
// benchmarks separately cover the disk publication and first HTTP request.
func BenchmarkResidentEventCheckpoint(b *testing.B) {
	for _, n := range []int{16, 1024, 4096, 8192, 16384} {
		b.Run(fmt.Sprintf("turns=%d", n), func(b *testing.B) {
			s := fixtureSession(b, nil)
			seedResidentTurns(s, n)
			v := s.state.Views["main"]
			for id := range v.InputScopes {
				v.Seen[id] = true
			}
			if _, err := s.encodeBindingLocked(); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				id := fmt.Sprintf("extra-%d", i)
				v.Items = append(v.Items, api.Item{Kind: "assistant", ID: id, Text: "synthetic", TurnKey: id, Status: "completed"})
				v.Seen[id] = true
				v.Cursor = id
				if _, err := s.encodeBindingLocked(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func benchmarkResidentPrompt(b *testing.B, routed bool) {
	for _, sample := range []struct{ turns, workers int }{{16, 0}, {256, 0}, {1024, 0}, {4096, 0}, {8192, 0}, {16384, 0}, {16, 8}, {16, 24}, {16, 64}, {16, 128}} {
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
			seedResidentTurns(s, n)
			s.bumpLocked()
			if err := s.saveLocked(); err != nil {
				b.Fatal(err)
			}
			submit := s.Submit
			if routed {
				routes, err := replyroute.Open(b.TempDir())
				if err != nil {
					b.Fatal(err)
				}
				submit = func(ctx context.Context, in api.Submission, files []api.InputFile) (api.Receipt, error) {
					return routes.Submit(replyroute.FromLocal(ctx), s, in, files)
				}
			}
			var admission int64
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				start := time.Now()
				id := fmt.Sprintf("new-%d", i)
				receipt, err := submit(b.Context(), api.Submission{ID: id, Text: "next message"}, nil)
				if err != nil || receipt.Outcome != "accepted" || posts.Load() != int64(i+1) {
					b.Fatalf("receipt=%+v posts=%d error=%v", receipt, posts.Load(), err)
				}
				admission += submitted.Load() - start.UnixNano()
			}
			b.StopTimer()
			b.ReportMetric(float64(admission)/float64(b.N)/1e6, "ms/post")
			info, err := os.Stat(s.path)
			if err != nil {
				b.Fatal(err)
			}
			b.ReportMetric(float64(info.Size())/(1<<20), "MiB")
			reopened, err := loadBinding(s.path)
			if err != nil {
				b.Fatal(err)
			}
			last := reopened.Operations[fmt.Sprintf("new-%d", b.N-1)]
			if len(reopened.Views) != 1+sample.workers || len(reopened.Views["main"].Items) != 2*n || last.Outcome != "committed" {
				b.Fatal("reopened binding lost a view or receipt")
			}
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
	if !reflect.DeepEqual(got, want) || got[1].Links[0].Source == opener {
		t.Fatal("projected host fields changed")
	}
	got[0].Artifacts[0].ID = "new"
	got[1].Artifacts[0].ID = "updated"
	got[1].Links[0].Image.ID = "updated"
	got[1].Links[0].Source.Name = "changed"
	*got[1].RemoteCommand = true
	if opener.Name != "local" || original[0].Artifacts[0].ID != "first" || original[1].Artifacts[0].ID != "file" || original[1].Links[0].Image.ID != "picture" || *original[1].RemoteCommand {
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

func TestSendingNotificationMatchesCanonicalState(t *testing.T) {
	for _, action := range []string{"prompt", "steer"} {
		t.Run(action, func(t *testing.T) {
			s := fixtureSession(t, nil)
			s.state.StoreID = "original"
			v := s.state.Views["main"]
			v.Items = []api.Item{{ID: "one", TurnKey: "prior", Kind: "user", Text: "first"}, {ID: "two", TurnKey: "prior", Kind: "assistant", Text: "answer"}}
			v.InputScopes = map[string]inputScope{"one": {InstanceID: s.state.InstanceID, SessionID: "main", TurnID: "prior"}}
			s.state.Operations["first"] = journal{Path: "/sessions/main/prompt", TurnID: "prior", Outcome: "committed"}
			if action == "steer" {
				v.State.Run = wire.RunState{Active: pointer(true), Status: pointer("running"), HandleId: pointer("h"), RunId: pointer("r"), TurnId: pointer("active")}
			}
			s.bumpLocked()
			external := s.Snapshot()
			prior := s.cached.Load()
			external.Items[0].Text = "must not enter the cached projection"
			j := journal{Path: "/sessions/main/" + action, Outcome: "unknown"}
			if action == "prompt" {
				j.PendingInput = &pendingInput{VisibleIDs: []string{"one"}}
			} else {
				j.TurnID = "active"
			}
			s.state.Operations["next"] = j
			s.dispatching = map[string]bool{"next": true}
			s.publishSendingLocked()
			got := s.cached.Load()
			if !reflect.DeepEqual(*got, s.snapshotLocked()) || got.Phase != "sending" || got.Revision != prior.Revision+1 || &got.Items[0] != &prior.Items[0] {
				t.Fatal("in-flight projection differed from fresh admission or rebuilt the transcript")
			}
			v.State.Run.TurnId = pointer("advanced")
			v.Items = append(v.Items, api.Item{ID: "updated", TurnKey: "advanced", Kind: "assistant", Text: "changed"})
			s.publishSendingLocked()
			if !reflect.DeepEqual(*s.cached.Load(), s.snapshotLocked()) {
				t.Fatal("reused a superseded view")
			}
		})
	}
}

func TestSendingDuringDreamRecomputesPresentation(t *testing.T) {
	s := fixtureSession(t, nil)
	v := s.state.Views["main"]
	v.State.Run = wire.RunState{Active: pointer(true), Status: pointer("running"), HandleId: pointer("h"), RunId: pointer("r"), TurnId: pointer("active")}
	s.state.Operations["dream"] = journal{Path: "/sessions/main/prompt", Outcome: "committed", Scheduled: true, Dream: true, TurnID: "active"}
	s.bumpLocked()
	if cached := s.cached.Load(); cached.Maintenance != "dreaming" || !cached.CanSteer {
		t.Fatal("missing active scheduled fixture")
	}
	s.state.Operations["human"] = journal{Path: "/sessions/main/steer", Outcome: "unknown", TurnID: "active"}
	s.dispatching = map[string]bool{"human": true}
	s.publishSendingLocked()
	got := s.cached.Load()
	if want := s.snapshotLocked(); !reflect.DeepEqual(*got, want) || got.Maintenance != "" || got.Phase != "sending" || !got.LastReceipt.Pending {
		t.Fatalf("got phase %q maintenance %q, want phase %q maintenance %q", got.Phase, got.Maintenance, want.Phase, want.Maintenance)
	}
}

func TestInputBoundaryIncludesUnpublishedProseAndUsesOnePOST(t *testing.T) {
	var posts atomic.Int32
	s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/api/control/v1/sessions/main/prompt" {
			http.NotFound(w, r)
			return
		}
		posts.Add(1)
		writeFixture(w, wire.CommandResult{OperationId: "new", Outcome: "committed", Target: &wire.CommandTarget{TurnId: pointer("new-turn")}})
	})
	s.state.StoreID = "store"
	v := s.state.Views["main"]
	v.Items = []api.Item{{Kind: "assistant", ID: "first", Text: "previous"}}
	s.bumpLocked()
	prior := s.cached.Load()
	api.InspectInput(s, func(got api.Snapshot) {
		if !s.mu.TryLock() {
			t.Fatal("input view held the binding mutex")
		}
		s.mu.Unlock()
		if len(got.Items) != 1 || &got.Items[0] != &prior.Items[0] {
			t.Fatal("unchanged transcript was rebuilt")
		}
	})
	at := time.Now()
	s.projectionPublishedAt, s.projectionSavedAt = at, at
	v.Items = append(v.Items, api.Item{Kind: "assistant", ID: api.ChatID(prior.ChatOwner, "scoped"), Text: "new fragment"})
	if err := s.publishProjectionLocked(proseDelivery(2), at); err != nil || s.cached.Load() != prior {
		t.Fatal("expected throttled prose", err)
	}
	routes, err := replyroute.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		receipt, err := routes.Submit(replyroute.FromLocal(t.Context()), s, api.Submission{ID: "new", Text: "next"}, nil)
		if err != nil || receipt.Outcome != "accepted" || receipt.ChatOwner != prior.ChatOwner || posts.Load() != 1 {
			t.Fatal(receipt, err, posts.Load())
		}
	}
	token, ok := routes.Current(prior.ChatOwner, replyroute.Endpoint{Channel: "local"})
	if !ok || routes.Includes(token, "first", token.Since+1) || routes.Includes(token, "scoped", token.Since+1) || !routes.Includes(token, "later", token.Since+1) {
		t.Fatal("routing changed the original publication boundary")
	}
}

func TestPromptReopenAfterLateUndispatchedJournal(t *testing.T) {
	for _, newer := range []bool{false, true} {
		t.Run(fmt.Sprintf("newer=%t", newer), func(t *testing.T) {
			var posts atomic.Int32
			s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "POST" || r.URL.Path != "/api/control/v1/sessions/main/prompt" {
					t.Errorf("unexpected request: %v", r.URL)
					return
				}
				posts.Add(1)
				writeFixture(w, wire.CommandResult{OperationId: "retry", Outcome: "committed"})
			})
			s.state.Operations["retry"] = journal{Path: "/sessions/main/prompt", Outcome: "unknown"}
			if err := s.saveLocked(); err != nil {
				t.Fatal(err)
			}
			s.mu.Lock()
			s.checkpointPath = ""
			delete(s.state.Operations, "retry")
			done := make(chan localstate.WriteCompletion, 1)
			failure := &localstate.WriteError{Err: context.Canceled, MayHavePublished: true, Completion: done}
			s.reconcileUnsentLocked(failure)
			s.state.Operations["later"] = journal{Path: "/sessions/main/prompt", Outcome: "committed"}
			s.mu.Unlock()
			if newer {
				if err := s.saveLocked(); err != nil {
					t.Fatal(err)
				}
			}
			done <- localstate.WriteCompletion{}
			select {
			case <-failure.Completion:
			case <-time.After(5 * time.Second):
				t.Fatal("missing checkpoint repair")
			}
			reopened, err := loadBinding(s.path)
			if err != nil {
				t.Fatal(err)
			}
			if _, found := reopened.Operations["retry"]; found || reopened.Operations["later"].Outcome != "committed" || posts.Load() != 0 {
				t.Fatal("unexpected dispatch or stale checkpoint")
			}
			s.state = reopened
			s.bumpLocked()
			for range 2 {
				r, err := s.Submit(t.Context(), api.Submission{ID: "retry", Text: "send once"}, nil)
				if err != nil || r.Outcome != "accepted" || posts.Load() != 1 {
					t.Fatalf("receipt=%s posts=%d err=%v", r.Outcome, posts.Load(), err)
				}
			}
		})
	}
}
