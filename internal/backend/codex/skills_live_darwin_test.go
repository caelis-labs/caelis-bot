package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/bot"
	"github.com/caelis-labs/caelis-bot/internal/botskills"
	"github.com/caelis-labs/caelis-bot/internal/botworkspace"
	"github.com/caelis-labs/caelis-bot/internal/chatlog"
	"github.com/caelis-labs/caelis-bot/internal/eventplan"
	"github.com/caelis-labs/caelis-bot/internal/notebook"
)

// Real App Server and native file tool, local deterministic provider. No account
// or global skill installation; captured requests contain only synthetic data.
func TestNativeProgressiveSkill(t *testing.T) {
	binary := os.Getenv("CAELIS_BOT_TEST_CODEX")
	if binary == "" {
		t.Skip("set CAELIS_BOT_TEST_CODEX to the installed CLI")
	}
	dir := t.TempDir()
	home := filepath.Join(dir, "runtime")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", dir)
	t.Setenv("CODEX_HOME", home)
	vault, err := notebook.OpenVault(filepath.Join(dir, "Notebook"))
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()
	const userRules = "Isolated user rule for native discovery."
	if err := os.WriteFile(filepath.Join(vault.Path(), "AGENTS.md"), []byte(userRules), 0600); err != nil {
		t.Fatal(err)
	}
	if err := botworkspace.EnsureNotebookRules(vault.Path()); err != nil {
		t.Fatal(err)
	}
	const historyRelative = "ChatHistory/2026/12/08.log"
	const historyMarker = "CODEX_SYNTHETIC_NOTEBOOK_ARCHIVE"
	historyFile := filepath.Join(vault.Path(), filepath.FromSlash(historyRelative))
	log := chatlog.Open(filepath.Join(dir, "chat.sqlite"))
	defer log.Close()
	log.Observe([]api.Item{{ID: "native-history-fixture", Kind: "assistant", Status: "completed", Text: historyMarker, SeenAt: time.Date(2026, 12, 8, 12, 0, 0, 0, time.Local).UnixMicro()}})
	log.StartHistoryArchive(dir, nil)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if info, err := os.Lstat(historyFile); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0222 == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the Notebook archive projection did not publish its read-only fixture")
		}
	}
	skillPath, err := botskills.InstallProject(vault.Path(), nil)
	if err != nil {
		t.Fatal(err)
	}
	// Instrument only this temporary installed bundle. Assert staged native reads
	// without coupling the contract to the guide's editorial headings.
	skillMarkers := map[string]string{}
	for _, relative := range []string{"SKILL.md", "references/tasks.md", "references/interactions.md", "references/screen-input.md", "references/recovery.md", "references/telegram-setup.md", "references/a2ui-chat.md"} {
		path := filepath.Join(filepath.Dir(skillPath), relative)
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		marker := "progressive-body-fixture:" + relative
		skillMarkers[relative] = marker
		if err := os.WriteFile(path, append(body, []byte("\n"+marker+"\n")...), 0600); err != nil {
			t.Fatal(err)
		}
	}

	os.WriteFile(filepath.Join(vault.Path(), "MEMORY.md"), []byte("# Memory\nNative core identity."), 0600)
	handoffPath := filepath.Join(vault.Path(), notebook.HandoffName)
	var mu sync.Mutex
	var requests []string
	workerRequested := make(chan struct{})
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(io.LimitReader(r.Body, 4<<20))
		mu.Lock()
		requests = append(requests, string(body))
		n := len(requests)
		mu.Unlock()
		if n == 6 {
			defer close(workerRequested)
		}
		id := fmt.Sprintf("skill-%d", n)
		w.Header().Set("Content-Type", "text/event-stream")
		emit := func(v any) { b, _ := json.Marshal(v); fmt.Fprintf(w, "data: %s\n\n", b); w.(http.Flusher).Flush() }
		emit(map[string]any{"type": "response.created", "response": map[string]any{"id": id, "status": "in_progress", "output": []any{}}})
		var item map[string]any
		if n == 2 {
			var items []any
			references := filepath.Join(filepath.Dir(skillPath), "references")
			for index, path := range []string{filepath.Join(references, "tasks.md"), filepath.Join(references, "interactions.md"), filepath.Join(references, "telegram-setup.md"), filepath.Join(references, "a2ui-chat.md"), historyRelative} {
				args, _ := json.Marshal(map[string]any{"cmd": "cat '" + strings.ReplaceAll(path, "'", "'\"'\"'") + "'", "max_output_tokens": 8000})
				item := map[string]any{"id": fmt.Sprintf("%s-%d", id, index), "type": "function_call", "name": "exec_command", "call_id": fmt.Sprintf("%s-%d", id, index), "arguments": string(args)}
				items = append(items, item)
				emit(map[string]any{"type": "response.output_item.done", "output_index": index, "item": item})
			}
			emit(map[string]any{"type": "response.completed", "response": map[string]any{"id": id, "status": "completed", "output": items, "usage": map[string]any{"input_tokens": 1, "output_tokens": 1, "total_tokens": 2}}})
			return
		}
		if n == 1 {
			p := skillPath
			command := "cat '" + strings.ReplaceAll(p, "'", "'\"'\"'") + "'"
			args, _ := json.Marshal(map[string]any{"cmd": command, "max_output_tokens": 8000})
			item = map[string]any{"id": id, "type": "function_call", "name": "exec_command", "call_id": id, "arguments": string(args)}
		} else if n == 4 {
			item = map[string]any{"id": id, "type": "function_call", "namespace": "mcp__caelis_context", "name": "bot_dream", "call_id": "native-skill-dream-call", "arguments": `{"handoff":"Identity: Caelis Bot. Current goal: finish the user's skill check. The task guide and references were read. No effect is pending. Next: answer the next user message from a fresh context."}`}
		} else {
			item = map[string]any{"id": id, "type": "message", "role": "assistant", "status": "completed", "phase": "final_answer", "content": []any{map[string]any{"type": "output_text", "text": "skill-read-complete", "annotations": []any{}}}}
		}
		emit(map[string]any{"type": "response.output_item.done", "output_index": 0, "item": item})
		emit(map[string]any{"type": "response.completed", "response": map[string]any{"id": id, "status": "completed", "output": []any{item}, "usage": map[string]any{"input_tokens": 1, "output_tokens": 1, "total_tokens": 2}}})
	}))
	defer provider.Close()
	config := fmt.Sprintf("model = \"skill-fixture\"\nmodel_provider = \"skill-fixture\"\n[model_providers.skill-fixture]\nname = \"Local fixture\"\nbase_url = %q\nwire_api = \"responses\"\nrequires_openai_auth = false\nrequest_max_retries = 0\nstream_max_retries = 0\nsupports_websockets = false\n", provider.URL)
	if err = os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	resident, err := bot.NewForRuntime(filepath.Join(dir, "bot.json"), "codex", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := resident.ConfigureDream(vault, ""); err != nil {
		t.Fatal(err)
	}
	bridge, err := bot.Serve(resident)
	if err != nil {
		t.Fatal(err)
	}
	defer bridge.Close()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	tools := bridge.Config(executable)
	tools.Args = []string{"-test.run=^TestDreamMCPHelper$"}
	tools.Env["CAELIS_BOT_MCP_HELPER"] = "1"
	tools.Env["FIXTURE_AUTH"] = "synthetic-only"
	tools.NotebookDirectory = vault.Path()
	tools.PrepareContext = func(ctx context.Context) (api.ContextSeed, error) {
		seed, err := vault.PrepareContext(ctx)
		if err != nil {
			return api.ContextSeed{}, err
		}
		handoff := resident.PrepareHandoffContext()
		seed.Text += handoff.Text
		seed.HandoffDigest = handoff.HandoffDigest
		return seed, nil
	}
	tools.ConsumeContext = resident.ConsumeHandoffContext
	tools.FinishTurn = func() {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			_ = resident.RenewPendingToolHandoff(ctx)
		}()
	}
	s := NewSession(SessionOptions{Binary: binary, Directory: vault.Path(), StateFile: filepath.Join(dir, "binding.json"), BotTools: tools})
	resident.Start(s)
	defer resident.Stop()
	defer func() {
		c, done := context.WithTimeout(context.Background(), 10*time.Second)
		defer done()
		_ = s.Close(c)
	}()
	if err = s.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	const userInput = "Read the applicable guide, its task reference, and the synthetic Notebook archive."
	r, err := resident.SubmitUser(ctx, api.Submission{ID: "progressive-skill-input", Text: userInput}, nil)
	if err != nil || r.Outcome != "accepted" {
		t.Fatal(r, err)
	}
	var revision uint64
	for {
		v, err := s.WaitSnapshot(ctx, revision)
		if err != nil {
			t.Fatal(err)
		}
		revision = v.Revision
		if v.Phase == "completed" {
			break
		}
		if v.Phase == "failed" || len(v.Approvals) > 0 {
			t.Fatal("native skill read failed", v.Phase, v.Message)
		}
	}
	mu.Lock()
	initial := append([]string(nil), requests...)
	mu.Unlock()
	if len(initial) != 3 {
		t.Fatalf("expected two native file-read stages: %d model requests", len(initial))
	}
	if strings.Contains(initial[0], historyMarker) || strings.Contains(initial[1], historyMarker) ||
		!strings.Contains(initial[2], `"type":"function_call_output"`) || !strings.Contains(initial[2], historyMarker) {
		t.Fatal("Notebook archive bytes must reach the model through a native tool result")
	}
	canonicalSkillPath, err := filepath.EvalSymlinks(skillPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(initial[0], "# Personal Agent") != 1 || strings.Count(initial[0], userRules) != 1 {
		t.Fatal("Codex did not load the Notebook rules and custom guidance exactly once")
	}
	// Codex can show just the name and a root-relative path in model input.
	// Verify the description at native discovery, independently of prompt layout.
	var catalog struct {
		Data []struct {
			Skills []struct {
				Name, Path, Description string
				Enabled                 bool
			}
		}
	}
	if err := callDecode(ctx, s.client, "skills/list", map[string]any{"cwds": []string{vault.Path()}}, &catalog); err != nil {
		t.Fatal(err)
	}
	discovered := false
	for _, group := range catalog.Data {
		for _, skill := range group.Skills {
			if skill.Enabled && skill.Path == canonicalSkillPath && skill.Name == "bot-core" && strings.Contains(skill.Description, "A2UI") {
				discovered = true
			}
		}
	}
	if !discovered {
		t.Fatal("native catalog missing enabled bot-core metadata for this Notebook")
	}
	if !strings.Contains(initial[0], "- bot-core:") || !strings.Contains(initial[0], "caelis-bot-core/SKILL.md") ||
		strings.Contains(initial[0], skillMarkers["SKILL.md"]) {
		t.Fatal("native skill name or path absent, or body eagerly loaded")
	}
	if !strings.Contains(initial[1], skillMarkers["SKILL.md"]) || strings.Contains(initial[1], skillMarkers["references/tasks.md"]) || !strings.Contains(initial[2], skillMarkers["references/tasks.md"]) {
		t.Fatal("native file tools did not progressively load skill")
	}
	if strings.Contains(initial[1], skillMarkers["references/interactions.md"]) || !strings.Contains(initial[2], skillMarkers["references/interactions.md"]) {
		t.Fatal("interaction policy reference was not progressively loaded")
	}
	for _, marker := range []string{skillMarkers["references/telegram-setup.md"], skillMarkers["references/a2ui-chat.md"]} {
		if strings.Contains(initial[0], marker) || strings.Contains(initial[1], marker) || !strings.Contains(initial[2], marker) {
			t.Fatal("conditional guide did not load", marker)
		}
	}
	correlated := false
	for _, item := range s.Snapshot().Items {
		if item.Kind == "user" && item.RequestID == "progressive-skill-input" {
			correlated = true
			if item.Text != userInput {
				t.Fatal("context prefix leaked into native chat projection")
			}
		}
	}
	if !correlated {
		t.Fatal("native user input did not preserve submission identity")
	}
	if !strings.Contains(initial[1], "references/memory.md") || !strings.Contains(initial[1], "references/interactions.md") || strings.Contains(initial[1], skillMarkers["references/recovery.md"]) {
		t.Fatal("bot-core routes or progressive disclosure missing")
	}
	old := s.ConversationState().Session
	r, err = resident.SubmitUser(ctx, api.Submission{ID: "native-dream", Text: "Continue the skill check and renew your context with bot_dream."}, nil)
	if err != nil || r.Outcome != "accepted" {
		t.Fatal(r, err)
	}
	for {
		state := s.ConversationState()
		if state.Session != "" && state.Session != old && resident.PrepareHandoffContext().HandoffDigest != "" {
			break
		}
		select {
		case <-time.After(25 * time.Millisecond):
		case <-ctx.Done():
			t.Fatal("native bot_dream did not renew the original Turn", ctx.Err(), state)
		}
	}
	mu.Lock()
	dreamRequests := append([]string(nil), requests...)
	mu.Unlock()
	if len(dreamRequests) != 4 || !strings.Contains(dreamRequests[3], "bot_dream") {
		t.Fatal("old Turn continued or resident bot_dream was not called")
	}
	if _, err = os.Stat(handoffPath); !os.IsNotExist(err) {
		t.Fatal("bot_dream wrote the retired Notebook HANDOFF.md")
	}
	r, err = resident.SubmitUser(ctx, api.Submission{ID: "after-native-dream", Text: "A new topic."}, nil)
	if err != nil || r.Outcome != "accepted" {
		t.Fatal(r, err)
	}
	for !s.Snapshot().CanSend {
		v, e := s.WaitSnapshot(ctx, revision)
		if e != nil {
			t.Fatal(e)
		}
		revision = v.Revision
	}
	mu.Lock()
	nextRequests := append([]string{}, requests...)
	mu.Unlock()
	if len(nextRequests) != 5 || !strings.Contains(nextRequests[4], "Native core identity.") || !strings.Contains(nextRequests[4], "No effect is pending.") || strings.Contains(nextRequests[4], userInput) {
		t.Fatal("new session context did not reset and restore")
	}
	if strings.Count(nextRequests[4], "# Personal Agent") != 1 || strings.Count(nextRequests[4], userRules) != 1 ||
		strings.Contains(nextRequests[4], skillMarkers["SKILL.md"]) {
		t.Fatal("new native thread lost workspace discovery or eagerly loaded the manual")
	}
	if resident.PrepareHandoffContext().HandoffDigest != "" {
		t.Fatal("accepted private handoff was not consumed")
	}
	workerDir := filepath.Join(dir, "Tasks", "isolated")
	if err = os.MkdirAll(workerDir, 0700); err != nil {
		t.Fatal(err)
	}
	workerParams := s.workerParams(workerDir, "Complete the assigned task.", &taskRecord{})
	if contextTool := workerParams["config"].(map[string]any)["mcp_servers.caelis_context"].(map[string]any); contextTool["enabled"] != false {
		t.Fatal("resident bot_dream service was not disabled for the Worker")
	}
	var worker threadExecutionResponse
	if err = callDecode(ctx, s.client, "thread/start", workerParams, &worker); err != nil {
		t.Fatal(err)
	}
	var started struct {
		Turn nativeTurn `json:"turn"`
	}
	if err = callDecode(ctx, s.client, "turn/start", map[string]any{"threadId": worker.Thread.ID, "input": []nativeInput{{Type: "text", Text: "Worker isolation check", TextElements: []any{}}}}, &started); err != nil {
		t.Fatal(err)
	}
	select {
	case <-workerRequested:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	mu.Lock()
	workerRequest := requests[5]
	mu.Unlock()
	if strings.Contains(workerRequest, canonicalSkillPath) || strings.Contains(workerRequest, "caelis-bot-core/SKILL.md") ||
		strings.Contains(workerRequest, skillMarkers["SKILL.md"]) ||
		strings.Contains(workerRequest, "# Personal Agent") || strings.Contains(workerRequest, userRules) {
		t.Fatal("resident skill leaked into native worker")
	}
	nativeEngine, err := eventplan.Open(filepath.Join(dir, "events.json"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	definition := eventplan.Event{ID: "native-event", Label: "Native fixture", Kind: "wake", Context: "Synthetic scheduled activation"}
	plan, err := nativeEngine.Save(eventplan.Plan{ID: definition.ID, Kind: "after", Seconds: 1}, &definition, now)
	if err != nil {
		t.Fatal(err)
	}
	now = plan.Next

	before := s.Snapshot().CurrentTurn
	err = nativeEngine.Tick(ctx, now, eventplan.Delivery{Ready: func() bool { return s.Snapshot().CanSend }, Receipt: func(id string) string { return s.SystemReceipt(id).Outcome }, Submit: func(ctx context.Context, wake eventplan.Wake) (string, error) {
		receipt, err := s.Submit(ctx, api.Submission{ID: wake.ID, Text: wake.Text, Scheduled: true}, nil)
		return receipt.Outcome, err
	}})
	if err != nil {
		t.Fatal(err)
	}
	for {
		v, err := s.WaitSnapshot(ctx, revision)
		if err != nil {
			t.Fatal(err)
		}
		revision = v.Revision
		if v.CurrentTurn != before && v.Phase == "completed" {
			break
		}
	}
	a := nativeEngine.Snapshot().Occurrences[0]
	if a.Status != "completed" || s.SystemReceipt(a.ID).Outcome != "accepted" || !s.Snapshot().Scheduled {
		t.Fatal("native event did not use native background projection")
	}

	if err = nativeEngine.Tick(ctx, time.Now(), eventplan.Delivery{Receipt: func(id string) string { return s.SystemReceipt(id).Outcome }}); err != nil {
		t.Fatal(err)
	}
	if nativeEngine.Snapshot().Occurrences[0].Status != "completed" {
		t.Fatal("original native completion not retained")
	}
	sessionID := s.ConversationState().Session
	if err := s.Close(ctx); err != nil {
		t.Fatal(err)
	}
	reopened := NewSession(SessionOptions{Binary: binary, Directory: vault.Path(), StateFile: filepath.Join(dir, "binding.json"), BotTools: tools})
	t.Cleanup(func() { _ = reopened.Close(context.Background()) })
	if err := reopened.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	if reopened.ConversationState().Session != sessionID {
		t.Fatal("Codex replaced the original native thread during reconnect")
	}
	receipt, err := reopened.Submit(ctx, api.Submission{ID: "after-reconnect", Text: "Verify resumed workspace discovery."}, nil)
	if err != nil || receipt.Outcome != "accepted" {
		t.Fatal(receipt, err)
	}
	for revision := uint64(0); ; {
		view, err := reopened.WaitSnapshot(ctx, revision)
		if err != nil {
			t.Fatal(err)
		}
		if view.Phase == "completed" && view.CanSend {
			break
		}
		revision = view.Revision
	}
	mu.Lock()
	last := requests[len(requests)-1]
	mu.Unlock()
	if !strings.Contains(last, "Verify resumed workspace discovery.") ||
		strings.Count(last, "# Personal Agent") != 1 || strings.Count(last, userRules) != 1 ||
		strings.Contains(last, skillMarkers["SKILL.md"]) {
		t.Fatal("resumed native thread lost rules, received duplicates, or loaded the manual")
	}
	t.Log("native provider requests contain on-demand Skill reads and the Notebook archive tool output under the default resident policy")
}
