package weixin

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"syscall"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/localstate"
)

func TestPauseWriteRejectionRequiresProofBeforeReplacement(t *testing.T) {
	for _, tc := range []struct {
		name    string
		failure *localstate.WriteError
		want    bool
	}{
		{"sidecar parent sync failure", &localstate.WriteError{Stage: "delivery_payload", Err: &localstate.WriteError{Stage: "parent_sync", Err: syscall.EIO}}, true},
		{"file sync failure", &localstate.WriteError{Stage: "sync", Err: syscall.EIO}, true},
		{"rename refusal", &localstate.WriteError{Stage: "rename", Err: os.ErrPermission}, true},
		{"existing rename destination", &localstate.WriteError{Stage: "rename", Err: os.ErrExist}, true},
		{"ambiguous rename error", &localstate.WriteError{Stage: "rename", Err: syscall.EIO}, false},
		{"in-flight writer", &localstate.WriteError{Stage: "sync", Completion: make(chan localstate.WriteCompletion)}, false},
		{"published replacement", &localstate.WriteError{Stage: "parent_sync", Err: os.ErrPermission}, false},
		{"missing write evidence", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := pauseWriteRejected(tc.failure); got != tc.want {
				t.Fatalf("pause write rejected = %t, want %t", got, tc.want)
			}
		})
	}
}

func TestPauseCommitsBeforeStoppingChannel(t *testing.T) {
	b, err := Open(t.TempDir(), Host{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	b.state.BotID, b.state.OwnerID, b.state.BaseURL, b.state.Enabled = "fixture-bot", "fixture-owner", defaultBase, true
	b.secretInbox["pending"] = "fixture"
	if err := b.saveLocked(); err != nil {
		t.Fatal(err)
	}
	path := b.path
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() {
		<-ctx.Done()
		close(done)
	}()
	stops := 0
	b.cancel, b.done = cancel, done
	b.client, err = newProtocol(defaultBase, "fixture-token", &http.Client{Transport: mediaTransport(func(r *http.Request) (*http.Response, error) {
		stops++
		if r.URL.Path != "/ilink/bot/msg/notifystop" {
			t.Errorf("unexpected channel request: %s", r.URL.Path)
		}
		data, err := os.ReadFile(path)
		var saved document
		if err != nil || json.Unmarshal(data, &saved) != nil || saved.Enabled {
			t.Error("channel stopped before its paused state was published")
		}
		return mediaResponse(http.StatusOK, []byte(`{"ret":0}`)), nil
	})})
	if err != nil {
		t.Fatal(err)
	}

	b.path = t.TempDir() // Renaming the state file over a directory fails.
	status, err := b.Pause()
	t.Logf("failed pause: enabled=%t canceled=%t stopNotifications=%d", status.Enabled, ctx.Err() != nil, stops)
	if err == nil || !status.Enabled || ctx.Err() != nil || stops != 0 || b.secretInbox["pending"] != "fixture" {
		t.Fatal("failed write stopped the active channel or cleared its pending input")
	}

	b.path = path
	status, err = b.Pause()
	if err != nil || status.Enabled || ctx.Err() == nil || stops != 1 || len(b.secretInbox) != 0 {
		t.Fatalf("committed pause did not stop and join the original channel: enabled=%t stops=%d err=%v", status.Enabled, stops, err)
	}
}
