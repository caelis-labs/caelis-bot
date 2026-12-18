package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/elicitation"
	"github.com/caelis-labs/caelis-bot/internal/diagnosticlog"
	"github.com/caelis-labs/caelis-bot/internal/lockwait"
)

type prompt struct {
	id                         json.RawMessage
	sequence                   uint64
	method, thread, turn, item string
	view                       api.Approval
	choices                    map[string]any
	questions                  []nativeQuestion
	form                       *elicitation.Schema
	permissions                map[string]json.RawMessage
	sentChoice                 string // Original response written; resolved is still required.
	nativeResolved             bool
}
type nativeQuestion struct {
	ID       string `json:"id"`
	Header   string `json:"header"`
	Question string `json:"question"`
	IsOther  bool   `json:"isOther"`
	IsSecret bool   `json:"isSecret"`
	Options  []struct {
		Label       string `json:"label"`
		Description string `json:"description"`
	} `json:"options"`
}

func pretty(v json.RawMessage) string {
	if len(v) == 0 || string(v) == "null" {
		return ""
	}
	var a any
	if json.Unmarshal(v, &a) != nil {
		return ""
	}
	b, _ := json.MarshalIndent(a, "", "  ")
	return string(b)
}
func (s *Session) replacePrompt(id string, view api.Approval) {
	s.retainWorkApprovalLocked(view)
	for i, p := range s.state.Approvals {
		if p.ID == id {
			s.state.Approvals[i] = view
			return
		}
	}
	s.state.Approvals = append(s.state.Approvals, view)
}
func (s *Session) addPrompt(event Notification) {
	var n struct {
		ThreadID    string                     `json:"threadId"`
		TurnID      string                     `json:"turnId"`
		ItemID      string                     `json:"itemId"`
		Reason      string                     `json:"reason"`
		Command     string                     `json:"command"`
		Cwd         string                     `json:"cwd"`
		GrantRoot   string                     `json:"grantRoot"`
		Network     json.RawMessage            `json:"networkApprovalContext"`
		Additional  json.RawMessage            `json:"additionalPermissions"`
		Permissions map[string]json.RawMessage `json:"permissions"`
		Decisions   []json.RawMessage          `json:"availableDecisions"`
		Questions   []nativeQuestion           `json:"questions"`
		Mode        string                     `json:"mode"`
		Message     string                     `json:"message"`
		ServerName  string                     `json:"serverName"`
		URL         string                     `json:"url"`
		Schema      json.RawMessage            `json:"requestedSchema"`
		Meta        struct {
			ApprovalKind string          `json:"codex_approval_kind"`
			Persist      json.RawMessage `json:"persist"`
		} `json:"_meta"`
	}
	// The pinned FileChangeApprovalDecision is a fixed enum, unlike command
	// approvals. An explicit offer (including [] or null) replaces it on decode.
	if event.Method == "item/fileChange/requestApproval" {
		n.Decisions = []json.RawMessage{
			json.RawMessage(`"accept"`), json.RawMessage(`"acceptForSession"`),
			json.RawMessage(`"decline"`), json.RawMessage(`"cancel"`),
		}
	}
	if err := json.Unmarshal(event.Params, &n); err != nil {
		s.logEvent(event, "server_request_decode_failed", diagnosticlog.DecodeReason(err))
		s.rejectRequest(event)
		return
	}
	if !s.ownsThread(n.ThreadID) || (n.ThreadID == s.binding.ThreadID && n.TurnID != "" && terminal(s.runs[n.TurnID])) || s.childTerminals[opaque(n.ThreadID, n.TurnID)] {
		s.rejectRequest(event)
		return
	}
	id := opaque(s.instance, fmt.Sprint(s.epoch), fmt.Sprint(event.Sequence), string(event.RequestID))
	p := &prompt{id: event.RequestID, sequence: event.Sequence, method: event.Method, thread: n.ThreadID, turn: n.TurnID, item: n.ItemID, choices: map[string]any{}}
	p.view = api.Approval{NativeID: string(event.RequestID), ID: id, SeenAt: time.Now().UnixMicro(), TurnKey: opaque(n.TurnID), Description: n.Reason, Status: "pending", Choices: []api.Choice{}, Questions: []api.Question{}}
	add := func(id, labelKey string, value any) {
		p.view.Choices = append(p.view.Choices, api.Choice{ID: id, LabelKey: labelKey})
		p.choices[id] = value
	}
	switch event.Method {
	case "item/commandExecution/requestApproval":
		p.view.TitleKey = "chat.approveCommand"
		p.view.Action = n.Command
		p.view.Target = n.Cwd

		networkRequested := pretty(n.Network) != ""
		if strings.TrimSpace(n.Command) == "" && !networkRequested {
			p.view.UserOnlyReason = "incomplete_request"
		}
		if value := pretty(n.Network); value != "" {
			p.view.TitleKey = "chat.approveNetwork"
			p.view.Sections = append(p.view.Sections, api.ApprovalSection{TitleKey: "chat.networkTargets", Text: value})
		}
		if value := pretty(n.Additional); value != "" {
			p.view.Sections = append(p.view.Sections, api.ApprovalSection{TitleKey: "chat.additionalPermissions", Text: value})
		}
		// availableDecisions is the ordered native offer. A missing list is
		// not permission to invent a session grant.
		for i, d := range n.Decisions {
			var choice string
			_ = json.Unmarshal(d, &choice)
			detail := ""
			scope := map[string]string{"accept": "once", "acceptForSession": "conversation", "decline": "deny", "cancel": "deny"}[choice]
			label := map[string]string{"accept": "chat.allowOnce", "acceptForSession": "chat.allowConversation", "decline": "chat.decline", "cancel": "chat.cancelOperation"}[choice]
			if choice == "acceptForSession" && !networkRequested {
				label, scope = "chat.allowSession", "session"
			}
			if label == "" {
				var object map[string]json.RawMessage
				if json.Unmarshal(d, &object) != nil {
					continue
				}
				if _, ok := object["acceptWithExecpolicyAmendment"]; ok {
					label = "chat.allowCommandRule"
				} else if _, ok := object["applyNetworkPolicyAmendment"]; ok {
					label = "chat.applyNetworkRule"
				} else {
					continue
				}
				detail = pretty(d)
				scope = "rule"
			}
			add(fmt.Sprintf("decision-%d", i), label, map[string]any{"decision": d})
			p.view.Choices[len(p.view.Choices)-1].Scope = scope
			p.view.Choices[len(p.view.Choices)-1].Details = detail
		}
		if len(p.view.Choices) != len(n.Decisions) {
			p.view.UserOnlyReason = "unsupported_request"
		}
		if len(p.view.Choices) == 0 {
			p.view.NoticeKey = "chat.nativeOptionsUnavailable"
		}
	case "item/fileChange/requestApproval":
		preview := s.approvalPreview(fileTarget{n.ThreadID, n.TurnID, n.ItemID})
		p.projectFileApproval(preview, n.GrantRoot, n.Decisions)
	case "item/permissions/requestApproval":
		p.view.TitleKey = "chat.approvePermissions"
		p.view.Target = n.Cwd
		b, _ := json.Marshal(n.Permissions)
		p.view.Sections = append(p.view.Sections, api.ApprovalSection{TitleKey: "chat.turnPermissions", Text: pretty(b)})
		p.permissions = n.Permissions
		granted := map[string]json.RawMessage{}
		for _, key := range []string{"network", "fileSystem"} {
			if value, ok := n.Permissions[key]; ok && string(value) != "null" {
				granted[key] = value
			}
		}
		for key, value := range n.Permissions {
			if string(value) != "null" && granted[key] == nil {
				p.view.UserOnlyReason = "unsupported_request"
			}
		}
		if len(granted) > 0 {
			add("allow", "chat.allowTurn", map[string]any{"permissions": granted, "scope": "turn"})
		}
		add("decline", "chat.decline", map[string]any{"permissions": map[string]any{}, "scope": "turn"})
	case "item/tool/requestUserInput":
		p.view.TitleKey = "chat.confirmationRequired"
		p.questions = n.Questions
		if len(n.Questions) == 0 {
			p.view.UserOnlyReason = "unsupported_form"
		}
		for _, q := range n.Questions {
			view := api.Question{ID: q.ID, Title: q.Question, Secret: q.IsSecret, Required: true, Type: "text", Options: []api.Choice{}}
			if q.Header != "" {
				view.Title = q.Header + "\n" + q.Question
			}
			for _, o := range q.Options {
				view.Options = append(view.Options, api.Choice{ID: o.Label, Label: o.Label + " " + o.Description})
			}
			if len(q.Options) > 0 && !q.IsOther {
				view.Type = "select"
			}
			p.view.Questions = append(p.view.Questions, view)
		}
		add("answer", "chat.submitAnswer", nil)
	case "mcpServer/elicitation/request":
		p.view.Title = n.ServerName
		p.view.TitleKey = "chat.serverConfirmationRequired"
		p.view.Description = n.Message
		messageOnly := false
		if n.Mode == "url" && safeWebURL(n.URL) {
			p.view.URL = n.URL
			add("accept", "chat.authorizationDone", map[string]any{"action": "accept", "content": nil, "_meta": nil})
		} else if n.Mode == "form" || n.Mode == "openai/form" || n.Mode == "openaiForm" {
			// Only the ordinary Codex form defines a null schema as a
			// message-only approval. Extensions need a full typed schema.
			if n.Mode == "form" && (len(n.Schema) == 0 || bytes.Equal(bytes.TrimSpace(n.Schema), []byte("null"))) {
				p.form = &elicitation.Schema{}
			} else {
				p.form, p.view.Questions = elicitation.Parse(n.Schema, "")
			}
			if p.form != nil {
				p.view.Description = p.form.DescriptionWithMessage(n.Message)
				messageOnly = len(p.form.Properties) == 0
				if messageOnly {
					add("accept", "chat.allowOnce", nil)
					p.view.Choices[len(p.view.Choices)-1].Scope = "once"
					for _, mode := range []struct{ value, label string }{{"session", "chat.allowSession"}, {"always", "chat.allowAlways"}} {
						if !approvalPersistOffered(n.Meta.Persist, mode.value) {
							continue
						}
						add("accept-"+mode.value, mode.label, map[string]any{"action": "accept", "content": map[string]any{}, "_meta": map[string]string{"persist": mode.value}})
						p.view.Choices[len(p.view.Choices)-1].Scope = mode.value
					}
				} else {
					add("accept", "chat.submitApproval", nil)
				}
			}
			if p.form == nil {
				p.view.Questions = nil
				p.view.NoticeKey = "chat.unsupportedApprovalForm"
				p.view.UserOnlyReason = "unsupported_form"
			}
		} else if n.Mode == "url" {
			p.view.UserOnlyReason = "external_authorization"
		} else {
			p.view.UserOnlyReason = "unsupported_request"
		}
		// A tool-call approval's refusal cancels that call. Other elicitations
		// expose distinct decline and cancel actions in the native TUI.
		if n.Meta.ApprovalKind != "mcp_tool_call" || !messageOnly {
			add("decline", "chat.decline", map[string]any{"action": "decline", "content": nil, "_meta": nil})
		}
		cancelLabel := "chat.cancelApproval"
		if n.Meta.ApprovalKind == "mcp_tool_call" && messageOnly {
			cancelLabel = "chat.decline"
		}
		add("cancel", cancelLabel, map[string]any{"action": "cancel", "content": nil, "_meta": nil})
		p.view.Choices[len(p.view.Choices)-1].Scope = "deny"
	default:
		s.rejectRequest(event)
		s.state.Message = "后端请求了尚不支持的交互，已明确拒绝；任务结果请以后端回执为准。"
		return
	}
	if task := s.taskByThread(n.ThreadID); task != nil {
		p.view.Owner = "task"
		if s.opts.RequireApproval || s.opts.Execution.ApprovalMode == "ask" {
			p.view.UserOnlyReason = "manual_review"
		}
		p.view.TaskTitle = task.View.Title
		p.view.TaskID = task.View.ID
	} else {
		// The resident thread and its non-task children share the main
		// conversation's approval gate, even when their turn keys differ.
		p.view.Owner = "conversation"
	}
	s.prompts[id] = p
	s.promptHandles[string(event.RequestID)] = id
	s.replacePrompt(id, p.view)
	if s.hasConversationPrompt() {
		s.state.Phase = "attention"
	}
}

func approvalPersistOffered(raw json.RawMessage, mode string) bool {
	var value string
	if json.Unmarshal(raw, &value) == nil {
		return value == mode
	}
	var values []json.RawMessage
	if json.Unmarshal(raw, &values) != nil {
		return false
	}
	for _, entry := range values {
		if json.Unmarshal(entry, &value) == nil && value == mode {
			return true
		}
	}
	return false
}

func resolvedDecision(p *prompt) *api.ApprovalResolution {
	if p.sentChoice == "" {
		return nil
	}
	result := &api.ApprovalResolution{ChoiceID: p.sentChoice, Outcome: "handled"}
	for _, choice := range p.view.Choices {
		if choice.ID == p.sentChoice {
			result.Scope = choice.Scope
			break
		}
	}
	switch p.method {
	case "mcpServer/elicitation/request":
		switch p.sentChoice {
		case "decline":
			result.Outcome = "declined"
		case "cancel":
			result.Outcome = "cancelled"
		case "accept", "accept-session", "accept-always":
			if len(p.view.Questions) == 0 && p.view.URL == "" {
				result.Outcome = "allowed"
			}
		}
	case "item/commandExecution/requestApproval":
		if payload, ok := p.choices[p.sentChoice].(map[string]any); ok {
			var native string
			value, _ := json.Marshal(payload["decision"])
			if json.Unmarshal(value, &native) == nil {
				switch native {
				case "decline":
					result.Outcome = "declined"
				case "cancel":
					result.Outcome = "cancelled"
				case "accept", "acceptForSession":
					result.Outcome = "allowed"
				}
			} else if result.Scope == "rule" {
				result.Outcome = "allowed"
			}
		}
	case "item/fileChange/requestApproval":
		switch p.sentChoice {
		case "accept", "acceptForSession":
			result.Outcome = "allowed"
		case "decline":
			result.Outcome = "declined"
		case "cancel":
			result.Outcome = "cancelled"
		}
	case "item/permissions/requestApproval":
		switch p.sentChoice {
		case "allow":
			result.Outcome = "allowed"
		case "decline":
			result.Outcome = "declined"
		}
	}
	return result
}

func (s *Session) Decide(ctx context.Context, d api.Decision) error {
	s.mu.Lock()
	trustDecision := s.trustApprovalID != "" && d.ID == s.trustApprovalID
	s.mu.Unlock()
	limit := 15 * time.Second
	if trustDecision {
		limit = 30 * time.Second // trust write, verification, then resident connection
	}
	ctx, stop := s.operation(ctx, limit)
	defer stop()
	if err := lockwait.Lock(ctx, &s.op); err != nil {
		return err
	}
	defer s.op.Unlock()
	return s.decideLocked(ctx, d)
}

// decideLocked keeps source-binding validation and native response in one op lock.
func (s *Session) decideLocked(ctx context.Context, d api.Decision) error {
	s.mu.Lock()
	trustApproval := s.trustApprovalID != "" && d.ID == s.trustApprovalID
	s.mu.Unlock()
	if trustApproval {
		return s.decideWorkspaceTrust(ctx, d)
	}
	if err := lockwait.Lock(ctx, &s.mu); err != nil {
		return err
	}
	p, ok := s.prompts[d.ID]
	if !ok || p.view.Status != "pending" || s.state.Connection != "ready" {
		s.mu.Unlock()
		return api.DecisionValidationError{Message: "这项请求已失效或已处理"}
	}
	result, offered := p.choices[d.Choice]
	if !offered {
		s.mu.Unlock()
		return api.DecisionValidationError{Message: "请选择当前请求提供的选项"}
	}
	var err error
	if p.view.Owner == "task" && len(d.Answers) > 0 && d.Choice != "answer" && !(d.Choice == "accept" && p.form != nil) {
		s.mu.Unlock()
		return api.DecisionValidationError{Message: "This choice does not take answers."}
	}
	if d.Choice == "answer" {
		result, err = questionAnswers(p, d.Answers)
	} else if d.Choice == "accept" && p.form != nil {
		result, err = formAnswers(p.form, d.Answers)
	}
	if err != nil {
		s.mu.Unlock()
		return api.DecisionValidationError{Message: err.Error()}
	}
	p.view.Status = "sending"
	s.replacePrompt(d.ID, p.view)
	s.update()
	c := s.client
	s.mu.Unlock()
	ctx, cancel := s.operation(ctx, 15*time.Second)
	defer cancel()
	err = c.rpc.respond(ctx, p.id, p.sequence, result, nil)
	s.mu.Lock()
	defer s.mu.Unlock()
	if current, exists := s.prompts[d.ID]; exists && current == p {
		if err == nil {
			p.sentChoice = d.Choice
			p.view.Status = "sent"
		} else {
			p.view.Status = "unknown"
			s.state.Message = "确认结果尚未收到，请重新连接核对；不要重复授权"
		}
		s.replacePrompt(d.ID, p.view)
		s.update()
	} else if err == nil && p.nativeResolved {
		// The native resolution may arrive before respond returns from its write.
		p.sentChoice = d.Choice
		p.view.Resolution = resolvedDecision(p)
		s.replacePrompt(d.ID, p.view)
		s.update()
	}
	if err != nil {
		return errors.New("该请求已失效，或确认结果尚未收到")
	}
	return nil
}

// A native MCP call can wait for an elicitation even after turn/interrupt is
// requested. User Stop also cancels those outstanding decisions; it never grants
// access. The caller holds s.op, and transport generation checks fence stale IDs.
func (s *Session) cancelPendingElicitations(ctx context.Context, c *Client, targets map[string]string) {
	s.mu.Lock()
	pending := map[string]*prompt{}
	for id, p := range s.prompts {
		if run, owned := targets[p.thread]; owned && (run == "" || run == p.turn) && p.method == "mcpServer/elicitation/request" && p.view.Status == "pending" {
			pending[id] = p
			p.view.Status = "sending"
			s.replacePrompt(id, p.view)
		}
	}
	s.update()
	s.mu.Unlock()
	for id, p := range pending {
		err := c.rpc.respond(ctx, p.id, p.sequence, p.choices["cancel"], nil)
		s.mu.Lock()
		if s.prompts[id] == p {
			p.view.Status = "sent"
			if err != nil {
				p.view.Status = "unknown"
			} else {
				p.sentChoice = "cancel"
			}
			s.replacePrompt(id, p.view)
			s.update()
		} else if err == nil && p.nativeResolved {
			p.sentChoice = "cancel"
			p.view.Resolution = resolvedDecision(p)
			s.replacePrompt(id, p.view)
			s.update()
		}
		s.mu.Unlock()
	}
}

func questionAnswers(p *prompt, answers map[string][]string) (any, error) {
	if len(p.questions) == 0 || len(answers) != len(p.questions) {
		return nil, errors.New("请回答每个问题")
	}
	result := map[string]any{}
	for _, q := range p.questions {
		if _, exists := result[q.ID]; exists || q.ID == "" {
			return nil, errors.New("问题编号无效")
		}
		a := answers[q.ID]
		if len(a) != 1 || strings.TrimSpace(a[0]) == "" {
			return nil, errors.New("请回答每个问题")
		}
		if len(q.Options) > 0 && !q.IsOther && !slices.ContainsFunc(q.Options, func(o struct {
			Label       string `json:"label"`
			Description string `json:"description"`
		}) bool {
			return o.Label == a[0]
		}) {
			return nil, errors.New("请选择提供的答案")
		}
		result[q.ID] = map[string]any{"answers": a}
	}
	return map[string]any{"answers": result}, nil
}
func formAnswers(schema *elicitation.Schema, answers map[string][]string) (any, error) {
	content, err := schema.Answers(answers)
	if err != nil {
		return nil, err
	}
	return map[string]any{"action": "accept", "content": content, "_meta": nil}, nil
}
func safeWebURL(value string) bool {
	u, err := url.Parse(value)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" && u.User == nil
}
func (s *Session) ApprovalURL(id string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.prompts[id]
	if !ok || p.view.Status != "pending" || !safeWebURL(p.view.URL) {
		return "", errors.New("授权链接已失效")
	}
	return p.view.URL, nil
}
