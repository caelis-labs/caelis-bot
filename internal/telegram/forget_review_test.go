package telegram

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
	"github.com/caelis-labs/caelis-bot/internal/secretstore"
)

func TestReviewFailedForgetPreservesCredential(t *testing.T) {
	b, _ := testBridge(t, Host{})
	paired(b)
	b.state.Bot = "fixture_bot"
	b.state.Owner = "Fixture Alice"
	if err := b.saveLocked(); err != nil {
		t.Fatal(err)
	}
	root := filepath.Dir(b.path)
	var deleted bool
	b.secrets = secretstore.Functions{
		DeleteFunc: func(string) error { deleted = true; return nil },
	}
	b.path = filepath.Join(root, "synthetic-write-obstruction")
	if err := os.Mkdir(b.path, 0700); err != nil {
		t.Fatal(err)
	}
	stopped := false
	b.cancel = func() { stopped = true }
	b.done = make(chan struct{})
	close(b.done)
	status, err := b.Forget(b.Status().RemovalTarget)
	if err == nil {
		t.Fatal("fixture did not trigger a failed state write")
	}
	if stopped {
		t.Fatal("a refusal before replacement stopped the running channel")
	}
	reopened, err := Open(root, Host{})
	if err != nil {
		t.Fatal(err)
	}
	if deleted || !status.Paired || !reopened.Status().Paired {
		t.Errorf("Forget returned error, current paired=%t, reopened paired=%t, credential deleted=%t", status.Paired, reopened.Status().Paired, deleted)
	}
	b.path = reopened.path
	if status, err = b.Forget(b.Status().RemovalTarget); err != nil || status.Paired || status.RemovalID != "" || !deleted {
		t.Fatal("retry after the filesystem recovered did not complete removal")
	}
	reopened, err = Open(root, Host{})
	if err != nil || reopened.Status().Paired || reopened.Status().RemovalID != "" {
		t.Fatal("successful retry reopened as paired or pending")
	}
}

func TestForgetKeepsDurableCleanupAcrossRestart(t *testing.T) {
	for _, mode := range []string{"normal", "delete failed", "final checkpoint failed", "final parent sync failed"} {
		t.Run(mode, func(t *testing.T) {
			finalParentFailure := mode == "final parent sync failed"
			if finalParentFailure && (os.Getuid() == 0 || (runtime.GOOS != "linux" && runtime.GOOS != "darwin")) {
				t.Skip("requires ordinary-user directory permissions")
			}
			wantPending := mode == "delete failed" || mode == "final checkpoint failed"
			root := t.TempDir()
			b, err := Open(root, Host{})
			if err != nil {
				t.Fatal(err)
			}
			paired(b)
			b.state.Bot = "fixture_bot"
			b.state.Owner = "Fixture Owner"
			if err := b.saveLocked(); err != nil {
				t.Fatal(err)
			}
			credential := &secretstore.FileStore{Root: filepath.Join(root, "FixtureCredentials"), Namespace: "fixture"}
			const value = "SYNTHETIC_private_cleanup_value"
			if err := credential.Save(b.account, value); err != nil {
				t.Fatal("fixture credential could not be saved")
			}
			path := b.path
			obstruction := filepath.Join(root, "checkpoint-obstruction")
			if err := os.Mkdir(obstruction, 0700); err != nil {
				t.Fatal(err)
			}
			if finalParentFailure {
				t.Cleanup(func() { _ = os.Chmod(root, 0700) })
			}
			deletes := 0
			b.secrets = secretstore.Functions{DeleteFunc: func(id string) error {
				deletes++
				reopened, err := Open(root, Host{})
				if err != nil || reopened.Status().Paired || reopened.Status().RemovalID == "" {
					t.Error("credential deletion preceded the durable unpaired checkpoint")
				}
				if mode == "delete failed" {
					return errors.New(value)
				}
				if err := credential.Delete(id); err != nil {
					return err
				}
				if mode == "final checkpoint failed" {
					b.path = obstruction
				}
				if finalParentFailure {
					if err := os.Chmod(root, 0300); err != nil {
						t.Fatal(err)
					}
					if err := localstate.SyncParent(path); !errors.Is(err, os.ErrPermission) {
						t.Fatal("fixture did not deny the final checkpoint's parent open")
					}
				}
				return nil
			}}
			result, err := b.Forget(b.Status().RemovalTarget)
			if finalParentFailure {
				if err := os.Chmod(root, 0700); err != nil {
					t.Fatal(err)
				}
			}
			if result.Paired || deletes != 1 {
				t.Fatal("remove retained the active pairing or duplicated the delete")
			}
			if !wantPending {
				if err != nil || result.RemovalID != "" {
					t.Fatal("normal remove did not finish")
				}
			} else if err == nil || strings.Contains(err.Error(), value) || result.RemovalID == "" {
				t.Fatal("partial remove omitted its durable cleanup or exposed the raw failure")
			}
			raw, err := os.ReadFile(path)
			if err != nil || strings.Contains(string(raw), value) {
				t.Fatal("credential entered the pairing document")
			}
			reopened, err := Open(root, Host{})
			if err != nil || reopened.Status().Paired || (reopened.Status().RemovalID != "") != wantPending {
				t.Fatal("restart changed the committed removal")
			}
			reopened.secrets = secretstore.Functions{DeleteFunc: func(id string) error {
				deletes++
				return credential.Delete(id)
			}}
			reopened.Start()
			if reopened.Status().Paired || reopened.Status().RemovalID != "" {
				t.Fatal("startup did not settle the original cleanup")
			}
			expected := 1
			if wantPending {
				expected++
			}
			if deletes != expected {
				t.Fatal("startup missed pending cleanup or removed an already settled credential")
			}
			if _, err := credential.Load(b.account); err == nil {
				t.Fatal("removed credential remained readable")
			}
			reopenedAgain, err := Open(root, Host{})
			if err != nil || reopenedAgain.Status().Paired || reopenedAgain.Status().RemovalID != "" {
				t.Fatal("completed cleanup did not survive another restart")
			}
		})
	}
}

func TestForgetRejectsStaleConfiguredBotBeforeStopping(t *testing.T) {
	b, _ := testBridge(t, Host{})
	var credential string
	b.secrets = secretstore.Functions{
		SaveFunc:   func(_, value string) error { credential = value; return nil },
		DeleteFunc: func(string) error { credential = ""; return nil },
	}
	a, err := b.Connect(t.Context(), "SYNTHETIC_config_A", false)
	if err != nil || a.Paired || a.RemovalTarget == "" {
		t.Fatal("configured bot A did not expose a removal target")
	}
	fresh, err := b.Connect(t.Context(), "SYNTHETIC_config_B", false)
	if err != nil || fresh.Paired || fresh.Bot != a.Bot || fresh.RemovalTarget == "" || fresh.RemovalTarget == a.RemovalTarget {
		t.Fatal("same-name bot setup did not change its removal target")
	}
	reopened, err := Open(filepath.Dir(b.path), Host{})
	if err != nil || reopened.Status().RemovalTarget != fresh.RemovalTarget {
		t.Fatal("configured target did not survive restart")
	}
	b.mu.Lock()
	running := b.done
	b.mu.Unlock()
	for _, target := range []string{"", a.RemovalTarget} {
		status, err := b.Forget(target)
		var rejected *api.ActionRejectedError
		if !errors.As(err, &rejected) || rejected.Code != "channel_removal_changed" || status.RemovalTarget != fresh.RemovalTarget {
			t.Fatal("stale configured target was not rejected")
		}
		b.mu.Lock()
		sameLoop := running != nil && b.done == running
		b.mu.Unlock()
		if !sameLoop || credential != "SYNTHETIC_config_B" {
			t.Fatal("a stale confirmation stopped the bot or touched its credential")
		}
	}
	removed, err := b.Forget(fresh.RemovalTarget)
	if err != nil || removed.RemovalTarget != "" || removed.RemovalID != "" || credential != "" {
		t.Fatal("fresh confirmation did not remove the configured bot")
	}
}
