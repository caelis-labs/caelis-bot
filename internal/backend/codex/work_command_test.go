package codex

import (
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
