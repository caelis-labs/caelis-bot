package bot

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
	"github.com/caelis-labs/caelis-bot/internal/tasks"
)

// PrepareWrite runs after acquiring the real document gate. Abort the
// synthetic writer without ever replacing the test ledger.
func holdTaskWriter(t *testing.T, path string) func() {
	t.Helper()
	entered, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	stop := errors.New("fixture stopped")
	go func() {
		done <- localstate.Write(path, localstate.PrepareWrite(func() (any, error) {
			close(entered)
			<-release
			return nil, stop
		}))
	}()
	<-entered
	return func() {
		close(release)
		if err := <-done; !errors.Is(err, stop) {
			t.Fatal(err)
		}
	}
}

func TestTaskHistoryListWithBlockedWriter(t *testing.T) {
	for _, blocked := range []string{"events-codex.json", "tasks.json"} {
		t.Run(blocked, func(t *testing.T) {
			r, resident := systemFixture(t)
			root := filepath.Dir(r.path)
			path := filepath.Join(root, "tasks.json")
			work := &delegateAdmissionRuntime{states: []api.WorkState{
				{ExecutionKey: "turn-a", Task: api.Task{ID: "task-a", Status: "working", Outcome: "accepted"}},
				{ExecutionKey: "turn-b", Task: api.Task{ID: "task-b", Status: "working", Outcome: "accepted"}},
			}}
			m, err := tasks.Open(path, filepath.Join(root, "Tasks"), "codex", work, r, resident.Snapshot)
			if err != nil {
				t.Fatal(err)
			}
			if err := r.ConfigureTasks(m, m); err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			work.states[1].Task.Status = "failed"
			release := holdTaskWriter(t, filepath.Join(root, blocked))
			out := r.CallTool(t.Context(), "bot_tasks", []byte(`{"request":{"type":"list","query":"task-a"}}`))
			release()
			if out.IsError {
				t.Fatalf("list failed: %v", out.StructuredContent)
			}
			page := out.StructuredContent["data"].(map[string]any)["tasks"].([]api.TaskHistoryEntry)
			if len(page) != 1 || page[0].ID != "task-a" || page[0].Status != "working" || len(resident.inputs) != 0 {
				t.Fatalf("list changed task or dispatched: %+v", page)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(before, data) {
				t.Fatal("list published an unrelated state transition")
			}
			if err := m.RefreshWatchlist(); err != nil {
				t.Fatal(err)
			}
			updated := r.CallTool(t.Context(), "bot_tasks", []byte(`{"request":{"type":"list","status":"failed"}}`))
			if updated.IsError {
				t.Fatal(updated.StructuredContent)
			}
			after := updated.StructuredContent["data"].(map[string]any)["tasks"].([]api.TaskHistoryEntry)
			if len(after) != 1 || after[0].ID != "task-b" {
				t.Fatal("fresh checkpoint not visible", after)
			}
			for range 2 {
				if err := m.DeliverTaskReport(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			if len(resident.inputs) != 1 || work.starts != 0 {
				t.Fatalf("starts=%d notices=%d", work.starts, len(resident.inputs))
			}
			t.Logf("blocked=%s list=%s unchanged=true after release=%s notices=%d", blocked, page[0].ID, after[0].Status, len(resident.inputs))
		})
	}
}

type failureHistory struct {
	*delegateAdmissionRuntime
}

func (f *failureHistory) ReadWork(_ context.Context, id string) (api.Task, error) {
	for _, v := range f.states {
		if v.Task.ID == id {
			return v.Task, nil
		}
	}
	return api.Task{}, errors.New("unknown fixture task")
}
func (f *failureHistory) ReadWorkConversation(context.Context, string) ([]api.TaskConversationMessage, error) {
	return []api.TaskConversationMessage{{ID: "original", Role: "user", Text: "fixture input"}, {ID: "result", Role: "assistant", Text: "fixture result"}}, nil
}

func TestDelayedWorkerReportAfterTaskRead(t *testing.T) {
	for _, test := range []struct {
		name string
		want int
	}{
		{"delivered", 0}, {"undelivered", 1}, {"partial", 1}, {"preview", 1}, {"next execution", 1}, {"already dispatched", 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			r, resident := systemFixture(t)
			root := filepath.Dir(r.path)
			work := &failureHistory{&delegateAdmissionRuntime{states: []api.WorkState{{ExecutionKey: "turn-a", Activity: "idle", Task: api.Task{ID: "task-a", Status: "failed", Outcome: "accepted"}}}}}
			open := func() *tasks.Manager {
				m, err := tasks.Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), "codex", work, r, resident.Snapshot)
				if err != nil {
					t.Fatal(err)
				}
				return m
			}
			m := open()
			if err := r.ConfigureTasks(m, m); err != nil {
				t.Fatal(err)
			}
			deliver := func() {
				if err := m.DeliverTaskReport(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			if test.name == "already dispatched" {
				resident.outcome = "unknown"
				deliver()
				if len(resident.inputs) != 1 {
					t.Fatal("missing native dispatch")
				}
			}
			read := func(raw string) api.ToolResult {
				out := r.CallTool(t.Context(), "bot_tasks", []byte(raw))
				if out.IsError {
					t.Fatal(out.StructuredContent)
				}
				return out
			}
			raw := `{"request":{"type":"read","task":"task-a","view":"history","limit":1}}`
			if test.name == "preview" {
				raw = `{"request":{"type":"read","task":"task-a","view":"preview"}}`
			}
			page := read(raw)
			if test.name != "preview" && test.name != "partial" {
				if page.StructuredContent["resultFingerprint"] != nil {
					t.Fatal("exposed internal fingerprint")
				}
				last := read(`{"request":{"type":"read","task":"task-a","view":"history","offset":1}}`)
				if last.OnDelivery != nil {
					last.OnDelivery(true)
				}
			}
			if test.name == "next execution" {
				work.states[0].ExecutionKey = "turn-b"
				if err := m.RefreshWatchlist(); err != nil {
					t.Fatal(err)
				}
			}
			if page.OnDelivery != nil {
				page.OnDelivery(test.name != "undelivered")
			}
			var err error
			r, err = New(r.path, nil)
			if err != nil {
				t.Fatal(err)
			}
			r.engine = resident
			m = open()
			deliver()
			if test.name == "already dispatched" {
				id := resident.inputs[0].ID
				if r.SystemReceipt(id).Outcome != "unknown" {
					t.Fatal("unconfirmed notice became accepted")
				}
				resident.receipts[id] = api.Receipt{ID: id, Outcome: "accepted"}
				deliver()
				if r.SystemReceipt(id).Outcome != "accepted" {
					t.Fatal("original notice not reconciled")
				}
			}
			m = open()
			deliver()
			if len(resident.inputs) != test.want || len(m.HostReportIDs()) != test.want || work.starts != 0 {
				t.Fatalf("after reopen: extra starts=%d resident inputs=%d report IDs=%d, want %d notices", work.starts, len(resident.inputs), len(m.HostReportIDs()), test.want)
			}
		})
	}
}

func TestWorkerBatchAfterPartialReads(t *testing.T) {
	r, resident := systemFixture(t)
	root := filepath.Dir(r.path)
	work := &failureHistory{&delegateAdmissionRuntime{}}
	for _, id := range []string{"read", "partial", "untouched"} {
		work.states = append(work.states, api.WorkState{ExecutionKey: "turn-" + id, Activity: "idle", Task: api.Task{ID: id, Status: "failed", Outcome: "accepted"}})
	}
	bind := func() *tasks.Manager {
		t.Helper()
		m, err := tasks.Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), "codex", work, r, resident.Snapshot)
		if err != nil {
			t.Fatal(err)
		}
		if err := r.ConfigureTasks(m, m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	bind()
	read := func(options string) {
		t.Helper()
		out := r.CallTool(t.Context(), "bot_tasks", []byte(`{"request":{"type":"read","view":"history",`+options+`}}`))
		if out.IsError || out.OnDelivery == nil {
			t.Fatal("missing result delivery", out.StructuredContent)
		}
		out.OnDelivery(true)
	}
	read(`"task":"read"`)
	read(`"task":"partial","limit":1`)
	reopen := func() *tasks.Manager {
		t.Helper()
		var err error
		r, err = New(r.path, nil)
		if err != nil {
			t.Fatal(err)
		}
		r.BindEngine(resident)
		return bind()
	}
	reopen()
	resident.outcome = "unknown"
	if err := r.Tick(t.Context()); err != nil || len(resident.inputs) != 1 {
		t.Fatal(err, len(resident.inputs))
	}
	msg := resident.inputs[0]
	if strings.Contains(msg.Text, "Task read ") || !strings.Contains(msg.Text, "Task partial ") || !strings.Contains(msg.Text, "Task untouched ") {
		t.Fatal("wrong pending results", msg)
	}
	read(`"task":"partial"`)
	m := reopen()
	if err := r.Tick(t.Context()); err != nil || len(resident.inputs) != 1 || r.SystemReceipt(msg.ID).Outcome != "unknown" {
		t.Fatal("read settled or repeated an uncertain batch", err)
	}
	resident.receipts[msg.ID] = api.Receipt{ID: msg.ID, Outcome: "accepted"}
	if err := r.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	if pending, _ := m.ReportWork(); pending || len(resident.inputs) != 1 || len(m.HostReportIDs()) != 1 || work.starts != 0 {
		t.Fatal("original receipt did not settle the batch")
	}
}

func TestFullReadDoesNotCheckpointAnotherWorker(t *testing.T) {
	r, resident := systemFixture(t)
	root := filepath.Dir(r.path)
	path := filepath.Join(root, "tasks.json")
	work := &failureHistory{&delegateAdmissionRuntime{states: []api.WorkState{
		{ExecutionKey: "turn-a", Activity: "idle", Task: api.Task{ID: "task-a", Status: "failed", Outcome: "accepted"}},
		{ExecutionKey: "turn-b", Activity: "active", Task: api.Task{ID: "task-b", Status: "working", Outcome: "accepted"}},
	}}}
	m, err := tasks.Open(path, filepath.Join(root, "Tasks"), "codex", work, r, resident.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.ConfigureTasks(m, m); err != nil {
		t.Fatal(err)
	}
	work.states[1].Task.Status, work.states[1].Activity = "failed", "idle"
	release := holdTaskWriter(t, path)
	out := r.CallTool(t.Context(), "bot_tasks", []byte(`{"request":{"type":"read","task":"task-a","view":"history"}}`))
	release()
	if out.IsError || out.OnDelivery == nil || out.StructuredContent["resultFingerprint"] != nil {
		t.Fatalf("full read unavailable: %v", out.StructuredContent["error"])
	}
	data := out.StructuredContent["data"].(map[string]any)
	if data["status"] != "failed" || len(data["messages"].([]api.TaskConversationMessage)) != 2 {
		t.Fatal("lost original failure or messages")
	}
	out.OnDelivery(true)
	rows, err := m.QueryTaskHistory(api.TaskHistoryQuery{Query: "task-b"})
	if err != nil || len(rows) != 1 || rows[0].Status != "working" {
		t.Fatal("unrelated change checkpointed", rows, err)
	}
	if err := m.RefreshWatchlist(); err != nil {
		t.Fatal(err)
	}
	rows, err = m.QueryTaskHistory(api.TaskHistoryQuery{Status: "failed"})
	if err != nil || len(rows) != 2 || work.starts != 0 || len(resident.inputs) != 0 {
		t.Fatal("lost transition or dispatched work", rows, err)
	}
}
