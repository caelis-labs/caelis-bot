package eventplan

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestUpgradePreservesClockCadenceAndOriginalReceipts(t *testing.T) {
	e, now := setup(t)
	raw := []byte(`{
		"version":1,
		"migration":{"version":1,"digest":"old-import","completed":"2026-10-01T00:00:00Z"},
		"events":[{"id":"clock","label":"Periodic clock","kind":"wake"},
			{"id":"old","label":"Legacy plugin","kind":"tool","arguments":{"old":"sensitive collector args"}},
			{"id":"native","label":"Desktop observer","kind":"native"}],
		"plans":[
			{"id":"repeat","event":"clock","kind":"interval","seconds":60,"cooldownSeconds":3600,"status":"active","created":"2026-10-19T08:00:00Z","next":"2026-10-19T08:01:00Z","expires":"2026-11-18T08:00:00Z"},
			{"id":"old","event":"old","kind":"interval","seconds":60,"status":"active","created":"2026-10-19T08:00:00Z","next":"2026-10-19T08:00:00Z"},
			{"id":"native","event":"native","kind":"native","grantId":"care:old","status":"active","created":"2026-10-19T08:00:00Z","next":"2026-10-19T08:00:00Z"}],
		"occurrences":[
			{"id":"occurrence:unsent","plan":"old","event":"old","status":"pending","at":"2026-10-19T08:00:00Z"},
			{"id":"original-activation","plan":"native","event":"native","status":"dispatching","at":"2026-10-19T08:00:00Z"}]}`)
	if err := os.WriteFile(e.path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	restored, err := Open(e.path, *now)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	s := restored.Snapshot()
	if s.Version != 3 || len(s.Events) != 1 || s.Events[0].ID != "clock" || s.Occurrences[0].Status != "cancelled" || s.Occurrences[1].Status != "unknown_wake" {
		t.Fatal("old collector could still run or receipt was discarded", s)
	}
	settled, wakes, revoked := false, 0, 0
	d := Delivery{
		Ready: func() bool { return true },
		Submit: func(_ context.Context, w Wake) (string, error) {
			if w.Plan != "repeat" {
				t.Fatal("legacy collector was replayed", w)
			}
			wakes++
			return "accepted", nil
		},
		Receipt: func(id string) string {
			if id != "original-activation" {
				t.Fatal("wrong receipt", id)
			}
			if settled {
				return "accepted"
			}
			return "unknown"
		},
		Revoke: func(id string) error {
			if id == "care:old" {
				if !settled {
					t.Fatal("grant revoked before original receipt")
				}
				revoked++
			}
			return nil
		},
	}
	tick(t, restored, now.Add(time.Minute), d)
	settled = true
	tick(t, restored, now.Add(2*time.Minute), d)
	tick(t, restored, now.Add(2*time.Minute), d)
	if wakes != 2 || revoked != 1 {
		t.Fatalf("clock=%d, grant=%d", wakes, revoked)
	}
	upgraded, err := os.ReadFile(e.path)
	if err != nil || strings.Contains(string(upgraded), "sensitive collector args") || strings.Contains(string(upgraded), "cooldownSeconds") {
		t.Fatal("legacy execution payload stayed in the active ledger", err)
	}
	if reopened, err := Open(e.path, now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	} else {
		reopened.Close()
	}
}

func TestUpgradeV2RetiresShellObservationsAndPreservesClocksAndReceipts(t *testing.T) {
	e, now := setup(t)
	raw := []byte(`{
		"version":2,
		"events":[
			{"id":"clock","label":"Periodic clock","kind":"wake","context":"Check agenda","created":"2026-10-19T08:00:00Z"},
			{"id":"shell-watch","label":"Watch PR","kind":"shell","command":"gh pr view 123 --json state","when":"event.state == 'MERGED'","retain":true,"created":"2026-10-19T08:00:00Z"},
			{"id":"shell-inflight","label":"In-flight watch","kind":"shell","command":"curl http://example.internal/status","when":"event.ok == true","created":"2026-10-19T08:00:00Z"}
		],
		"plans":[
			{"id":"clock","event":"clock","kind":"interval","seconds":60,"status":"active","created":"2026-10-19T08:00:00Z","next":"2026-10-19T08:01:00Z"},
			{"id":"shell-watch","event":"shell-watch","kind":"interval","seconds":60,"when":"event.state == 'MERGED'","status":"active","created":"2026-10-19T08:00:00Z","next":"2026-10-19T08:00:30Z"},
			{"id":"shell-inflight","event":"shell-inflight","kind":"after","seconds":10,"when":"event.ok == true","grantId":"schedule:shell-inflight","status":"active","created":"2026-10-19T08:00:00Z","next":"2026-10-19T08:00:10Z"}
		],
		"occurrences":[
			{"id":"occurrence:notice","plan":"shell-watch","event":"shell-watch","at":"2026-10-19T08:00:00Z","status":"pending","collectionNotice":{"at":"2026-10-19T08:00:00Z","status":"failed","issue":"collection_failed"}},
			{"id":"occurrence:collecting","plan":"shell-watch","event":"shell-watch","at":"2026-10-19T08:00:00Z","status":"collecting"},
			{"id":"occurrence:dispatched","plan":"shell-inflight","event":"shell-inflight","at":"2026-10-19T08:00:00Z","status":"dispatching"}
		]
	}`)
	if err := os.WriteFile(e.path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	restored, err := Open(e.path, *now)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()

	s := restored.Snapshot()
	if s.Version != 3 || len(s.Events) != 1 || s.Events[0].ID != "clock" {
		t.Fatalf("expected only clock event to survive v2->v3 upgrade: %+v", s)
	}
	byPlan := map[string]Plan{}
	for _, p := range s.Plans {
		byPlan[p.ID] = p
	}
	if byPlan["clock"].Status != "active" ||
		byPlan["shell-watch"].Status != "cancelled" || byPlan["shell-watch"].Issue != "shell_observation_retired" ||
		byPlan["shell-inflight"].Status != "cancelled" || byPlan["shell-inflight"].Issue != "shell_observation_retired" {
		t.Fatalf("unexpected upgraded plan states: %+v", byPlan)
	}
	byOcc := map[string]Occurrence{}
	for _, o := range s.Occurrences {
		byOcc[o.ID] = o
	}
	if byOcc["occurrence:notice"].Status != "cancelled" ||
		byOcc["occurrence:collecting"].Status != "unknown" || byOcc["occurrence:collecting"].Issue != "collection_unconfirmed" || byOcc["occurrence:collecting"].Finished.IsZero() ||
		byOcc["occurrence:dispatched"].Status != "unknown_wake" || !byOcc["occurrence:dispatched"].Finished.IsZero() {
		t.Fatalf("unexpected upgraded occurrence states: %+v", byOcc)
	}

	// Shell commands must be scrubbed from persisted v3 ledger.
	upgraded, err := os.ReadFile(e.path)
	if err != nil || strings.Contains(string(upgraded), "gh pr view") || strings.Contains(string(upgraded), "example.internal") {
		t.Fatalf("retired shell command remained on disk: %s, err=%v", string(upgraded), err)
	}

	var wakes []Wake
	settled := false
	revoked := 0
	d := Delivery{
		Ready: func() bool { return true },
		Submit: func(_ context.Context, w Wake) (string, error) {
			wakes = append(wakes, w)
			return "accepted", nil
		},
		Receipt: func(id string) string {
			if id == "occurrence:dispatched" && settled {
				return "accepted"
			}
			return "unknown"
		},
		Revoke: func(id string) error {
			if id == "schedule:shell-inflight" {
				revoked++
			}
			return nil
		},
	}
	tick(t, restored, now.Add(time.Minute), d)
	if len(wakes) != 1 || wakes[0].Plan != "clock" || revoked != 0 {
		t.Fatalf("clock failed or grant revoked before receipt settled: wakes=%+v revoked=%d", wakes, revoked)
	}
	settled = true
	tick(t, restored, now.Add(2*time.Minute), d)
	if len(wakes) != 2 || revoked != 1 {
		t.Fatalf("expected second clock wake and retired grant revocation: wakes=%d revoked=%d", len(wakes), revoked)
	}
}

func TestUpgradeV2CollectingAndLegacyUnknownAllowGrantRevocationAndHistoryReclaim(t *testing.T) {
	e, now := setup(t)
	raw := []byte(`{
		"version":2,
		"events":[
			{"id":"shell-collecting","label":"Collecting","kind":"shell","command":"echo 1","when":"event.ok == true","created":"2026-10-19T08:00:00Z"},
			{"id":"shell-legacy-unknown","label":"Prior Unknown","kind":"shell","command":"echo 2","when":"event.ok == true","created":"2026-10-19T08:00:00Z"},
			{"id":"shell-mixed","label":"Mixed","kind":"shell","command":"echo 3","when":"event.ok == true","created":"2026-10-19T08:00:00Z"}
		],
		"plans":[
			{"id":"shell-collecting","event":"shell-collecting","kind":"interval","seconds":60,"when":"event.ok == true","grantId":"schedule:shell-collecting","status":"active","created":"2026-10-19T08:00:00Z","next":"2026-10-19T08:01:00Z"},
			{"id":"shell-legacy-unknown","event":"shell-legacy-unknown","kind":"interval","seconds":60,"when":"event.ok == true","grantId":"schedule:shell-legacy-unknown","status":"suspended","issue":"collection_unconfirmed","created":"2026-10-19T08:00:00Z","next":"2026-10-19T08:01:00Z"},
			{"id":"shell-mixed","event":"shell-mixed","kind":"after","seconds":10,"when":"event.ok == true","grantId":"schedule:shell-mixed","status":"active","created":"2026-10-19T08:00:00Z","next":"2026-10-19T08:00:10Z"}
		],
		"occurrences":[
			{"id":"occurrence:col-1","plan":"shell-collecting","event":"shell-collecting","at":"2026-10-19T08:00:00Z","status":"collecting"},
			{"id":"occurrence:unk-2","plan":"shell-legacy-unknown","event":"shell-legacy-unknown","at":"2026-10-19T08:00:00Z","status":"unknown","issue":"collection_unconfirmed"},
			{"id":"occurrence:col-3","plan":"shell-mixed","event":"shell-mixed","at":"2026-10-19T08:00:00Z","status":"collecting"},
			{"id":"occurrence:disp-3","plan":"shell-mixed","event":"shell-mixed","at":"2026-10-19T08:00:00Z","status":"dispatching"}
		]
	}`)
	if err := os.WriteFile(e.path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	restored, err := Open(e.path, *now)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()

	// Only shell-mixed has a real unresolved wake delivery (occurrence:disp-3),
	// so only shell-mixed may consume an active plan slot.
	if got := restored.activePlans(); got != 1 {
		t.Fatalf("expected activePlans=1 (only shell-mixed with unknown_wake), got %d", got)
	}

	s := restored.Snapshot()
	byOcc := map[string]Occurrence{}
	for _, o := range s.Occurrences {
		byOcc[o.ID] = o
	}
	for _, id := range []string{"occurrence:col-1", "occurrence:unk-2", "occurrence:col-3"} {
		if byOcc[id].Status != "unknown" || byOcc[id].Issue != "collection_unconfirmed" || byOcc[id].Finished.IsZero() {
			t.Fatalf("retired collection occurrence %s not finalized for retention/grant release: %+v", id, byOcc[id])
		}
	}
	if byOcc["occurrence:disp-3"].Status != "unknown_wake" || !byOcc["occurrence:disp-3"].Finished.IsZero() {
		t.Fatalf("real unresolved wake delivery lost pending state: %+v", byOcc["occurrence:disp-3"])
	}

	revoked := map[string]int{}
	mixedSettled := false
	d := Delivery{
		Ready: func() bool { return true },
		Submit: func(_ context.Context, w Wake) (string, error) {
			t.Fatalf("retired observation replayed wake: %+v", w)
			return "rejected", nil
		},
		Receipt: func(id string) string {
			if id != "occurrence:disp-3" {
				t.Fatalf("unexpected receipt query for non-wake occurrence %q", id)
			}
			if mixedSettled {
				return "accepted"
			}
			return "unknown"
		},
		Revoke: func(id string) error {
			revoked[id]++
			return nil
		},
	}

	// Step past the 5s grant-revocation spacing to revoke both retired collection grants.
	tick(t, restored, now.Add(10*time.Second), d)
	tick(t, restored, now.Add(20*time.Second), d)
	tick(t, restored, now.Add(30*time.Second), d)
	if revoked["schedule:shell-collecting"] != 1 || revoked["schedule:shell-legacy-unknown"] != 1 {
		t.Fatalf("retired collection grants remained blocked: %+v", revoked)
	}
	if revoked["schedule:shell-mixed"] != 0 {
		t.Fatalf("grant with real unresolved wake delivery revoked early: %+v", revoked)
	}

	// History remains auditable during retention window before expiry.
	if len(restored.Snapshot().Occurrences) != 4 {
		t.Fatalf("expected all 4 occurrences retained within retention window, got %d", len(restored.Snapshot().Occurrences))
	}

	// Once the real unresolved wake delivery settles, shell-mixed's grant is revoked.
	mixedSettled = true
	tick(t, restored, now.Add(40*time.Second), d)
	if revoked["schedule:shell-mixed"] != 1 {
		t.Fatalf("mixed plan grant not revoked after unknown_wake settled: %+v", revoked)
	}
	if got := restored.activePlans(); got != 0 {
		t.Fatalf("expected activePlans=0 after all grants/wakes settled, got %d", got)
	}

	// After retention elapses, retired collection occurrences and plans are reclaimed.
	tick(t, restored, now.Add(Retention+time.Hour), d)
	after := restored.Snapshot()
	if len(after.Occurrences) != 0 || len(after.Plans) != 0 {
		t.Fatalf("expected retired occurrences and plans reclaimed after retention, got occ=%d plans=%d", len(after.Occurrences), len(after.Plans))
	}

	// Also verify an already-v3 ledger left with an unfinished unknown collection
	// occurrence is healed on Open without blocking grant revocation or reclaim.
	v3Path := filepath.Join(t.TempDir(), "events-v3-stuck.json")
	stuckV3 := []byte(`{
		"version":3,
		"events":[],
		"plans":[{"id":"stuck-plan","event":"stuck-plan","grantId":"schedule:stuck-plan","status":"cancelled","issue":"shell_observation_retired","created":"2026-10-19T08:00:00Z","finished":"2026-10-19T08:00:00Z"}],
		"occurrences":[{"id":"occurrence:stuck","plan":"stuck-plan","event":"stuck-plan","at":"2026-10-19T08:00:00Z","status":"unknown","issue":"collection_unconfirmed"}]
	}`)
	if err := os.WriteFile(v3Path, stuckV3, 0600); err != nil {
		t.Fatal(err)
	}
	healed, err := Open(v3Path, *now)
	if err != nil {
		t.Fatal(err)
	}
	defer healed.Close()
	if healed.activePlans() != 0 {
		t.Fatalf("healed v3 stuck plan still consumed active slot: %d", healed.activePlans())
	}
	stuckRevoked := 0
	tick(t, healed, now.Add(10*time.Second), Delivery{
		Revoke: func(id string) error {
			if id == "schedule:stuck-plan" {
				stuckRevoked++
			}
			return nil
		},
	})
	if stuckRevoked != 1 {
		t.Fatalf("expected stuck v3 grant revoked once, got %d", stuckRevoked)
	}
	tick(t, healed, now.Add(Retention+time.Hour), Delivery{})
	if s := healed.Snapshot(); len(s.Occurrences) != 0 || len(s.Plans) != 0 {
		t.Fatalf("healed v3 stuck history not reclaimed: %+v", s)
	}
}

func TestCareImportIsReadOnlyAndKeepsOutstandingIDs(t *testing.T) {
	e, now := setup(t)
	path := filepath.Join(t.TempDir(), "care.json")
	old := []byte(`{"version":2,"rules":[{"id":"old"}],"activations":[
		{"id":"original-accepted","ruleId":"old","status":"accepted"},
		{"id":"original-unknown","ruleId":"old","status":"unknown"},
		{"id":"never-dispatched","ruleId":"old","status":"pending"}]}`)
	if err := os.WriteFile(path, old, 0600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := e.MigrateLegacy(path, *now); err != nil {
			t.Fatal(err)
		}
	}
	s := e.Snapshot()
	if len(s.Events) != 0 || len(s.Occurrences) != 2 || s.Occurrences[0].ID != "original-accepted" || s.Occurrences[1].ID != "original-unknown" {
		t.Fatal("import changed the recoverable scope", s)
	}
	source, _ := os.ReadFile(path)
	if string(source) != string(old) {
		t.Fatal("legacy source altered")
	}
	raw, err := os.ReadFile(e.path)
	var saved State
	if err != nil || json.Unmarshal(raw, &saved) != nil || saved.Migration == nil {
		t.Fatal("migration lost its checkpoint", err)
	}
}
