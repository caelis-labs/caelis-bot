package acp

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	wire "github.com/caelis-labs/acp-go-sdk"
	v2 "github.com/caelis-labs/acp-go-sdk/experimental/v2"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

type draftFixture struct {
	v2.Agent  // This fixture does not advertise authentication.
	peer      *v2.AgentSideConnection
	ready     chan struct{}
	cancelled chan struct{}
}

func runDraftFixture() {
	a := &draftFixture{ready: make(chan struct{}), cancelled: make(chan struct{}, 1)}
	c, err := v2.NegotiateAgentStdio(context.Background(), &fixtureAgent{}, a, draftFixtureOutput{}, os.Stdin, wire.ConnectionOptions{})
	if err != nil || c.V2 == nil {
		os.Exit(1)
	}
	a.peer = c.V2
	close(a.ready)
	_ = c.V2.Wait(context.Background())
}

// Publish the marker only after the fixture has transmitted its reverse RPC.
type draftFixtureOutput struct{}

func (draftFixtureOutput) Write(frame []byte) (int, error) {
	n, err := os.Stdout.Write(frame)
	if err == nil {
		var envelope struct{ Method string }
		if json.Unmarshal(frame, &envelope) == nil && envelope.Method == v2.ClientMethodSessionRequestPermission {
			if _, statErr := os.Stat("resume.permission"); statErr == nil {
				err = os.WriteFile("resume.permission.sent", nil, 0600)
			}
		}
	}
	return n, err
}

func (a *draftFixture) Initialize(context.Context, v2.InitializeRequest) (v2.InitializeResponse, error) {
	title := " "
	return v2.InitializeResponse{
		ProtocolVersion: v2.ProtocolVersionNumber, Info: v2.Implementation{Name: "fixture-agent-v2", Title: &title, Version: "1"},
		Capabilities: v2.AgentCapabilities{Session: &v2.SessionCapabilities{Prompt: &v2.PromptCapabilities{Image: &v2.PromptImageCapabilities{}}}},
	}, nil
}

func (a *draftFixture) NewSession(context.Context, v2.NewSessionRequest) (v2.NewSessionResponse, error) {
	category := v2.SessionConfigOptionCategory("model")
	models := v2.SessionConfigSelectOptionsUngrouped{{Value: "draft-model", Name: "Draft Catalog Model"}}
	return v2.NewSessionResponse{
		SessionId: v2.SessionId(rand.Text()),
		ConfigOptions: []v2.SessionConfigOption{{Select: &v2.SessionConfigOptionSelect{
			Type: "select", ConfigId: "model", Category: &category, Name: "Model", CurrentValue: "draft-model",
			Options: v2.SessionConfigSelectOptions{Ungrouped: &models},
		}}},
	}, nil
}

func (a *draftFixture) ResumeSession(_ context.Context, in v2.ResumeSessionRequest) (v2.ResumeSessionResponse, error) {
	if in.ReplayFrom != nil {
		return v2.ResumeSessionResponse{}, wire.NewInvalidParams(nil)
	}
	if _, err := os.Stat(filepath.Join(string(in.Cwd), "resume.expected")); err == nil {
		marker := filepath.Join(string(in.Cwd), "resumed")
		if err := publishReceiptMarker(marker, []byte(in.SessionId)); err != nil {
			return v2.ResumeSessionResponse{}, err
		}
		if _, err := os.Stat("resume.permission"); err == nil {
			go a.requestResumedPermission(in.SessionId)
		} else if _, err := os.Stat("resume.without-state"); errors.Is(err, os.ErrNotExist) {
			if err := a.sendBridgeState(in.SessionId, "running"); err != nil {
				return v2.ResumeSessionResponse{}, err
			}
		}
	}
	return v2.ResumeSessionResponse{}, nil
}

func (a *draftFixture) rpc() *v2.AgentSideConnection {
	<-a.ready
	return a.peer
}

func (a *draftFixture) Prompt(ctx context.Context, in v2.PromptRequest) (v2.PromptResponse, error) {
	inputID := v2.MessageId(rand.Text())
	var text string
	var image *v2.ContentBlockImage
	for _, block := range in.Prompt {
		if block.Text != nil {
			text += block.Text.Text
		}
		if block.Image != nil {
			image = block.Image
		}
	}
	if strings.HasSuffix(text, "fixture-resident-input memory-refuse") {
		return v2.PromptResponse{}, wire.NewInvalidParams(nil)
	}
	if strings.HasSuffix(text, "fixture-resident-input memory-disconnect") {
		os.Exit(0)
	}
	if _, name, ok := strings.Cut(text, "worker-bridge:"); ok {
		return a.bridgePrompt(ctx, in, name)
	}
	update := func(u v2.SessionUpdate) error {
		return a.rpc().SessionUpdate(context.Background(), v2.UpdateSessionNotification{SessionId: in.SessionId, Update: u})
	}
	echo := func(id v2.MessageId) error {
		return update(v2.SessionUpdate{UserMessage: &v2.SessionUpdateUserMessage{SessionUpdate: "user_message", MessageId: id}})
	}
	idle := func(value v2.IdleStateUpdate) error {
		state := v2.StateUpdate{Idle: &v2.StateUpdateIdle{State: "idle", IdleStateUpdate: value}}
		return update(v2.SessionUpdate{StateUpdate: &v2.SessionStateUpdate{SessionUpdate: "state_update", StateUpdate: state}})
	}
	output := func(block v2.ContentBlock) error {
		return update(v2.SessionUpdate{AgentMessageChunk: &v2.SessionUpdateAgentMessageChunk{SessionUpdate: "agent_message_chunk", MessageId: "answer", Content: block}})
	}
	end := v2.IdleStateUpdate{EndTurn: &v2.IdleStateUpdateEndTurn{StopReason: "end_turn"}}
	if text == "early-completion" {
		if err := errors.Join(a.sendBridgeState(in.SessionId, "running"), echo(inputID), output(v2.ContentBlock{Text: &v2.ContentBlockText{Type: "text", Text: "before ACK"}}), idle(end)); err != nil {
			return v2.PromptResponse{}, err
		}
		return v2.PromptResponse{MessageId: inputID}, nil
	}
	written := make(chan bool, 1)
	if err := wire.OnResponseWrite(ctx, func() {}, func(ok bool) { written <- ok }); err != nil {
		return v2.PromptResponse{}, err
	}
	go func() {
		if !<-written {
			return
		}
		if text == "held" {
			// A foreign echo and idle arrive after our ACK. They cannot
			// terminate our foreground Activity.
			_ = echo("foreign")
			_ = output(v2.ContentBlock{Text: &v2.ContentBlockText{Type: "text", Text: "foreign output"}})
			_ = idle(end)
		}
		_ = a.sendBridgeState(in.SessionId, "running")
		_ = echo(inputID)
		if text == "custom-stop" || text == "unspecified-stop" {
			raw := `{"state":"idle","stopReason":"_custom_completion"}`
			if text == "unspecified-stop" {
				raw = `{"state":"idle"}`
			}
			var stopped v2.IdleStateUpdate
			if err := stopped.UnmarshalJSON([]byte(raw)); err == nil {
				_ = idle(stopped)
			}
			return
		}
		if (text == "requires-input" || text == "persistent-input" || text == "tool-call-edit") && !a.reverseRequests(in.SessionId, text) {
			_ = idle(v2.IdleStateUpdate{Refusal: &v2.IdleStateUpdateRefusal{StopReason: "refusal"}})
			return
		}
		if image != nil {
			_ = output(v2.ContentBlock{Image: image})
		}
		if text == "held" {
			<-a.cancelled
			_ = idle(v2.IdleStateUpdate{Cancelled: &v2.IdleStateUpdateCancelled{StopReason: "cancelled"}})
			return
		}
		reply := "new reply"
		if strings.Contains(text, "fixture-resident-input") {
			reply = text
		}
		_ = output(v2.ContentBlock{Text: &v2.ContentBlockText{Type: "text", Text: reply}})
		_ = idle(end)
	}()
	return v2.PromptResponse{MessageId: inputID}, nil
}

func (a *draftFixture) reverseRequests(session v2.SessionId, mode string) bool {
	ctx := context.Background()
	if mode == "tool-call-edit" {
		kind := v2.ToolKindEdit
		title := "Edit README.md"
		description := "Update the fixture README"
		request := v2.RequestPermissionRequest{
			SessionId: session, Title: title, Description: &description,
			Subject: &v2.RequestPermissionSubject{ToolCall: &v2.RequestPermissionSubjectToolCall{
				Type: "tool_call",
				ToolCall: v2.ToolCallUpdate{
					ToolCallId: "edit-1", Kind: &kind, Title: &title,
					Locations: []v2.ToolCallLocation{{Path: "/fixture/README.md"}},
					RawInput:  map[string]any{"path": "/fixture/README.md", "newText": "updated"},
				},
			}},
			Options: []v2.PermissionOption{{OptionId: "original-once", Name: "Allow once", Kind: "allow_once"}, {OptionId: "original-deny", Name: "Reject", Kind: "reject_once"}},
		}
		permission, err := a.rpc().RequestPermission(ctx, request)
		return err == nil && permission.Outcome.Selected != nil && permission.Outcome.Selected.OptionId == "original-deny"
	}
	persistent := mode == "persistent-input"
	request := v2.RequestPermissionRequest{
		SessionId: session, Title: "Allow the original fixture operation?",
		Subject: &v2.RequestPermissionSubject{Command: &v2.RequestPermissionSubjectCommand{Type: "command", Command: "printf fixture", Cwd: "/fixture"}},
		Options: []v2.PermissionOption{{OptionId: "original-once", Name: "Allow once", Kind: "allow_once"}, {OptionId: "original-deny", Name: "Reject", Kind: "reject_once"}},
	}
	if persistent {
		request.Options = append([]v2.PermissionOption{{OptionId: "remember", Name: "Allow this workspace", Kind: "allow_always"}}, request.Options...)
	}
	permission, err := a.rpc().RequestPermission(ctx, request)
	if persistent {
		return err == nil && permission.Outcome.Selected != nil && permission.Outcome.Selected.OptionId == "original-deny"
	}
	if err != nil || permission.Outcome.Selected == nil || permission.Outcome.Selected.OptionId != "original-once" {
		return false
	}
	form, err := a.rpc().CreateElicitation(ctx, v2.CreateElicitationRequest{Form: &v2.CreateElicitationForm{
		Mode: "form", SessionId: &session, Message: "Choose an original fixture value",
		RequestedSchema: v2.ElicitationSchema{Type: "object", Properties: map[string]any{"answer": map[string]any{"type": "string", "enum": []string{"one", "two"}}}, Required: []string{"answer"}},
	}})
	return err == nil && form.Accept != nil && form.Accept.Content["answer"] == "two"
}

func (a *draftFixture) Cancel(context.Context, v2.CancelSessionNotification) error {
	a.cancelled <- struct{}{}
	return nil
}

func TestACPDraftInsertionWaitsForMatchingTerminalAndRetainsImages(t *testing.T) {
	options := fixtureOptions(t, "")
	options.Agent.Args = []string{"--acp-draft-fixture"}
	e := fixtureEngine(t, options, false)
	if err := e.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !e.resident.connection.usingV2() {
		t.Fatal("fixture selected stable protocol")
	}
	image := filepath.Join(options.Notebook, "image.png")
	data, err := base64.StdEncoding.DecodeString(pngFixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(image, data, 0600); err != nil {
		t.Fatal(err)
	}
	submit := func(id, text string, files ...api.InputFile) {
		t.Helper()
		if r, err := e.Submit(t.Context(), api.Submission{ID: id, Text: text}, files); err != nil || r.Outcome == "rejected" {
			t.Fatalf("submit: %+v %v", r, err)
		}
	}
	submit("prompt-held", "held", api.InputFile{Name: "image.png", Path: image})
	view := waitFor(t, e, func(v api.Snapshot) bool {
		return slices.ContainsFunc(v.Items, func(i api.Item) bool { return len(i.Artifacts) == 1 })
	})
	if view.LastReceipt.Outcome != "accepted" || view.Phase != "working" || view.CanSend || view.CanSteer {
		t.Fatalf("insertion claimed completion: %+v", view)
	}
	if slices.ContainsFunc(view.Items, func(i api.Item) bool { return i.Text == "foreign output" }) {
		t.Fatal("projected unowned output")
	}
	if err := e.Interrupt(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, e, func(v api.Snapshot) bool { return v.Phase == "interrupted" })
	submit("prompt-early", "early-completion")
	view = waitFor(t, e, func(v api.Snapshot) bool { return v.Phase == "completed" })
	if !slices.ContainsFunc(view.Items, func(i api.Item) bool { return i.Text == "before ACK" }) {
		t.Fatal("terminal before insertion response was lost")
	}
	owner := view.RuntimeOwner
	if err := e.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	reopened := fixtureEngine(t, options, false)
	if err := reopened.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	view = reopened.Snapshot()
	if view.RuntimeOwner != owner || !slices.ContainsFunc(view.Items, func(i api.Item) bool { return len(i.Links) > 0 && i.Links[0].Source != nil }) {
		t.Fatal("reopen changed the native owner or lost the media handle")
	}
}

func TestACPDraftWorkerReturnsOriginalImageFileWithoutTerminal(t *testing.T) {
	options := fixtureOptions(t, "")
	options.Agent.Args = []string{"--acp-draft-fixture"}
	e := fixtureEngine(t, options, true)
	image := blueImage(t, options.Directory)
	work := api.WorkStart{ID: "image-worker", Workspace: filepath.Join(options.Directory, "Worker"),
		TaskStart: api.TaskStart{RequestID: "image-request", Title: "Image fixture", Prompt: "echo image", Files: []api.InputFile{image}}}
	if _, err := e.StartWork(t.Context(), work); err != nil {
		t.Fatal(err)
	}
	waitFor(t, e, func(api.Snapshot) bool {
		task, _ := e.ReadWork(t.Context(), work.ID)
		return task.Status == "completed"
	})
	checkTitle := func(engine *Engine) {
		t.Helper()
		obs, err := engine.ObserveWork(t.Context(), work.ID)
		task := obs.State.Task
		if err != nil || obs.Owner.Runtime != Antigravity || task.RuntimeName != "fixture-agent-v2" || task.Execution == nil || task.Execution.Model != "draft-model" || task.ModelName != "Draft Catalog Model" {
			t.Fatalf("v2 Worker lost its negotiated Agent or model: %+v, %v", task, err)
		}
	}
	checkTitle(e)
	caps, err := e.WorkCapabilities(t.Context(), work.ID)
	if err != nil || !caps.Interactions || !caps.Files {
		t.Fatalf("worker capability = %+v %v", caps, err)
	}
	if _, err := e.WorkTerminal(t.Context(), work.ID); err == nil {
		t.Fatal("ACP worker offered a terminal")
	}
	history, err := e.ReadWorkConversation(t.Context(), work.ID)
	if err != nil || len(history) != 2 || len(history[1].Artifacts) != 1 {
		t.Fatalf("worker media history = %+v %v", history, err)
	}
	id := history[1].Artifacts[0].ID
	got, err := e.ReadWorkFile(t.Context(), work.ID, id)
	if err != nil || got.MediaType != "image/png" {
		t.Fatalf("worker image: type %q %v", got.MediaType, err)
	}
	want, err := os.ReadFile(image.Path)
	if err != nil || !slices.Equal(got.Data, want) {
		t.Fatal("Worker did not retain the original image bytes", err)
	}
	if _, err := e.ReadWorkFile(t.Context(), "different-worker", id); err == nil {
		t.Fatal("file handle acquired a new Worker owner")
	}
	if err := e.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	checkTitle(fixtureEngine(t, options, true))
}

func TestDraftPersistentOfferKeepsCommandAndOriginalOrderOnUserCard(t *testing.T) {
	options := fixtureOptions(t, "")
	options.Agent.Args = []string{"--acp-draft-fixture"}
	e := fixtureEngine(t, options, true)
	work := api.WorkStart{ID: "draft-options", Workspace: t.TempDir(),
		TaskStart: api.TaskStart{RequestID: "original", Prompt: "persistent-input"}}
	if _, err := e.StartWork(t.Context(), work); err != nil {
		t.Fatal(err)
	}
	card := waitFor(t, e, func(s api.Snapshot) bool { return len(s.Approvals) == 1 }).Approvals[0]
	if card.Command == nil || card.Command.Line != "printf fixture" || card.Command.Directory != "/fixture" || card.Command.BypassSandbox != nil ||
		card.Details == "" || card.GuardianEligible() || card.WorkerRestriction() != "extended_scope" {
		t.Fatalf("command lost or permission widened: %+v", card)
	}
	if len(card.Choices) != 3 || card.Choices[0].ID != "remember" || card.Choices[0].Label != "Allow this workspace" ||
		card.Choices[1].ID != "original-once" || card.Choices[2].ID != "original-deny" {
		t.Fatalf("original ACP offer changed: %+v", card.Choices)
	}
	decision := api.Decision{ID: card.ID, Choice: card.Choices[2].ID}
	if err := e.DecideWork(t.Context(), api.WorkDecision{TaskID: work.ID, RequestID: api.WorkDecisionRequestID(work.ID, decision), Decision: decision}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, e, func(api.Snapshot) bool {
		final, _ := e.ReadWork(t.Context(), work.ID)
		return final.Status == "completed"
	})
}

func TestDraftToolCallPermissionPreservesOriginalPayloadAndOptions(t *testing.T) {
	options := fixtureOptions(t, "")
	options.Agent.Args = []string{"--acp-draft-fixture"}
	e := fixtureEngine(t, options, true)
	work := api.WorkStart{ID: "draft-edit", Workspace: t.TempDir(),
		TaskStart: api.TaskStart{RequestID: "original-edit", Prompt: "tool-call-edit"}}
	if _, err := e.StartWork(t.Context(), work); err != nil {
		t.Fatal(err)
	}
	card := waitFor(t, e, func(s api.Snapshot) bool { return len(s.Approvals) == 1 }).Approvals[0]
	if !card.GuardianEligible() || card.WorkerRestriction() != "" || card.Action != "permission" ||
		card.ChannelDisclosure != nil || card.Title != "Edit README.md" || card.Description != "Update the fixture README" ||
		!strings.Contains(card.Details, "README.md") || !strings.Contains(card.Details, "updated") {
		t.Fatalf("draft tool-call permission lost original payload or was rewritten: %+v", card)
	}
	if len(card.Choices) != 2 || card.Choices[0].ID != "original-once" || card.Choices[1].ID != "original-deny" {
		t.Fatalf("draft choices changed: %+v", card.Choices)
	}
	decision := api.Decision{ID: card.ID, Choice: "original-deny"}
	if err := e.DecideWork(t.Context(), api.WorkDecision{TaskID: work.ID, RequestID: api.WorkDecisionRequestID(work.ID, decision), Decision: decision}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, e, func(api.Snapshot) bool {
		final, _ := e.ReadWork(t.Context(), work.ID)
		return final.Status == "completed"
	})
}
