package acp

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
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
	for _, entrance := range []string{"workbench", "delegate"} {
		t.Run(entrance, func(t *testing.T) {
			testLiveV1Steer(t, binary, entrance)
		})
	}
}

func testLiveV1Steer(t *testing.T, binary, entrance string) {
	ctx, cancel := context.WithTimeout(t.Context(), 120*time.Second)
	defer cancel()
	root, workspace := t.TempDir(), t.TempDir()
	// open selects both options on the actual Worker and requires the
	// peer to confirm them before it can dispatch even the first prompt.
	want := api.WorkExecutionSettings{Model: "gemini-4-hydrogen", Effort: "low"}
	e, err := New(Options{
		Agent: AntigravityAgent(binary), Directory: root,
		Notebook: filepath.Join(root, "Notebook"), WorkExecution: want,
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		closeCtx, done := context.WithTimeout(context.Background(), 10*time.Second)
		defer done()
		if err := e.Close(closeCtx); err != nil {
			t.Error(err)
		}
	})
	m, service, sink, call := agyWorkerServices(t, e)
	// Wait on actual engine changes. The resident is simulated and never
	// runs a model. Only the Worker receives the two synthetic inputs.
	wait := func(what string, ready func() bool) {
		t.Helper()
		for {
			e.mu.Lock()
			changed := e.changed
			e.mu.Unlock()
			if ready() {
				return
			}
			select {
			case <-changed:
			case <-ctx.Done():
				t.Fatalf("waiting for %s: %v", what, ctx.Err())
			}
		}
	}
	run := rand.Text()
	label := run[:8]
	start := call(ctx, "delegate", "start-"+run, map[string]string{
		"title":     "Live AGY v1 steer " + entrance,
		"workspace": workspace,
		"prompt":    "Your batch label is " + label + ". Use no tools or files. Write 36 different short sentences about birds, one per line, each starting with LINE and its number (LINE 01 through LINE 36). Start immediately with LINE 01. No introduction or code block.",
	})
	if start.IsError {
		t.Fatal("initial delegate failed")
	}
	states := e.WorkStates()
	if len(states) != 1 {
		t.Fatalf("expected a single Worker, got %d", len(states))
	}
	id := states[0].Task.ID
	observe := func() api.WorkerTaskObservation {
		t.Helper()
		obs, err := service.WorkerTaskObservation(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return obs
	}
	var initial api.WorkerTaskObservation
	wait("first streamed text", func() bool {
		initial = observe()
		if e.WorkStates()[0].Activity != "active" {
			t.Fatalf("initial prompt finished before steer, status=%s", initial.Task.Status)
		}
		return initial.Task.Status == "running" && initial.Task.CanPromptWhileActive && initial.CanContinue &&
			initial.SteerToken != "" && slices.ContainsFunc(initial.Items, func(i api.Item) bool {
			return i.Kind == "assistant" && strings.TrimSpace(i.Text) != ""
		})
	})
	e.mu.Lock()
	w := e.workers[id]
	sessionID, execution, conn, active := w.Session, w.Turn, w.connection, w.active
	e.mu.Unlock()
	if conn == nil || conn.usingV2() || !conn.v1SteerSupported || conn.current() != want ||
		sessionID == "" || execution == "" || active == nil {
		t.Fatal("original Worker did not confirm the requested v1 configuration")
	}
	t.Logf("AGY %s ACP v1 model=%s effort=%s execution=%x", conn.build, want.Model, want.Effort, sha256.Sum256([]byte(execution)))

	// The expected answer is absent from both prompts. It must combine
	// the original label with a fresh code introduced only during streaming.
	code := rand.Text()[:12]
	answer := label + "-" + code
	prompt := "Change of task. Stop the bird list. Without tools, reply only with the original batch label, a hyphen, and this new code: " + code + ". Use no spaces, formatting or punctuation other than the hyphen."
	done := make(chan api.Receipt, 1)
	go func() {
		if entrance == "workbench" {
			done <- service.SteerWorkerTask(ctx, id, "steer-"+run, prompt, initial.SteerToken)
			return
		}
		out := call(ctx, "delegate", "steer-"+run, map[string]string{"task": id, "prompt": prompt})
		data, _ := out.StructuredContent["data"].(map[string]any)
		req, _ := data["requestId"].(string)
		outcome, _ := data["outcome"].(string)
		if out.IsError {
			outcome = "error"
		}
		done <- api.Receipt{ID: req, Outcome: outcome}
	}()

	var request string
	wait("early first end_turn", func() bool {
		e.mu.Lock()
		defer e.mu.Unlock()
		if w.active != active || w.Phase != "working" || active.stopSent {
			t.Fatal("original execution ended or stopped before handoff")
		}
		if len(active.v1Prompts) < 2 || active.v1Prompts[0].inflight {
			return false
		}
		p1, p2 := active.v1Prompts[0], active.v1Prompts[1]
		request = p2.request
		if p1.err != nil || p1.reason != wire.StopReasonEndTurn || !p2.inflight ||
			w.Operations[request].Outcome != "unknown" || !w.receiptPendingLocked(request) {
			t.Fatal("missing handoff or premature steer settlement")
		}
		return true
	})
	if err := m.DeliverTaskReport(ctx); err != nil {
		t.Fatal(err)
	}
	if sink.count() != 0 || observe().Task.Status != "running" {
		t.Fatal("first end_turn completed the task or woke the resident")
	}
	t.Log("first end_turn with steer pending, task running, zero reports")
	wait("terminal response", func() bool {
		e.mu.Lock()
		defer e.mu.Unlock()
		return w.active == nil
	})
	receipt := <-done
	if receipt.ID != request || request == "" || !(receipt.Outcome == "accepted" ||
		entrance == "workbench" && receipt.Outcome == "unknown" && receipt.Pending ||
		entrance == "delegate" && receipt.Outcome == "pending") {
		t.Fatalf("unexpected initial steer receipt, outcome=%s pending=%t", receipt.Outcome, receipt.Pending)
	}
	final := observe()
	if final.Task.Status != "completed" || !final.Task.StatusCurrent || conn.current() != want {
		t.Fatalf("unconfirmed final execution, status=%s", final.Task.Status)
	}
	for range 2 {
		if err := m.DeliverTaskReport(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if sink.count() != 1 {
		t.Fatalf("expected exactly one completion report, got %d", sink.count())
	}

	var transcript, result strings.Builder
	for _, item := range final.Items {
		if item.Kind == "assistant" {
			transcript.WriteString(item.Text)
			if item.WorkerPhase == "final_answer" {
				result.WriteString(item.Text)
			}
		}
	}
	t.Logf("assistant bytes=%d sha256=%x answer sha256=%x", transcript.Len(), sha256.Sum256([]byte(transcript.String())), sha256.Sum256([]byte(answer)))
	if !strings.Contains(transcript.String(), "LINE 01") || strings.Count(transcript.String(), answer) != 1 ||
		strings.TrimSpace(result.String()) != answer {
		t.Fatal("transcript lacks initial text or the exact steered final answer")
	}
	read := call(ctx, "tasks", "read-"+run, map[string]string{"type": "read", "task": id})
	data, _ := read.StructuredContent["data"].(map[string]any)
	messages, _ := data["messages"].([]api.TaskConversationMessage)
	if read.IsError || data["verified"] != true || data["status"] != "completed" || len(messages) != 1 ||
		messages[0].Role != "assistant" || messages[0].Text != result.String() {
		t.Fatalf("tasks read did not verify the exact steered answer, verified=%v messages=%d", data["verified"], len(messages))
	}
	check := call(ctx, "tasks", "receipt-"+run, map[string]string{"type": "read", "task": id, "requestId": request})
	op, ok := check.StructuredContent["data"].(api.WorkOperation)
	if check.IsError || !ok || op.TaskID != id || op.RequestID != request || op.Outcome != "accepted" || op.Pending {
		t.Fatal("tasks did not confirm the original steer receipt")
	}
	for range 2 {
		if r := service.WorkerTaskReceipt(ctx, id, request); r.ID != request || r.Outcome != "accepted" || r.Pending {
			t.Fatal("workbench did not confirm the original steer receipt")
		}
	}
	if entries, err := os.ReadDir(workspace); err != nil || len(entries) != 0 {
		t.Fatal("expected an unchanged empty workspace")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.workers) != 1 || e.workers[id] != w || w.connection != conn || w.Session != sessionID || w.Turn != execution ||
		len(w.Operations) != 2 || len(active.v1Prompts) != 2 || active.stopSent || active.v1Prompts[1].reason != wire.StopReasonEndTurn {
		t.Fatal("unexpected execution, session, dispatch count or stop reason")
	}
	for _, p := range active.v1Prompts {
		if op := w.Operations[p.request]; op.Turn != execution || op.Outcome != "accepted" || op.Terminal != "completed" {
			t.Fatal("original prompt did not settle on the same execution")
		}
	}
	t.Logf("same session and execution, two inputs, no stop, one report, steer %s -> accepted, tasks read verified=true", receipt.Outcome)
}
