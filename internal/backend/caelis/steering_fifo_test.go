package caelis

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
)

func activeSteerSession(t *testing.T, handler http.HandlerFunc) *Session {
	t.Helper()
	s := fixtureSession(t, handler)
	s.state.StoreID = "store"
	s.state.Views["main"].State.Run = wire.RunState{Active: pointer(true), Status: pointer("running"), HandleId: pointer("h"), RunId: pointer("r"), TurnId: pointer("t")}
	return s
}

func TestResidentSteerFIFOImages(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	var mu sync.Mutex
	var posts, consumed []string
	s := activeSteerSession(t, func(w http.ResponseWriter, r *http.Request) {
		var in wire.SteerRequest
		if r.URL.Path != "/api/control/v1/sessions/main/steer" || json.NewDecoder(r.Body).Decode(&in) != nil {
			t.Error("unexpected native operation", r.URL.Path)
			return
		}
		id := value(in.OperationId)
		if in.Target != (wire.TurnTarget{HandleId: "h", RunId: "r", TurnId: "t"}) || value(in.SessionId) != "main" || value(in.Input) != "same" ||
			len(in.ContentParts) != 1 || value(in.ContentParts[0].FileName) != id+".png" || value(in.ContentParts[0].Data) != base64.StdEncoding.EncodeToString([]byte(id)) {
			t.Error("steer lost its target or attachment", id)
		}
		mu.Lock()
		posts = append(posts, id)
		mu.Unlock()
		if id == "one" {
			close(entered)
			<-release
		}
		writeFixture(w, wire.CommandResult{OperationId: id, Outcome: "committed"})
	})
	var callers sync.WaitGroup
	defer callers.Wait()
	defer unblock()
	root := t.TempDir()
	ids := []string{"one", "two", "three"}
	for _, id := range ids {
		if err := os.WriteFile(filepath.Join(root, id), []byte(id), 0600); err != nil {
			t.Fatal(err)
		}
	}
	preparing, prepared := make(chan struct{}), make(chan struct{})
	finishPreparation := sync.OnceFunc(func() { close(prepared) })
	defer finishPreparation()
	svc := backend.NewService(s, func(ids []string) ([]api.InputFile, error) {
		if ids[0] == "two" {
			close(preparing)
			<-prepared
		}
		return []api.InputFile{{Name: ids[0] + ".png", Path: filepath.Join(root, ids[0])}}, nil
	}, func(ids []string) error {
		mu.Lock()
		defer mu.Unlock()
		consumed = append(consumed, ids...)
		return nil
	}, nil, nil)
	if err := svc.ConfigureDraft(filepath.Join(root, "draft.json")); err != nil {
		t.Fatal(err)
	}
	done := make(chan api.Receipt, len(ids))
	for i, id := range ids {
		callers.Go(func() {
			r, err := svc.Submit(t.Context(), api.Submission{ID: id, Text: "same", FileIDs: []string{id}})
			if err != nil {
				t.Error(err)
			}
			done <- r
		})
		deadline := time.After(5 * time.Second)
		if i == 0 {
			select {
			case <-entered:
			case r := <-done:
				t.Fatal("first submission failed", r)
			case <-deadline:
				t.Fatal("first steer never arrived")
			}
			continue
		}
		if i == 1 {
			select {
			case <-preparing:
			case r := <-done:
				t.Fatal("second submission rejected during dispatch", r)
			case <-deadline:
				t.Fatal("second upload never started")
			}
			continue
		}
		for {
			v := svc.Snapshot()
			if len(v.Items) == 2 && v.Items[1].RequestID == "three" {
				finishPreparation()
			}
			if len(v.Items) == len(ids) {
				for index, item := range v.Items {
					if item.RequestID != ids[index] || item.Status != "sending" || item.TurnKey != "t" {
						t.Fatal("wrong queued row", index, item)
					}
				}
				break
			}
			select {
			case r := <-done:
				t.Fatal("submission settled while the first steer was still dispatching", r)
			case <-deadline:
				t.Fatal("queued submission missing", id)
			case <-time.After(5 * time.Millisecond):
			}
		}
	}
	if r, err := svc.Submit(t.Context(), api.Submission{ID: "two", Text: "same", FileIDs: []string{"two"}}); err != nil || !r.Pending || r.Outcome != "unknown" {
		t.Fatal("duplicate did not retain its place", r, err)
	}
	if v := svc.Snapshot(); !v.CanSteer || v.CanSend || v.LastReceipt.ID != "one" || !v.LastReceipt.Pending || v.LastReceipt.Outcome != "unknown" {
		t.Fatal("invalid live steering capabilities", v.Phase)
	}
	mu.Lock()
	before := slices.Clone(posts)
	mu.Unlock()
	if !slices.Equal(before, []string{"one"}) {
		t.Fatal("parallel dispatch", before)
	}
	unblock()
	for range ids {
		if r := <-done; r.Outcome != "accepted" {
			t.Fatal(r)
		}
	}
	for _, id := range ids {
		if r := s.ReadSubmissionReceipt(id); r.ID != id || r.Outcome != "accepted" || r.Pending || s.state.Operations[id].TurnID != "t" {
			t.Fatal("lost original receipt or target", id, r)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(posts, ids) || !slices.Equal(consumed, ids) {
		t.Fatal("wrong dispatch or cleanup order", posts, consumed)
	}
}

func TestResidentSteerFIFOReconcileAndApproval(t *testing.T) {
	approval := testApproval()
	var posts, reads, decisions atomic.Int32
	looked := make(chan struct{})
	s := activeSteerSession(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/control/v1/sessions/main/steer":
			var req wire.SteerRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			if posts.Add(1) == 1 {
				if value(req.OperationId) != "lost" {
					t.Error("unexpected first request")
				}
				drop(w)
				return
			}
			if value(req.OperationId) != "next" || reads.Load() < 2 {
				t.Error("replayed or overtook unresolved steer")
			}
			writeFixture(w, wire.CommandResult{OperationId: "next", Outcome: "committed"})
		case "/api/control/v1/operations/lost":
			if r.Method != "GET" {
				t.Error("recovery was not read-only")
			}
			if reads.Add(1) == 1 {
				close(looked)
				w.WriteHeader(404)
				return
			}
			writeFixture(w, wire.CommandResult{OperationId: "lost", Outcome: "committed", Target: &wire.CommandTarget{TurnId: pointer("t")}})
		case "/api/control/v1/sessions/main/state":
			writeFixture(w, wire.SessionState{SessionId: "main", Approval: wire.ApprovalState{Active: approval}})
		case "/api/control/v1/sessions/main/approvals/approval/resolve":
			var req wire.ResolveApprovalRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.Target != *approval.Target || value(req.OptionId) != "native-reject" || req.Approved || req.ApprovalRequestId != approval.RequestId {
				t.Error("decision changed")
			}
			decisions.Add(1)
			writeFixture(w, wire.CommandResult{OperationId: value(req.OperationId), Outcome: "committed"})
		default:
			t.Error("unexpected path", r.URL.Path)
		}
	})
	s.state.Views["main"].State.Approval.Active = approval
	svc := backend.NewService(s, nil, nil, nil, nil)
	if err := svc.ConfigureDraft(filepath.Join(t.TempDir(), "draft.json")); err != nil {
		t.Fatal(err)
	}
	if r, err := svc.Submit(t.Context(), api.Submission{ID: "lost", Text: "same"}); err != nil || r.Outcome != "unknown" || s.Snapshot().CanSteer {
		t.Fatal(r, err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan api.Receipt, 1)
	go func() { r, _ := svc.Submit(ctx, api.Submission{ID: "next", Text: "same"}); done <- r }()
	select {
	case <-looked:
	case r := <-done:
		t.Fatal("next steer was refused before reconciliation", r)
	case <-ctx.Done():
		t.Fatal("original receipt not read")
	}
	v := s.Snapshot()
	if len(v.Approvals) != 1 || posts.Load() != 1 || decisions.Load() != 0 || !s.ReadSubmissionReceipt("next").Pending {
		t.Fatal("lost pending input or approval")
	}
	if err := s.Decide(ctx, api.Decision{ID: v.Approvals[0].ID, Choice: "native-reject"}); err != nil {
		t.Fatal(err)
	}
	if err := s.recoverOperation(ctx, "lost"); err != nil {
		t.Fatal(err)
	}
	if r := <-done; r.ID != "next" || r.Outcome != "accepted" || posts.Load() != 2 || decisions.Load() != 1 {
		t.Fatal(r, posts.Load(), decisions.Load())
	}
	if d := svc.Draft(); d.PendingSend {
		t.Fatal("draft never released")
	}
	if items := svc.Snapshot().Items; len(items) != 2 || items[0].RequestID != "lost" || items[0].Status != "accepted" || items[1].RequestID != "next" {
		t.Fatal("outgoing order or receipt lost", items)
	}
}

func TestResidentSteerFIFOEndAndRestart(t *testing.T) {
	var posts atomic.Int32
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	s := activeSteerSession(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" && r.URL.Path == "/api/control/v1/operations/one" {
			writeFixture(w, wire.CommandResult{OperationId: "one", Outcome: "committed"})
			return
		}
		if posts.Add(1) != 1 {
			t.Error("duplicate or retargeted mutation", r.URL.Path)
			return
		}
		close(entered)
		<-release
		writeFixture(w, wire.CommandResult{OperationId: "one", Outcome: "committed"})
	})
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	var callers sync.WaitGroup
	defer callers.Wait()
	defer cancel()
	defer unblock()
	send := func(id string) <-chan api.Receipt {
		done := make(chan api.Receipt, 1)
		callers.Go(func() { r, _ := s.Submit(ctx, api.Submission{ID: id, Text: id}, nil); done <- r })
		return done
	}
	one := send("one")
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("first request failed")
	}
	two := send("two")
	for {
		s.mu.Lock()
		_, waiting := s.state.UnsentSteers["two"]
		s.mu.Unlock()
		if waiting {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("missing queued intent")
		case <-time.After(5 * time.Millisecond):
		}
	}
	// Restore the exact crash checkpoint on a separate temporary binding.
	copyDir := filepath.Join(t.TempDir(), "private")
	data, err := os.ReadFile(s.path)
	if err != nil {
		t.Fatal(err)
	}
	if err := privateWrite(filepath.Join(copyDir, "application.json"), json.RawMessage(data)); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.state.Views["main"].State.Run = wire.RunState{Active: pointer(false), Status: pointer("completed")}
	s.bumpLocked()
	s.mu.Unlock()
	unblock()
	if r := <-one; r.Outcome != "accepted" {
		t.Fatal(r)
	}
	if r := <-two; r.Outcome != "rejected" || r.Rejection != "steer_target_changed" || r.Message == "" {
		t.Fatal("missing explicit refusal", r)
	}
	restored := New(Options{Directory: copyDir})
	restored.connected, restored.client = true, s.client
	if r := restored.ReadSubmissionReceipt("one"); r.Outcome != "unknown" || r.Pending {
		t.Fatal("restart lost uncertainty", r, restored.loadErr)
	}
	if r := restored.ReadSubmissionReceipt("two"); r.Outcome != "rejected" || r.Pending {
		t.Fatal("undispatched input was lost", r)
	}
	if err := restored.recoverOperations(ctx); err != nil {
		t.Fatal(err)
	}
	restored.state.Views["main"].State.Run.TurnId = pointer("other")
	for _, id := range []string{"one", "two"} {
		r, err := restored.Submit(ctx, api.Submission{ID: id, Text: id}, nil)
		if err != nil || r.Outcome != map[string]string{"one": "accepted", "two": "rejected"}[id] {
			t.Fatal(r, err)
		}
	}
	if posts.Load() != 1 {
		t.Fatal("restart posted a mutation")
	}
}

func TestResidentSteerFreezesTargetBeforeUpload(t *testing.T) {
	var s *Session
	s = activeSteerSession(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/control/v1/sessions/main/resources" {
			t.Error("steer migrated during upload", r.URL.Path)
			return
		}
		var req wire.SessionResourceRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		s.mu.Lock()
		s.state.Views["main"].State.Run.RunId = pointer("other-run")
		s.bumpLocked()
		s.mu.Unlock()
		writeFixture(w, wire.CommandResult{OperationId: value(req.OperationId), Outcome: "committed", SessionResource: &wire.SessionResource{Id: "file", SessionId: "main", Size: 3, Sha256: req.Sha256}})
	})
	path := filepath.Join(t.TempDir(), "note.txt")
	if err := os.WriteFile(path, []byte("abc"), 0600); err != nil {
		t.Fatal(err)
	}
	r, err := s.Submit(t.Context(), api.Submission{ID: "old", Text: "note"}, []api.InputFile{{Name: "note.txt", Path: path}})
	if err != nil || r.Outcome != "rejected" || r.Rejection != "steer_target_changed" {
		t.Fatal(r, err)
	}
	if got := s.ReadSubmissionReceipt("old"); got.Outcome != "rejected" || got.Pending {
		t.Fatal("missing local refusal", got)
	}
}

func TestResidentSteerFIFOCancellationAndMismatchedReceipt(t *testing.T) {
	var posts atomic.Int32
	s := activeSteerSession(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			posts.Add(1)
		}
		writeFixture(w, wire.CommandResult{OperationId: "first", Outcome: "committed", Target: &wire.CommandTarget{HandleId: pointer("other")}})
	})
	first, _ := s.ReserveSteer("first")
	defer first.Release()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if r, _ := s.Submit(ctx, api.Submission{ID: "cancelled", Text: "same"}, nil); r.Outcome != "rejected" || posts.Load() != 0 {
		t.Fatal(r)
	}
	ctx, stopped := first.Wait(t.Context())
	if stopped.ID != "" {
		t.Fatal(stopped)
	}
	if r, _ := s.Submit(ctx, api.Submission{ID: "first", Text: "same"}, nil); r.Outcome != "unknown" {
		t.Fatal("wrong handle settled steer", r)
	}
	first.Release()
	if err := s.recoverOperation(t.Context(), "first"); err == nil || s.Snapshot().CanSteer || posts.Load() != 1 {
		t.Fatal("wrong recovery target released queue", err)
	}
	if r, _ := s.Submit(t.Context(), api.Submission{ID: "first", Text: "same"}, nil); r.Outcome != "unknown" || posts.Load() != 1 {
		t.Fatal("duplicate replayed", r)
	}
}
