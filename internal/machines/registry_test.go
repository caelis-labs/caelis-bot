package machines

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
	"github.com/caelis-labs/caelis-bot/internal/tasks"
)

type registryLocal struct {
	inert
	sent int
}

func (l *registryLocal) SendWork(context.Context, api.TaskMessage) (api.Task, error) {
	l.sent++
	return api.Task{Outcome: "accepted"}, nil
}

const originalRegistry = `{"version":2,"profileId":"original","profiles":{"target":{"view":{"id":"target","name":"Target","state":"ready","pairingStatus":"approved","runtime":"caelis"}}},"routes":{"job":"target"},"runtimes":{"job":"codex"}}`

func TestIncompleteRegistryCannotAuthorizeWorkOrReload(t *testing.T) {
	for _, missing := range []string{"version", "profileId", "profiles", "routes", "runtimes", "route-runtime", "null", "empty"} {
		t.Run(missing, func(t *testing.T) {
			var doc map[string]json.RawMessage
			if err := json.Unmarshal([]byte(originalRegistry), &doc); err != nil {
				t.Fatal(err)
			}
			switch missing {
			case "route-runtime":
				doc["runtimes"] = json.RawMessage(`{}`)
			case "null":
				doc = nil
			case "empty":
				clear(doc)
			default:
				delete(doc, missing)
			}
			damaged, err := json.Marshal(doc)
			if err != nil {
				t.Fatal(err)
			}
			root := t.TempDir()
			path := filepath.Join(root, "machines.json")
			if err := os.WriteFile(path, damaged, 0600); err != nil {
				t.Fatal(err)
			}
			local := &registryLocal{}
			s, err := Open(root, local)
			if s == nil {
				t.Fatal("unavailable machine store disabled local work")
			}
			defer s.Close()
			if err == nil || s.state.ProfileID != "" {
				t.Error("adopted incomplete machine registry")
			}
			if len(s.Machines()) != 0 || len(s.TaskMachines()) != 0 || len(s.workPolls()) != 0 || s.loadErr == nil {
				t.Error("reload adopted incomplete authority")
			}
			in := api.TaskStart{Machine: "target"}
			if _, err := s.BindWork(t.Context(), in, "job", "codex"); err == nil {
				t.Error("bound a remote task without original registry")
			}
			if _, err := s.BindWork(t.Context(), in, "fresh", ""); err == nil {
				t.Error("reserved new remote work on damaged authority")
			}
			if _, err := s.SendWork(t.Context(), api.TaskMessage{ID: "job"}); err == nil || local.sent != 0 {
				t.Error("original remote input escaped to local owner")
			}
			if got := s.MachineMutation("original-change"); got.Status != "unknown" {
				t.Error("damaged registry settled a metadata operation")
			}
			if saved, err := os.ReadFile(path); err != nil || !bytes.Equal(saved, damaged) {
				t.Fatal("changed corrupt registry", err)
			}
			if err := os.WriteFile(path, []byte(originalRegistry), 0600); err != nil {
				t.Fatal(err)
			}
			if len(s.Machines()) != 1 || s.loadErr != nil || s.state.ProfileID != "original" {
				t.Fatal("did not recover original registry", s.loadErr)
			}
			if runtime, err := s.BindWork(t.Context(), in, "job", ""); err != nil || runtime != "codex" {
				t.Fatal("default replaced task's original runtime", runtime, err)
			}
			if runtime, err := s.BindWork(t.Context(), in, "fresh", ""); err != nil || runtime != "caelis" {
				t.Fatal("restored registry cannot bind new work", runtime, err)
			}
		})
	}
}

func TestLegacyRegistryCanOmitEmptyRuntimeMap(t *testing.T) {
	for _, routes := range []string{`{}`, `{"job":"target"}`} {
		root := t.TempDir()
		path := filepath.Join(root, "machines.json")
		legacy := []byte(`{"version":1,"profileId":"original","profiles":{"target":{"view":{"id":"target","runtime":"codex"}}},"routes":` + routes + `}`)
		if err := os.WriteFile(path, legacy, 0600); err != nil {
			t.Fatal(err)
		}
		s, err := Open(root, inert{})
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		if s.state.ProfileID != "original" || !s.state.Profiles["target"].Legacy || s.state.Runtimes == nil || !s.legacyUnpublished {
			t.Fatal("legacy profile did not retain its identity")
		}
		if routes != "{}" && s.state.Runtimes["job"] != "codex" {
			t.Fatal("original v1 runtime not restored")
		}
		if receipt := s.MachineMutation("lost-change"); receipt.Code != "machine_not_submitted" {
			t.Fatal("v1 metadata readback disagreed with open", receipt.Code)
		}
		if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, legacy) {
			t.Fatal("migration changed v1 source", err)
		}
	}
}

func TestRegistryRepairPreservesTaskLedgerTarget(t *testing.T) {
	for _, registry := range []string{
		`{"version":2,"profileId":"replacement","profiles":{},"routes":{"job":"target"},"runtimes":{"job":"codex"}}`,
		`{"version":2,"profileId":"original","profiles":{},"routes":{},"runtimes":{}}`,
		`{"version":2,"profileId":"original","profiles":{},"routes":{"job":"other"},"runtimes":{"job":"codex"}}`,
		`{"version":2,"profileId":"original","profiles":{},"routes":{"job":"target"},"runtimes":{"job":"caelis"}}`,
	} {
		root := t.TempDir()
		path := filepath.Join(root, "machines.json")
		if err := os.WriteFile(path, []byte(`{"version":2,"profileId":"original"}`), 0600); err != nil {
			t.Fatal(err)
		}
		local := &registryLocal{}
		s, err := Open(root, local)
		if err == nil || s == nil {
			t.Fatal("expected isolated registry failure")
		}
		defer s.Close()
		if _, err := s.BindWork(t.Context(), api.TaskStart{Machine: "target"}, "job", "codex"); err == nil {
			t.Fatal("restored remote route from damaged data")
		}
		if err := os.WriteFile(path, []byte(registry), 0600); err != nil {
			t.Fatal(err)
		}
		s.Machines()
		if s.loadErr == nil {
			t.Error("accepted registry inconsistent with retained task")
		}
		if _, err := s.SendWork(t.Context(), api.TaskMessage{ID: "job"}); err == nil || local.sent != 0 {
			t.Error("routed old remote input to local owner")
		}
		if _, err := s.SendWork(t.Context(), api.TaskMessage{ID: "local-task"}); err != nil || local.sent != 1 {
			t.Error("remote failure disabled unrelated local work")
		}
		if err := os.WriteFile(path, []byte(originalRegistry), 0600); err != nil {
			t.Fatal(err)
		}
		if len(s.Machines()) != 1 || s.route("job") != "target" || s.state.Runtimes["job"] != "codex" {
			t.Error("original route did not recover")
		}
	}
}

func TestRegistryReopenWaitsForFirstV2Publication(t *testing.T) {
	root := t.TempDir()
	legacy := []byte(`{"version":1,"profileId":"original","profiles":{},"routes":{}}`)
	if err := os.WriteFile(filepath.Join(root, "machines.json"), legacy, 0600); err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		entered, release := make(chan struct{}), make(chan struct{})
		done := make(chan error, 1)
		go func() {
			done <- localstate.Write(filepath.Join(root, "machines-v2.json"), localstate.PrepareWrite(func() (any, error) {
				close(entered)
				<-release
				return json.RawMessage(originalRegistry), nil
			}))
		}()
		<-entered
		type result struct {
			service *Service
			err     error
		}
		opened := make(chan result, 1)
		go func() {
			s, err := Open(root, inert{})
			opened <- result{s, err}
		}()
		synctest.Wait()
		early := len(opened) != 0
		close(release)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		got := <-opened
		if got.err != nil {
			t.Fatal(got.err)
		}
		defer got.service.Close()
		if early || got.service.legacyUnpublished || got.service.state.Runtimes["job"] != "codex" {
			t.Fatalf("restored stale v1 before v2 publication: early=%v", early)
		}
	})
}

func TestRegistryReadbackKeepsCompletedCleanup(t *testing.T) {
	s, err := Open(t.TempDir(), inert{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	const id = "lost-delete-result"
	pending := api.MachineMutationResult{ID: id, Status: "checking", CleanupPending: true, Machine: removedMachine("original")}
	s.state.Mutations[id] = pending
	if err := s.save(); err != nil {
		t.Fatal(err)
	}
	// The profile removal reached disk before its receipt was acknowledged.
	delete(s.state.Mutations, id)
	s.loadErr = errors.New("machine_save_unknown")
	got := s.MachineMutation(id)
	if got.Status != "succeeded" || got.CleanupPending || s.loadErr != nil {
		t.Fatal("did not settle original cleanup", got.Status, s.loadErr)
	}
	if s.state.Mutations[id] != got {
		t.Error("restored stale pending cleanup after publishing the final receipt")
	}
	if err := s.save(); err != nil {
		t.Fatal(err)
	}
	value, err := s.readMutationRegistryLocked()
	if err != nil || value.Mutations[id] != got {
		t.Fatal("the next save lost the completed cleanup", err)
	}
}

func TestLegacyRemoteTaskWithoutRuntimeKeepsMachineDuringRepair(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "machines.json")
	if err := os.WriteFile(path, []byte(`{"version":2,"profileId":"original"}`), 0600); err != nil {
		t.Fatal(err)
	}
	local := &registryLocal{}
	s, err := Open(root, local)
	if err == nil || s == nil {
		t.Fatal("expected isolated registry failure")
	}
	defer s.Close()
	ledger := filepath.Join(root, "tasks.json")
	if err := os.WriteFile(ledger, []byte(`{"version":1,"records":{"job":{"provider":"codex","view":{"id":"job","machine":"target","status":"completed"}}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := tasks.Open(ledger, filepath.Join(root, "Tasks"), "codex", s, reviewReports{}, func() api.Snapshot { return api.Snapshot{} }); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SendWork(t.Context(), api.TaskMessage{ID: "job"}); err == nil || local.sent != 0 {
		t.Error("legacy remote input escaped to local owner")
	}
	if _, err := s.BindWork(t.Context(), api.TaskStart{Machine: "target"}, "fresh", ""); err == nil || s.route("fresh") != "" {
		t.Error("failed new reservation retained a remote binding")
	}
	if err := os.WriteFile(path, []byte(`{"version":2,"profileId":"original","profiles":{},"routes":{"job":"other"},"runtimes":{"job":"codex"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	s.Machines()
	if s.loadErr == nil || s.route("job") != "target" {
		t.Error("lost the original machine fence on repair")
	}
	if err := os.WriteFile(path, []byte(originalRegistry), 0600); err != nil {
		t.Fatal(err)
	}
	if len(s.Machines()) != 1 || s.route("job") != "target" || s.state.Runtimes["job"] != "codex" {
		t.Error("did not recover runtime from original route")
	}
}
