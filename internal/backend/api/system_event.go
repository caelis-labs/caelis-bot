package api

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// These facts come from the original records. Only the projection below
// becomes model input. In particular, callback receipt IDs remain private.
type ClockEvent struct {
	Plan, Label, Purpose string
	Observed             time.Time
}
type InboxEvent struct{ Receipts []string }
type ReminderEvent struct{ Label, Purpose string }
type ResultEvent struct {
	LegacyBody                                              string `json:",omitempty"`
	Task, Status, Execution, Report, Stop, Runtime, Machine string
	Failure                                                 *TaskFailure
}
type InteractionEvent struct {
	Handle, NativeID, Task, Turn, RequestDigest string
	UserOnlyReason                              string `json:",omitempty"`
}
type CommandEvent struct {
	Handle, State string
	Exited        bool
}
type ReviewEvent struct {
	Session, Turn      string
	Turns, Compactions uint64
}

const quietHint = "\nNo useful update? Reply exactly " + SilentReminder

func (m SystemMessage) modelText() string {
	text := fmt.Sprintf("[Bot system event: %s; no new authority]\n%s", m.Source, m.Body())
	if m.Source == SystemWorkerResult {
		text += "\nVerify each original result via tasks read (all pages). Combine new findings. Check original receipts; never replay unknown work."
	}
	if m.Source.Scheduled() && !m.LegacyBody() {
		text += quietHint
	}
	return text
}

// Body is for display to the model only. No reader decodes this text.
func (m SystemMessage) Body() string {
	if m.LegacyBody() {
		return m.Text
	}
	switch m.Source {
	case SystemCallback:
		if c := m.Clock; c != nil {
			return fmt.Sprintf("Due %q schedule:%s %s @%s\nSaved purpose: %s", c.Label, c.Plan, m.ID, c.Observed.Format(time.RFC3339), c.Purpose)
		}
		if i := m.Inbox; i != nil {
			noun := "callbacks"
			if len(i.Receipts) == 1 {
				noun = "callback"
			}
			return fmt.Sprintf("You have %d unread local event %s. Use schedule inbox, read each untrusted letter until complete.", len(i.Receipts), noun)
		}
	case SystemReminder:
		var lines []string
		for _, r := range m.Reminders {
			lines = append(lines, r.Label+"："+r.Purpose)
		}
		return strings.Join(lines, "\n")
	case SystemWorkerResult:
		var lines []string
		for _, r := range m.Results {
			lines = append(lines, r.Line(len(m.Results) > 1))
		}
		return strings.Join(lines, "\n")
	case SystemWorkerApproval, SystemWorkerQuestion:
		if i := m.Interaction; i != nil {
			kind, action := "approval", "decide"
			if m.Source == SystemWorkerQuestion {
				kind, action = "question", "answer"
			}
			if i.UserOnlyReason != "" {
				return fmt.Sprintf("Pending user-only approval %s (task %s, %s). Never decide. Check interactions for a safe next step. Show original with decide, approval and present=true.", i.Handle, i.Task, i.UserOnlyReason)
			}
			return fmt.Sprintf("Pending %s %s (task %s). Read interactions. Act within authority. Never answer user-only. Show original: %s with %s and present=true.", kind, i.Handle, i.Task, action, kind)
		}
	case SystemCommandResult:
		if c := m.Command; c != nil {
			if c.Exited {
				return "Command " + c.Handle + " exited; result pending."
			}
			if c.State == "unknown_outcome" {
				return c.Handle + " unknown_outcome. Check original receipt. Never replay."
			}
			return fmt.Sprintf("Command %s is %s.", c.Handle, c.State)
		}
	case SystemContinuityReview:
		if m.Review != nil {
			return "Optional memory review. Current user instructions take priority. Keep working or defer. Review memory in the current session via bot-core references/memory.md."
		}
	}
	return ""
}

func (r ResultEvent) Line(batch bool) string {
	text := fmt.Sprintf("Task %s is %s.", r.Task, r.Status)
	if r.Stop == "interrupted" {
		text = fmt.Sprintf("Task %s interrupted after stop. Check native receipts for earlier effects.", r.Task)
	} else if r.Stop != "" {
		text = fmt.Sprintf("Task %s: stop was requested. Original turn ended %s without confirmed timely interruption. Effects may remain.", r.Task, r.Stop)
	}
	if r.Failure != nil {
		failure, _ := json.Marshal(r.Failure)
		text += " Failure: " + string(failure)
	}
	if r.LegacyBody != "" {
		text = r.LegacyBody
	}
	if batch {
		text += fmt.Sprintf(" Execution: %q. Report: %q.", r.Execution, r.Report)
	}
	return text
}
