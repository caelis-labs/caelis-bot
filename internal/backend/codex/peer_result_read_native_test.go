package codex

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/bot"
	"github.com/caelis-labs/caelis-bot/internal/machines"
	"github.com/caelis-labs/caelis-bot/internal/tasks"
	"github.com/caelis-labs/caelis-bot/internal/workerpeer"
)

type isolatedPeerSource struct{ api.WorkRuntime }

func (isolatedPeerSource) WorkAdmission(ctx context.Context) error { return ctx.Err() }
func (isolatedPeerSource) WorkStates() []api.WorkState             { return nil }

// The caller already set a private HOME/CODEX_HOME and deterministic model.
// Source and execution host have separate Bot ledgers and native owners.
func checkNativePeerResultRead(t *testing.T, ctx context.Context, root, binary string) {
	t.Helper()
	targetDir := filepath.Join(root, "peer-target")
	if err := os.Mkdir(targetDir, 0700); err != nil {
		t.Fatal(err)
	}
	var ownerMu sync.Mutex
	var owner *WorkOwner
	target, err := workerpeer.Open(filepath.Join(targetDir, "peer"), func(_ context.Context, _, _, source string) (workerpeer.Owner, string, *api.WorkExecutionSettings, error) {
		ownerMu.Lock()
		defer ownerMu.Unlock()
		if owner == nil {
			dir := filepath.Join(source, "codex")
			if err := os.MkdirAll(dir, 0700); err != nil {
				return nil, "", nil, err
			}
			var err error
			owner, err = NewWorkOwner(SessionOptions{Binary: binary, Directory: dir, StateFile: filepath.Join(dir, "bindings.json"), WorkRoot: filepath.Join(source, "tasks")})
			if err != nil {
				return nil, "", nil, err
			}
			t.Cleanup(func() { _ = owner.Close(context.Background()) })
		}
		return owner, "codex", &api.WorkExecutionSettings{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	host := httptest.NewServer(target)
	defer host.Close()
	sourceDir := filepath.Join(root, "peer-source")
	service, err := machines.Open(sourceDir, isolatedPeerSource{})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	machine, err := service.ConnectBot(ctx, api.BotConnectionInput{Name: "Isolated execution host", Address: host.URL})
	if err != nil {
		t.Fatal(err)
	}
	pairing := target.Status().Requests
	if len(pairing) != 1 {
		t.Fatal("isolated peer did not receive exactly one pairing request")
	}
	if err := target.DecidePairing(ctx, api.WorkerPairingDecision{ID: pairing[0].ID, Allow: true}); err != nil {
		t.Fatal(err)
	}
	machine, err = service.InspectMachine(ctx, machine.ID, "")
	if err != nil || machine.State != "ready" {
		t.Fatal("isolated execution owner did not pair", machine.State, err)
	}
	resident, err := bot.NewForRuntime(filepath.Join(sourceDir, "bot.json"), "codex", nil)
	if err != nil {
		t.Fatal(err)
	}
	manager, err := tasks.Open(filepath.Join(sourceDir, "tasks.json"), filepath.Join(sourceDir, "Tasks"), "codex", service, resident, func() api.Snapshot { return api.Snapshot{} })
	if err != nil {
		t.Fatal(err)
	}
	if err := resident.ConfigureTasks(manager, nil); err != nil {
		t.Fatal(err)
	}
	task, err := manager.StartTask(ctx, api.TaskStart{
		Machine: machine.ID, RequestID: "native-peer-result-read", Title: "Isolated peer Worker", Prompt: "FIXTURE_PEER_WORKER_INPUT",
	})
	if err != nil || task.Outcome != "accepted" {
		t.Fatal("isolated peer task was not accepted", task.Outcome, err)
	}
	ownerMu.Lock()
	executionOwner := owner
	ownerMu.Unlock()
	awaitState(t, executionOwner.engine, func(api.Snapshot) bool {
		for _, work := range executionOwner.WorkStates() {
			if work.Task.ID == task.ID {
				return work.Task.Status == "completed"
			}
		}
		return false
	})
	executionOwner.engine.mu.Lock()
	thread, run := executionOwner.engine.binding.Tasks[task.ID].Thread, executionOwner.engine.binding.Tasks[task.ID].Run
	executionOwner.engine.mu.Unlock()
	endpoint, err := executionOwner.NativeEndpoint()
	if err != nil {
		t.Fatal(err)
	}
	observer, err := Start(ctx, Options{Socket: strings.TrimPrefix(endpoint, "unix://"), RequiredSocket: true, Experimental: true})
	if err != nil {
		t.Fatal(err)
	}
	defer observer.Close()
	preRead := readFixtureWorkerReadState(t, ctx, observer, thread)
	history, err := manager.ReadTaskConversation(ctx, task.ID)
	if err != nil || len(history.Messages) != 2 || history.Messages[1].Text != "FIXTURE_PEER_RESULT" {
		t.Fatal("peer history did not preserve the original Worker result", err)
	}
	before := readFixtureWorkerReadState(t, ctx, observer, thread)
	if before.Revision == "" || before.Revision != preRead.Revision || before.FirstUnread == nil || before.FirstUnread.Type != "turn" || before.FirstUnread.TurnID != run {
		t.Fatal("ordinary peer history read changed the original Worker read state")
	}
	out := resident.CallTool(ctx, "bot_tasks", raw(map[string]any{"request": map[string]any{"type": "read", "task": task.ID}}))
	if out.IsError {
		t.Fatal("source Bot could not retrieve the peer Worker result", out)
	}
	if out.OnDelivery == nil {
		t.Fatal("peer result did not provide a delivery callback")
	}
	out.OnDelivery(true)
	waitForFixtureWorkerRead(t, ctx, observer, thread)
	after := readFixtureWorkerReadState(t, ctx, observer, thread)
	if after.Revision == "" || after.Revision == before.Revision || after.FirstUnread != nil {
		t.Fatal("execution host did not mark its original Worker read")
	}
	history, err = manager.ReadTaskConversation(ctx, task.ID)
	if err != nil || len(history.Messages) != 2 || history.Messages[1].Text != "FIXTURE_PEER_RESULT" {
		t.Fatal("peer history became unreadable after the update", err)
	}
	t.Log("authenticated Bot peer retrieval reached the original Codex execution host. Ordinary history left firstUnread at the completed turn, bot_tasks read cleared it, and the original messages stayed readable.")
}
