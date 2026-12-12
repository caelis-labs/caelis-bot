package acp

import (
	"bytes"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	wire "github.com/caelis-labs/acp-go-sdk"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

// Check the original JSON before the SDK's typed projection can drop extensions.
// Leave unsupported shapes on the existing native card and keep extensions
// outside the resident Bot projection.
func stablePermissionCard(in wire.RequestPermissionRequest, raw json.RawMessage, directory, agentID string) (api.Approval, *wire.ToolCallUpdate, error) {
	card := api.Approval{Title: "Agent permission request", Action: "permission"}
	if in.ToolCall.Title != nil {
		card.Title = *in.ToolCall.Title
	}
	envelope := permissionObject(raw, "sessionId", "toolCall", "options")
	var options []json.RawMessage
	knownOptions := json.Unmarshal(envelope["options"], &options) == nil && len(options) == len(in.Options) && len(options) > 0
	once := knownOptions
	ids := make(map[wire.PermissionOptionId]bool, len(in.Options))
	for i, opt := range in.Options {
		if opt.OptionId == "" || ids[opt.OptionId] {
			return api.Approval{}, nil, wire.NewInvalidParams(nil)
		}
		ids[opt.OptionId] = true
		card.Choices = append(card.Choices, permissionChoice(string(opt.OptionId), opt.Name, string(opt.Kind)))
		if knownOptions && permissionObject(options[i], "optionId", "kind", "name") == nil {
			knownOptions = false
		}
		once = once && (opt.Kind == wire.PermissionOptionKindAllowOnce || opt.Kind == wire.PermissionOptionKindRejectOnce)
	}
	card.Details = originalPermissionDetails(raw)
	if card.Details == "" {
		return api.Approval{}, nil, wire.NewInvalidParams(nil)
	}
	tool := in.ToolCall
	common := []string{"kind", "name", "title", "status", "toolCallId"}
	commandKeys := append(slices.Clone(common), "rawInput")
	fields := permissionObject(envelope["toolCall"], commandKeys...)
	if fields == nil && agentID == Antigravity {
		// agy can embed a tool_call update with a second copy of its input.
		fields = permissionObject(envelope["toolCall"], append(commandKeys, "sessionUpdate", "args")...)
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
		if knownOptions && once {
			// The full native operation remains in the disclosure. Only a
			// fully represented, one-time choice enters the resident bridge.
			card.Sections = []api.ApprovalSection{{TitleKey: "chat.approvalDetails", Text: card.Details}}
			card.Details = ""
		}
		return card, nil, nil
	}
	// A named read tool or an extended location can have additional effects
	// the old file-only projection cannot describe.
	read := permissionObject(envelope["toolCall"], append(common, "locations")...)
	var locations []json.RawMessage
	if !knownOptions || !once || tool.Name != nil ||
		json.Unmarshal(read["locations"], &locations) != nil || len(locations) != 1 ||
		permissionObject(locations[0], "path", "line") == nil {
		return card, nil, nil
	}
	return card, &in.ToolCall, nil
}

func shellPermission(tool wire.ToolCallUpdate, fields map[string]json.RawMessage, directory string) *api.ApprovalCommand {
	if tool.Kind == nil || *tool.Kind != wire.ToolKindExecute || tool.Name == nil || *tool.Name != "run_command" ||
		tool.ToolCallId == "" || directory == "" {
		return nil
	}
	keys := []string{"CommandLine", "BypassSandbox", "WaitMsBeforeAsync", "toolSummary"}
	input := permissionObject(fields["rawInput"], keys...)
	if input == nil {
		return nil
	}
	if raw := fields["args"]; raw != nil {
		args := permissionObject(raw, keys...)
		if args == nil || !maps.EqualFunc(input, args, func(a, b json.RawMessage) bool { return bytes.Equal(a, b) }) {
			return nil
		}
	}
	command := api.ApprovalCommand{Tool: *tool.Name, Directory: directory}
	var bypass *bool
	if json.Unmarshal(input["CommandLine"], &command.Line) != nil || strings.TrimSpace(command.Line) == "" ||
		json.Unmarshal(input["BypassSandbox"], &bypass) != nil || bypass == nil {
		return nil
	}
	command.BypassSandbox = *bypass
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

// Keep exact JSON member names and reject duplicate members, even when the
// last value alone would have been supported by a normal JSON unmarshal.
func permissionObject(raw json.RawMessage, allowed ...string) map[string]json.RawMessage {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return nil
	}
	fields := make(map[string]json.RawMessage, len(allowed))
	for decoder.More() {
		key, err := decoder.Token()
		name, ok := key.(string)
		if err != nil || !ok || !slices.Contains(allowed, name) || fields[name] != nil {
			return nil
		}
		var value json.RawMessage
		if decoder.Decode(&value) != nil {
			return nil
		}
		fields[name] = value
	}
	return fields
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
		card.Choices = nil
	}
	const maxCards = 32
	s.approvalHistory = append(s.approvalHistory, card)
	if len(s.approvalHistory) > maxCards {
		s.approvalHistory = slices.Delete(s.approvalHistory, 0, 1)
	}
}
