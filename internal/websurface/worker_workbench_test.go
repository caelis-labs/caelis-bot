package websurface

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

type workbenchActions struct {
	api.WorkerTaskViewer
	input      api.TaskMessage
	humanInput bool
	stopped    [2]string
	checked    [2]string
	waiting    bool
}

func (*workbenchActions) WorkerPendingFollowup(string) string { return "" }

func (w *workbenchActions) SendTask(ctx context.Context, input api.TaskMessage) (api.Task, error) {
	w.input = input
	w.humanInput = api.IsWorkerUserMessage(ctx, input)
	return api.Task{Outcome: "accepted"}, nil
}

func (w *workbenchActions) StopTaskAt(_ context.Context, task, token string) (api.Task, error) {
	w.stopped = [2]string{task, token}
	return api.Task{Outcome: "accepted"}, nil
}

func (w *workbenchActions) ReconcileTaskRequest(_ context.Context, task, request string) (api.WorkOperation, error) {
	w.checked = [2]string{task, request}
	r := api.WorkOperation{WorkOperationQuery: api.WorkOperationQuery{TaskID: task, RequestID: request, Kind: "send"}, Outcome: "accepted"}
	if w.waiting {
		r.Outcome, r.Pending = "unknown", true
	}
	return r, nil
}

func TestWorkbenchActionsRequireCurrentEditor(t *testing.T) {
	s := testServer(t)
	worker := &workbenchActions{}
	s.services.Backend.ConfigureWorkerTaskView(worker)
	first := pairClient(t, s)
	if !first.claim(t, false) {
		t.Fatal("initial editor denied")
	}
	next := &client{s: s, cookie: first.cookie, csrf: first.csrf, tab: token()}
	if !next.claim(t, true) {
		t.Fatal("editor takeover denied")
	}
	const task, request, prompt = "original-peer-task", "original-worker-request", "Keep this on the Worker."
	for _, tc := range []struct {
		path string
		args []string
	}{
		{"continue", []string{task, request, prompt}},
		{"steer", []string{task, request, prompt, "original-steer-token"}},
		{"receipt", []string{task, request}},
		{"stop", []string{task, "original-stop-token"}},
	} {
		body := map[string]any{"args": tc.args}
		path := "/api/v1/tasks/worker-" + tc.path
		if got := first.request(path, body).Code; got != http.StatusConflict {
			t.Fatalf("%s admitted an expired editor: %d", tc.path, got)
		}
		noCSRF := *next
		noCSRF.csrf = ""
		if got := noCSRF.request(path, body).Code; got != http.StatusForbidden {
			t.Fatalf("%s admitted a missing CSRF token: %d", tc.path, got)
		}
		response := next.request(path, body)
		if response.Code != http.StatusOK {
			t.Fatalf("%s rejected the current editor: %d", tc.path, response.Code)
		}
		if tc.path != "stop" {
			var result struct{ Value api.Receipt }
			if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil ||
				result.Value.ID != request || result.Value.Outcome != "accepted" {
				t.Fatalf("%s changed the original receipt: %+v, %v", tc.path, result.Value, err)
			}
		}
	}
	worker.waiting = true
	response := next.request("/api/v1/tasks/worker-receipt", map[string]any{"args": []string{task, request}})
	var receipt struct{ Value api.Receipt }
	if err := json.Unmarshal(response.Body.Bytes(), &receipt); response.Code != http.StatusOK || err != nil ||
		receipt.Value.ID != request || receipt.Value.Outcome != "unknown" || !receipt.Value.Pending {
		t.Fatalf("worker-receipt lost the original live wait: %+v, %v", receipt.Value, err)
	}
	if !worker.humanInput || worker.input.ID != task || worker.input.RequestID != request ||
		worker.input.Prompt != prompt || worker.input.SteerToken != "original-steer-token" || worker.checked != [2]string{task, request} ||
		worker.stopped != [2]string{task, "original-stop-token"} || len(s.operations) != 0 {
		t.Fatal("Web changed Worker ownership, receipt, or execution fence")
	}
}
