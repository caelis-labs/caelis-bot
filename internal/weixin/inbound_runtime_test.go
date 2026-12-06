//go:build darwin || linux

package weixin

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/codex"
	"github.com/caelis-labs/caelis-bot/internal/workerfiles"
)

// A real App Server talks only to a loopback synthetic Responses provider.
// iLink and CDN traffic use the independent, in-memory transport fixtures.
func TestWeixinInboundCodexRuntime(t *testing.T) {
	binary := os.Getenv("CAELIS_BOT_TEST_CODEX")
	if binary == "" {
		t.Skip("set CAELIS_BOT_TEST_CODEX to an installed Codex CLI")
	}
	root, err := os.MkdirTemp("/tmp", "bot-weixin-media-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	ctx, cancel := context.WithTimeout(t.Context(), 75*time.Second)
	defer cancel()
	workspace := filepath.Join(root, "notebook")
	profile := filepath.Join(root, "codex")
	for _, dir := range []string{workspace, profile} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	const model = "weixin-fixture-model"
	const fileText = "item,amount\nlime,42\n"
	var calls atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/responses" || r.Header.Get("Authorization") != "" {
			t.Error("unexpected model route or credential")
			w.WriteHeader(400)
			return
		}
		var req struct {
			Input []struct {
				Role    string
				Content []struct {
					Type     string
					Text     string
					ImageURL string `json:"image_url"`
				}
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		var summary, order []string
		for i := len(req.Input) - 1; i >= 0; i-- {
			if req.Input[i].Role != "user" {
				continue
			}
			for _, part := range req.Input[i].Content {
				userText, _, _ := strings.Cut(part.Text, "\n\n<bot_uploaded_files>")
				switch {
				case part.Type == "input_image":
					_, encoded, _ := strings.Cut(part.ImageURL, ",")
					data, err := base64.StdEncoding.DecodeString(encoded)
					img, imageErr := png.Decode(bytes.NewReader(data))
					if err != nil || imageErr != nil {
						t.Errorf("Runtime did not send a decodable PNG: %v %v", err, imageErr)
						continue
					}
					rr, gg, bb, _ := img.At(0, 0).RGBA()
					if rr != 230*257 || gg != 0 || bb != 0 || img.Bounds().Dx() != 3 || img.Bounds().Dy() != 2 {
						t.Error("Runtime image content differs from source pixels")
					}
					order = append(order, "image")
					summary = append(summary, "3×2 image with a red pixel")
				case strings.Contains(part.Text, "[用户附件："):
					match := regexp.MustCompile(`本机文件副本路径：("[^"\n]*")`).FindStringSubmatch(part.Text)
					if len(match) != 2 {
						t.Error("Runtime file reference missing")
						continue
					}
					target, err := strconv.Unquote(match[1])
					rel, relErr := filepath.Rel(workspace, target)
					if err != nil || relErr != nil || !filepath.IsLocal(rel) || !strings.HasPrefix(rel, ".attachments"+string(filepath.Separator)) {
						t.Error("Runtime exposed a path outside the fixture attachments")
						continue
					}
					data, err := os.ReadFile(target)
					if err != nil || string(data) != fileText {
						t.Errorf("Runtime reference did not expose original file bytes: %v", err)
						continue
					}
					order = append(order, "file")
					summary = append(summary, "CSV reports lime=42")
				case strings.TrimSpace(part.Text) == "先看":
					order = append(order, "before")
				case strings.TrimSpace(part.Text) == "再看表":
					order = append(order, "middle")
				case strings.TrimSpace(userText) == "最后汇总":
					order = append(order, "after")
				}
			}
			break
		}
		caseNumber := int(calls.Add(1))
		want := [][]string{{"image"}, {"file"}, {"before", "image", "middle", "file", "after"}}
		if caseNumber > len(want) || !slices.Equal(order, want[caseNumber-1]) {
			t.Errorf("provider request %d ordered parts %v", caseNumber, order)
		}
		id := fmt.Sprintf("fixture-%d", caseNumber)
		item := map[string]any{"id": "message-" + id, "type": "message", "role": "assistant", "status": "completed", "phase": "final_answer", "content": []any{
			map[string]any{"type": "output_text", "text": strings.Join(summary, "; "), "annotations": []any{}},
		}}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, event := range []map[string]any{
			{"type": "response.created", "response": map[string]any{"id": id, "status": "in_progress", "output": []any{}}},
			{"type": "response.output_item.done", "item": item, "output_index": 0},
			{"type": "response.completed", "response": map[string]any{"id": id, "status": "completed", "output": []any{item},
				"usage": map[string]int{"input_tokens": 1, "output_tokens": 1, "total_tokens": 2}}},
		} {
			data, _ := json.Marshal(event)
			_, _ = fmt.Fprintf(w, "data: %s\n\n", data)
		}
	}))
	defer provider.Close()
	const catalog = `{"models":[{"slug":"weixin-fixture-model","display_name":"Fixture","description":"Synthetic","default_reasoning_level":"medium","supported_reasoning_levels":[{"effort":"medium","description":"Synthetic"}],"shell_type":"disabled","visibility":"list","supported_in_api":true,"priority":0,"support_verbosity":false,"supports_image":true,"input_modalities":["text","image"],"truncation_policy":{"mode":"tokens","limit":10000},"experimental_supported_tools":[],"base_instructions":"Isolated acceptance fixture."}]}`
	catalogPath := filepath.Join(profile, "models.json")
	if err := os.WriteFile(catalogPath, []byte(catalog), 0600); err != nil {
		t.Fatal(err)
	}
	config := fmt.Sprintf(`model_catalog_json = %q
model = %q
model_provider = "fixture"
[model_providers.fixture]
name = "Loopback fixture"
base_url = %q
wire_api = "responses"
requires_openai_auth = false
request_max_retries = 0
stream_max_retries = 0
supports_websockets = false
`, catalogPath, model, provider.URL+"/v1")
	if err := os.WriteFile(filepath.Join(profile, "config.toml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(root, "fixture.sock")
	cmd := exec.CommandContext(ctx, binary, "app-server", "--listen", "unix://"+socket)
	cmd.Dir = workspace
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + root, "CODEX_HOME=" + profile, "TMPDIR=" + root}
	log, err := os.Create(filepath.Join(root, "runtime.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	cmd.Stderr = log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	t.Cleanup(func() {
		if t.Failed() {
			data, _ := os.ReadFile(filepath.Join(root, "runtime.log"))
			t.Logf("isolated runtime log: %s", data)
		}
	})
	waitWeixinFixture(t, ctx, "isolated App Server socket", func() bool {
		info, err := os.Stat(socket)
		return err == nil && info.Mode()&os.ModeSocket != 0
	})
	engine := codex.NewSession(codex.SessionOptions{Directory: workspace, StateFile: filepath.Join(root, "binding.json"),
		Socket: socket, RequiredSocket: true, Execution: api.ExecutionSettings{Model: model, Effort: "medium"}})
	defer engine.Close(context.Background())
	if err := engine.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	s := backend.NewService(engine, nil, nil, nil, nil)
	s.ConfigureChat(filepath.Join(root, "chat.sqlite"))
	uploads := filepath.Join(root, "uploads")
	backend.ConfigureWorkerInputs(s, uploads)
	s.ConfigureUploadArtifactCopies(workerfiles.OpenOutputs(filepath.Join(root, "copies")))
	if err := backend.ConfigureMessageMedia(s, filepath.Join(root, "media")); err != nil {
		t.Fatal(err)
	}
	h := Host{Snapshot: s.Snapshot, Recovery: s.RecoveryState, Submit: func(ctx context.Context, in api.Submission, files []api.InputFile) (api.Receipt, error) {
		return backend.SubmitRemote(ctx, s, in, files)
	}}
	b, err := Open(root, h)
	if err != nil {
		t.Fatal(err)
	}
	b.state.BotID, b.state.OwnerID, b.state.BaseURL = "bot", "owner", defaultBase
	img := mediaFixturePNG(t)
	imgCipher, fileCipher := mediaFixtureCiphertext(t, img), mediaFixtureCiphertext(t, []byte(fileText))
	p := &protocol{client: &http.Client{Transport: mediaTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/c2c/download" {
			return nil, errors.New("unexpected test request")
		}
		if r.URL.Query().Get("fixture") == "picture" {
			return mediaResponse(200, imgCipher), nil
		}
		if r.URL.Query().Get("encrypted_query_param") == "document" {
			return mediaResponse(200, fileCipher), nil
		}
		return nil, errors.New("unexpected CDN query")
	})}}
	fileItem := fmt.Sprintf(`{"type":4,"file_item":{"file_name":"data.csv","len":"%d","media":{"aes_key":"%s","encrypt_query_param":"document"}}}`, len(fileText), base64.StdEncoding.EncodeToString([]byte("30313233343536373839616263646566")))
	mixed := `{"type":1,"text_item":{"text":"先看"}},` + mediaFixtureImageItem + `,{"type":1,"text_item":{"text":"再看表"}},` + fileItem + `,{"type":1,"text_item":{"text":"最后汇总"}}`
	cursor := ""
	for i, items := range []string{mediaFixtureImageItem, fileItem, mixed} {
		id := strconv.Itoa(i + 1)
		body := mediaFixtureMessage(id, "owner", "bot", "", items)
		mediaFixtureBatch(t, b, cursor, "cursor-"+id, body)
		cursor = "cursor-" + id
		waitWeixinFixture(t, ctx, "Runtime ready", func() bool { return engine.Snapshot().CanSend })
		b.dispatch(ctx, p)
		request := "weixin:bot:" + id
		if b.state.Inputs[request] != "accepted" {
			t.Fatal(request, b.state.Inputs[request], b.Status(), engine.Snapshot().LastReceipt)
		}
		summary := []string{"3×2 image with a red pixel", "CSV reports lime=42", "3×2 image with a red pixel; CSV reports lime=42"}[i]
		waitWeixinFixture(t, ctx, "Runtime summary "+id, func() bool {
			snapshot := engine.Snapshot()
			s.ObserveChat(snapshot)
			return snapshot.CanSend && slices.ContainsFunc(snapshot.Items, func(item api.Item) bool {
				return item.Kind == "assistant" && item.Text == summary
			})
		})
		chat := s.ChatSnapshot(0, "", "").Snapshot
		row := slices.IndexFunc(chat.Items, func(item api.Item) bool { return item.Kind == "user" && item.RequestID == request })
		if row < 0 {
			t.Fatal("missing original input", request)
		}
		item := chat.Items[row]
		if i != 1 {
			if item.Media == nil || len(item.Media.Images) != 1 {
				t.Fatal("missing image preview", item)
			}
			src, err := s.MediaImage(item.Media.Images[0].ID, false)
			if err != nil || src != "data:image/png;base64,"+base64.StdEncoding.EncodeToString(img) {
				t.Fatal("preview handle did not retain exact PNG bytes", err)
			}
		}
		if i != 0 {
			if len(item.Artifacts) != 1 {
				t.Fatal("missing file attachment handle", item)
			}
			ref := item.Artifacts[0].ID
			copy, err := backend.ResolveRemoteArtifactCopy(s, ref)
			if err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(copy.Path)
			if err != nil || copy.Name != "data.csv" || string(data) != fileText {
				t.Fatal("attachment handle did not open original file bytes", err)
			}
			reopened, err := workerfiles.OpenInputs(uploads)
			if err != nil {
				t.Fatal(err)
			}
			value, err := reopened.Read(ctx, ref)
			if err != nil || string(value.Data) != fileText {
				t.Fatal("original upload handle failed after store reopen", err)
			}
		}
		t.Log("verified native handoff, summary and chat attachment access for", request)
	}
	if calls.Load() != 3 {
		t.Fatal("expected exactly three model calls", calls.Load())
	}
}

func waitWeixinFixture(t *testing.T, parent context.Context, what string, ready func() bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for !ready() {
		select {
		case <-ctx.Done():
			t.Fatal("timed out waiting for", what)
		case <-ticker.C:
		}
	}
}
