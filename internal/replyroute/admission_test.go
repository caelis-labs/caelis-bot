package replyroute

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

type admissionEngine struct {
	view api.Snapshot
	run  func(*admissionEngine, api.Submission) (api.Receipt, error)
}

func (e *admissionEngine) Snapshot() api.Snapshot { return e.view }
func (e *admissionEngine) Submit(_ context.Context, in api.Submission, _ []api.InputFile) (api.Receipt, error) {
	return e.run(e, in)
}

func TestReplyDestinationSettlesRefusalAndRetainsRealUncertainty(t *testing.T) {
	for _, tc := range []struct {
		name, id, outcome, want string
		cause                   error
	}{
		{"rejected with empty ID", "", "rejected", "rejected", errors.New("preparation was refused")},
		{"original rejected ID after switch", "candidate", "rejected", "rejected", nil},
		{"pre-dispatch recovery", "", "", "rejected", api.ErrRecoveryPending},
		{"lost response", "", "", "unknown", context.DeadlineExceeded},
		{"another receipt", "foreign", "rejected", "unknown", nil},
		{"success lacks original owner", "candidate", "accepted", "unknown", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			store, err := Open(root)
			if err != nil {
				t.Fatal(err)
			}
			phone := Endpoint{Channel: "weixin", Binding: "pair-a"}
			before := api.Snapshot{ChatOwner: "original", RuntimeOwner: "connection-a"}
			e := &admissionEngine{view: before, run: func(_ *admissionEngine, in api.Submission) (api.Receipt, error) {
				return api.Receipt{ID: in.ID, Outcome: "accepted"}, nil
			}}
			_, _ = store.Submit(WithSource(t.Context(), phone), e, api.Submission{ID: "phone-first"}, nil)
			token, ok := store.Current("original", phone)
			if !ok {
				t.Fatal("fixture lacks initial route")
			}
			e.run = func(e *admissionEngine, _ api.Submission) (api.Receipt, error) {
				e.view = api.Snapshot{ChatOwner: "successor", RuntimeOwner: "connection-b"}
				return api.Receipt{ID: tc.id, Outcome: tc.outcome}, tc.cause
			}
			receipt, _ := store.Submit(FromLocal(t.Context()), e, api.Submission{ID: "candidate"}, nil)
			if receipt.ID != "candidate" || receipt.Outcome != tc.want {
				t.Fatal(receipt)
			}
			store, err = Open(root)
			if err != nil {
				t.Fatal(err)
			}
			if store.Obsolete(token) || store.Matches(token) != (tc.want == "rejected") {
				t.Fatalf("original fence after restart does not match %s", tc.want)
			}
			if _, ok := store.Current("successor", Endpoint{Channel: "local"}); ok {
				t.Fatal("successor acquired the old receipt")
			}
		})
	}
}

func TestReplyDestinationFirstOwnerAndOutOfOrderCompletion(t *testing.T) {
	root := t.TempDir()
	store, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	phone := Endpoint{Channel: "telegram", Binding: "pair-b"}
	e := &admissionEngine{run: func(e *admissionEngine, _ api.Submission) (api.Receipt, error) {
		e.view = api.Snapshot{ChatOwner: "created", RuntimeOwner: "new-connection"}
		return api.Receipt{}, context.DeadlineExceeded
	}}
	receipt, _ := store.Submit(WithSource(t.Context(), phone), e, api.Submission{ID: "first"}, nil)
	if receipt.Outcome != "unknown" {
		t.Fatal(receipt)
	}
	store, err = Open(root)
	if err != nil {
		t.Fatal(err)
	}
	store.Observe(api.Snapshot{ChatOwner: "wrong", LastReceipt: api.Receipt{ID: "first", Outcome: "accepted"}})
	if len(store.pending) != 1 {
		t.Fatal("unbound input settled from selected session")
	}
	store.Observe(api.Snapshot{ChatOwner: "another", InputSources: []api.InputSource{{ChatOwner: "created", RuntimeOwner: "original-connection", TurnKey: "native-turn", RequestID: "first"}}})
	if _, ok := store.Current("created", phone); !ok {
		t.Fatal("original native input did not bind first admission")
	}

	entered, release, completed := make(chan struct{}), make(chan struct{}), make(chan api.Receipt, 1)
	old := &admissionEngine{view: e.view, run: func(_ *admissionEngine, in api.Submission) (api.Receipt, error) {
		close(entered)
		<-release
		return api.Receipt{ID: in.ID, ChatOwner: "created", Outcome: "accepted"}, nil
	}}
	go func() {
		r, _ := store.Submit(WithSource(t.Context(), Endpoint{Channel: "weixin", Binding: "late"}), old, api.Submission{ID: "concurrent-old"}, nil)
		completed <- r
	}()
	<-entered
	var calls atomic.Int32
	fast := &admissionEngine{view: e.view, run: func(_ *admissionEngine, in api.Submission) (api.Receipt, error) {
		calls.Add(1)
		return api.Receipt{ID: in.ID, ChatOwner: "created", Outcome: "accepted"}, nil
	}}
	r, _ := store.Submit(FromLocal(t.Context()), fast, api.Submission{ID: "concurrent-old"}, nil)
	if r.Outcome != "rejected" || calls.Load() != 0 {
		t.Error("foreign retry touched native admission", r)
	}
	r, _ = store.Submit(FromLocal(t.Context()), fast, api.Submission{ID: "concurrent-new"}, nil)
	close(release)
	if oldReceipt := <-completed; r.Outcome != "accepted" || oldReceipt.Outcome != "accepted" {
		t.Fatal(r, oldReceipt)
	}
	if _, ok := store.Current("created", Endpoint{Channel: "local"}); !ok {
		t.Fatal("late acknowledgement overtook newest admission")
	}
}

func TestReplyDestinationSameMicrosecondAndArchivedOriginals(t *testing.T) {
	root := t.TempDir()
	store, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().Truncate(time.Microsecond)
	store.now = func() time.Time { return at }
	e := &admissionEngine{view: api.Snapshot{ChatOwner: "original", Items: []api.Item{
		{ID: "old-same-micro", ChatOwner: "original", Kind: "assistant", SeenAt: at.UnixMicro()},
		{ID: "old-undated", ChatOwner: "original", Kind: "tool"},
	}}, run: func(_ *admissionEngine, in api.Submission) (api.Receipt, error) {
		return api.Receipt{ID: in.ID, ChatOwner: "original", Outcome: "accepted"}, nil
	}}
	wx := Endpoint{Channel: "weixin", Binding: "binding"}
	submit := func(endpoint Endpoint, id string) api.Receipt {
		t.Helper()
		r, err := store.Submit(WithSource(t.Context(), endpoint), e, api.Submission{ID: id}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	submit(wx, "oldest")
	token, ok := store.Current("original", wx)
	if !ok || !store.Includes(token, "new-same-micro", at.UnixMicro()) ||
		store.Includes(token, api.ChatID("original", "old-same-micro"), at.UnixMicro()) ||
		store.Includes(token, "old-undated", at.Add(time.Second).UnixMicro()) ||
		store.Includes(token, "old-history", at.Add(-time.Microsecond).UnixMicro()) {
		t.Fatal("same-timestamp publication order lost", token)
	}
	if _, err := store.beginInput(t.Context(), "unresolved", input{Session: "original", Endpoint: wx}, false); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < acceptedLimit+20; i++ {
		submit(wx, fmt.Sprint("accepted-", i))
	}
	submit(Endpoint{Channel: "local"}, "desktop")
	if _, present := store.state.Inputs["oldest"]; present || len(store.state.Inputs) > acceptedLimit+1 || !store.state.Archived {
		t.Fatal("accepted hot checkpoint grew without compaction")
	}
	store, err = Open(root)
	if err != nil {
		t.Fatal(err)
	}
	originalCalls := 0
	e.run = func(_ *admissionEngine, in api.Submission) (api.Receipt, error) {
		originalCalls++
		return api.Receipt{ID: in.ID, Outcome: "accepted"}, nil
	}
	e.view = api.Snapshot{ChatOwner: "replacement"}
	for _, id := range []string{"oldest", fmt.Sprint("accepted-", acceptedLimit+19), "unresolved"} {
		want := "accepted"
		if id == "unresolved" {
			want = "unknown"
		}
		if got := submit(wx, id); got.Outcome != want || got.ChatOwner != "original" || !got.Replayed {
			t.Fatal("lost original receipt after restart and replacement", id, got)
		}
		for _, other := range []Endpoint{{Channel: "weixin", Binding: "other-pair"}, {Channel: "telegram", Binding: wx.Binding}, {Channel: "local"}} {
			if got := submit(other, id); got.Outcome != "rejected" || got.ChatOwner != "" {
				t.Fatal("foreign endpoint read the original receipt", id, got)
			}
		}
		if got, err := store.Submit(WithSource(t.Context(), wx), e, api.Submission{ID: id, SystemOwner: "replacement"}, nil); err != nil || got.Outcome != "rejected" {
			t.Fatal("bound input crossed the original owner", got, err)
		}
	}
	if _, ok := store.Current("replacement", wx); ok {
		t.Fatal("replayed input claimed the new route")
	}
	if originalCalls != 0 {
		t.Fatal("compacted originals replayed")
	}
	if _, ok := store.Current("original", wx); ok {
		t.Fatal("a compacted original gained delivery")
	}
	if err := os.Rename(filepath.Join(root, "reply-receipts.sqlite"), filepath.Join(root, "offline-index")); err != nil {
		t.Fatal(err)
	}
	r, err := store.Submit(WithSource(t.Context(), wx), e, api.Submission{ID: "oldest"}, nil)
	if r.Outcome != "rejected" || err == nil || originalCalls != 0 {
		t.Fatal("unavailable replay index dispatched", r, err)
	}
}
