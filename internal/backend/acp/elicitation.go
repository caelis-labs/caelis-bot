package acp

import (
	"encoding/json"

	wire "github.com/caelis-labs/acp-go-sdk"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/elicitation"
	"github.com/caelis-labs/caelis-bot/internal/backend/protocoljson"
)

// Inspect the original request for v1 and v2. SDK conversion alone can
// discard a write-only marker, constraints or extensions.
func elicitationRequest(in wire.CreateElicitationRequest, raw json.RawMessage, worker bool) (*wire.SessionId, *interaction) {
	var session *wire.SessionId
	reason := "unsupported_form"
	switch {
	case in.Form != nil:
		f := in.Form
		if f.RequestId != nil || f.SessionId == nil {
			return nil, nil
		}
		session = f.SessionId
		fields := protocoljson.Object(raw, "sessionId", "mode", "message", "requestedSchema", "toolCallId")
		if form, questions := elicitation.Parse(fields["requestedSchema"], "object"); form != nil {
			return session, &interaction{form: form, card: api.Approval{
				Title: f.Message, Description: form.DescriptionWithMessage(""), Action: "question", Questions: questions,
				Choices: []api.Choice{{ID: "accept", LabelKey: "chat.submitApproval"}, {ID: "decline", LabelKey: "chat.decline"}},
			}}
		}
	case in.Url != nil && in.Url.RequestId == nil:
		// The client advertises form support only. Do not navigate or
		// acknowledge a login for an unnegotiated URL request.
		session = in.Url.SessionId
		reason = "external_authorization"
	case in.Other != nil:
		var binding struct {
			SessionID *wire.SessionId `json:"sessionId"`
			RequestID json.RawMessage `json:"requestId"`
		}
		if json.Unmarshal(raw, &binding) != nil || binding.RequestID != nil {
			return nil, nil
		}
		session = binding.SessionID
		reason = "unsupported_request"
	}
	if !worker || session == nil {
		return nil, nil
	}
	// Keep an unsupported, session-bound request visible on its original
	// card. Only the protocol's refusal is available, never a guessed answer.
	return session, &interaction{card: api.Approval{TitleKey: "chat.serverConfirmationRequired", NoticeKey: "chat.unsupportedApprovalForm", Action: "question", UserOnlyReason: reason, Choices: []api.Choice{{ID: "decline", LabelKey: "chat.decline"}}}}
}
