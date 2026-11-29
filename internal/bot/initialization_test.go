package bot

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestIntroductionIsOneDurableOrdinaryUserMessage(t *testing.T) {
	for _, desc := range []string{"", "简洁、温和"} {
		t.Run(desc, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "intro.json")
			i, err := OpenInitializer(path)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = i.Initialize(t.Context(), api.BotIntroduction{Description: desc}); err == nil {
				t.Fatal("missing name accepted")
			}
			if _, err = i.Initialize(t.Context(), api.BotIntroduction{Name: " 星星 ", Description: desc}); err != nil {
				t.Fatal(err)
			}
			f := &fakeEngine{outcome: "accepted"}
			if err = i.Deliver(t.Context(), f, "codex"); err != nil || len(f.submissions) != 0 {
				t.Fatal("offline delivery", err)
			}
			i, err = OpenInitializer(path)
			if err != nil {
				t.Fatal(err)
			}
			_, err = i.Initialize(t.Context(), api.BotIntroduction{Name: "must not replace"})
			if err != nil {
				t.Fatal(err)
			}
			f.view.CanSend = true
			var wg sync.WaitGroup
			for range 4 {
				wg.Go(func() {
					if err := i.Deliver(t.Context(), f, "codex"); err != nil {
						t.Error(err)
					}
				})
			}
			wg.Wait()
			want := "你的名字是星星。"
			if desc != "" {
				want += "\n描述是" + desc
			}
			if len(f.submissions) != 1 || f.submissions[0].Text != want {
				t.Fatal("changed or duplicated introduction", f.submissions)
			}
			b, _ := os.ReadFile(path)
			if !strings.Contains(string(b), `"name":"星星"`) && !strings.Contains(string(b), `"name": "星星"`) {
				t.Fatal("accepted name was not saved")
			}
			if strings.Contains(string(b), `"prompt"`) || strings.Contains(string(b), "简洁、温和") {
				t.Fatal("accepted introduction prompt retained in the receipt")
			}
			i, err = OpenInitializer(path)
			if err != nil {
				t.Fatal(err)
			}
			if i.Initialization().Required || i.Initialization().Status != "accepted" || i.ResidentName("next-message") != "星星" {
				t.Fatal("initialization repeated")
			}
			if err = i.Deliver(t.Context(), f, "caelis"); err != nil || len(f.submissions) != 1 {
				t.Fatal("provider switch resent introduction")
			}
		})
	}
}

func TestRestoreResidentNameFromAcceptedIntroduction(t *testing.T) {
	path := filepath.Join(t.TempDir(), "intro.json")
	const original = "intro-original"
	if err := os.WriteFile(path, []byte(`{"version":1,"id":"intro-original","status":"accepted","runtime":"codex"}`), 0600); err != nil {
		t.Fatal(err)
	}
	i, err := OpenInitializer(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := i.RestoreName(t.Context(), func(_ context.Context, id string) (string, error) {
		if id != original {
			t.Fatal("looked up a different introduction", id)
		}
		return "你的名字是小北。。\n描述是偏好简明", nil
	}); err != nil {
		t.Fatal(err)
	}
	i, err = OpenInitializer(path)
	if err != nil || i.ResidentName("later") != "小北。" || i.state.ID != original || i.state.Prompt != "" {
		t.Fatal("restored name or original receipt differs", err)
	}
}
func TestUncertainIntroductionReconcilesWithoutReplay(t *testing.T) {
	path := filepath.Join(t.TempDir(), "intro.json")
	i, _ := OpenInitializer(path)
	i.Initialize(t.Context(), api.BotIntroduction{Name: "Test"})
	f := &fakeEngine{view: api.Snapshot{CanSend: true}, outcome: "unknown"}
	if err := i.Deliver(t.Context(), f, "codex"); err != nil {
		t.Fatal(err)
	}
	if _, err := i.RetryInitialization(t.Context()); err == nil {
		t.Fatal("unknown outcome retried")
	}
	id := f.submissions[0].ID
	if i.ResidentName(id) != "" || i.ResidentName("other") != "" {
		t.Fatal("uncertain introduction name entered subsequent work")
	}
	i, err := OpenInitializer(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = i.GuardRuntimeChange(); err == nil {
		t.Fatal("uncertainty permitted switch")
	}
	f.outcome = "accepted"
	f.view.LastReceipt = api.Receipt{ID: id, Outcome: "accepted"}
	i.Deliver(t.Context(), f, "caelis")
	if i.Initialization().Status != "unknown" || len(f.submissions) != 1 {
		t.Fatal("foreign receipt or replay")
	}
	i.Deliver(t.Context(), f, "codex")
	if i.Initialization().Status != "accepted" || len(f.submissions) != 1 {
		t.Fatal("reconciliation failed")
	}
}

func TestRejectedIntroductionRequiresExplicitRetryWithFreshID(t *testing.T) {
	path := filepath.Join(t.TempDir(), "intro.json")
	i, _ := OpenInitializer(path)
	i.Initialize(t.Context(), api.BotIntroduction{Name: "Test"})
	f := &fakeEngine{view: api.Snapshot{CanSend: true}, outcome: "rejected"}
	if err := i.Deliver(t.Context(), f, "codex"); err != nil {
		t.Fatal(err)
	}
	i, err := OpenInitializer(path)
	if err != nil {
		t.Fatal(err)
	}
	i.Deliver(t.Context(), f, "codex")
	if i.Initialization().Status != "rejected" || len(f.submissions) != 1 {
		t.Fatal("automatic retry")
	}
	if _, err = i.RetryInitialization(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.outcome = "accepted"
	i.Deliver(t.Context(), f, "codex")
	if len(f.submissions) != 2 || f.submissions[0].ID == f.submissions[1].ID || f.submissions[0].Text != f.submissions[1].Text || i.Initialization().Status != "accepted" {
		t.Fatal("invalid explicit retry")
	}
	if _, err = i.RetryInitialization(t.Context()); err == nil {
		t.Fatal("accepted introduction replay")
	}
}
