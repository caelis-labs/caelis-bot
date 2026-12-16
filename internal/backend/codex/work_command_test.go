package codex

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestWorkerDisplayCommand(t *testing.T) {
	task := &taskRecord{Thread: "fixture"}
	command := "/bin/zsh -lc 'export GOWORK=off; C=/demo/" + strings.Repeat("segment/", 70) + "; cat [REDACTED] | head -4'"
	item := nativeItem{Type: "commandExecution", ID: "one", Command: command, Status: "inProgress"}
	s := &Session{workItems: map[string][]api.Item{}}
	s.upsertWorkItemLocked("fixture", projectWorkerItem(task, "turn", item, false), false)
	item.Command = ""
	item.Output = "partial"
	s.upsertWorkItemLocked("fixture", projectWorkerItem(task, "turn", item, false), false)
	exit := 3
	item.ExitCode = &exit
	item.Status = "failed"
	s.upsertWorkItemLocked("fixture", projectWorkerItem(task, "turn", item, true), true)
	item.Command = command
	for _, view := range []api.Item{s.workItems["fixture"][0], projectWorkerHistoryItem(task, "turn", item, true, true)} {
		tool := view.WorkerTool
		if tool.Command != command || tool.CommandTruncated || tool.Title != api.BoundWorkerText(command, 512) || view.Status != "failed" || *tool.ExitCode != 3 {
			t.Fatal("lost original command, legacy title or failed exit")
		}
	}
	item.Command = strings.Repeat("录", 30000)
	tool := projectWorkerItem(task, "turn", item, true).WorkerTool
	if !tool.CommandTruncated || !utf8.ValidString(tool.Command) || len(tool.Command) > (64<<10)+3 {
		t.Fatal("command exceeds display budget")
	}
}

// These commandExecution items match item/completed and thread/read. The
// public activity is a hint, separate from the invocation.
func TestWorkerCommandActionsPreserveExecution(t *testing.T) {
	task := &taskRecord{Thread: "fixture"}
	for _, tc := range []struct{ raw, activity, target string }{
		{`{"type":"commandExecution","id":"schema","cwd":"/reports","command":"cat metrics.json","status":"completed","commandActions":[{"type":"read","command":"cat metrics.json","name":"metrics.json","path":"/reports/metrics.json"}],"aggregatedOutput":"{}","exitCode":0}`, "read", "metrics.json"},
		{`{"type":"commandExecution","id":"search","cwd":"/reports","command":"rg month report.csv","status":"completed","commandActions":[{"type":"search","command":"rg month report.csv","query":"month","path":"report.csv"}],"aggregatedOutput":"month,count","exitCode":0}`, "search", "report.csv"},
		{`{"type":"commandExecution","id":"list","cwd":"/reports","command":"ls data","status":"completed","commandActions":[{"type":"listFiles","command":"ls data","path":"data"}],"aggregatedOutput":"totals.json","exitCode":0}`, "list", "data"},
	} {
		var item nativeItem
		if err := json.Unmarshal([]byte(tc.raw), &item); err != nil {
			t.Fatal(err)
		}
		for _, row := range []api.Item{projectWorkerItem(task, "turn", item, true), projectWorkerHistoryItem(task, "turn", item, true, true)} {
			if row.WorkerReadLocation != "" || row.Activity == nil || row.Activity.Kind != tc.activity || row.Activity.Target != tc.target {
				t.Fatalf("%s lost the public activity: %+v", item.ID, row.Activity)
			}
			tool := row.WorkerTool
			if row.Kind != "activity" || row.Status != "completed" || row.Text == "" || row.Text != item.Output ||
				tool == nil || tool.Kind != "execute" || tool.Command != item.Command || tool.Title != item.Command ||
				tool.ExitCode == nil || *tool.ExitCode != 0 {
				t.Fatalf("%s lost the command projection: %+v", item.ID, row)
			}
		}
	}
}
