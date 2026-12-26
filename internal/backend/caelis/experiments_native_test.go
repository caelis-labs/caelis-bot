package caelis

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func hasExperiment(v api.RuntimeExperiments, id string) bool {
	return slices.ContainsFunc(v.Features, func(f api.RuntimeExperiment) bool { return f.ID == id })
}

// Uses the externally supplied, pinned CLI. No provider, account or model call.
func TestNativeHostExperimentalPreferences(t *testing.T) {
	bin := os.Getenv("CAELIS_BOT_TEST_BINARY")
	if bin == "" {
		t.Skip("set CAELIS_BOT_TEST_BINARY for isolated Host acceptance")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	hostFixture := newNativeHostFixture(t, bin)
	root, settings := hostFixture.Root, hostFixture.settings
	env := newExecutionFixture(t, root)
	dir := filepath.Join(root, "bot")
	hostFixture.Env = env.env
	read := func() api.RuntimeExperiments {
		v, e := ReadRuntimeExperiments(ctx, settings, dir)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	hostFixture.start(t, ctx)
	v := read()
	if !v.Supported || !hasExperiment(v, "async_compact") {
		t.Fatal("pinned Host missing experimental contract")
	}
	defaults := v.Features
	for _, f := range defaults {
		if f.Enabled {
			t.Fatal("read initialized Core defaults", v)
		}
	}
	if err := ProbeBinding(ctx, settings, dir); err != nil {
		t.Fatal(err)
	}
	want := slices.Clone(defaults)
	for _, enabled := range []bool{true, false} {
		for i, f := range defaults {
			next, err := ChangeRuntimeExperiments(ctx, settings, dir, api.RuntimeExperimentChange{ID: f.ID, Enabled: enabled, ExpectedRevision: v.Revision})
			if err != nil || next.SaveState != "saved" || next.OperationID == "" || next.OperationID == v.OperationID {
				t.Fatalf("save %s=%t: %v %+v", f.ID, enabled, err, next)
			}
			want[i].Enabled = enabled
			if !slices.Equal(next.Features, want) {
				t.Fatalf("unexpected preferences after %s=%t: %+v", f.ID, enabled, next.Features)
			}
			v = next
		}
	}
	originalID, revision := v.OperationID, v.Revision
	hostFixture.stopForeground(t)
	hostFixture.start(t, ctx)
	for _, profile := range []string{dir, filepath.Join(root, "second-bot")} {
		if err := ProbeBinding(ctx, settings, profile); err != nil {
			t.Fatal(err)
		}
		current, e := ReadRuntimeExperiments(ctx, settings, profile)
		if e != nil || current.Revision != revision || !slices.Equal(current.Features, defaults) {
			t.Fatal("fresh profile changed shared configuration", current, e)
		}
	}
	v = read()
	for _, f := range v.Features {
		if f.Enabled {
			t.Fatal("restart overwrote user choice", v)
		}
	}
	if v.Revision != revision || v.OperationID != originalID {
		t.Fatal("restart wrote a new operation", v)
	}
	t.Logf("official Host: %d independent saves, restart and second profile preserved disabled choices", 2*len(defaults))
}
