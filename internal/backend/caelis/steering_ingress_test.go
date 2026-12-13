package caelis

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
	"github.com/caelis-labs/caelis-bot/internal/bot"
)

func residentIngress(t *testing.T, s *Session, files func([]string) ([]api.InputFile, error)) (*backend.Service, *bot.Runtime) {
	t.Helper()
	root := t.TempDir()
	svc := backend.NewService(s, files, nil, nil, nil)
	svc.ConfigureChat(filepath.Join(root, "chat.sqlite"))
	if err := svc.ConfigureDraft(filepath.Join(root, "draft.json")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := svc.Shutdown(); err != nil {
			t.Error(err)
		}
	})
	return svc, bindResident(t, svc, s)
}

func bindResident(t *testing.T, svc *backend.Service, s *Session) *bot.Runtime {
	t.Helper()
	r, err := bot.NewForRuntime(filepath.Join(t.TempDir(), "bot.json"), "caelis", nil)
	if err != nil {
		t.Fatal(err)
	}
	r.BindEngine(s)
	r.ConfigureIdleConversation(svc.BotConversationActivity)
	svc.SetUserActivityObserver(func() func() { done, _ := r.BeginUserActivity(); return done })
	svc.SetUserSubmitter(r.SubmitUser)
	svc.SetResidentSubmitter(func(api.Engine) func(context.Context, api.Submission, []api.InputFile) (api.Receipt, error) {
		return r.SubmitUser
	})
	return r
}

// Hold the remote head just outside Runtime.SubmitUser. The older, idle
// composer must finish while that head still needs the resident step lock.
func TestResidentSteerIdlePromptNeverWaitsInsideRuntime(t *testing.T) {
	var posts atomic.Int32
	s := activeSteerSession(t, func(w http.ResponseWriter, req *http.Request) {
		var in wire.SteerRequest
		if json.NewDecoder(req.Body).Decode(&in) != nil || value(in.OperationId) != "remote" || in.Target.TurnId != "t" || posts.Add(1) != 1 {
			t.Error("unexpected dispatch", req.URL.Path)
		}
		writeFixture(w, wire.CommandResult{OperationId: "remote", Outcome: "committed"})
	})
	run := s.state.Views["main"].State.Run
	s.state.Views["main"].State.Run = wire.RunState{}
	path := filepath.Join(t.TempDir(), "a.png")
	if err := os.WriteFile(path, []byte("a"), 0600); err != nil {
		t.Fatal(err)
	}
	reading, head := make(chan struct{}), make(chan struct{})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	var calls sync.WaitGroup
	defer calls.Wait()
	defer cancel()
	svc, resident := residentIngress(t, s, func([]string) ([]api.InputFile, error) {
		close(reading)
		select {
		case <-head:
		case <-ctx.Done():
		}
		return []api.InputFile{{Name: "a.png", Path: path}}, nil
	})
	release := make(chan struct{})
	svc.SetUserSubmitter(func(ctx context.Context, in api.Submission, files []api.InputFile) (api.Receipt, error) {
		if in.ID == "remote" {
			close(head)
			select {
			case <-release:
			case <-ctx.Done():
			}
		}
		return resident.SubmitUser(ctx, in, files)
	})
	idle, remote := make(chan api.Receipt, 1), make(chan api.Receipt, 1)
	calls.Go(func() {
		r, _ := svc.Submit(ctx, api.Submission{ID: "idle", Text: "old", FileIDs: []string{"a"}})
		idle <- r
	})
	select {
	case <-reading:
	case <-ctx.Done():
		t.Fatal("resolver never entered")
	}
	s.mu.Lock()
	s.state.Views["main"].State.Run = run
	s.bumpLocked()
	s.mu.Unlock()
	calls.Go(func() {
		r, _ := backend.SubmitRemote(ctx, svc, api.Submission{ID: "remote", Text: "first"}, nil)
		remote <- r
	})
	if r := <-idle; ctx.Err() != nil || r.Rejection != "steer_target_changed" || posts.Load() != 0 {
		t.Fatal("idle input joined the new turn or blocked its head", r, ctx.Err())
	}
	close(release)
	if r := <-remote; r.Outcome != "accepted" || posts.Load() != 1 {
		t.Fatal(r)
	}
}

func TestResidentSteerQuoteReservesBeforeImageRead(t *testing.T) {
	for _, change := range []string{"turn", "session"} {
		t.Run(change, func(t *testing.T) { testBlockedQuote(t, change) })
	}
}

func testBlockedQuote(t *testing.T, change string) {
	s := activeSteerSession(t, func(_ http.ResponseWriter, req *http.Request) { t.Error("retargeted input", req.URL.Path) })
	svc, _ := residentIngress(t, s, nil)
	owner := s.Snapshot().ChatOwner
	svc.ObserveChat(api.Snapshot{ChatOwner: owner, Items: []api.Item{{ID: "source", Kind: "assistant", Text: "picture", Status: "completed", ChatOwner: owner}}})
	in := api.Submission{ID: "quoted", Text: "inspect", Quoted: &api.QuotedMessage{Role: "assistant", LocalID: api.ChatID(owner, "source"), ImageID: "picture"}}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	var calls sync.WaitGroup
	defer calls.Wait()
	defer cancel()
	// Caelis observations are published only after the IM checks native aliases.
	for len(svc.ChatSnapshot(0, "", "").Snapshot.Items) == 0 {
		select {
		case <-ctx.Done():
			t.Fatal("original message never became visible")
		case <-time.After(time.Millisecond):
		}
	}
	reading, release := make(chan struct{}), make(chan struct{})
	results := make(chan api.Receipt, 2)
	calls.Go(func() {
		r, _ := backend.SubmitWithLocalImageQuote(ctx, svc, in, func(api.Item, string) (api.InputFile, error) {
			close(reading)
			select {
			case <-release:
			case <-ctx.Done():
			}
			return api.InputFile{Name: "quote.png", Path: "must-not-be-opened"}, nil
		})
		results <- r
	})
	select {
	case <-reading:
	case r := <-results:
		t.Fatal(r)
	case <-ctx.Done():
		t.Fatal("image not resolved")
	}
	if r := s.ReadSubmissionReceipt(in.ID); !r.Pending || r.ChatOwner != owner {
		t.Fatal("quote read before reservation", r)
	}
	queued := make(chan struct{})
	calls.Go(func() {
		next := backend.WithSteerReceipt(ctx, func(actual, id string) error {
			if actual != owner || id != "later" {
				t.Error("checkpoint lost native identity")
			}
			close(queued)
			return nil
		})
		r, _ := svc.Submit(next, api.Submission{ID: "later", Text: "second"})
		results <- r
	})
	select {
	case <-queued:
	case <-ctx.Done():
		t.Fatal("later input never reserved")
	}
	s.mu.Lock()
	if change == "session" {
		// Session renewal must not transfer even a matching native turn ID.
		s.state.Session.SessionId = "renewed"
		s.state.Views["renewed"] = &view{State: wire.SessionState{SessionId: "renewed", Run: s.state.Views["main"].State.Run}}
	} else {
		s.state.Views["main"].State.Run.TurnId = pointer("new-turn")
	}
	s.bumpLocked()
	s.mu.Unlock()
	close(release)
	for range 2 {
		if r := <-results; r.Outcome != "rejected" || r.ChatOwner != owner || r.Rejection != "steer_target_changed" {
			t.Fatal(r)
		}
	}
	if at, err := svc.BotConversationActivity(ctx, "new", owner, time.Now().Add(-24*time.Hour)); err != nil ||
		!at.LastUser.IsZero() || !at.First.IsZero() || at.Recent != 0 || at.Prior != 0 || at.AmbiguousRecent != 0 {
		t.Fatal("refusal counted as activity", at, err)
	}
	var rows []api.Item
	for _, row := range svc.ChatSnapshot(0, "", "").Snapshot.Items {
		if row.Kind == "user" {
			rows = append(rows, row)
		}
	}
	if len(rows) != 2 || rows[0].RequestID != "quoted" || rows[1].RequestID != "later" || rows[0].SeenAt >= rows[1].SeenAt {
		t.Fatal("original order lost", rows)
	}
	for _, row := range rows {
		if row.TurnKey != "t" || row.ChatOwner != owner || row.Status != "rejected" {
			t.Fatal("original identity lost", row)
		}
	}
}

func TestResidentSteerRemoteReadmission(t *testing.T) {
	var posts atomic.Int32
	s := activeSteerSession(t, func(w http.ResponseWriter, req *http.Request) {
		var in wire.SteerRequest
		if json.NewDecoder(req.Body).Decode(&in) != nil || value(in.OperationId) != "retry" || in.Target.TurnId != "t" || posts.Add(1) != 1 {
			t.Error("wrong retry", req.URL.Path)
		}
		writeFixture(w, wire.CommandResult{OperationId: "retry", Outcome: "committed"})
	})
	svc, resident := residentIngress(t, s, nil)
	first := map[string]bool{}
	svc.SetUserSubmitter(func(ctx context.Context, in api.Submission, files []api.InputFile) (api.Receipt, error) {
		if !first[in.ID] {
			first[in.ID] = true
			s.mu.Lock()
			s.recoveryGeneration++
			s.bumpLocked()
			s.mu.Unlock()
		}
		return resident.SubmitUser(ctx, in, files)
	})
	send := func(id, text string) (api.Receipt, error) {
		return backend.SubmitRemote(t.Context(), svc, api.Submission{ID: id, Text: text, IngressFence: svc.RecoveryState().Fence}, nil)
	}
	for _, id := range []string{"retry", "changed"} {
		if _, err := send(id, "same"); !errors.Is(err, api.ErrRecoveryPending) || posts.Load() != 0 || len(svc.Snapshot().Items) != 0 {
			t.Fatal("recovery caused an effect", err)
		}
	}
	if r, _ := send("retry", "different"); r.Rejection != "input_conflict" {
		t.Fatal(r)
	}
	for range 2 {
		if r, err := send("retry", "same"); err != nil || r.Outcome != "accepted" || posts.Load() != 1 {
			t.Fatal(r, err)
		}
	}
	s.mu.Lock()
	s.state.Views["main"].State.Run.TurnId = pointer("other")
	s.bumpLocked()
	s.mu.Unlock()
	if r, err := send("changed", "same"); err != nil || r.Rejection != "steer_target_changed" || posts.Load() != 1 {
		t.Fatal(r, err)
	}
}

func TestResidentSteerReconciliationTimeout(t *testing.T) {
	var posts, reads atomic.Int32
	s := activeSteerSession(t, func(w http.ResponseWriter, req *http.Request) {
		if req.Method == "POST" {
			posts.Add(1)
			drop(w)
			return
		}
		if req.Method != "GET" || req.URL.Path != "/api/control/v1/operations/lost" {
			t.Error(req.URL.Path)
		}
		reads.Add(1)
		w.WriteHeader(http.StatusNotFound)
	})
	svc, _ := residentIngress(t, s, nil)
	if r, _ := svc.Submit(t.Context(), api.Submission{ID: "lost", Text: "before"}); r.Outcome != "unknown" {
		t.Fatal(r)
	}
	if _, err := svc.SaveDraft(api.Draft{Text: "keep me"}); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	r, err := svc.Submit(t.Context(), api.Submission{ID: "later", Text: "keep me"})
	if err != nil || time.Since(start) < 10*time.Second || r.ID != "later" || r.Outcome != "rejected" || r.Rejection != "steer_reconcile_timeout" || !strings.Contains(r.Message, "未发送") {
		t.Fatal(r, err, time.Since(start))
	}
	if posts.Load() != 1 || reads.Load() != 1 || s.ReadSubmissionReceipt("lost").Outcome != "unknown" || s.ReadSubmissionReceipt("later").Outcome != "rejected" || svc.Draft().Text != "keep me" {
		t.Fatal("timeout changed the original receipt, draft or effects")
	}
}
