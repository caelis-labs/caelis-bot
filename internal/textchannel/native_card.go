package textchannel

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

// FileReviewReceipts checks the receiving adapter's multipart delivery ledger.
// Issuing a short reference alone does not confirm delivery.
type FileReviewReceipts interface {
	FileReviewDelivered(approval api.Approval, short string) bool
}

// Unprojected ACP envelopes and opaque Core subjects stay on the desktop.
// Never infer an operation, scope or decision from a title, identifier or JSON.
func ChannelActionable(a api.Approval) bool {
	if a.FileChange && (strings.TrimSpace(a.Details) == "" || len(a.Choices) == 0) {
		return false
	}
	if a.HistoryOnly || a.DiffOmitted || a.Available != nil && !*a.Available {
		return false
	}
	if a.ChannelDisclosure == nil && (a.Action == "permission" && (a.Details != "" || len(a.Sections) != 0) || jsonObject(a.Details)) {
		return false
	}
	for _, c := range a.Choices {
		if !readableOption(label(c)) || c.Label == "" && strings.HasPrefix(label(c), "Runtime 选项 ") {
			return false
		}
		if a.Action == "permission" {
			// Some agents reuse a stock one-shot label for a persistent
			// grant. A contradictory label cannot be safely presented.
			if scope := stockPermissionScope(label(c)); scope != "" && scope != c.Scope {
				return false
			}
			switch c.Scope {
			case "allow_once", "allow_always", "reject_once", "reject_always":
			default:
				return false
			}
		}
	}
	return true
}

func stockPermissionScope(name string) string {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "allow once", "允许一次", "仅允许一次":
		return "allow_once"
	case "always allow", "allow always", "始终允许", "总是允许":
		return "allow_always"
	case "reject once", "deny once", "拒绝一次":
		return "reject_once"
	case "always reject", "reject always", "always deny", "始终拒绝", "总是拒绝":
		return "reject_always"
	}
	return ""
}

func readableOption(v string) bool {
	return strings.TrimSpace(v) != "" && utf8.ValidString(v) && !strings.ContainsFunc(v, func(r rune) bool { return unicode.IsControl(r) || unicode.In(r, unicode.Cf) })
}

func jsonObject(v string) bool {
	v = strings.TrimSpace(v)
	return (strings.HasPrefix(v, "{") || strings.HasPrefix(v, "[")) && json.Valid([]byte(v))
}

// Preserve rule arguments verbatim, including order and repeated keys.
// Compact only structured disclosures, never a command or a diff.
func compactDetail(value string) string {
	var out bytes.Buffer
	if jsonObject(value) && json.Compact(&out, []byte(value)) == nil {
		return out.String()
	}
	return value
}

// Preserve the provider's option name alongside its protocol-defined reach.
func ScopedLabel(name, scope string) string {
	reach := map[string]string{"allow_once": "允许一次", "reject_once": "拒绝一次", "allow_always": "始终允许", "reject_always": "始终拒绝", "once": "仅本次", "always": "始终", "turn": "本轮", "conversation": "本次对话", "session": "本次会话", "rule": "规则", "deny": ""}
	text, ok := reach[scope]
	if !ok {
		text = scope
	}
	if text == "" || strings.Contains(name, text) {
		return name
	}
	return name + "（" + text + "）"
}

func disclosureLines(a api.Approval) []string {
	var lines []string
	if d := a.ChannelDisclosure; d != nil {
		for _, field := range [][2]string{{"工具", d.Tool}, {"影响", d.Effect}, {"范围", d.Scope}, {"命令", d.CommandLine}, {"目录", d.Directory}} {
			if field[1] != "" && (field[1] != a.Action || field[0] == "命令" || field[0] == "目录") {
				if a.Command != nil && (field[0] == "命令" || field[0] == "目录") {
					continue
				}
				lines = append(lines, field[0]+"："+field[1])
			}
		}
		for i, c := range a.Choices {
			if scope := d.Grants[c.ID]; scope != "" {
				lines = append(lines, fmt.Sprintf("选项 %d · %s：%s", i+1, label(c), scope))
			}
		}
	}
	if c := a.Command; c != nil {
		if c.Summary != "" && c.Summary != a.Title {
			lines = append(lines, c.Summary)
		}
		lines = append(lines, "命令："+c.Line, "目录："+c.Directory)
		if c.BypassSandbox == nil {
			lines = append(lines, "沙箱设置：未提供")
		} else if *c.BypassSandbox {
			lines = append(lines, "绕过沙箱：是")
		} else {
			lines = append(lines, "绕过沙箱：否")
		}
		if c.WaitMsBeforeAsync != nil {
			lines = append(lines, fmt.Sprintf("转入后台前等待 %d ms", *c.WaitMsBeforeAsync))
		}
	}
	return lines
}

// NativeButton comes only from an issued immutable short reference. Callbacks
// look it up again without issuing replacement references for expired prompts.
type NativeButton struct {
	Label, Command string
	QuestionID     string
	IssuedAt       int64
	fingerprint    string
}

func (s *Store) AnsweredFields(a api.Approval) map[string]bool {
	if a.ID == "" || len(a.Questions) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	schema := catalogFingerprint(a)
	key := answerKey(a.ID, schema)
	var answered map[string]bool
	for _, q := range a.Questions {
		if _, filled := s.answerLocked(key, q.ID); filled {
			if answered == nil {
				answered = make(map[string]bool)
			}
			answered[q.ID] = true
		}
	}
	return answered
}

func (s *Store) NativeButtons(a api.Approval) []NativeButton {
	if a.Status != "pending" || a.URL != "" || !ChannelActionable(a) {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state.Claims[a.ID].State != "" {
		return nil
	}
	schema := catalogFingerprint(a)
	var buttons []NativeButton
	for i := 0; i <= len(a.Questions); i++ {
		field, cmd := "", "/approve"
		if i < len(a.Questions) {
			field, cmd = a.Questions[i].ID, "/answer"
		}
		for id, p := range s.state.Prompts {
			if p.NativeID != a.ID || p.Schema != schema || p.QuestionID != field || p.Secret || p.Multiple || p.IssuedAt <= 0 || shortIDExpired(p.IssuedAt) {
				continue
			}
			if _, filled := s.answerLocked(answerKey(a.ID, schema), field); filled {
				continue
			}
			for j, o := range p.Options {
				name := ScopedLabel(o.Label, o.Scope)
				if field != "" && len(a.Questions) > 1 {
					name = "[" + id + "] " + name
				}
				if !readableOption(name) {
					return nil
				}
				buttons = append(buttons, NativeButton{Label: name, Command: fmt.Sprintf("%s %s %d", cmd, id, j+1), QuestionID: field, IssuedAt: p.IssuedAt, fingerprint: p.Fingerprint})
			}
			break
		}
	}
	return buttons
}

// A short ID may be recycled while the callback is queued. Check its
// exact immutable prompt again in Handle before dispatch to any owner.
func (s *Store) HandleNativeButton(ctx context.Context, in Inbound, button NativeButton, snapshot api.Snapshot) string {
	in.Text, in.ControlCommand, in.expectedNativeButton = button.Command, true, &button
	return s.Handle(ctx, in, snapshot)
}

func (s *Store) ConfirmedCard(channel, conversation, message string, a api.Approval) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.state.Cards[cardKey(channel, conversation, message)]
	return ok && b.NativeID == a.ID && b.Schema == catalogFingerprint(a) && !shortIDExpired(b.IssuedAt)
}

func (s *Store) ConfirmedCardQuestion(channel, conversation, message string, a api.Approval, questionID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.state.Cards[cardKey(channel, conversation, message)]
	if !ok || b.NativeID != a.ID || b.Schema != catalogFingerprint(a) || shortIDExpired(b.IssuedAt) {
		return false
	}
	if questionID == "" {
		return true
	}
	p, exists := s.state.Prompts[b.ShortID]
	return exists && p.NativeID == a.ID && p.Schema == b.Schema && p.QuestionID == questionID && !shortIDExpired(p.IssuedAt)
}
