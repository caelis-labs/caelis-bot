package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestFreshSetupDoesNotConnectAndDismissDoesNotChooseRuntime(t *testing.T) {
	root := t.TempDir()
	a, e := New(root, Host{})
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	if !a.NeedsSetup() || a.HasRuntimeChoice() {
		t.Fatal("fresh user bypassed choice")
	}
	if overview := a.setup.Overview(); overview.Active != "codex" || overview.HasRuntimeChoice {
		t.Fatalf("default provider must not imply a selection: %+v", overview)
	}
	if e = a.Backend.Connect(t.Context()); e == nil {
		t.Fatal("connected before selection")
	}
	if e = a.setup.Dismiss(); e != nil {
		t.Fatal(e)
	}
	if a.setup.Overview().Onboarding || a.HasRuntimeChoice() || !a.NeedsSetup() {
		t.Fatal("skip selected a runtime")
	}
	b, e := New(root, Host{})
	if e != nil {
		t.Fatal(e)
	}
	defer b.Close()
	if b.setup.Overview().Onboarding || b.HasRuntimeChoice() || !b.NeedsSetup() {
		t.Fatal("dismiss not retained")
	}
	if overview := b.setup.Overview(); overview.Active != "codex" || overview.HasRuntimeChoice {
		t.Fatalf("dismissed setup selected default provider: %+v", overview)
	}
}
func TestRuntimeProfilesAndDraftsStaySeparate(t *testing.T) {
	root := t.TempDir()
	a, e := New(root, Host{})
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	ca := api.RuntimeSettings{Runtime: "caelis", CLIPath: "/custom/caelis", CaelisStore: "/custom/store"}
	if e = a.setup.saveProfile(ca); e != nil {
		t.Fatal(e)
	}
	got, e := a.setup.Profile("caelis")
	if e != nil || got != ca {
		t.Fatal(got, e)
	}
	got, e = a.setup.Profile("codex")
	if e != nil || got.Runtime != "codex" || got.CLIPath != "" || got.CaelisStore != "" {
		t.Fatal("profiles leaked", got, e)
	}
	if _, e = a.setup.Profile("../../outside"); e == nil {
		t.Fatal("invalid profile path accepted")
	}
	if e = os.WriteFile(filepath.Join(root, "draft.json"), []byte(`{"text":"Codex draft","referenceIds":[]}`), 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(root, "runtime.json"), []byte(`{"runtime":"caelis"}`), 0600); e != nil {
		t.Fatal(e)
	}
	b, e := New(root, Host{})
	if e != nil {
		t.Fatal(e)
	}
	defer b.Close()
	if b.ProviderDirectory() == root {
		t.Fatal("Caelis used Codex draft directory")
	}
	if overview := b.setup.Overview(); overview.Active != "caelis" || !overview.HasRuntimeChoice {
		t.Fatalf("persisted selection missing from overview: %+v", overview)
	}
	if v := b.Backend.Draft(); v.Text != "" {
		t.Fatal("Codex draft crossed provider", v)
	}
}
func TestRestartGuardPreservesUnknownWork(t *testing.T) {
	var fileReads, dispatches int
	a, _ := fixtureApp(t, newTestEngine(), Host{ResolveFiles: func([]string) ([]api.InputFile, error) {
		fileReads++
		return nil, nil
	}})
	a.Backend.SetUserSubmitter(func(_ context.Context, in api.Submission, _ []api.InputFile) (api.Receipt, error) {
		dispatches++
		return api.Receipt{ID: in.ID, Outcome: "accepted"}, nil
	})
	if err := a.Backend.PrepareRestart(func() error { return os.ErrPermission }); err == nil {
		t.Fatal("guard ignored")
	}
	a.Backend.CancelRestart()
	// Every subsequent submission is refused before resolving file bytes.
	if err := a.Backend.PrepareRestart(func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	assertRestartSubmissionRejected(t, t.Context(), a, api.Submission{ID: "no-dispatch", Text: "blocked input", FileIDs: []string{"fixture-file"}})
	if fileReads != 0 || dispatches != 0 {
		t.Fatalf("restart refusal resolved files or dispatched input: reads=%d dispatches=%d", fileReads, dispatches)
	}
	a.Backend.CancelRestart()
	next := api.Submission{ID: "explicit-next", Text: "next input"}
	receipt, err := a.Backend.Submit(t.Context(), next)
	if err != nil || receipt.ID != next.ID || receipt.Outcome != "accepted" || dispatches != 1 {
		t.Fatalf("cancel restart did not admit the next explicit input once: %+v, %v, dispatches=%d", receipt, err, dispatches)
	}
}

func assertRestartSubmissionRejected(t *testing.T, ctx context.Context, a *Application, in api.Submission) {
	t.Helper()
	receipt, err := a.Backend.Submit(ctx, in)
	if err != nil || receipt.ID != in.ID || receipt.Outcome != "rejected" {
		t.Fatalf("restart admission did not return the original rejection for %q: %+v, %v", in.ID, receipt, err)
	}
}
