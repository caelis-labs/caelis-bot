package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/acp"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
)

func TestLiveAntigravityBotDelegation(t *testing.T) {
	binary := os.Getenv("CAELIS_BOT_TEST_AGY")
	if binary == "" {
		t.Skip("set CAELIS_BOT_TEST_AGY to an isolated official agy launcher")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	root := t.TempDir()
	if evidence := os.Getenv("CAELIS_BOT_TEST_AGY_EVIDENCE"); evidence != "" {
		var err error
		root, err = os.MkdirTemp(evidence, "bot-")
		if err != nil {
			t.Fatal(err)
		}
	}
	t.Log("isolated data directory", root)
	agy := api.RuntimeSettings{Runtime: acp.Antigravity, CLIPath: binary}
	settings := agy
	if existing := os.Getenv("CAELIS_BOT_TEST_AGY_RESIDENT"); existing != "" {
		settings = api.RuntimeSettings{Runtime: existing, CLIPath: os.Getenv("CAELIS_BOT_TEST_AGY_RESIDENT_BIN"), CaelisStore: os.Getenv("CAELIS_BOT_TEST_AGY_RESIDENT_STORE")}
	}
	if err := backend.SaveActiveRuntimeSettings(root, settings); err != nil {
		t.Fatal(err)
	}
	if err := backend.SaveRuntimeProfile(root, agy); err != nil {
		t.Fatal(err)
	}
	dir, _ := providerDirectory(root, agy.Runtime)
	const hydrogen = "gemini-4-hydrogen"
	const neon = "gemini-4-neon"
	profile := api.WorkerProfileID(agy.Runtime, neon)
	if err := localstate.WriteConfirmed(filepath.Join(dir, "execution.json"), api.ExecutionSettings{Model: hydrogen, Effort: "medium"}); err != nil {
		t.Fatal(err)
	}
	if err := localstate.WriteConfirmed(filepath.Join(dir, "work-execution.json"), api.WorkExecutionSettings{Model: hydrogen, Effort: "medium", Profile: api.WorkerProfileID(agy.Runtime, hydrogen)}); err != nil {
		t.Fatal(err)
	}
	if err := localstate.WriteConfirmed(filepath.Join(root, "worker-runtime.json"), map[string]any{"version": 1, "runtime": agy.Runtime}); err != nil {
		t.Fatal(err)
	}
	// A synthetic ancestry record avoids an unrelated model invocation.
	if err := localstate.WriteConfirmed(filepath.Join(root, "bot-initialization.json"), map[string]any{"version": 1, "id": "acp-live-identity", "status": "accepted", "name": "ACP verification Bot", "runtime": settings.Runtime}); err != nil {
		t.Fatal(err)
	}
	a, err := New(root, Host{ResolveFiles: func(ids []string) ([]api.InputFile, error) { return nil, nil }})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if err = a.Start(); err != nil {
		t.Fatal(err)
	}
	wait := func(label string, ok func() bool) {
		t.Helper()
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		seen := map[string]bool{}
		for !ok() {
			for _, approval := range a.currentEngine().Snapshot().Approvals {
				if seen[approval.ID] {
					continue
				}
				seen[approval.ID] = true
				t.Logf("native pending approval action=%s title=%q choices=%+v", approval.Action, approval.Title, approval.Choices)
				// The smoke run authorizes only its two synthetic resident
				// MCP calls, each through the native one-time choice.
				if os.Getenv("CAELIS_BOT_TEST_AGY_ALLOW_MCP") == "1" && settings.Runtime == agy.Runtime && approval.Action == "permission" &&
					(approval.Title == "Run mcp_caelis_tasks_bot_tasks" || approval.Title == "Run mcp_caelis_tasks_bot_delegate") {
					for _, choice := range approval.Choices {
						if choice.Scope == "allow_once" {
							if err := a.Backend.Decide(ctx, api.Decision{ID: approval.ID, Choice: choice.ID}); err != nil {
								t.Fatal(err)
							}
							t.Log("confirmed one-time native approval", approval.Title)
							break
						}
					}
				}
			}
			select {
			case <-ctx.Done():
				v := a.currentEngine().Snapshot()
				t.Fatalf("%s: %v; resident connection=%s issue=%s phase=%s receipt=%+v pending=%d", label, ctx.Err(), v.Connection, v.ConnectionIssue, v.Phase, v.LastReceipt, len(v.Approvals))
			case <-ticker.C:
			}
		}
	}
	wait("resident ready", func() bool { return a.currentEngine().Snapshot().CanSend })
	t.Log("connected resident", settings.Runtime)

	prompt := fmt.Sprintf(`Isolated integration test with synthetic data. First call bot_tasks with request {"type":"profiles"} to find the exact model profile %q. Then use bot_delegate once with profile %q and prompt "Reply with ACP_WORKER_OK only. Do not call any tools." Use no environment or workspace. Keep the original task receipt. Reply ACP_DELEGATED once you have a task ID. Do not attempt a second delegation. On the completion event, inspect the original task and report the result.`, profile, profile)
	if settings.Runtime != agy.Runtime {
		profile = api.WorkerProfileID(agy.Runtime, hydrogen)
		prompt = `Isolated integration test with synthetic data. Use the native Bot tool bot_delegate once with prompt "Reply with ACP_WORKER_OK only. Do not call any tools." Omit profile, environment and workspace. Use the saved local Worker default. Keep the original task receipt and reply ACP_DELEGATED once you have a task ID. Do not attempt a second delegation. On the completion event, report the result.`
	}

	receipt, err := a.Backend.Submit(ctx, api.Submission{ID: "acp-live-delegation", Text: prompt})
	if err != nil || receipt.Outcome == "rejected" {
		t.Fatalf("submit = %+v %v", receipt, err)
	}
	t.Log("submitted", receipt.ID, receipt.Outcome)
	var task api.Task
	wait("Worker completion", func() bool {
		for _, state := range a.workerStates() {
			if state.Task.Status == "completed" {
				task = state.Task
				return true
			}
		}
		return false
	})
	expected := neon
	if settings.Runtime != agy.Runtime {
		expected = hydrogen
	}
	if task.Profile != profile || task.Execution == nil || task.Execution.Model != expected || !strings.Contains(task.Result, "ACP_WORKER_OK") {
		t.Fatalf("unexpected worker evidence: %+v execution=%+v", task, task.Execution)
	}
	t.Logf("completed task=%s profile=%s actual=%+v output=%q", task.ID, task.Profile, task.Execution, task.Result)
	wait("completion notification to the original resident", func() bool {
		v := a.currentEngine().Snapshot()
		for _, source := range v.ReportSources {
			if source.Phase == "completed" {
				t.Log("resident completion receipt", source.ReportID, source.Phase)
				return true
			}
		}
		return false
	})
}
