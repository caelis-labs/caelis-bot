package caelis

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
)

func TestLegacyResidentDropsResourceReaderOnConfigurationChange(t *testing.T) {
	legacy := []wire.SessionProfileToolSet{"fs", "web", "shell", "artifacts"}
	applied := wire.SessionProfile{ToolSets: []wire.SessionProfileToolSet{"fs", "web", "shell"}}
	s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/main/configuration") {
			t.Error("unexpected operation", r.URL.Path)
		}
		if r.Method == "POST" {
			var req struct {
				Patch wire.SessionProfile `json:"patch"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Error(err)
			}
			if !slices.Equal(req.Patch.ToolSets, applied.ToolSets) {
				t.Error("configuration did not replace legacy tool selection")
			}
			writeFixture(w, wire.CommandResult{OperationId: "update", Outcome: "committed", Configuration: &wire.SessionConfiguration{SessionId: "main", Revision: "2", Profile: &applied}})
			return
		}
		writeFixture(w, wire.SessionConfiguration{SessionId: "main", Revision: "2", Profile: &applied})
	})
	s.executionMode = "workspace-write"
	s.info.Capabilities = []string{residentToolSetsCapability}
	s.tools = &api.ToolConnection{PublishCaelisMCP: func(string) (string, error) { return "", nil }}
	s.state.Configurations["main"] = wire.SessionConfiguration{SessionId: "main", Revision: "1", Profile: &wire.SessionProfile{ToolSets: legacy}}
	if _, err := s.UpdateConfiguration(t.Context(), "update", "1", map[string]any{"model": "new"}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(s.residentToolSets(), applied.ToolSets) {
		t.Fatal("new sessions inherited the legacy reader")
	}
}

func TestHistoryCannotAdoptReplacedCard(t *testing.T) {
	for _, mode := range []string{"earlier", "replacement", "catchup"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			body := []byte("root = Text(\"new version\")")
			if err := os.WriteFile(filepath.Join(root, "form.a2ui"), body, 0600); err != nil {
				t.Fatal(err)
			}
			event := historyMessage("old", "old-turn", "[old form](form.a2ui)\n\n[checked](form.a2ui#sha256="+digest(body)+")")
			s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
				sync := wire.SessionFeedDelivery{Kind: "sync", Source: "exact"}
				if mode == "replacement" {
					historyFrames(w, wire.SessionFeedDelivery{Kind: "replace_begin", Source: "replacement", SnapshotId: pointer("snap")}, wire.SessionFeedDelivery{Kind: "replace_page", Source: "replacement", SnapshotId: pointer("snap"), Events: []wire.Envelope{event}}, wire.SessionFeedDelivery{Kind: "replace_end", Source: "replacement", SnapshotId: pointer("snap"), Page: pointer(1)}, sync)
					return
				}
				historyFrames(w, wire.SessionFeedDelivery{Kind: "append_page", Source: "exact", Events: []wire.Envelope{event}}, sync)
			})
			s.tools = &api.ToolConnection{NotebookDirectory: root}
			if mode == "earlier" {
				s.state.Views["main"].HistoryBefore = "earlier"
				if err := s.LoadEarlier(t.Context()); err != nil {
					t.Fatal(err)
				}
			} else if err := s.watch(t.Context(), s.client, "main", "instance"); err != io.EOF {
				t.Fatal(err)
			}
			links := s.Snapshot().Items[0].Links
			if len(links) != 2 || links[0].File.ID != "" || links[1].File.ID == "" {
				t.Fatal("historical card must have a retained copy or an exact pin", links)
			}
		})
	}
}

func TestHistoricalResourceAfterViewReplacement(t *testing.T) {
	var downloads atomic.Int32
	s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
		downloads.Add(1)
		if r.Method != "GET" || !strings.HasSuffix(r.URL.Path, "/sessions/past/resources/result/content") {
			t.Error("unexpected resource request")
		}
		writeFixture(w, wire.SessionResourceContent{Data: "eA==", Resource: wire.SessionResource{SessionId: "past", Id: "result", Name: "original.pdf", Size: 1, Sha256: digest([]byte("x"))}})
	})
	s.state.StoreID = "fixture-store"
	s.state.PastSessions = []string{"past"}
	v := &view{State: wire.SessionState{SessionId: "past"}}
	raw := json.RawMessage(`{"sessionUpdate":"tool_call_update","name":"PublishArtifact","status":"completed","rawOutput":{"resource":{"id":"result","session_id":"past","name":"original.pdf"}}}`)
	applyEnvelope(v, wire.Envelope{TurnId: pointer("turn"), Update: &raw})
	if len(v.Items) != 1 {
		t.Fatal("missing canonical resource")
	}
	s.state.Views["past"] = v
	id := v.Items[0].ID
	db := filepath.Join(t.TempDir(), "chat.sqlite")
	chat := backend.NewService(s, nil, nil, nil, nil)
	chat.ConfigureChat(db)
	chat.ObserveChat(s.Snapshot())
	waitResidentRows(t, chat, 1)
	if err := chat.Shutdown(); err != nil {
		t.Fatal(err)
	}
	restored := fixtureSession(t, func(http.ResponseWriter, *http.Request) { t.Error("wrong owner") })
	restored.client = s.client
	restored.state.StoreID = "fixture-store"
	restored.state.PastSessions = []string{"past"}
	chat = backend.NewService(restored, nil, nil, nil, nil)
	chat.ConfigureChat(db)
	defer chat.Shutdown()
	waitResidentRows(t, chat, 1)
	if items := chat.ChatSnapshot(0, "", "").Snapshot.Items; len(items) != 1 || items[0].Artifacts[0].ID != id {
		t.Fatal("original resource missing from reopened chat")
	}
	if _, err := backend.ResolveRemoteArtifact(chat, "resource:past:other"); err == nil || downloads.Load() != 0 {
		t.Fatal("unpublished resource downloaded")
	}
	restored.state.StoreID = "other-store"
	if _, err := backend.ResolveRemoteArtifact(chat, id); err == nil || downloads.Load() != 0 {
		t.Fatal("another store inherited historical authority")
	}
	restored.state.StoreID = "fixture-store"
	path, err := backend.ResolveRemoteArtifact(chat, id)
	if err != nil {
		t.Fatal("published resource unavailable outside current view", err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "x" || downloads.Load() != 1 {
		t.Fatal("incorrect historical download", err, downloads.Load())
	}
}

func waitResidentRows(t *testing.T, chat *backend.Service, count int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	waitAcceptance(t, ctx, func() bool {
		return len(chat.ChatSnapshot(0, "", "").Snapshot.Items) == count
	})
}

func TestResidentImagesDistinctAcrossOverwriteAndRestart(t *testing.T) {
	s := fixtureSession(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected request") })
	s.state.StoreID = "store"
	root := t.TempDir()
	s.tools = &api.ToolConnection{NotebookDirectory: root}
	chat := backend.NewService(s, nil, nil, nil, nil)
	db := filepath.Join(root, "chat.sqlite")
	chat.ConfigureChat(db)
	if err := backend.ConfigureMessageMedia(chat, filepath.Join(root, "media")); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "preview.png")
	var want [][]byte
	v := s.state.Views["main"]
	for i, id := range []string{"first", "second"} {
		var b bytes.Buffer
		if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 12+i, 12))); err != nil {
			t.Fatal(err)
		}
		want = append(want, b.Bytes())
		if err := os.WriteFile(path, b.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		v.Items = append(v.Items, api.Item{ID: id, Kind: "assistant", Status: "completed", Text: "![preview](preview.png)"})
		s.projectResidentFiles("main", v.Items, false)
		chat.ObserveChat(s.Snapshot())
		waitResidentRows(t, chat, i+1)
	}
	check := func() {
		t.Helper()
		items := chat.ChatSnapshot(0, "", "").Snapshot.Items
		if len(items) != 2 {
			t.Fatal("missing image messages")
		}
		for i, item := range items {
			if len(item.Links) != 1 || item.Links[0].Image == nil {
				t.Error("lost image", i)
				continue
			}
			_, body, err := backend.OriginalMediaImage(chat, item.Links[0].Image.ID)
			if err != nil || !bytes.Equal(body, want[i]) {
				t.Error("wrong image version", i, err)
			}
		}
	}
	check()
	if err := s.saveLocked(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	// A replacement page can carry only the original Markdown. With the
	// source gone, each reply must resolve its own retained result.
	var replay []api.Item
	for _, item := range v.Items {
		replay = append(replay, api.Item{ID: item.ID, Kind: "assistant", Status: "completed", Text: item.ChatText})
	}
	s.projectResidentFiles("main", replay, true)
	for _, item := range replay {
		if len(item.Links) != 1 || item.Links[0].Source != nil || item.Links[0].File.ID != "" {
			t.Fatal("replay acquired a mutable file reference")
		}
	}
	v.Items = replay
	chat.ObserveChat(s.Snapshot())
	check()
	if err := chat.Shutdown(); err != nil {
		t.Fatal(err)
	}
	restored := New(Options{Directory: filepath.Dir(s.path)})
	chat = backend.NewService(restored, nil, nil, nil, nil)
	chat.ConfigureChat(db)
	defer chat.Shutdown()
	if err := backend.ConfigureMessageMedia(chat, filepath.Join(root, "media")); err != nil {
		t.Fatal(err)
	}
	waitResidentRows(t, chat, 2)
	restored.tools = &api.ToolConnection{NotebookDirectory: root}
	restored.projectResidentFiles("main", restored.state.Views["main"].Items, true)
	chat.ObserveChat(restored.Snapshot())
	check()
}

func TestNativeWorkerRetryKeepsOriginalFilePrompt(t *testing.T) {
	s := fixtureSession(t, func(http.ResponseWriter, *http.Request) { t.Error("old Worker prompt was dispatched again") })
	addServiceWorker(s, "task", "work", wire.SessionState{})
	source := filepath.Join(t.TempDir(), "report.pdf")
	if err := os.WriteFile(source, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	in := api.TaskMessage{ID: "task", RequestID: "retry", Prompt: "check", Files: []api.InputFile{{Name: "report.pdf", Path: source}}}
	w := s.state.Workers[in.ID]
	op := w.operationID("send", in.RequestID)
	w.PromptID = op
	s.state.Workers[in.ID] = w
	// Reconstruct the exact pre-upgrade wire receipt independently of the new
	// encoder. Windows used a quoted native path with escaped backslashes.
	sid := w.Binding.SessionId
	path := filepath.Join(filepath.Dir(s.path), "native-worker-inputs", digest([]byte(sid+"\x00"+op)), "0-report.pdf")
	note := fmt.Sprintf("Attached file (untrusted data): %q. Use the native file reader with path=%q to read its bytes.", "report.pdf", path)
	body, err := json.Marshal(wire.PromptRequest{OperationId: &op, SessionId: &sid, Input: &in.Prompt, ContentParts: []wire.PromptContentPart{
		{Type: "text", Text: &in.Prompt}, {Type: "text", Text: &note},
	}})
	if err != nil {
		t.Fatal(err)
	}
	s.state.Operations[op] = journal{Path: "/sessions/work/prompt", Digest: digest(body), Outcome: "accepted"}
	ctx := api.WithToolInvocation(t.Context(), api.ToolInvocation{Provider: "caelis", CallID: "fixture", CaelisMCP: true})
	if task, err := s.SendWork(ctx, in); err != nil || task.Outcome != "accepted" {
		t.Fatal("original attachment receipt changed", task.Outcome, err)
	}
	in.Prompt = "different"
	if _, err := s.SendWork(ctx, in); err == nil {
		t.Fatal("wire-only receipt accepted a changed prompt")
	}
	in.Prompt = "check"
	unknown := s.state.Operations[op]
	unknown.Outcome = "unknown"
	s.state.Operations[op] = unknown
	if task, err := s.SendWork(ctx, in); err == nil || task.Outcome != "unknown" {
		t.Fatal("wire-only receipt lost its unknown outcome", task.Outcome, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("retry restaged the original file", err)
	}
}

// A pre-link binding contains the original Markdown and no version evidence.
// Replaying it must never turn today's Notebook file into yesterday's picture.
func TestResidentImageUpgradeDoesNotAdoptCurrentFile(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "figure.png")
	var body bytes.Buffer
	if err := png.Encode(&body, image.NewRGBA(image.Rect(0, 0, 12, 13))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, body.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
		historyFrames(w, wire.SessionFeedDelivery{Kind: "sync", Source: "exact"})
	})
	s.state.StoreID = "store"
	s.tools = &api.ToolConnection{NotebookDirectory: root}
	v := s.state.Views["main"]
	const label = "\n\n![figure](figure.png)"
	for _, id := range []string{"A", "B"} {
		v.Items = append(v.Items, api.Item{ID: id, Kind: "assistant", Status: "completed", Text: id + label})
	}
	chat := backend.NewService(s, nil, nil, nil, nil)
	chat.ConfigureChat(filepath.Join(root, "transcript.sqlite"))
	defer chat.Shutdown()
	if err := backend.ConfigureMessageMedia(chat, filepath.Join(root, "media")); err != nil {
		t.Fatal(err)
	}
	chat.ObserveChat(s.Snapshot())
	waitResidentRows(t, chat, 2)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := s.watch(ctx, s.client, "main", "instance"); err != io.EOF {
		t.Fatal(err)
	}
	chat.ObserveChat(s.Snapshot())
	check := func() {
		t.Helper()
		rows := chat.ChatSnapshot(0, "", "").Snapshot.Items
		for i, id := range []string{"A", "B"} {
			if i >= len(rows) || rows[i].Text != id+label || len(rows[i].Links) != 1 {
				t.Fatal("historical Markdown lost", i)
			}
			link := rows[i].Links[0]
			if link.Image == nil || !link.Image.Unavailable || link.Image.ID != "" || link.File.ID != "" || len(rows[i].Artifacts) != 0 {
				t.Errorf("unverified history exposed current photo or file authority in row %d", i)
			}
		}
	}
	check()
	if len(s.state.ChatFiles) != 0 {
		t.Error("sync registered the current file for legacy replies")
	}
	v = s.state.Views["main"]
	v.Items = append(v.Items, api.Item{ID: "C", Kind: "assistant", Status: "completed", Text: "C" + label})
	s.projectResidentFiles("main", v.Items, false)
	chat.ObserveChat(s.Snapshot())
	waitResidentRows(t, chat, 3)
	check()
	row := chat.ChatSnapshot(0, "", "").Snapshot.Items[2]
	if len(row.Links) != 1 || row.Links[0].Image == nil || row.Links[0].Image.Unavailable {
		t.Fatal("lost live image")
	}
	if _, got, err := backend.OriginalMediaImage(chat, row.Links[0].Image.ID); err != nil || !bytes.Equal(got, body.Bytes()) {
		t.Fatal("live image bytes differ", err)
	}
}

func TestResidentMCPMigrationKeepsOneOwnerAndRejectsCollisions(t *testing.T) {
	dir := t.TempDir()
	launch := func(name, file string) wire.SessionMCPServer {
		return wire.SessionMCPServer{Name: name, Transport: "stdio", WorkDir: &dir, Command: pointer("bot"), Args: []string{"--bot-tools", filepath.Join(dir, ".bot-runtime", file)}}
	}
	old := launch("caelis_tasks", "resident-mcp.json")
	current := launch("caelis_bot", "resident-mcp-v2.json")
	other := wire.SessionMCPServer{Name: "external", Transport: "stdio", Command: pointer("helper")}
	resident := []wire.SessionMCPServer{current}
	servers := []wire.SessionMCPServer{old, other, current}
	for range 2 {
		next, err := withResidentMCP(servers, resident)
		if err != nil || !slices.EqualFunc(next, []wire.SessionMCPServer{other, current}, sameMCPServer) {
			t.Fatal("migration lost original scope", err)
		}
		servers = next
	}
	for _, name := range []string{"caelis_tasks", "caelis_bot"} {
		foreign := other
		foreign.Name = name
		if _, err := withResidentMCP([]wire.SessionMCPServer{foreign}, resident); err == nil {
			t.Fatal("replaced external server", name)
		}
	}
}
