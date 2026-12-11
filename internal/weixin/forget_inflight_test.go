package weixin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/secretstore"
)

func TestForgetJoinsAdmittedInputBeforeDeletingCredential(t *testing.T) {
	const inputID = "fixture-admitted-input"
	submitted, canceled, release := make(chan string, 2), make(chan struct{}), make(chan struct{})
	releaseReceipt := sync.OnceFunc(func() { close(release) })
	root := t.TempDir()
	b, err := Open(root, Host{
		Snapshot: func() api.Snapshot { return api.Snapshot{Connection: "ready"} },
		Recovery: func() api.RecoveryState { return api.RecoveryState{} },
		Submit: func(ctx context.Context, input api.Submission, _ []api.InputFile) (api.Receipt, error) {
			submitted <- input.ID
			if input.ID == inputID {
				<-ctx.Done()
				close(canceled)
				<-release
			}
			// The original Runtime can accept a request even if the waiter was canceled.
			return api.Receipt{ID: input.ID, Outcome: "accepted"}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	b.state.BotID, b.state.OwnerID, b.state.BaseURL = "fixture-bot", "fixture-owner", defaultBase
	b.state.Binding, b.state.Enabled = "fixture-original-binding", true
	b.state.Inbox = []inbound{{ID: inputID, Text: "synthetic input"}, {ID: "fixture-queued-input", Text: "synthetic queued input"}}
	if err := b.saveLocked(); err != nil {
		t.Fatal(err)
	}

	type stopObservation struct {
		status  Status
		outcome string
		disk    []byte
		err     error
	}
	stopped := make(chan stopObservation, 1)
	var deleted atomic.Int32
	b.secrets = secretstore.Functions{
		LoadFunc: func(string) (string, error) { return "fixture-credential", nil },
		DeleteFunc: func(string) error {
			deleted.Add(1)
			if len(stopped) == 0 {
				return errors.New("credential deletion preceded the stop notification")
			}
			return nil
		},
	}
	originalTransport := http.DefaultTransport
	defer func() { http.DefaultTransport = originalTransport }()
	defer b.Close()
	defer releaseReceipt()
	http.DefaultTransport = mediaTransport(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/ilink/bot/getupdates":
			<-r.Context().Done()
			return nil, r.Context().Err()
		case "/ilink/bot/msg/notifystop":
			b.mu.Lock()
			outcome := b.state.Inputs[inputID]
			b.mu.Unlock()
			disk, err := os.ReadFile(b.path)
			stopped <- stopObservation{b.Status(), outcome, disk, err}
		case "/ilink/bot/msg/notifystart":
		default:
			return nil, errors.New("unexpected synthetic provider request")
		}
		return mediaResponse(http.StatusOK, []byte(`{"ret":0}`)), nil
	})

	target := b.Status().RemovalTarget
	b.Start()
	deadline := time.After(8 * time.Second)
	select {
	case id := <-submitted:
		if id != inputID {
			t.Fatalf("submitted unexpected request %q", id)
		}
	case <-deadline:
		t.Fatal("Runtime did not receive the original request")
	}
	removed := make(chan error, 1)
	go func() { _, err := b.Forget(target); removed <- err }()
	select {
	case <-canceled:
	case <-deadline:
		t.Fatal("removal did not cancel the original process loop")
	}
	pending := b.Status()
	if pending.Paired || pending.Enabled || pending.RemovalID == "" || pending.RemovalTarget != "" {
		t.Fatalf("status while draining = %+v", pending)
	}
	before, err := os.ReadFile(b.path)
	var checkpoint document
	if err != nil || json.Unmarshal(before, &checkpoint) != nil ||
		checkpoint.RemovalID != pending.RemovalID || checkpoint.BotID != "" || checkpoint.Enabled || len(checkpoint.Inbox) != 0 {
		t.Fatal("disk did not publish the same pending removal with an empty inbox")
	}
	if deleted.Load() != 0 || len(stopped) != 0 {
		t.Fatal("cleanup began before the original Runtime returned")
	}
	releaseReceipt()
	select {
	case err := <-removed:
		if err != nil {
			t.Fatal(err)
		}
	case <-deadline:
		t.Fatal("removal did not finish after the original request settled")
	}
	select {
	case stop := <-stopped:
		if stop.err != nil || !bytes.Equal(before, stop.disk) || stop.status.RemovalID != pending.RemovalID ||
			stop.status.Paired || stop.outcome != "accepted" {
			t.Fatal("stop did not observe the original accepted outcome and unchanged pending checkpoint")
		}
	default:
		t.Fatal("missing stop notification")
	}
	if len(submitted) != 0 || deleted.Load() != 1 {
		t.Fatal("removed connection admitted another input or did not delete its credential exactly once")
	}
	reopened, err := Open(root, Host{})
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if after := reopened.Status(); after.Paired || after.RemovalID != "" || len(reopened.state.Inputs) != 0 {
		t.Fatalf("reopened removal = %+v", after)
	}
}
