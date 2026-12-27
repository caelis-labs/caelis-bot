package contentpack

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestCaelisCostumePreference(t *testing.T) {
	const (
		sage  = "builtin:caelis"
		witch = "builtin:caelis/star-witch"
		berry = "builtin:caelis/berry-winter"
		tea   = "builtin:caelis/sakura-tea"
		auto  = "builtin:caelis/local-time"
	)
	root := t.TempDir()
	open := func() *Registry {
		t.Helper()
		r, err := NewRegistry(root)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	r := open()
	state := r.BotState()
	if state.Appearance.Selection.Character != sage {
		t.Fatalf("unexpected default: %+v", state.Appearance)
	}
	if slices.ContainsFunc(state.Characters, func(c Choice) bool { return c.ID == auto }) {
		t.Fatalf("local-time choice must be removed: %+v", state.Characters)
	}
	for _, id := range []string{witch, berry, tea, sage, "builtin:whale-girl/maid"} {
		if !slices.ContainsFunc(state.Characters, func(c Choice) bool { return c.ID == id }) {
			t.Fatalf("missing choice %s", id)
		}
		wanted := Selection{Character: id, Avatar: "follow"}
		if _, err := r.Select(wanted); err != nil {
			t.Fatal(err)
		}
		r = open()
		got := r.BotState().Appearance
		if got.Selection != wanted || got.Key != id {
			t.Fatalf("restore %s: %+v", id, got)
		}
		if id == sage && (got.Model != "" || got.Avatar != "") {
			t.Fatal(got)
		}
		if id == tea && (got.Model != "/models/caelis-sakura-tea-v1.glb" || got.Avatar != "") {
			t.Fatal(got)
		}
		if id == witch && (got.Model != "/models/caelis-star-witch-v1.glb" || got.Avatar != "") {
			t.Fatal(got)
		}
		if id == berry && (got.Model != "/models/caelis-berry-winter-v1.glb" || got.Avatar != "") {
			t.Fatal(got)
		}
	}

	// Legacy automatic preference resolves to the fixed default outfit on restart.
	if err := os.WriteFile(filepath.Join(root, "selection.json"), []byte(`{"character":"builtin:caelis/local-time","avatar":"follow"}`), 0600); err != nil {
		t.Fatal(err)
	}
	r = open()
	restored := r.BotState()
	if restored.Appearance.Selection != (Selection{Character: sage, Avatar: "follow"}) || restored.Appearance.Key != sage || restored.Appearance.Model != "" || restored.Appearance.Avatar != "" {
		t.Fatalf("legacy local-time did not resolve to default outfit: %+v", restored.Appearance)
	}
	if restored.Notice != "" {
		t.Fatalf("unexpected notice for retired local-time choice: %q", restored.Notice)
	}
	if _, err := r.Select(Selection{Character: auto, Avatar: "follow"}); err != nil {
		t.Fatal(err)
	}
	if got := open().BotState().Appearance; got.Selection.Character != sage || got.Key != sage {
		t.Fatalf("selecting retired local-time must persist default outfit: %+v", got)
	}
}
