package codex

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/botpolicy"
)

func TestDelegateEffortOnResolvedWorker(t *testing.T) {
	s, f, d, m := taskPair(t)
	f.mu.Lock()
	f.modelPages = map[string]any{"": map[string]any{"data": []any{catalogEntry()}}}
	f.mu.Unlock()
	s.mu.Lock()
	s.opts.WorkExecution = api.WorkExecutionSettings{Model: "test-model", Effort: "low"}
	s.mu.Unlock()
	sendSynthetic(t, s, "effort-parent")
	in := api.TaskStart{RequestID: "bad-effort", Title: "Fixture", Prompt: "Synthetic", Effort: "invalid"}
	var rejection *api.WorkMessageRejection
	for range 2 {
		task, err := m.StartTask(t.Context(), in)
		if !errors.As(err, &rejection) || rejection.Code != "worker_effort_unsupported" || task.Outcome != "rejected" {
			t.Fatal(task, err)
		}
	}
	in.RequestID, in.Effort = "valid-effort", "high"
	task, err := m.StartTask(t.Context(), in)
	if err != nil {
		t.Fatal(task, err)
	}
	if again, err := m.StartTask(t.Context(), in); err != nil || again.ID != task.ID {
		t.Fatal(again, err)
	}
	in.Effort = ""
	if _, err := m.StartTask(t.Context(), in); err == nil {
		t.Fatal("changed intent reused original receipt")
	}
	s.mu.Lock()
	saved := s.opts.WorkExecution
	s.mu.Unlock()
	if saved.Effort != "low" {
		t.Fatal(saved)
	}
	f.mu.Lock()
	starts, sends, thread, turn := d.starts, d.sends, d.threadParams, d.turnParams
	f.modelPages = nil
	f.mu.Unlock()
	if starts != 1 || sends != 1 || thread["model"] != "test-model" || thread["config"].(map[string]any)["model_reasoning_effort"] != "high" || turn["effort"] != "high" {
		t.Fatal("unexpected launch selection or duplicate submission", starts, sends)
	}
	finishTask(s, f, task.ID, "completed")
	if _, err = m.ReadTask(t.Context(), task.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = m.SendTask(t.Context(), api.TaskMessage{ID: task.ID, RequestID: "effort-followup", Prompt: "Continue"}); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if d.starts != 1 || d.sends != 2 || d.resumed["config"].(map[string]any)["model_reasoning_effort"] != "high" || d.turnParams["effort"] != "high" {
		t.Fatal("continuation lost the original effort")
	}
}

func TestWorkModelResolutionAndPinnedContinuation(t *testing.T) {
	bot := api.ExecutionSettings{Model: "bot-luna", Effort: "low", ServiceTier: "fast", ApprovalMode: "read-only"}
	for _, tc := range []struct {
		name   string
		config any
		custom api.WorkExecutionSettings
		want   api.WorkExecutionSettings
		fail   bool
	}{
		{name: "runtime", config: map[string]any{"config": map[string]any{"model": "runtime-astra", "model_reasoning_effort": "high", "service_tier": "priority"}}, want: api.WorkExecutionSettings{Model: "runtime-astra", Effort: "high", ServiceTier: "priority"}},
		{name: "runtime missing model", config: map[string]any{"config": map[string]any{"model": nil, "model_reasoning_effort": "high"}}, want: api.WorkModel(bot)},
		{name: "custom bypasses unavailable config", config: &NativeError{Code: -32601, Message: "unavailable"}, custom: api.WorkExecutionSettings{Model: "work-sol", Effort: "medium"}, want: api.WorkExecutionSettings{Model: "work-sol", Effort: "medium"}},
		{name: "failed read is not missing model", config: &NativeError{Code: -32601, Message: "unavailable"}, fail: true},
		{name: "missing model field is not unconfigured", config: map[string]any{"config": map[string]any{}}, fail: true},
		{name: "malformed read is not missing model", config: map[string]any{}, fail: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f, d, m := taskPair(t)
			s.mu.Lock()
			s.opts.Execution = bot
			s.opts.WorkExecution = tc.custom
			s.mu.Unlock()
			f.mu.Lock()
			d.config = tc.config
			f.mu.Unlock()
			sendSynthetic(t, s, "work-model-parent")
			v, err := m.StartTask(t.Context(), api.TaskStart{RequestID: "work-model-start", Title: "Fixture", Prompt: "Synthetic work"})
			if tc.fail {
				f.mu.Lock()
				starts := d.starts
				f.mu.Unlock()
				if err == nil || starts != 0 {
					t.Fatal("failed resolution dispatched work", err, starts)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			s.mu.Lock()
			record := s.binding.Tasks[v.ID]
			got := *record.Execution
			s.mu.Unlock()
			if got != tc.want {
				t.Fatalf("work = %+v; want %+v", got, tc.want)
			}
			f.mu.Lock()
			p := d.threadParams
			root := f.lastParams
			f.mu.Unlock()
			if p["sandbox"] != "read-only" || p["model"] != tc.want.Model || string(root["model"]) != `"bot-luna"` {
				t.Fatal("models or permission boundary crossed", p)
			}
			loaded := NewSession(s.opts)
			defer loaded.cancelLife()
			if loaded.loadErr != nil || *loaded.binding.Tasks[v.ID].Execution != tc.want {
				t.Fatal("work model lost on restart", loaded.loadErr)
			}
			task := loaded.taskView(loaded.binding.Tasks[v.ID])
			if task.ModelProvider != "fixture-provider" || task.Execution == nil || task.Execution.Model != tc.want.Model {
				t.Fatalf("reopened task lost its native provider or model: %+v", task)
			}
			s.mu.Lock()
			s.opts.Execution.Model = "changed-bot"
			s.opts.WorkExecution = api.WorkExecutionSettings{Model: "changed-work"}
			s.mu.Unlock()
			f.mu.Lock()
			d.config = &NativeError{Code: -32601, Message: "runtime unavailable"}
			f.mu.Unlock()
			// Same request and later continuation must not resolve configuration again.
			again, err := m.StartTask(t.Context(), api.TaskStart{RequestID: "work-model-start", Title: "Fixture", Prompt: "Synthetic work"})
			if err != nil || again.ID != v.ID {
				t.Fatal("retry reselected model", err)
			}
			finishTask(s, f, v.ID, "completed")
			if _, err = m.ReadTask(t.Context(), v.ID); err != nil {
				t.Fatal(err)
			}
			if _, err = m.SendTask(t.Context(), api.TaskMessage{ID: v.ID, RequestID: "work-model-followup", Prompt: "Continue synthetic work"}); err != nil {
				t.Fatal(err)
			}
			f.mu.Lock()
			resume, turn := d.resumed, d.turnParams
			f.mu.Unlock()
			if resume["model"] != tc.want.Model || turn["model"] != tc.want.Model || resume["modelProvider"] != "fixture-provider" {
				t.Fatal("continuation changed model", resume, turn)
			}
			if tc.want.ServiceTier == "" && (resume["serviceTier"] != nil || turn["serviceTier"] != nil) {
				t.Fatal("manual standard inherited Bot Fast")
			}
		})
	}
}

func TestLegacyWorkResumesNativeModelBeforePinning(t *testing.T) {
	s, f, d, m := taskPair(t)
	sendSynthetic(t, s, "legacy-model-parent")
	v := newTask(t, m, "legacy-model-create")
	finishTask(s, f, v.ID, "completed")
	if _, err := m.ReadTask(t.Context(), v.ID); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.binding.Tasks[v.ID].Execution = nil
	old := s.taskView(s.binding.Tasks[v.ID])
	s.opts.Execution.Model = "new-bot"
	s.opts.WorkExecution = api.WorkExecutionSettings{Model: "new-work"}
	s.mu.Unlock()
	if old.Execution != nil || old.ModelProvider != "" {
		t.Fatal("legacy task presented unconfirmed execution", old)
	}
	if _, err := m.SendTask(t.Context(), api.TaskMessage{ID: v.ID, RequestID: "legacy-model-continue", Prompt: "Continue"}); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	resume, turn := d.resumed, d.turnParams
	f.mu.Unlock()
	if _, present := resume["model"]; present || turn["model"] != "native-default" {
		t.Fatal("legacy task model overwritten", resume, turn)
	}
}

func TestWorkFallbackUsesNativeResidentModelWithoutBotOverride(t *testing.T) {
	s, f, d, m := taskPair(t)
	if s.residentExecution.Model != "native-default" {
		t.Fatal("resident receipt model not captured")
	}
	sendSynthetic(t, s, "native-bot-fallback-parent")
	newTask(t, m, "native-bot-fallback-start")
	f.mu.Lock()
	p := d.threadParams
	f.mu.Unlock()
	if p["model"] != "native-default" {
		t.Fatal("fallback did not use the resident Bot model", p)
	}
}

func TestRuntimeDefaultDoesNotUseBotOrWorkOverrides(t *testing.T) {
	s, f, d, _ := taskPair(t)
	s.opts.Execution.Model = "bot-override"
	s.opts.WorkExecution.Model = "work-override"
	f.mu.Lock()
	d.config = map[string]any{"config": map[string]any{"model": "configured-runtime", "model_reasoning_effort": "xhigh", "service_tier": "priority"}}
	f.mu.Unlock()
	got, err := s.RuntimeDefault(t.Context())
	want := api.WorkExecutionSettings{Model: "configured-runtime", Effort: "xhigh", ServiceTier: "priority"}
	if err != nil || got != want {
		t.Fatalf("default = %+v, %v", got, err)
	}
	f.mu.Lock()
	d.config = map[string]any{"config": map[string]any{"model": nil}}
	f.mu.Unlock()
	got, err = s.RuntimeDefault(t.Context())
	if err != nil || got.Model != "" {
		t.Fatal("unconfigured model was replaced by an override", got, err)
	}
}

func TestConversationExecutionUsesConfirmedNativeDefault(t *testing.T) {
	s := &Session{}
	s.state.Connection = "ready"
	s.residentExecution = api.WorkExecutionSettings{Model: "native-default", Effort: "medium", ServiceTier: "priority"}
	got, err := s.ConversationExecution(t.Context())
	if err != nil || got != s.residentExecution {
		t.Fatal(got, err)
	}
	s.opts.Execution = api.ExecutionSettings{Model: "selected-model", Effort: "high"}
	got, err = s.ConversationExecution(t.Context())
	if err != nil || got != api.WorkModel(s.opts.Execution) {
		t.Fatal(got, err)
	}
	s.state.Connection = "offline"
	if _, err = s.ConversationExecution(t.Context()); err == nil {
		t.Fatal("offline model accepted")
	}
}

func TestWorkTitleRecordsOriginalCodexConnection(t *testing.T) {
	const model = "fixture-sol"
	for _, tc := range []struct {
		name, nativeProvider, configuredProvider, model, baseURL, account, selector string
		override                                                                    bool
		accountReads                                                                int
	}{
		{name: "subscription", nativeProvider: "openai", model: model, account: "chatgpt", selector: "codex/" + model, accountReads: 1},
		{name: "API", nativeProvider: "openai", configuredProvider: "openai", model: model, account: "apiKey", selector: "openai/" + model, accountReads: 1},
		{name: "named provider", nativeProvider: "office-gateway", model: model, account: "chatgpt"},
		{name: "endpoint override", nativeProvider: "openai", model: model, baseURL: "https://fixture.invalid/v1", account: "chatgpt", selector: "openai/" + model, override: true},
		{name: "already qualified", nativeProvider: "openai", model: "codex/" + model, account: "apiKey", selector: "codex/" + model},
		{name: "no account", nativeProvider: "openai", model: model, accountReads: 1},
		{name: "config without matching provider", nativeProvider: "openai", configuredProvider: "other-provider", model: model, account: "chatgpt"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f, d, m := taskPair(t)
			sendSynthetic(t, s, "connection-parent")
			s.mu.Lock()
			s.opts.WorkExecution.Model = tc.model
			s.mu.Unlock()
			f.mu.Lock()
			d.provider = tc.nativeProvider
			d.config = map[string]any{"config": map[string]any{"model_provider": tc.configuredProvider, "openai_base_url": tc.baseURL}}
			account := map[string]any{"requiresOpenaiAuth": true}
			if tc.account != "" {
				account["account"] = map[string]any{"type": tc.account}
			}
			d.account = account
			f.mu.Unlock()

			started := newTask(t, m, "connection-worker")
			obs, err := s.ObserveWork(t.Context(), started.ID)
			if err != nil {
				t.Fatal(err)
			}
			check := func(task api.Task) {
				t.Helper()
				if task.Execution == nil || task.Execution.Model != tc.model || task.ModelProvider != tc.nativeProvider || task.ModelSelector != tc.selector || task.ModelEndpointOverride != tc.override {
					t.Fatalf("task display and native facts = %+v", task)
				}
			}
			check(obs.State.Task)
			if obs.Owner.Runtime != "codex" {
				t.Fatalf("observation lost its native owner: %+v", obs.Owner)
			}
			f.mu.Lock()
			cwd, reads := d.connectionCwd, d.accountReads
			d.account = map[string]any{"requiresOpenaiAuth": true, "account": map[string]string{"type": "amazonBedrock"}}
			f.mu.Unlock()
			if reads != tc.accountReads || (tc.nativeProvider == "openai" && cwd != started.Workspace) {
				t.Fatalf("connection read had cwd %q and %d account reads", cwd, reads)
			}

			reloaded := NewSession(s.opts)
			defer reloaded.cancelLife()
			if reloaded.loadErr != nil {
				t.Fatal(reloaded.loadErr)
			}
			record := reloaded.binding.Tasks[started.ID]
			check(reloaded.taskView(record))
			// Old records retain the native receipt without inheriting today's account.
			record.View.ModelSelector, record.View.ModelEndpointOverride = "", false
			legacy := reloaded.taskView(record)
			if legacy.ModelSelector != "" || legacy.ModelProvider != tc.nativeProvider {
				t.Fatalf("legacy projection invented a connection: %+v", legacy)
			}
			if tc.selector == "" {
				return
			}
			finishTask(s, f, started.ID, "completed")
			if _, err := m.ReadTask(t.Context(), started.ID); err != nil {
				t.Fatal(err)
			}
			if _, err := m.SendTask(t.Context(), api.TaskMessage{ID: started.ID, RequestID: "connection-followup", Prompt: "Continue synthetic work"}); err != nil {
				t.Fatal(err)
			}
			continued, err := s.ObserveWork(t.Context(), started.ID)
			if err != nil {
				t.Fatal(err)
			}
			check(continued.State.Task)
			f.mu.Lock()
			resumedProvider, reads := d.resumed["modelProvider"], d.accountReads
			f.mu.Unlock()
			if resumedProvider != tc.nativeProvider || reads != tc.accountReads {
				t.Fatalf("continuation used provider %v and took %d account reads", resumedProvider, reads)
			}
		})
	}
}

func TestClearedWorkOverrideResolvesEffectiveDefaults(t *testing.T) {
	for _, configModel := range []string{"", "workspace-astra"} {
		t.Run("workspace="+configModel, func(t *testing.T) {
			s, f, d, _ := taskPair(t)
			s.mu.Lock()
			s.opts.WorkExecution = api.WorkExecutionSettings{Model: "old-worker"}
			s.opts.Execution.Model = "bot-luna"
			s.mu.Unlock()
			f.mu.Lock()
			d.config = map[string]any{"config": map[string]any{"model": configModel}}
			f.mu.Unlock()
			sendSynthetic(t, s, "cleared-override-parent")
			workspace, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			work := api.WorkStart{
				TaskStart: api.TaskStart{RequestID: "cleared-override-request", Title: "Fixture", Prompt: "Synthetic work", Workspace: workspace},
				ID:        "task-1234567890abcdef1234567890abcdef", Workspace: workspace, Instructions: botpolicy.WorkerInstructions,
				ExecutionOverride: &api.WorkExecutionSettings{},
			}
			v, err := s.StartWork(t.Context(), work)
			f.mu.Lock()
			native := d.threadParams["model"]
			f.mu.Unlock()
			want := configModel
			if want == "" {
				want = "bot-luna"
			}
			s.mu.Lock()
			var execution *api.WorkExecutionSettings
			if bound := s.binding.Tasks[v.ID]; bound != nil {
				execution = bound.Execution
			}
			s.mu.Unlock()
			if err != nil || v.Outcome != "accepted" || execution == nil || execution.Model != want || native != want {
				t.Fatalf("cleared override: request model=%v bound=%+v outcome=%s err=%v, want %q", native, execution, v.Outcome, err, want)
			}
		})
	}
}
