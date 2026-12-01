package acp

import (
	"encoding/base64"
	"testing"

	v2 "github.com/caelis-labs/acp-go-sdk/experimental/v2"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestWorkerDraftTerminalSnapshotAndChunks(t *testing.T) {
	s := &session{savedSession: savedSession{Task: api.Task{ID: "worker"}}}
	turn := &turn{id: "original-turn"}
	encode := func(value string) string { return base64.StdEncoding.EncodeToString([]byte(value)) }
	command := "npm test"
	projectDraftTerminal(s, turn, &v2.SessionTerminalUpdate{TerminalId: "original", Command: &command, Output: &v2.TerminalOutput{Data: encode("one\n")}}, nil)
	projectDraftTerminal(s, turn, nil, &v2.SessionUpdateTerminalOutputChunk{TerminalId: "original", Data: encode("two\n")})
	if len(s.Items) != 1 || s.Items[0].WorkerTool.Output != "one\ntwo\n" {
		t.Fatalf("terminal chunk failed to extend original output: %+v", s.Items)
	}
	exit := int64(3)
	projectDraftTerminal(s, turn, &v2.SessionTerminalUpdate{TerminalId: "original", Output: &v2.TerminalOutput{Data: encode("final")}, ExitStatus: &v2.TerminalExitStatus{ExitCode: &exit}}, nil)
	item := s.Items[0]
	if len(s.Items) != 1 || item.Status != "failed" || item.WorkerTool.Title != command || item.WorkerTool.Output != "final" || item.WorkerTool.ExitCode == nil || *item.WorkerTool.ExitCode != 3 {
		t.Fatalf("terminal replacement or exit was lost: %+v %+v", item, item.WorkerTool)
	}
}
