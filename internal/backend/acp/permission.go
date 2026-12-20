package acp

import (
	"bytes"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	wire "github.com/caelis-labs/acp-go-sdk"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/protocoljson"
)

// Preserve the original ACP permission text, payload and options. Only
// recognized command fields are normalized for UI display; never rewrite
// action, ChannelDisclosure or choices to guess a request type.
func stablePermissionCard(in wire.RequestPermissionRequest, raw json.RawMessage, directory, agentID string) (api.Approval, error) {
	card := api.Approval{Title: "Agent permission request", Action: "permission"}
	if in.ToolCall.Title != nil && strings.TrimSpace(*in.ToolCall.Title) != "" {
		card.Title = *in.ToolCall.Title
	}
	envelope := protocoljson.Object(raw, "sessionId", "toolCall", "options")
	var options []json.RawMessage
	knownOptions := json.Unmarshal(envelope["options"], &options) == nil && len(options) == len(in.Options) && len(options) > 0
	ids := make(map[wire.PermissionOptionId]bool, len(in.Options))
	for i, opt := range in.Options {
		if opt.OptionId == "" || ids[opt.OptionId] {
			return api.Approval{}, wire.NewInvalidParams(nil)
		}
		ids[opt.OptionId] = true
		card.Choices = append(card.Choices, permissionChoice(string(opt.OptionId), opt.Name, string(opt.Kind)))
		switch opt.Kind {
		case wire.PermissionOptionKindAllowOnce, wire.PermissionOptionKindAllowAlways, wire.PermissionOptionKindRejectOnce, wire.PermissionOptionKindRejectAlways:
		default:
			card.UserOnlyReason = "unsupported_request"
		}
		if knownOptions && protocoljson.Object(options[i], "optionId", "kind", "name") == nil {
			knownOptions = false
		}
	}
	card.Details = originalPermissionDetails(raw)
	if card.Details == "" {
		return api.Approval{}, wire.NewInvalidParams(nil)
	}
	tool := in.ToolCall
	if !toolCallHasContext(tool) && card.UserOnlyReason == "" {
		card.UserOnlyReason = "incomplete_request"
	}
	common := []string{"kind", "name", "title", "status", "toolCallId"}
	commandKeys := append(slices.Clone(common), "rawInput")
	fields := protocoljson.Object(envelope["toolCall"], commandKeys...)
	if fields == nil && agentID == Antigravity {
		// agy can embed a tool_call update with a second copy of its input.
		fields = protocoljson.Object(envelope["toolCall"], append(commandKeys, "sessionUpdate", "args")...)
		var update string
		if json.Unmarshal(fields["sessionUpdate"], &update) != nil || update != "tool_call" || fields["args"] == nil {
			fields = nil
		}
	}
	if command := shellPermission(tool, fields, directory); command != nil {
		card.Command = command
		if knownOptions {
			card.ChannelDisclosure = &api.ApprovalDisclosure{Tool: command.Tool}
		}
	}
	return card, nil
}

func toolCallHasContext(tool wire.ToolCallUpdate) bool {
	return (tool.Title != nil && strings.TrimSpace(*tool.Title) != "") ||
		(tool.Name != nil && strings.TrimSpace(*tool.Name) != "") ||
		(tool.Kind != nil && strings.TrimSpace(string(*tool.Kind)) != "") ||
		tool.RawInput != nil || len(tool.Locations) > 0 || len(tool.Content) > 0
}

func shellPermission(tool wire.ToolCallUpdate, fields map[string]json.RawMessage, directory string) *api.ApprovalCommand {
	if tool.Kind == nil || *tool.Kind != wire.ToolKindExecute || tool.Name == nil || *tool.Name != "run_command" ||
		tool.ToolCallId == "" || directory == "" {
		return nil
	}
	keys := []string{"CommandLine", "BypassSandbox", "WaitMsBeforeAsync", "toolSummary"}
	input := protocoljson.Object(fields["rawInput"], keys...)
	if input == nil {
		return nil
	}
	if raw := fields["args"]; raw != nil {
		args := protocoljson.Object(raw, keys...)
		if args == nil || !maps.EqualFunc(input, args, func(a, b json.RawMessage) bool { return bytes.Equal(a, b) }) {
			return nil
		}
	}
	command := api.ApprovalCommand{Tool: *tool.Name, Directory: directory}
	if json.Unmarshal(input["CommandLine"], &command.Line) != nil || strings.TrimSpace(command.Line) == "" {
		return nil
	}
	if raw, present := input["BypassSandbox"]; present {
		if json.Unmarshal(raw, &command.BypassSandbox) != nil || command.BypassSandbox == nil {
			return nil
		}
	} else if fields["args"] == nil {
		// Only the validated Antigravity tool_call with matching inputs
		// supports an omitted marker (observed in 1.6.0). Never infer false.
		return nil
	}
	if raw, present := input["WaitMsBeforeAsync"]; present {
		if json.Unmarshal(raw, &command.WaitMsBeforeAsync) != nil || command.WaitMsBeforeAsync == nil || *command.WaitMsBeforeAsync < 0 {
			return nil
		}
	}
	if raw, present := input["toolSummary"]; present {
		var summary *string
		if json.Unmarshal(raw, &summary) != nil || summary == nil {
			return nil
		}
		command.Summary = *summary
	}
	return &command
}

func originalPermissionDetails(raw json.RawMessage) string {
	var original bytes.Buffer
	if json.Indent(&original, raw, "", "  ") != nil {
		return ""
	}
	return original.String()
}

// Retain only recent terminal projections in memory. The native request and
// its response receipt remain the sole authority for a decision.
func (s *session) retainPermissionResult(card api.Approval, selected string, written, accepted bool) {
	eligible := card.GuardianEligible()
	card.Status = "unknown"
	card.HistoryOnly = true
	card.Available = nil
	switch {
	case accepted:
		card.Status = "resolved"
		if index := slices.IndexFunc(card.Choices, func(choice api.Choice) bool { return choice.ID == selected }); index >= 0 {
			choice := card.Choices[index]
			outcome := "handled"
			switch choice.Scope {
			case "allow_once", "allow_always":
				outcome = "allowed"
			case "reject_once", "reject_always":
				outcome = "declined"
			}
			scope := strings.TrimPrefix(choice.Scope, "allow_")
			card.Resolution = &api.ApprovalResolution{ChoiceID: selected, Outcome: outcome, Scope: scope}
		}
	case written && selected == "":
		card.Status = "resolved"
		card.Resolution = &api.ApprovalResolution{Outcome: "cancelled"}
	}
	// Keep receipt readback for previously bridgeable requests without retaining
	// the command or raw payload. HistoryOnly prevents a second decision.
	card.Description, card.Action, card.Details, card.URL, card.Target = "", "", "", "", ""
	card.Command, card.Sections, card.Questions, card.ChannelDisclosure = nil, nil, nil, nil
	if !eligible {
		card.Title = ""
		card.Choices = nil
	}
	const maxCards = 32
	s.approvalHistory = append(s.approvalHistory, card)
	if len(s.approvalHistory) > maxCards {
		s.approvalHistory = slices.Delete(s.approvalHistory, 0, 1)
	}
}
