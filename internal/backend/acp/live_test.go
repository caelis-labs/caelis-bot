package acp

import (
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	wire "github.com/caelis-labs/acp-go-sdk"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestLiveAntigravityCatalog(t *testing.T) {
	binary := os.Getenv("CAELIS_BOT_TEST_AGY")
	if binary == "" {
		t.Skip("set CAELIS_BOT_TEST_AGY to the local isolated Antigravity launcher")
	}
	root := t.TempDir()
	e, err := New(Options{Agent: AntigravityAgent(binary), Directory: root, Notebook: filepath.Join(root, "Notebook")}, false)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close(t.Context())
	if err = e.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	catalog, err := e.Models(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, model := range catalog {
		t.Logf("%s %s default=%t effort=%s options=%v", api.WorkerProfileID(Antigravity, model.Model), model.Model, model.Default, model.DefaultEffort, model.Efforts)
	}
	if len(catalog) == 0 {
		t.Fatal("agent returned no models")
	}
}

func TestLiveNegotiatedAgentSessions(t *testing.T) {
	for _, tc := range []struct {
		name, launcherEnv string
		draft             bool
	}{
		{name: "Core", launcherEnv: "CAELIS_BOT_TEST_CORE_ACP", draft: true},
		{name: "Antigravity", launcherEnv: "CAELIS_BOT_TEST_AGY", draft: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			binary := os.Getenv(tc.launcherEnv)
			if binary == "" {
				t.Skip("requires an isolated real launch command")
			}
			ctx, cancel := context.WithTimeout(t.Context(), 80*time.Second)
			defer cancel()
			root := t.TempDir()
			options := Options{Agent: AntigravityAgent(binary), Directory: root, Notebook: filepath.Join(root, "Notebook")}
			e, err := New(options, false)
			if err != nil {
				t.Fatal(err)
			}
			if err = e.Connect(ctx); err != nil {
				t.Fatal(err)
			}
			defer e.Close(context.Background())
			c := e.resident.connection
			if c == nil || c.id == "" || c.usingV2() != tc.draft {
				t.Fatalf("wrong protocol or session missing")
			}
			t.Logf("negotiated ACP v%d, agent=%s, new session confirmed, load=%t, image input=%t, model options=%d",
				map[bool]int{false: 1, true: 2}[c.usingV2()], c.build, c.capabilities.LoadSession, c.capabilities.PromptCapabilities.Image, len(c.models()))
			if !tc.draft {
				if !c.capabilities.PromptCapabilities.Image {
					t.Fatal("Antigravity did not advertise image input")
				}
				input := api.Submission{
					ID:   "live-acp-synthetic",
					Text: "If the attached picture is solid blue, reply ACP_BLUE. Otherwise reply ACP_OTHER. Reply with exactly one token from these options. Use no tools.",
				}
				files := []api.InputFile{blueImage(t, root)}
				if receipt, err := e.Submit(ctx, input, files); err != nil || receipt.Outcome == "rejected" {
					t.Fatalf("submit outcome %s: %v", receipt.Outcome, err)
				}
				view := e.Snapshot()
				for view.Phase == "working" {
					next, err := e.WaitSnapshot(ctx, view.Revision)
					if err != nil {
						t.Fatal(err)
					}
					view = next
				}
				if view.Phase != "completed" || !slices.ContainsFunc(view.Items, func(i api.Item) bool {
					return i.Kind == "assistant" && strings.Contains(i.Text, "ACP_BLUE")
				}) {
					t.Fatalf("native terminal phase=%s receipt=%s items=%d", view.Phase, view.LastReceipt.Outcome, len(view.Items))
				}
				t.Log("synthetic prompt received a matching assistant reply and terminal completion")
			}
			if c.capabilities.LoadSession {
				if err := e.Close(ctx); err != nil {
					t.Fatal(err)
				}
				reopened, err := New(options, false)
				if err != nil {
					t.Fatal(err)
				}
				defer reopened.Close(context.Background())
				if err := reopened.Connect(ctx); err != nil {
					t.Fatal(err)
				}
				if reopened.resident.Session != string(c.id) || reopened.resident.connection.usingV2() != tc.draft {
					t.Fatal("native session identity changed on reopen")
				}
				t.Log("reopened the same native session")
			}
		})
	}
}

func blueImage(t *testing.T, root string) api.InputFile {
	t.Helper()
	path := filepath.Join(root, "synthetic.png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rect(0, 0, 48, 48))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.RGBA{B: 255, A: 255}), image.Point{}, draw.Src)
	err = png.Encode(f, img)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		t.Fatal(err)
	}
	return api.InputFile{Name: "synthetic.png", Path: path}
}

func TestLiveAntigravitySeparateApprovalModes(t *testing.T) {
	binary := os.Getenv("CAELIS_BOT_TEST_AGY")
	if binary == "" {
		t.Skip("requires the isolated official agy launcher")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 55*time.Second)
	defer cancel()
	root := t.TempDir()
	e, err := New(Options{Agent: AntigravityAgent(binary), Directory: root, Notebook: filepath.Join(root, "Notebook")}, false)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close(context.Background())
	if err := e.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	worker := &session{path: filepath.Join(root, "worker-test.json")}
	if err := e.open(ctx, worker, filepath.Join(root, "worker"), api.WorkExecutionSettings{}, false); err != nil {
		t.Fatal(err)
	}
	defer worker.connection.close()
	const mode = wire.SessionConfigOptionCategoryMode
	read := func(c *connection) *wire.SessionConfigOptionSelect {
		c.configMu.Lock()
		defer c.configMu.Unlock()
		return configOption(c.config, mode)
	}
	residentMode, workerMode := read(e.resident.connection), read(worker.connection)
	if residentMode == nil || workerMode == nil || residentMode.CurrentValue != "auto" || workerMode.CurrentValue != "auto" {
		t.Fatal("Auto not confirmed in both original sessions")
	}
	config, err := worker.connection.setOption(ctx, workerMode.Id, "plan")
	changed := configOption(config, mode)
	if err != nil || changed == nil || changed.CurrentValue != "plan" {
		t.Fatalf("worker didn't confirm independent Plan: %v", err)
	}
	config, err = e.resident.connection.setOption(ctx, residentMode.Id, "auto")
	still := configOption(config, mode)
	if err != nil || still == nil || still.CurrentValue != "auto" {
		t.Fatalf("resident didn't independently confirm Auto: %v", err)
	}
	config, err = worker.connection.setOption(ctx, workerMode.Id, "plan")
	still = configOption(config, mode)
	if err != nil || still == nil || still.CurrentValue != "plan" {
		t.Fatalf("worker didn't independently confirm Plan: %v", err)
	}
	t.Log("official agy confirmed resident Auto and Worker Auto, then simultaneous resident Auto and Worker Plan")
}

func TestLiveAntigravityV1WorkerSteer(t *testing.T) {
	if os.Getenv("CAELIS_BOT_LIVE_AGY_STEER") != "1" {
		t.Skip("set CAELIS_BOT_LIVE_AGY_STEER=1 for billable Worker steering tests")
	}
	binary := os.Getenv("CAELIS_BOT_TEST_AGY")
	if binary == "" {
		t.Skip("set CAELIS_BOT_TEST_AGY to the local isolated official agy launcher")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 180*time.Second)
	defer cancel()

	// Discover the Neon model from an isolated catalog probe so we avoid
	// hardcoding a model ID that could change across CLI releases.
	probeRoot := t.TempDir()
	probeEngine, err := New(Options{Agent: AntigravityAgent(binary), Directory: probeRoot, Notebook: filepath.Join(probeRoot, "Notebook")}, false)
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := probeEngine.Models(ctx)
	if closeErr := probeEngine.Close(context.Background()); closeErr != nil {
		t.Errorf("close catalog probe: %v", closeErr)
	}
	if err != nil {
		t.Fatal(err)
	}
	var neonModel, neonEffort string
	for _, m := range catalog {
		if strings.Contains(strings.ToLower(m.Model), "neon") {
			neonModel = m.Model
			neonEffort = m.DefaultEffort
			if slices.Contains(m.Efforts, "low") {
				neonEffort = "low"
			}
			break
		}
	}
	if neonModel == "" {
		t.Fatalf("no Neon model found in catalog (%d models)", len(catalog))
	}
	t.Logf("selected live model=%s effort=%s", neonModel, neonEffort)

	for _, entrance := range []string{"workbench", "delegate"} {
		t.Run(entrance, func(t *testing.T) {
			subCtx, subCancel := context.WithTimeout(ctx, 90*time.Second)
			defer subCancel()

			root := t.TempDir()
			workspace := t.TempDir()
			files := map[string]string{
				"a.txt": "ALPHA_TOKEN_731\n",
				"b.txt": "BETA_TOKEN_842\n",
				"c.txt": "GAMMA_TOKEN_953\n",
				"d.txt": "DELTA_TOKEN_444\n",
			}
			for name, body := range files {
				if err := os.WriteFile(filepath.Join(workspace, name), []byte(body), 0600); err != nil {
					t.Fatal(err)
				}
			}

			e, err := New(Options{
				Agent:         AntigravityAgent(binary),
				Directory:     root,
				Notebook:      filepath.Join(root, "Notebook"),
				WorkExecution: api.WorkExecutionSettings{Model: neonModel, Effort: neonEffort},
			}, true)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				closeCtx, closeCancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer closeCancel()
				if err := e.Close(closeCtx); err != nil {
					t.Error(err)
				}
			})

			m, service, sink, callTool := agyWorkerServices(t, e)

			p1Prompt := "You have read-only files a.txt, b.txt, c.txt, and d.txt in the current workspace. Do not create, edit, or delete any files. First write a 30-line numbered plan ('PLAN 1' through 'PLAN 30'), with one concise sentence per line, describing how you will inspect them one by one. After finishing the plan, read a.txt, b.txt, c.txt, and d.txt strictly one file at a time (never in parallel), printing each file's exact token on its own line after reading it."
			startDone := make(chan api.ToolResult, 1)
			go func() {
				startDone <- callTool(subCtx, "delegate", "live-start-"+entrance, map[string]string{
					"title":     "Live AGY v1 steer " + entrance,
					"prompt":    p1Prompt,
					"workspace": workspace,
				})
			}()

			// Wait for the Worker to become active and expose mid-turn steering
			// right after the first live activity event.
			var taskID string
			var initialObs api.WorkerTaskObservation
			deadline := time.Now().Add(45 * time.Second)
			for time.Now().Before(deadline) {
				for _, st := range e.WorkStates() {
					if st.Activity == "active" && st.Task.CanPromptWhileActive {
						obs, obsErr := service.WorkerTaskObservation(subCtx, st.Task.ID)
						if obsErr == nil && obs.Task.Status == "running" && obs.Task.CanPromptWhileActive && obs.CanContinue && obs.SteerToken != "" {
							taskID = st.Task.ID
							initialObs = obs
							break
						}
					}
				}
				if taskID != "" {
					break
				}
				select {
				case <-subCtx.Done():
					t.Fatalf("timed out waiting for active steerable Worker: %v", subCtx.Err())
				case <-time.After(15 * time.Millisecond):
				}
			}
			if taskID == "" {
				t.Fatal("Worker did not become active and steerable before deadline")
			}

			e.mu.Lock()
			ws := e.workers[taskID]
			initialSession := ws.Session
			initialExec := ws.Turn
			conn := ws.connection
			protocolV2 := conn != nil && conn.usingV2()
			steerSupported := conn != nil && conn.v1SteerSupported
			build := ""
			if conn != nil {
				build = conn.build
			}
			e.mu.Unlock()
			if protocolV2 || !steerSupported {
				t.Fatalf("unexpected protocol negotiation: v2=%t v1SteerSupported=%t build=%q", protocolV2, steerSupported, build)
			}
			t.Logf("live Worker active build=%q canContinue=%t stopToken=%t", build, initialObs.CanContinue, initialObs.StopToken != "")

			steerToken := "STEER_LIVE_" + strings.ToUpper(entrance) + "_OK"
			steerPrompt := "STOP immediately. Do NOT read any remaining files (especially do NOT read c.txt or d.txt). Ignore the remaining plan and reply with the exact token " + steerToken + " and nothing else."

			// Observe live mid-turn state concurrently while P2 is in flight.
			type midObservation struct {
				sawOverlap      bool
				sawEarlyHandoff bool
				p2ReqID         string
				violation       string
			}
			midCh := make(chan midObservation, 1)
			stopObserve := make(chan struct{})
			go func() {
				var obs midObservation
				defer func() { midCh <- obs }()
				tick := time.NewTicker(5 * time.Millisecond)
				defer tick.Stop()
				for {
					e.mu.Lock()
					w := e.workers[taskID]
					if w != nil && w.active != nil && len(w.active.v1Prompts) >= 2 {
						obs.sawOverlap = true
						p1 := w.active.v1Prompts[0]
						p2 := w.active.v1Prompts[1]
						if obs.p2ReqID == "" {
							obs.p2ReqID = p2.request
						}
						if !p1.inflight && p2.inflight {
							obs.sawEarlyHandoff = true
							op := w.Operations[p2.request]
							if w.Phase != "working" && obs.violation == "" {
								obs.violation = "early P1 end_turn changed phase to " + w.Phase
							}
							if op.Outcome != "unknown" && obs.violation == "" {
								obs.violation = "early P1 end_turn changed P2 receipt to " + op.Outcome
							}
							if sink.count() != 0 && obs.violation == "" {
								obs.violation = "early P1 end_turn woke resident"
							}
						}
					}
					e.mu.Unlock()
					select {
					case <-stopObserve:
						return
					case <-tick.C:
					}
				}
			}()

			steerDone := make(chan api.Receipt, 1)
			const wbReqID = "live-wb-steer-p2"
			go func() {
				if entrance == "workbench" {
					steerDone <- service.SteerWorkerTask(subCtx, taskID, wbReqID, steerPrompt, initialObs.SteerToken)
					return
				}
				out := callTool(subCtx, "delegate", "live-delegate-steer-p2", map[string]string{
					"task":   taskID,
					"prompt": steerPrompt,
				})
				if out.IsError {
					steerDone <- api.Receipt{Outcome: "error"}
					return
				}
				data, _ := out.StructuredContent["data"].(map[string]any)
				reqID, _ := data["requestId"].(string)
				outcome, _ := data["outcome"].(string)
				steerDone <- api.Receipt{ID: reqID, Outcome: outcome}
			}()

			startResult := <-startDone
			if startResult.IsError {
				close(stopObserve)
				t.Fatalf("start delegate returned error: %v", startResult.StructuredContent)
			}

			steerReceipt := <-steerDone
			t.Logf("live %s steer returned initial receipt: %+v", entrance, steerReceipt)
			if steerReceipt.ID == "" {
				close(stopObserve)
				t.Fatalf("empty steer receipt ID: %+v", steerReceipt)
			}
			if entrance == "workbench" {
				if steerReceipt.Outcome != "accepted" && !(steerReceipt.Outcome == "unknown" && steerReceipt.Pending) {
					close(stopObserve)
					t.Fatalf("unexpected workbench steer receipt: %+v", steerReceipt)
				}
			} else {
				if steerReceipt.Outcome != "accepted" && steerReceipt.Outcome != "pending" {
					close(stopObserve)
					t.Fatalf("unexpected delegate steer receipt: %+v", steerReceipt)
				}
			}

			// Wait for the steered logical turn to settle cleanly. Actively invoke
			// DeliverTaskReport while running to prove early P1 end_turn cannot
			// trigger a premature completion wakeup.
			var finalObs api.WorkerTaskObservation
			finalDeadline := time.Now().Add(60 * time.Second)
			for time.Now().Before(finalDeadline) {
				obs, obsErr := service.WorkerTaskObservation(subCtx, taskID)
				if obsErr == nil && obs.Task.Status != "running" && obs.Task.Status != "unknown" {
					finalObs = obs
					break
				}
				if obsErr == nil && obs.Task.Status == "running" {
					if reportErr := m.DeliverTaskReport(subCtx); reportErr != nil {
						close(stopObserve)
						t.Fatal(reportErr)
					}
					if sink.count() != 0 && e.WorkStates()[0].Activity == "active" {
						close(stopObserve)
						t.Fatalf("resident woken up while steered turn still running (reports=%d)", sink.count())
					}
				}
				select {
				case <-subCtx.Done():
					close(stopObserve)
					t.Fatalf("timed out waiting for steered turn completion: %v", subCtx.Err())
				case <-time.After(50 * time.Millisecond):
				}
			}
			close(stopObserve)
			mid := <-midCh
			if mid.violation != "" {
				t.Fatalf("mid-turn invariant violated: %s", mid.violation)
			}
			if !mid.sawOverlap || !mid.sawEarlyHandoff {
				t.Fatalf("did not observe live overlapping steer handoff: sawOverlap=%t sawEarlyHandoff=%t", mid.sawOverlap, mid.sawEarlyHandoff)
			}
			if mid.p2ReqID != steerReceipt.ID {
				t.Fatalf("p2 request ID mismatch: observed=%q receipt=%q", mid.p2ReqID, steerReceipt.ID)
			}

			if err := m.DeliverTaskReport(subCtx); err != nil {
				t.Fatal(err)
			}
			if sink.count() != 1 {
				t.Fatalf("expected exactly 1 completion report after steered turn, got %d", sink.count())
			}

			e.mu.Lock()
			finalSession := e.workers[taskID].Session
			finalExec := e.workers[taskID].Turn
			e.mu.Unlock()
			if finalSession != initialSession {
				t.Fatalf("session changed across steer: %q -> %q", initialSession, finalSession)
			}
			if finalExec != initialExec {
				t.Fatalf("execution key drifted across steer: %q -> %q", initialExec, finalExec)
			}

			if finalObs.Task.Status != "completed" || !finalObs.Task.StatusCurrent {
				t.Fatalf("unexpected final task status: %+v", finalObs.Task)
			}

			finalOp, err := m.ReconcileTaskRequest(subCtx, taskID, steerReceipt.ID)
			if err != nil || finalOp.Outcome != "accepted" || finalOp.Pending {
				t.Fatalf("reconciled steer receipt not accepted: %+v %v", finalOp, err)
			}
			wbReceipt := service.WorkerTaskReceipt(subCtx, taskID, steerReceipt.ID)
			if wbReceipt.ID != steerReceipt.ID || wbReceipt.Outcome != "accepted" || wbReceipt.Pending {
				t.Fatalf("workbench receipt not accepted: %+v", wbReceipt)
			}

			var assistantText strings.Builder
			var assistantItems int
			for _, item := range finalObs.Items {
				if item.Kind == "assistant" {
					assistantItems++
					assistantText.WriteString(item.Text)
					assistantText.WriteString("\n")
				}
			}
			combined := assistantText.String()
			t.Logf("live %s completed: items=%d assistantItems=%d textLen=%d sawEarlyHandoff=%t reports=%d",
				entrance, len(finalObs.Items), assistantItems, len(combined), mid.sawEarlyHandoff, sink.count())
			if !strings.Contains(combined, "PLAN 1") {
				t.Fatalf("initial P1 output missing from final transcript (len=%d)", len(combined))
			}
			if !strings.Contains(combined, steerToken) {
				t.Fatalf("steer token missing from final transcript (len=%d)", len(combined))
			}
			if strings.Contains(combined, "DELTA_TOKEN_444") {
				t.Fatalf("steer failed to stop later file reads (found DELTA_TOKEN_444)")
			}

			if entrance == "delegate" {
				readOut := callTool(subCtx, "tasks", "live-read-after-steer", map[string]string{
					"type": "read",
					"task": taskID,
				})
				if readOut.IsError {
					t.Fatalf("tasks read failed: %v", readOut.StructuredContent)
				}
				readJSON, err := json.Marshal(readOut.StructuredContent)
				if err != nil {
					t.Fatal(err)
				}
				data, _ := readOut.StructuredContent["data"].(map[string]any)
				if data["verified"] != true || !strings.Contains(string(readJSON), steerToken) {
					t.Fatal("tasks read did not verify the steered answer")
				}
				receiptOut := callTool(subCtx, "tasks", "live-receipt-after-steer", map[string]string{
					"type":      "read",
					"task":      taskID,
					"requestId": steerReceipt.ID,
				})
				if receiptOut.IsError {
					t.Fatalf("tasks receipt read failed: %v", receiptOut.StructuredContent)
				}
				op, ok := receiptOut.StructuredContent["data"].(api.WorkOperation)
				if !ok || op.TaskID != taskID || op.RequestID != steerReceipt.ID || op.Outcome != "accepted" || op.Pending {
					t.Fatal("tasks did not confirm the original steer receipt")
				}
			}

			// Re-checking the receipt must be side-effect-free and keep the same execution.
			recheck := service.WorkerTaskReceipt(subCtx, taskID, steerReceipt.ID)
			if recheck != wbReceipt {
				t.Fatalf("receipt recheck drifted: %+v vs %+v", recheck, wbReceipt)
			}
			e.mu.Lock()
			afterRecheckExec := e.workers[taskID].Turn
			e.mu.Unlock()
			if afterRecheckExec != initialExec {
				t.Fatalf("receipt recheck started a new execution: %q -> %q", initialExec, afterRecheckExec)
			}

			// Confirm zero workspace side effects.
			entries, err := os.ReadDir(workspace)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != len(files) {
				t.Fatalf("workspace entry count changed: got %d, want %d", len(entries), len(files))
			}
			for name, wantBody := range files {
				gotBody, err := os.ReadFile(filepath.Join(workspace, name))
				if err != nil || string(gotBody) != wantBody {
					t.Fatalf("workspace file %s altered: %q %v", name, gotBody, err)
				}
			}
		})
	}
}
