package acp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	wire "github.com/caelis-labs/acp-go-sdk"
	v2 "github.com/caelis-labs/acp-go-sdk/experimental/v2"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/protocoljson"
)

type draftClient struct{ connection *connection }

func (c *connection) openDraftSession(ctx context.Context, cwd, id string, servers []wire.McpServer, system *wire.SystemPrompt, beforeCreate func() error) error {
	var mcp []v2.McpServer
	for _, server := range servers {
		switch {
		case server.Stdio != nil:
			stdio := server.Stdio
			mcp = append(mcp, v2.McpServer{Stdio: &v2.McpServerStdioInline{
				Type: "stdio", Name: stdio.Name, Command: v2.AbsolutePath(stdio.Command), Args: stdio.Args,
			}})
		case server.Http != nil:
			mcp = append(mcp, v2.McpServer{Http: &v2.McpServerHttpInline{
				Type: "http", Name: server.Http.Name, Url: server.Http.Url,
			}})
		}
	}
	prompt, err := convertProtocol[*v2.SystemPrompt](system)
	if err != nil {
		return err
	}
	var options []v2.SessionConfigOption
	if id == "" {
		if beforeCreate != nil {
			if err := beforeCreate(); err != nil {
				return err
			}
		}
		result, err := c.draft.NewSession(ctx, v2.NewSessionRequest{Cwd: v2.AbsolutePath(cwd), McpServers: mcp, SystemPrompt: prompt})
		if err != nil {
			return err
		}
		if result.SessionId == "" {
			return errors.New("ACP agent omitted the session ID")
		}
		c.engine.mu.Lock()
		c.id = wire.SessionId(result.SessionId)
		c.engine.mu.Unlock()
		options = result.ConfigOptions
	} else {
		// Bot already owns the display transcript. Resume the native context
		// without requesting replay of the Agent's history.
		result, err := c.draft.ResumeSession(ctx, v2.ResumeSessionRequest{SessionId: v2.SessionId(id), Cwd: v2.AbsolutePath(cwd), McpServers: mcp, SystemPrompt: prompt})
		if err != nil {
			return sessionLoadError(err)
		}
		options = result.ConfigOptions
	}
	c.config, err = draftConfigOptions(options)
	return err
}

func draftConfigOptions(options []v2.SessionConfigOption) ([]wire.SessionConfigOption, error) {
	var out []wire.SessionConfigOption
	for _, option := range options {
		if option.Select == nil {
			continue
		}
		selectOption := option.Select
		values, err := convertProtocol[wire.SessionConfigSelectOptions](selectOption.Options)
		if err != nil {
			return nil, err
		}
		var category *wire.SessionConfigOptionCategory
		if selectOption.Category != nil {
			v := wire.SessionConfigOptionCategory(*selectOption.Category)
			category = &v
		}
		out = append(out, wire.SessionConfigOption{Select: &wire.SessionConfigOptionSelect{
			Type: selectOption.Type, Id: wire.SessionConfigId(selectOption.ConfigId), Category: category,
			Name: selectOption.Name, Description: selectOption.Description,
			CurrentValue: wire.SessionConfigValueId(selectOption.CurrentValue), Options: values,
		}})
	}
	return out, nil
}

type dispatchedPrompt interface {
	Dispatch(context.Context, wire.DispatchOptions) error
	Abandon() wire.RequestSubmissionState
}

type promptRequest struct {
	dispatchedPrompt
	stable *wire.PreparedRequest[wire.PromptResponse]
	draft  *wire.PreparedRequest[v2.PromptResponse]
}

func (c *connection) preparePrompt(id string, blocks []wire.ContentBlock) (promptRequest, error) {
	if !c.usingV2() {
		req, err := wire.PrepareRequest[wire.PromptResponse](c.rpc, wire.AgentMethodSessionPrompt, wire.PromptRequest{SessionId: c.id, Prompt: blocks})
		return promptRequest{dispatchedPrompt: req, stable: req}, err
	}
	content, err := convertProtocol[[]v2.ContentBlock](blocks)
	if err != nil {
		return promptRequest{}, err
	}
	in := v2.PromptRequest{SessionId: v2.SessionId(c.id), Prompt: content}
	if c.worker {
		in.IdempotencyKey = new(v2.IdempotencyKey(id))
	}
	req, err := c.draft.PreparePrompt(in)
	if err != nil {
		return promptRequest{}, err
	}
	if err := req.ObserveResponse(func(_ context.Context, reply wire.RPCResponse) error {
		if c.worker {
			return c.observeDraftWorkerResponse(id, reply)
		}
		return c.observeInsertion(id, reply)
	}); err != nil {
		req.Abandon()
		return promptRequest{}, err
	}
	return promptRequest{dispatchedPrompt: req, draft: req}, nil
}

func (c *connection) observeInsertion(id string, reply wire.RPCResponse) error {
	if reply.Error != nil {
		return nil
	}
	var result v2.PromptResponse
	if err := json.Unmarshal(reply.Result, &result); err != nil {
		return err
	}
	if result.MessageId == "" {
		return errors.New("ACP prompt response omitted the inserted message ID")
	}
	e, s := c.engine, c.session
	defer e.consumeSeed(s, c.tools)
	e.mu.Lock()
	defer e.mu.Unlock()
	t := s.active
	if t == nil || t.request != id || s.connection != c {
		return nil
	}
	t.inserted = result.MessageId
	if err := e.confirm(s, t); err != nil {
		return err
	}
	if t.echo == t.inserted {
		for _, event := range t.beforeInsertion {
			c.projectDraftContent(s, t, event)
		}
		if t.terminal != "" {
			close(t.draftDone)
		}
	} else {
		t.terminal = ""
	}
	t.beforeInsertion = nil
	e.signal()
	return nil
}

func (r promptRequest) wait(ctx context.Context, c *connection, t *turn) (wire.StopReason, error) {
	if r.stable != nil {
		result, err := r.stable.Wait(ctx)
		if err != nil {
			select {
			case <-c.rpc.Done():
				// Drain final updates before settlement. Only a fresh
				// resident session can infer acceptance from activity.
				_ = c.rpc.Wait(ctx)
			default:
			}
		}
		return result.StopReason, err
	}
	if _, err := r.draft.Wait(ctx); err != nil {
		return "", err
	}
	// Connection.Wait drains the SDK's ordered notification worker. A final
	// idle already read from the stream can settle even when the peer exits.
	select {
	case <-t.draftDone:
	case <-ctx.Done():
	case <-c.rpc.Done():
		_ = c.rpc.Wait(context.WithoutCancel(ctx))
	}
	c.engine.mu.Lock()
	reason := t.terminal
	c.engine.mu.Unlock()
	if reason != "" {
		return reason, nil
	}
	return "", wire.ErrConnectionClosed
}

type draftContent struct {
	id            string
	kind          string
	blocks        []v2.ContentBlock
	replace       bool
	tool          *v2.SessionToolCallUpdate
	chunk         *v2.ToolCallContent
	terminal      *v2.SessionTerminalUpdate
	terminalChunk *v2.SessionUpdateTerminalOutputChunk
}

func (d draftClient) SessionUpdate(_ context.Context, in v2.UpdateSessionNotification) error {
	c := d.connection
	e, s := c.engine, c.session
	e.mu.Lock()
	defer e.mu.Unlock()
	if in.SessionId != v2.SessionId(c.id) {
		return nil
	}
	u := in.Update
	if state := u.StateUpdate; state != nil {
		c.draftSnapshot = &state.StateUpdate
		if idle := state.StateUpdate.Idle; idle != nil {
			wasBusy := c.draftState == "busy" || c.draftState == "idle_background"
			c.draftState = "idle"
			if _, background := draftIdle(idle.IdleStateUpdate); background {
				c.draftState = "idle_background"
			} else if wasBusy && s != nil && s.connection == c && s.Task.ID != "" && s.active == nil {
				go e.trimAfterWorkerTurn()
			}
		} else {
			c.draftState = "busy"
		}
	}
	if s == nil || s.connection != c {
		return nil
	}
	if u.ConfigOptionUpdate != nil {
		options, err := draftConfigOptions(u.ConfigOptionUpdate.ConfigOptions)
		if err != nil {
			return err
		}
		c.configMu.Lock()
		c.config = options
		c.configMu.Unlock()
	}
	t := s.active
	var late draftContent
	switch {
	case u.ToolCallUpdate != nil:
		late.id, late.tool = string(u.ToolCallUpdate.ToolCallId), u.ToolCallUpdate
		late.replace = u.ToolCallUpdate.ContentState() != v2.NullableFieldAbsent
	case u.ToolCallContentChunk != nil:
		late.id, late.chunk = string(u.ToolCallContentChunk.ToolCallId), &u.ToolCallContentChunk.Content
	}
	if original := lateWorkerToolTurn(s, t, late.id); original != nil {
		c.projectDraftWorkerTool(s, original, late)
		e.signal()
		return s.save()
	}
	if s.Task.ID != "" {
		return c.projectDraftWorkerUpdate(s, u)
	}
	if t != nil && (t.terminal == "" || t.inserted == "") {
		switch {
		case u.UserMessage != nil:
			t.observeEcho(u.UserMessage.MessageId)
		case u.UserMessageChunk != nil:
			t.observeEcho(u.UserMessageChunk.MessageId)
		case u.AgentMessage != nil && u.AgentMessage.ContentState() != v2.NullableFieldAbsent:
			c.observeDraftContent(s, t, draftContent{id: string(u.AgentMessage.MessageId), kind: "assistant", blocks: u.AgentMessage.Content, replace: true})
		case u.AgentMessageChunk != nil:
			c.observeDraftContent(s, t, draftContent{id: string(u.AgentMessageChunk.MessageId), kind: "assistant", blocks: []v2.ContentBlock{u.AgentMessageChunk.Content}})
		case u.ToolCallUpdate != nil:
			call := u.ToolCallUpdate
			c.observeDraftContent(s, t, draftContent{id: string(call.ToolCallId), kind: "tool", blocks: draftToolMedia(call.Content), replace: call.ContentState() != v2.NullableFieldAbsent, tool: call})
		case u.ToolCallContentChunk != nil:
			c.observeDraftContent(s, t, draftContent{id: string(u.ToolCallContentChunk.ToolCallId), kind: "tool", blocks: draftToolMedia([]v2.ToolCallContent{u.ToolCallContentChunk.Content}), chunk: &u.ToolCallContentChunk.Content})
		case u.TerminalUpdate != nil && s.Task.ID != "":
			c.observeDraftContent(s, t, draftContent{terminal: u.TerminalUpdate})
		case u.TerminalOutputChunk != nil && s.Task.ID != "":
			c.observeDraftContent(s, t, draftContent{terminalChunk: u.TerminalOutputChunk})
		case u.StateUpdate != nil && u.StateUpdate.StateUpdate.Idle != nil && t.echo != "" && (t.inserted == "" || t.inserted == t.echo):
			if t.terminal == "" {
				t.terminal, _ = draftIdle(u.StateUpdate.StateUpdate.Idle.IdleStateUpdate)
				if t.inserted != "" {
					close(t.draftDone)
				}
			}
		}
	}
	e.signal()
	return nil
}

func (t *turn) observeEcho(id v2.MessageId) {
	if id == "" || t.echo == id {
		return
	}
	// An idle observed before the response only belongs to its echoed input.
	if t.inserted == "" {
		t.terminal = ""
		t.beforeInsertion = nil
		t.unconfirmedBytes = 0
	}
	t.echo = id
}

func (c *connection) observeDraftContent(s *session, t *turn, content draftContent) {
	switch {
	case t.echo == "":
	case t.inserted == "":
		// A slow ACK can follow the entire turn. Bound the tentative projection.
		size := 0
		for _, block := range content.blocks {
			raw, err := json.Marshal(block)
			if err != nil {
				return
			}
			size += len(raw)
		}
		for _, payload := range []any{content.tool, content.chunk, content.terminal, content.terminalChunk} {
			raw, err := json.Marshal(payload)
			if err != nil {
				return
			}
			size += len(raw)
		}
		if len(t.beforeInsertion) < 128 && t.unconfirmedBytes+size <= 32<<20 {
			t.beforeInsertion = append(t.beforeInsertion, content)
			t.unconfirmedBytes += size
		}
	case t.inserted == t.echo:
		c.projectDraftContent(s, t, content)
	}
}

func (c *connection) projectDraftContent(s *session, t *turn, content draftContent) {
	if content.terminal != nil || content.terminalChunk != nil {
		projectDraftTerminal(s, t, content.terminal, content.terminalChunk)
		return
	}
	itemID := t.id + "/" + content.kind + "/" + content.id
	if content.kind == "tool" && s.Task.ID != "" {
		if content.replace {
			for i := len(s.Items) - 1; i >= 0 && s.Items[i].TurnKey == t.id; i-- {
				if s.Items[i].ID == itemID {
					s.Items[i].Artifacts = nil
					break
				}
			}
		}
		c.projectDraftWorkerTool(s, t, content)
		content.replace = false
	}
	for _, block := range content.blocks {
		v, err := convertProtocol[wire.ContentBlock](block)
		if err == nil {
			c.engine.appendContent(s, t, itemID, content.kind, v, content.replace)
			content.replace = false
		}
	}
	if content.replace {
		c.engine.replaceContent(s, itemID)
	}
}

func (c *connection) projectDraftWorkerTool(s *session, t *turn, content draftContent) {
	switch {
	case content.tool != nil:
		call := content.tool
		title := call.Title
		if call.TitleState() == v2.NullableFieldNull {
			empty := ""
			title = &empty
		}
		kind, status := draftToolString(call.Kind, call.KindState(), "other"), draftToolString(call.Status, call.StatusState(), "pending")
		if call.Locations != nil || call.LocationsState() == v2.NullableFieldNull {
			path := ""
			if len(call.Locations) == 1 {
				path = string(call.Locations[0].Path)
			}
			s.workerLocation(t.id+"/tool/"+content.id, path)
		}
		c.engine.workerTool(s, t, content.id, title, kind, status, draftWorkerContent(call.Content), content.replace, false)
	case content.chunk != nil:
		c.engine.workerTool(s, t, content.id, nil, nil, nil, draftWorkerContent([]v2.ToolCallContent{*content.chunk}), false, true)
	}
}

func draftToolString[T ~string](value *T, state v2.NullableFieldState, reset string) *string {
	if value != nil {
		result := string(*value)
		return &result
	}
	if state == v2.NullableFieldNull {
		return &reset
	}
	return nil
}

func draftWorkerContent(content []v2.ToolCallContent) api.WorkerTool {
	var blocks []wire.ToolCallContent
	var diffs []api.WorkerDiff
	for _, block := range content {
		if block.Content != nil && block.Content.Content.Text != nil {
			if converted, err := convertProtocol[wire.ToolCallContent](block); err == nil {
				blocks = append(blocks, converted)
			}
		}
		if diff := block.Diff; diff != nil {
			for i, change := range diff.Changes {
				if len(diffs) >= 4 {
					break
				}
				row := api.WorkerDiff{Path: api.BoundWorkerText(draftDiffPath(change), 1024)}
				if i == 0 && diff.Patch != nil {
					row.Patch = api.BoundWorkerText(diff.Patch.Text, 12<<10)
				}
				diffs = append(diffs, row)
			}
		}
	}
	data := workerToolContent(blocks)
	data.Diffs = diffs
	return data
}

func draftDiffPath(change v2.DiffChange) string {
	switch {
	case change.Add != nil:
		return string(change.Add.Path)
	case change.Delete != nil:
		return string(change.Delete.Path)
	case change.Modify != nil:
		return string(change.Modify.Path)
	case change.Move != nil:
		return string(change.Move.Path)
	case change.Copy != nil:
		return string(change.Copy.Path)
	default:
		return ""
	}
}

func draftToolMedia(content []v2.ToolCallContent) []v2.ContentBlock {
	var blocks []v2.ContentBlock
	for _, block := range content {
		if block.Content != nil && block.Content.Content.Text == nil {
			blocks = append(blocks, block.Content.Content)
		}
	}
	return blocks
}

// ACP permits idle with an omitted or implementation-specific stop reason.
const unknownStopReason wire.StopReason = "unknown_stop_reason"

func draftIdle(idle v2.IdleStateUpdate) (wire.StopReason, bool) {
	switch {
	case idle.EndTurn != nil:
		return wire.StopReasonEndTurn, len(idle.EndTurn.Background) != 0
	case idle.Cancelled != nil:
		return wire.StopReasonCancelled, len(idle.Cancelled.Background) != 0
	case idle.MaxTokens != nil:
		return wire.StopReasonMaxTokens, len(idle.MaxTokens.Background) != 0
	case idle.MaxTurnRequests != nil:
		return wire.StopReasonMaxTurnRequests, len(idle.MaxTurnRequests.Background) != 0
	case idle.Refusal != nil:
		return wire.StopReasonRefusal, len(idle.Refusal.Background) != 0
	case idle.Error != nil:
		return "error", len(idle.Error.Background) != 0
	case idle.Other != nil:
		var extension struct {
			Background []json.RawMessage `json:"background"`
		}
		err := json.Unmarshal(*idle.Other, &extension)
		return unknownStopReason, err != nil || len(extension.Background) != 0
	default:
		return unknownStopReason, idle.None != nil && len(idle.None.Background) != 0
	}
}

func (d draftClient) RequestPermission(ctx context.Context, in v2.RequestPermissionRequest) (v2.RequestPermissionResponse, error) {
	card := api.Approval{Title: in.Title, Action: "permission"}
	if in.Description != nil {
		card.Description = *in.Description
	}
	raw, _ := wire.InboundParamsFromContext(ctx)
	fields := protocoljson.Object(raw, "sessionId", "title", "options", "description", "subject")
	var options []json.RawMessage
	known := json.Unmarshal(fields["options"], &options) == nil && len(options) == len(in.Options)
	once := true
	ids := make(map[v2.PermissionOptionId]bool, len(in.Options))
	for i, option := range in.Options {
		if option.OptionId == "" || ids[option.OptionId] {
			return v2.RequestPermissionResponse{}, wire.NewInvalidParams(nil)
		}
		ids[option.OptionId] = true
		choice := permissionChoice(string(option.OptionId), option.Name, string(option.Kind))
		known = known && protocoljson.Object(options[i], "optionId", "kind", "name") != nil
		once = once && (choice.Scope == "allow_once" || choice.Scope == "reject_once")
		card.Choices = append(card.Choices, choice)
	}
	original := originalPermissionDetails(raw)
	if original == "" {
		return v2.RequestPermissionResponse{}, wire.NewInvalidParams(nil)
	}
	if known && strings.TrimSpace(card.Title) != "" {
		card.ChannelDisclosure = draftPermissionDisclosure(in.Subject, fields["subject"])
	}
	// A verified command is displayable even with persistent options. Keep
	// their original opaque details and restrictions on the resident path.
	if disclosure := card.ChannelDisclosure; disclosure != nil && disclosure.CommandLine != "" {
		card.Command = &api.ApprovalCommand{Tool: "command", Line: disclosure.CommandLine, Directory: disclosure.Directory}
	}
	if known && once && card.ChannelDisclosure != nil {
		if in.Subject != nil {
			card.ChannelDisclosure = &api.ApprovalDisclosure{Tool: "command"}
		}
		card.Sections = []api.ApprovalSection{{TitleKey: "chat.approvalDetails", Text: original}}
	} else {
		card.Details = original
	}
	selected, ok := d.connection.waitDecision(ctx, wire.SessionId(in.SessionId), &interaction{card: card, recordCard: true})
	if !ok {
		return v2.RequestPermissionResponse{Outcome: v2.RequestPermissionOutcome{Cancelled: &v2.RequestPermissionOutcomeCancelled{Outcome: "cancelled"}}}, nil
	}
	return v2.RequestPermissionResponse{Outcome: v2.RequestPermissionOutcome{Selected: &v2.RequestPermissionOutcomeSelected{
		Outcome: "selected", OptionId: v2.PermissionOptionId(selected.Choice),
	}}}, nil
}

func (d draftClient) CreateElicitation(ctx context.Context, in v2.CreateElicitationRequest) (v2.CreateElicitationResponse, error) {
	stable, err := convertProtocol[wire.CreateElicitationRequest](in)
	if err != nil {
		return v2.CreateElicitationResponse{Decline: &v2.CreateElicitationDecline{Action: "decline"}}, nil
	}
	result, err := d.connection.CreateElicitation(ctx, stable)
	if err != nil {
		return v2.CreateElicitationResponse{}, err
	}
	return convertProtocol[v2.CreateElicitationResponse](result)
}

// The v2 command subject has no sandbox flag. Preserve the reviewed command
// and directory without implying a privilege mode or extending Bot authority.
func draftPermissionDisclosure(subject *v2.RequestPermissionSubject, raw json.RawMessage) *api.ApprovalDisclosure {
	if subject == nil {
		return &api.ApprovalDisclosure{}
	}
	cmd := subject.Command
	if cmd == nil || strings.TrimSpace(cmd.Command) == "" || cmd.Cwd == "" || protocoljson.Object(raw, "type", "command", "cwd", "toolCallId") == nil {
		return nil
	}
	return &api.ApprovalDisclosure{CommandLine: cmd.Command, Directory: string(cmd.Cwd)}
}
