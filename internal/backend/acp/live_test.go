package acp

import (
	"context"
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
