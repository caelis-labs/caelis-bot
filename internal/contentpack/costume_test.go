package contentpack

import (
	"slices"
	"testing"
)

func TestCaelisCostumePreference(t *testing.T) {
	const (
		sage  = "builtin:caelis"
		witch = "builtin:caelis/star-witch"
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
		t.Fatalf("unexpected opt-in: %+v", state.Appearance)
	}
	for _, id := range []string{auto, witch, sage, auto, "builtin:whale-girl/maid"} {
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
		if (id == sage || id == auto) && (got.Model != "" || got.Avatar != "") {
			t.Fatal(got)
		}
		if id == witch && (got.Model != "/models/caelis-star-witch-v1.glb" || got.Avatar != "") {
			t.Fatal(got)
		}
	}
	for _, id := range []string{"sage-dress", "star-witch"} {
		old, _ := readBuiltinFigures(`{"defaultCharacter":"caelis","defaultVariant":"sage-dress","characters":[{"id":"caelis","variants":[{"id":"` + id + `","model":"only.glb"}]}]}`)
		if slices.ContainsFunc(old, func(f builtinFigure) bool { return f.choice.ID == auto }) {
			t.Fatal("no day/night mode with only " + id)
		}
	}
}
