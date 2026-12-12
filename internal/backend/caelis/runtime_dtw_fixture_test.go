package caelis

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"strings"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

// Route the Worker's synthetic Guardian decision separately from the scripted
// turns. Core supplies the direct DTW tools and owns their execution.
func nativeDTWModel(model *acceptanceModel) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
		if err != nil {
			http.Error(w, "fixture read failed", 400)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		var request map[string]any
		_ = json.Unmarshal(raw, &request)
		text, _ := request["text"].(map[string]any)
		format, _ := text["format"].(map[string]any)
		schema, _ := format["schema"].(map[string]any)
		props, _ := schema["properties"].(map[string]any)
		if props["option_id"] != nil {
			model.mu.Lock()
			model.requests["DTW_GUARDIAN"] = append(model.requests["DTW_GUARDIAN"], request)
			model.mu.Unlock()
			review := newAcceptanceModel()
			review.set("DTW_GUARDIAN", modelStep{Reply: `{"option_id":"allow_session","rationale":"Synthetic read-only app scope decision"}`})
			review.serveCase(w, r, "DTW_GUARDIAN")
			return
		}
		model.serve(w, r)
	})
}

// A Responses turn must contain both the direct call and its own output.
// Quoted history, arguments alone and outputs from other turns aren't evidence.
func dtwToolOutput(requests []map[string]any, name string, args map[string]string) (id, output string) {
	for _, request := range requests {
		calls := map[string]bool{}
		items, _ := request["input"].([]any)
		for _, item := range items {
			message, _ := item.(map[string]any)
			callID, _ := message["call_id"].(string)
			if callID == "" {
				continue
			}
			switch message["type"] {
			case "function_call":
				raw, _ := message["arguments"].(string)
				var got map[string]string
				calls[callID] = message["name"] == name && json.Unmarshal([]byte(raw), &got) == nil && maps.Equal(got, args)
			case "function_call_output":
				if calls[callID] {
					text, _ := message["output"].(string)
					return callID, text
				}
			}
		}
	}
	return "", ""
}

func dtwReturnedApp(requests []map[string]any, app string) string {
	id, output := dtwToolOutput(requests, "dtw__apps", map[string]string{"query": app})
	metadata, table, _ := strings.Cut(output, "\n\nApps (app, name, state)\n")
	var result struct {
		Apps []struct {
			App     string
			Running bool
		}
		Coverage struct{ Installed bool }
	}
	if app == "" || json.Unmarshal([]byte(metadata), &result) != nil {
		return ""
	}
	for _, row := range result.Apps {
		if row.App == app && row.Running {
			return id
		}
	}
	// DTW can render the rows as a compact table after the JSON metadata.
	if result.Coverage.Installed {
		for line := range strings.Lines(table) {
			var bundle, name string
			var instances int
			if n, _ := fmt.Sscanf(line, "  %q %q running instances=%d", &bundle, &name, &instances); n == 3 && bundle == app && instances > 0 {
				return id
			}
		}
	}
	return ""
}

func dtwReadSource(probe string) string {
	return fmt.Sprintf("const observation=await app.look(); return {probe:%q, observed:!!observation};", probe)
}

func dtwCompletedRead(requests []map[string]any, app, probe string) string {
	id, output := dtwToolOutput(requests, "dtw__exec", map[string]string{"app": app, "source": dtwReadSource(probe)})
	var reply struct {
		Status string
		Result struct {
			Probe    string
			Observed bool
		}
	}
	if json.Unmarshal([]byte(output), &reply) != nil || reply.Status != "completed" || reply.Result.Probe != probe || !reply.Result.Observed {
		return ""
	}
	return id
}

func dtwLastToolOutput(requests []map[string]any) any {
	if len(requests) == 0 {
		return nil
	}
	last := requests[len(requests)-1]
	var output any
	for _, field := range []string{"input", "messages"} {
		items, _ := last[field].([]any)
		for _, item := range items {
			message, _ := item.(map[string]any)
			if message["type"] == "function_call_output" {
				output = message["output"]
			} else if message["role"] == "tool" {
				output = message["content"]
			}
		}
	}
	return output
}

func approveDTWApp(t *testing.T, ctx context.Context, s *Session, app, source string) string {
	t.Helper()
	waitAcceptance(t, ctx, func() bool { return len(s.Snapshot().Approvals) != 0 || s.Snapshot().Phase == "completed" })
	approvals := s.Snapshot().Approvals
	if len(approvals) != 1 {
		t.Fatal("native app call did not request independent consent", len(approvals))
	}
	pending := approvals[0]
	s.mu.Lock()
	ref, ok := s.approvalLocked(pending.ID)
	native := clone(ref.active)
	s.mu.Unlock()
	if !ok || native == nil {
		t.Fatal("native approval target absent")
	}
	raw, _ := json.Marshal(native.Permission)
	var permission nativePermission
	if json.Unmarshal(raw, &permission) != nil {
		t.Fatal("native permission shape")
	}
	var input map[string]any
	if json.Unmarshal(permission.ToolCall.RawInput, &input) != nil || len(input) != 2 || input["app"] != app || input["source"] != source {
		t.Fatal("native app approval did not project actual exec arguments")
	}
	choice := ""
	for _, option := range pending.Choices {
		if option.ID == "allow_session" {
			choice = option.ID
		}
	}
	if choice == "" {
		t.Fatal("native scoped session consent unavailable")
	}
	if err := s.Decide(ctx, api.Decision{ID: pending.ID, Choice: choice}); err != nil {
		t.Fatal(err)
	}
	return pending.NativeID
}
