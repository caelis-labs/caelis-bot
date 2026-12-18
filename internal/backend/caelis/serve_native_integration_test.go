package caelis

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
)

const serveAssignment = "isolated-serve-worker-synthetic"

// Run the shipped Bot HTTP entry, resident, private stdio bridge and Worker.
// Core and Bot share only a disposable Host endpoint and public protocol.
func serveNativeWorker(t *testing.T, parent context.Context, settings api.RuntimeSettings, resident, worker string, provider *acceptanceModel) {
	t.Helper()
	binary := os.Getenv("CAELIS_BOT_TEST_APP_BINARY")
	if binary == "" {
		t.Skip("set CAELIS_BOT_TEST_APP_BINARY for the Bot serve entry")
	}
	ctx, cancel := context.WithTimeout(parent, 65*time.Second)
	defer cancel()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(root, "bot")
	dir := filepath.Join(data, "providers", "caelis")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for path, config := range map[string]any{
		filepath.Join(data, "runtime.json"):  settings,
		filepath.Join(dir, "execution.json"): api.ExecutionSettings{Model: resident, ApprovalMode: "workspace-write"},
		filepath.Join(data, "worker-runtime.json"): map[string]any{
			"version": 1, "runtime": "caelis",
			"choices": map[string]api.WorkExecutionSettings{
				"caelis": {Model: worker, Profile: api.WorkerProfileID("caelis", worker)},
			},
		},
	} {
		if err := localstate.Write(path, config); err != nil {
			t.Fatal(err)
		}
	}
	const input = "CASE_SERVE_DELEGATE"
	provider.set(input, residentToolStep("delegate", map[string]any{"title": "Isolated Worker", "prompt": serveAssignment}))
	provider.set(serveAssignment, modelStep{Reply: "WORKER_FINISHED_FROM_SERVE"})
	cmd := exec.CommandContext(ctx, binary, "serve", "--data-dir", data, "--listen", "127.0.0.1:0")
	cmd.Dir = root
	cmd.Env = []string{"HOME=" + root, "PATH=" + os.Getenv("PATH"), "TMPDIR=" + root, "LANG=en_US.UTF-8"}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = cmd.Process.Signal(os.Interrupt)
		stop := time.AfterFunc(5*time.Second, cancel)
		defer stop.Stop()
		if err := cmd.Wait(); err != nil {
			t.Errorf("Bot serve exit: %v", err)
		}
	}()
	scan := bufio.NewScanner(stdout)
	var url string
	for scan.Scan() {
		if address, ok := strings.CutPrefix(scan.Text(), "CaelisBot: "); ok {
			url = strings.TrimSpace(address)
			break
		}
	}
	if !strings.HasPrefix(url, "http://127.0.0.1:") {
		t.Fatal("missing loopback Bot listener", scan.Err())
	}
	go io.Copy(io.Discard, stdout)
	t.Logf("Bot serve PID %d ready", cmd.Process.Pid)
	var cookie, csrf, epoch string
	post := func(route string, payload any) map[string]any {
		t.Helper()
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url+"/api/v1/"+route, bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		for name, value := range map[string]string{"Origin": url, "Content-Type": "application/json", "X-Caelis-Request": "1", "X-CSRF-Token": csrf, "X-Caelis-Tab": "serve-native-fixture", "X-Caelis-Edit-Epoch": epoch, "Cookie": cookie} {
			req.Header.Set(name, value)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(route, err)
		}
		defer res.Body.Close()
		if h := res.Header.Get("Set-Cookie"); h != "" {
			cookie, _, _ = strings.Cut(h, ";")
		}
		var body map[string]any
		if err := json.NewDecoder(res.Body).Decode(&body); err != nil || res.StatusCode != http.StatusOK {
			t.Fatal(route, res.StatusCode, body["error"], err)
		}
		return body
	}
	csrf, _ = post("bootstrap", struct{}{})["csrf"].(string)
	waitAcceptance(t, ctx, func() bool {
		snapshot, _ := post("conversation/snapshot", map[string]any{"args": []any{}})["value"].(map[string]any)
		return snapshot["canSend"] == true
	})
	epoch, _ = post("composer/claim", struct{}{})["epoch"].(string)
	if csrf == "" || epoch == "" {
		t.Fatal("missing composer authority")
	}
	receipt, _ := post("conversation/submit", map[string]any{"id": "serve-submit-request", "args": []any{map[string]string{"id": "serve-native-request", "text": input}}})["value"].(map[string]any)
	if receipt["outcome"] != "accepted" {
		t.Fatal("resident input outcome", receipt["outcome"])
	}
	t.Log("resident input accepted")
	var ledger struct {
		Records map[string]struct {
			View                             api.Task
			ReportID, ReportState, Execution string
		}
	}
	waitAcceptance(t, ctx, func() bool {
		raw, err := os.ReadFile(filepath.Join(data, "tasks.json"))
		if os.IsNotExist(err) {
			return false
		}
		if err != nil {
			t.Fatal(err)
		}
		ledger.Records = nil
		if err := json.Unmarshal(raw, &ledger); err != nil {
			t.Fatal(err)
		}
		if len(ledger.Records) > 1 {
			t.Fatal("duplicate Worker")
		}
		for _, r := range ledger.Records {
			if r.View.Status == "completed" && (r.View.Execution == nil || r.View.Execution.Model != worker) {
				t.Fatal("unexpected recorded Worker selection", r.View.Profile, r.View.Execution)
			}
			if r.View.Status == "failed" {
				t.Fatal("Worker failed")
			}
			return r.View.Status == "completed" && r.Execution != "" && r.ReportID != "" && r.ReportState == "delivered"
		}
		return false
	})
	requests := provider.seen(input)
	work := provider.seen(serveAssignment)
	if len(requests) == 0 || requests[0]["model"] != "mimo-v2.6-flash" || len(work) != 1 || work[0]["model"] != "deepseek-v4-flash" {
		t.Fatal("unexpected resident or Worker model selection", len(requests), len(work))
	}
	// A single report sends only the task and status in model text. Match
	// both operation IDs and native Turns against the durable journals.
	for id, r := range ledger.Records {
		waitAcceptance(t, ctx, func() bool {
			var state binding
			raw, err := os.ReadFile(filepath.Join(dir, "application.json"))
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(raw, &state); err != nil {
				t.Fatal(err)
			}
			sid := state.Session.SessionId
			child := state.Workers[id]
			start := state.Operations[child.PromptID]
			report := state.Operations[r.ReportID]
			user := state.Operations["serve-native-request"]
			if sid == "" || child.Binding.SessionId == "" || sid == child.Binding.SessionId ||
				user.TurnID == "" || !succeeded(wire.Outcome(user.Outcome)) || !succeeded(wire.Outcome(start.Outcome)) ||
				start.TurnID != r.Execution || start.Path != "/sessions/"+idPath(child.Binding.SessionId)+"/prompt" ||
				report.Path != "/sessions/"+idPath(sid)+"/prompt" || user.Path != report.Path {
				t.Fatal("report or execution owner mismatch")
			}
			if report.TurnID == "" || state.Views[sid] == nil || state.Views[sid].Turns[report.TurnID] != "completed" {
				return false
			}
			if !succeeded(wire.Outcome(report.Outcome)) || report.TurnID == user.TurnID {
				t.Fatal("missing independent report receipt")
			}
			return true
		})
		count := 0
		for _, req := range provider.seen(input) {
			raw, err := json.Marshal(req)
			if err != nil {
				t.Fatal(err)
			}
			if req["model"] == "mimo-v2.6-flash" {
				count += bytes.Count(raw, []byte("Task "+id+" is completed."))
			}
		}
		if count != 1 {
			t.Fatal("resident provider report count", count)
		}
	}
	t.Log("one Worker completed, native receipts matched and the resident received its report once")
}
