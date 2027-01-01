package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/tasks"
)

func TestNativeWorkerWorkbenchRecovery(t *testing.T) {
	binary := os.Getenv("CAELIS_BOT_TEST_CODEX")
	if binary == "" {
		t.Skip("set CAELIS_BOT_TEST_CODEX for native protocol acceptance")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(root, "runtime")
	if err := os.Mkdir(profile, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", profile)
	var calls atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(io.LimitReader(r.Body, 4<<20))
		n := calls.Add(1)
		id := fmt.Sprintf("system-%d", n)
		w.Header().Set("Content-Type", "text/event-stream")
		emit := func(v any) { b, _ := json.Marshal(v); fmt.Fprintf(w, "data: %s\n\n", b); w.(http.Flusher).Flush() }
		emit(map[string]any{"type": "response.created", "response": map[string]any{"id": id, "status": "in_progress", "output": []any{}}})
		reply := fmt.Sprintf("ACK_%d", n)
		if n > 2 && !strings.Contains(string(body), "Continue the synthetic task") {
			t.Error("missing follow-up in native request")
		}
		item := map[string]any{"id": id, "type": "message", "role": "assistant", "status": "completed", "phase": "final_answer", "content": []any{map[string]any{"type": "output_text", "text": reply, "annotations": []any{}}}}
		emit(map[string]any{"type": "response.output_item.done", "output_index": 0, "item": item})
		emit(map[string]any{"type": "response.completed", "response": map[string]any{"id": id, "status": "completed", "output": []any{item}, "usage": map[string]any{"input_tokens": 100, "output_tokens": 5, "total_tokens": 105}}})
	}))
	defer provider.Close()

	config := fmt.Sprintf("model = \"delivery-fixture\"\nmodel_provider = \"delivery-fixture\"\n[model_providers.delivery-fixture]\nname = \"Local fixture\"\nbase_url = %q\nwire_api = \"responses\"\nrequires_openai_auth = false\nrequest_max_retries = 0\nstream_max_retries = 0\nsupports_websockets = false\n", provider.URL)
	if err := os.WriteFile(filepath.Join(profile, "config.toml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	opts := SessionOptions{Binary: binary, Directory: root, WorkRoot: filepath.Join(root, "Tasks"), StateFile: filepath.Join(root, "binding.json")}
	var s *Session
	var m *tasks.Manager
	var service *backend.Service
	connect := func() {
		s = NewSession(opts)
		s.workerIdleDelay = time.Second
		if err := s.Connect(ctx); err != nil {
			t.Fatal(err)
		}
		router := workbenchRouter{taggedCodexRouter{s}}
		var err error
		m, err = tasks.Open(filepath.Join(root, "tasks.json"), opts.WorkRoot, "codex", router, s, s.Snapshot)
		if err != nil {
			t.Fatal(err)
		}
		service = backend.NewService(s, nil, nil, nil, nil)
		service.ConfigureWorkerTaskView(m)
	}
	connect()
	defer func() { s.Close(context.Background()) }()
	var ids []string
	type identity struct{ thread, run, owner, build string }
	original := map[string]identity{}
	identify := func(id string) identity {
		s.mu.Lock()
		defer s.mu.Unlock()
		r := s.binding.Tasks[id]
		return identity{r.Thread, r.Run, r.Owner, r.Build}
	}
	await := func(id, reply string) {
		for {
			rev := s.Revision()
			v, err := s.ObserveWork(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if v.State.Task.Status == "completed" && strings.Contains(v.State.Task.Result, reply) {
				return
			}
			if _, err = s.WaitSnapshot(ctx, rev); err != nil {
				t.Fatal(err, v.State.Task.Status)
			}
		}
	}
	check := func(stage string) {
		for _, id := range ids {
			s.mu.Lock()
			before := s.binding.Tasks[id].Activity
			s.mu.Unlock()
			if identify(id) != original[id] {
				t.Fatal(stage, "binding changed")
			}
			if _, err := service.WorkerTaskHistory(ctx, id, ""); err != nil {
				t.Fatal(err)
			}
			for {
				rev := s.Revision()
				v, err := service.WorkerTaskObservation(ctx, id)
				if err == nil && !v.CanContinue {
					if _, err = s.WaitSnapshot(ctx, rev); err != nil {
						t.Fatal(stage, err)
					}
					continue
				}
				after, _ := s.ObserveWork(ctx, id)
				t.Log(stage, after.Owner.Build, before, "=>", after.State.Activity, after.Owner.Observe, v.CanContinue)
				if err != nil || !v.CanContinue || v.SteerToken != "" || after.State.Activity != "idle" || !after.Owner.Observe || after.Owner.Owner != original[id].owner {
					t.Error(stage, err)
				}
				break
			}
		}
	}
	for i := 1; i <= 2; i++ {
		v := newTask(t, m, fmt.Sprintf("workbench-native-%d", i))
		ids = append(ids, v.ID)
		await(v.ID, fmt.Sprintf("ACK_%d", i))
		original[v.ID] = identify(v.ID)
	}
	check("completed")
	for _, id := range ids {
		s.mu.Lock()
		thread := s.binding.Tasks[id].Thread
		s.mu.Unlock()
		waitWorkerRetired(t, s, thread)
	}
	check("retired")
	if err := s.Close(ctx); err != nil {
		t.Fatal(err)
	}
	connect()
	check("restart")
	s.mu.Lock()
	old := s.client
	s.mu.Unlock()
	old.rpc.fail(io.EOF)
	for {
		rev := s.Revision()
		s.mu.Lock()
		ready := s.client != old && s.state.Connection == "ready"
		s.mu.Unlock()
		if ready {
			break
		}
		if _, err := s.WaitSnapshot(ctx, rev); err != nil {
			t.Fatal("reconnect", err)
		}
	}
	check("reconnected")
	for i, id := range ids {
		request := fmt.Sprintf("native-followup-%d", i)
		receipt := service.ContinueWorkerTask(ctx, id, request, "Continue the synthetic task")
		if receipt.Outcome != "accepted" || receipt.ID != request || service.WorkerTaskReceipt(ctx, id, request) != receipt {
			t.Fatal(receipt)
		}
		await(id, fmt.Sprintf("ACK_%d", i+3))
		next := identify(id)
		if next.thread != original[id].thread || next.run == "" || next.run == original[id].run {
			t.Fatal("follow-up did not run on original thread")
		}
		t.Log("same thread, new turn, accepted receipt, reply", i+3)
	}
	if calls.Load() != 4 {
		t.Fatal(calls.Load())
	}
}
