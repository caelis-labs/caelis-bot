package codex

import (
	"path/filepath"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/tasks"
)

func TestUnknownWorkerStartVisibility(t *testing.T) {
	for _, bound := range []bool{false, true} {
		name := "thread/start"
		if bound {
			name = "turn/start"
		}
		t.Run(name, func(t *testing.T) {
			s, f, d, m := taskPair(t)
			sendSynthetic(t, s, "synthetic-parent")
			f.mu.Lock()
			handle := f.handle
			f.handle = func(msg wireMessage) (any, bool) {
				v, ok := handle(msg)
				if msg.Method == name && ok {
					return map[string]any{}, true
				}
				return v, ok
			}
			f.mu.Unlock()
			in := api.TaskStart{RequestID: "uncertain-start", Title: "Synthetic", Prompt: "Synthetic work"}
			v, err := m.StartTask(testContext(t), in)
			if err == nil || v.ID == "" || v.Outcome != "unknown" {
				t.Fatal(v, err)
			}
			check := func() {
				t.Helper()
				service := backend.NewService(s, nil, nil, nil, nil)
				service.ConfigureWorkerTaskView(m)
				if (len(m.TaskPreviews()) == 1) != bound || (len(service.WorkerTasks()) == 1) != bound {
					t.Fatal("unexpected dock or workbench visibility", m.TaskPreviews(), service.WorkerTasks())
				}
				page, err := m.QueryTasks(api.TaskQuery{})
				if err != nil || len(page.Tasks) != 1 || page.Tasks[0].ID != v.ID || page.Tasks[0].Pinned != bound || !m.HasUnfinishedTasks() || m.NotebookIdle() {
					t.Fatal(page, err)
				}
				if !bound && page.Reserved != 1 {
					t.Fatal("lost reservation", page)
				}
			}
			check()
			m, err = tasks.Open(filepath.Join(filepath.Dir(s.opts.StateFile), "product-tasks.json"), s.workRoot(), "codex", s, s, s.Snapshot)
			if err != nil {
				t.Fatal(err)
			}
			check()
			if got, _ := m.StartTask(testContext(t), in); got.ID != v.ID {
				t.Fatal(got)
			}
			if got, _ := m.ReadTaskRequest(testContext(t), in.RequestID); got.ID != v.ID || !bound && got.Outcome != "unknown" {
				t.Fatal(got)
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			if d.starts != 1 || bound && d.sends != 1 || !bound && d.sends != 0 {
				t.Fatal(d.starts, d.sends)
			}
		})
	}
}
