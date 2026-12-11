package weixin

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
	root := t.TempDir()
	b, err := Open(root, Host{})
	if err != nil {
		t.Fatal(err)
	}
	b.state.BotID = "fixture-bot"
	b.state.OwnerID = "fixture-owner"
	b.state.BaseURL = "https://ilinkai.weixin.qq.com"
	b.state.Enabled = true
	if err := b.saveLocked(); err != nil {
		t.Fatal(err)
	}
	var deleted bool
	b.secrets = secretstore.Functions{DeleteFunc: func(string) error { deleted = true; return nil }}
	b.path = filepath.Join(root, "synthetic-write-obstruction")
	if err := os.Mkdir(b.path, 0700); err != nil {
		t.Fatal(err)
	}
	stopped := false
	b.pairCancel = func() { stopped = true }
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
			b.state.BotID = "fixture-bot"
			b.state.OwnerID = "fixture-owner"
			b.state.BaseURL = "https://ilinkai.weixin.qq.com"
			b.state.Enabled = true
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

func TestForgetRejectsStaleTargetBeforeStopping(t *testing.T) {
	b, err := Open(t.TempDir(), Host{})
	if err != nil {
		t.Fatal(err)
	}
	b.state.BotID, b.state.OwnerID, b.state.Binding = "synthetic-bot", "synthetic-owner", "generation-A"
	a := b.Status()
	b.state.Binding = "generation-B"
	fresh := b.Status()
	if a.RemovalTarget == "" || fresh.RemovalTarget == "" || a.RemovalTarget == fresh.RemovalTarget {
		t.Fatal("same-account re-pairing did not change the removal target")
	}
	stopped := false
	b.pairCancel = func() { stopped = true }
	b.secrets = secretstore.Functions{DeleteFunc: func(string) error {
		t.Error("stale confirmation touched the credential")
		return nil
	}}
	for _, target := range []string{"", a.RemovalTarget} {
		status, err := b.Forget(target)
		var rejected *api.ActionRejectedError
		if !errors.As(err, &rejected) || rejected.Code != "channel_removal_changed" ||
			stopped || !status.Paired || status.RemovalTarget != fresh.RemovalTarget {
			t.Fatal("stale removal was not rejected before stopping the bridge")
		}
	}
}
