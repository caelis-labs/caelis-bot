package caelis

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

// TestRuntimeACPProcess is a separate ACP peer launched by the real Host fixture.
// It declares two models; no model inference, credentials or network are involved.
func TestRuntimeACPProcess(t *testing.T) {
	if os.Args[len(os.Args)-1] != "runtime-acp-fixture" {
		t.Skip("ACP subprocess only")
	}
	decoder, encoder := json.NewDecoder(os.Stdin), json.NewEncoder(os.Stdout)
	for {
		var request struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
		}
		if decoder.Decode(&request) != nil {
			os.Exit(0)
		}
		if request.ID == nil {
			continue
		}
		var result any = map[string]any{}
		switch request.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": 1, "agentInfo": map[string]string{"name": "Settings ACP Fixture", "version": "1"}, "agentCapabilities": map[string]any{}, "authMethods": []any{}}
		case "session/new":
			result = map[string]any{"sessionId": "settings-fixture", "models": map[string]any{"currentModelId": "fixture-one", "availableModels": []any{map[string]string{"modelId": "fixture-one", "name": "Fixture One"}, map[string]string{"modelId": "fixture-two", "name": "Fixture Two"}}}}
		case "session/prompt":
			for _, update := range []json.RawMessage{
				json.RawMessage(`{"sessionUpdate":"tool_call","toolCallId":"command","kind":"execute","title":"pwd","status":"in_progress"}`),
				json.RawMessage(`{"sessionUpdate":"tool_call_update","toolCallId":"command","kind":"execute","title":"pwd","status":"completed","content":[{"type":"content","content":{"type":"text","text":"fixture-output\n"}}],"rawOutput":{"output":"fixture-output\n","exit_code":0}}`),
			} {
				_ = encoder.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": "settings-fixture", "update": update}})
			}
			result = map[string]string{"stopReason": "cancelled"}
		case "session/set_model", "authenticate":
		default:
			_ = encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "error": map[string]any{"code": -32601, "message": "method unavailable"}})
			continue
		}
		_ = encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": result})
	}
}

// A completed command and an interrupted prompt have independent outcomes.
func TestNativeACPWorkerInterruptedOutput(t *testing.T) {
	if os.Getenv("CAELIS_BOT_TEST_CANDIDATE") != "1" {
		t.Skip("requires the candidate Host")
	}
	ctx, s, _, _ := nativeResidentFixture(t, nil)
	peer, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	connections := &Connections{}
	defer connections.Close()
	flow, err := connections.Start(ctx, s.settings, api.RuntimeConnectionInput{Kind: "agent", Choice: "custom", Command: strconv.Quote(peer) + " -test.run=^TestRuntimeACPProcess$ -- runtime-acp-fixture"})
	if err != nil {
		t.Fatal(err)
	}
	flow = waitConnection(t, connections, flow.ID, "models")
	_, err = connections.Advance(ctx, api.RuntimeFlowAction{ID: flow.ID, Revision: flow.Revision, Action: "connect", Input: api.RuntimeFlowInput{Model: "fixture-two"}})
	if err != nil {
		t.Fatal(err)
	}
	waitConnection(t, connections, flow.ID, "complete")
	config, err := ReadRuntimeConfiguration(ctx, s.settings)
	if err != nil {
		t.Fatal(err)
	}
	var selector string
	for _, group := range config.Connections {
		for _, m := range group.Models {
			if group.Kind == "agent" && m.Remote == "fixture-two" {
				selector = m.ID
			}
		}
	}
	if selector == "" {
		t.Fatal("missing fixture model")
	}
	s.mu.Lock()
	s.workExecution = api.WorkExecutionSettings{Model: selector}
	s.mu.Unlock()
	service, m := workerWorkbench(t, s)
	task, err := m.StartTask(authorizedWorkerCall(ctx, s), api.TaskStart{RequestID: "acp-stop", Title: "Synthetic interruption", Prompt: "CASE_ACP_STOP"})
	if err != nil || task.Outcome != "accepted" {
		t.Fatal("start", task.Status, task.Outcome, err)
	}
	// Synchronize on the exact native turn before the single workbench read.
	// Observing during output delivery can exhaust both stable-read attempts.
	waitAcceptance(t, ctx, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		w := s.state.Workers[task.ID]
		view := s.state.Views[w.Binding.SessionId]
		turn := s.state.Operations[w.PromptID].TurnID
		if view == nil || turn == "" {
			return false
		}
		switch view.Turns[turn] {
		case "completed", "failed":
			t.Fatalf("unexpected prompt outcome %s", view.Turns[turn])
		case "cancelled", "interrupted", "stopped":
			return s.workerViewLocked(w).Status == "interrupted"
		}
		return false
	})
	v, err := service.WorkerTaskObservation(ctx, task.ID)
	if err != nil || v.Task.ID != task.ID || v.Task.Status != "interrupted" || v.ActiveTurnKey != "" {
		t.Fatal("interrupted workbench observation", v.Task.Status, err)
	}
	for _, item := range v.Items {
		if cmd := item.WorkerTool; cmd != nil && strings.TrimSpace(cmd.Output) == "fixture-output" && cmd.ExitCode != nil && *cmd.ExitCode == 0 {
			t.Log("workbench read back command output, exit 0 and interrupted prompt")
			return
		}
	}
	t.Fatalf("interrupted without command result, items=%d", len(v.Items))
}
