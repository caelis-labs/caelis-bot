package api

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"time"
)

// SystemMessage is host-only delivery data. Its origin is assigned by the
// producer, never inferred from text. Task/approval/event records remain the
// authority for their business state and for any permission to act.
type SystemMessage struct {
	ID string `json:"id"`
	// Text is the opaque body of a legacy intent. New producers supply one typed payload.
	Text           string            `json:"text,omitempty"`
	Clock          *ClockEvent       `json:"clock,omitempty"`
	Inbox          *InboxEvent       `json:"inbox,omitempty"`
	Reminders      []ReminderEvent   `json:"reminders,omitempty"`
	Results        []ResultEvent     `json:"results,omitempty"`
	Interaction    *InteractionEvent `json:"interaction,omitempty"`
	Command        *CommandEvent     `json:"command,omitempty"`
	Review         *ReviewEvent      `json:"review,omitempty"`
	OriginRequests []string          `json:"originRequests,omitempty"`
	Source         SystemSource      `json:"source"`
	// Grants reference existing native schedule grants; the body grants nothing.
	Grants []string `json:"grants,omitempty"`
	// RuntimeOwner fences notices produced by a specific native conversation.
	RuntimeOwner string `json:"runtimeOwner,omitempty"`
	// ReportRuntime is the original resident provider of a Worker report.
	ReportRuntime string `json:"-"`
}

type SystemSource string

const (
	SystemContinuityReview SystemSource = "continuity_review"
	SystemWorkerResult     SystemSource = "worker_result"
	SystemWorkerApproval   SystemSource = "worker_approval"
	SystemWorkerQuestion   SystemSource = "worker_question"
	SystemReminder         SystemSource = "reminder"
	SystemCallback         SystemSource = "callback"
	SystemCommandResult    SystemSource = "command_result"
)

const MaxCodexInputBytes = 128 << 10
const MaxSystemMessageTextBytes = 250 << 10

// LegacyBody reports whether the producer only has an older opaque intent.
func (m SystemMessage) LegacyBody() bool { return m.payloadCount() == 0 }

func (m SystemMessage) payloadCount() int {
	n := 0
	for _, set := range []bool{m.Clock != nil, m.Inbox != nil, len(m.Reminders) > 0, len(m.Results) > 0, m.Interaction != nil, m.Command != nil, m.Review != nil} {
		if set {
			n++
		}
	}
	return n
}

func (m SystemMessage) Valid() bool {
	if m.ID == "" || len(m.ID) > 128 {
		return false
	}
	switch m.payloadCount() {
	case 0:
		return (m.Source.BusinessWake() || m.Source == SystemContinuityReview) && m.Text != "" && len(m.Text) <= MaxSystemMessageTextBytes
	case 1:
		if !m.validPayload() {
			return false
		}
		return len(m.Body()) <= MaxSystemMessageTextBytes
	}
	return false
}

func (m SystemMessage) validPayload() bool {
	switch m.Source {
	case SystemCallback:
		return m.Clock != nil && m.Clock.Plan != "" && !m.Clock.Observed.IsZero() || m.Inbox != nil && len(m.Inbox.Receipts) > 0
	case SystemReminder:
		return len(m.Reminders) > 0
	case SystemWorkerResult:
		for _, r := range m.Results {
			if r.Task == "" || r.Status == "" || r.Report == "" {
				return false
			}
		}
		return len(m.Results) > 0
	case SystemWorkerApproval, SystemWorkerQuestion:
		return m.Interaction != nil && m.Interaction.Handle != "" && m.Interaction.NativeID != ""
	case SystemCommandResult:
		return m.Command != nil && m.Command.Handle != "" && m.Command.State != ""
	case SystemContinuityReview:
		return m.Review != nil && m.Review.Turn != "" && m.Review.Session != ""
	}
	return false
}

func (s SystemSource) Scheduled() bool {
	return s == SystemReminder || s == SystemCallback || s == SystemContinuityReview
}

// Fingerprint binds the producer facts, including routing and authority references.
// Keep the original JSON digest for untyped, frozen messages during upgrade.
func (m SystemMessage) Fingerprint() string {
	if m.LegacyBody() {
		return WorkFingerprint(m)
	}
	m.Text = ""
	return systemDigestPrefix + WorkFingerprint(struct {
		SystemMessage
		Provider string
	}{m, m.ReportRuntime})
}

// SameSystemIntent is only for an existing receipt with matching ID and
// source. A legacy SHA-256 digest has no comparable semantic payload. It
// remains a no-replay fence, never permission for a fresh submission.
func SameSystemIntent(old, current string) bool {
	return old == current || len(old) == sha256.Size*2 && strings.HasPrefix(current, systemDigestPrefix)
}

const systemDigestPrefix = "event1:"

// NativeInput is an independent input, never appended to a user's prompt.
func (m SystemMessage) NativeInput() Submission {
	return Submission{ID: m.ID, SystemSource: m.Source, OriginRequests: append([]string(nil), m.OriginRequests...),
		Text: m.modelText(), HostNotice: true, SystemOwner: m.RuntimeOwner, Scheduled: m.Source.Scheduled(), SystemFingerprint: m.Fingerprint()}
}

// WorkerInteractionMessageID preserves pre-unification notice identities.
func WorkerInteractionMessageID(kind, nativeID string) string {
	sum := sha256.Sum256([]byte(kind + ":" + nativeID))
	return fmt.Sprintf("worker-interaction-%x", sum[:])
}

// SystemDelivery is the single resident input port for system producers. Native
// adapters implement the same port as the transport below resident admission.
type SystemDelivery interface {
	SubmitSystem(context.Context, SystemMessage) (Receipt, error)
	SystemReceipt(string) Receipt
}

// ErrSystemDispatchExpired proves that the current attempt was stopped before
// native dispatch. It does not cancel a request already sent.
var ErrSystemDispatchExpired = errors.New("system dispatch deadline passed")

type systemDispatchDeadlineKey struct{}

// WithSystemDispatchDeadline carries host admission policy without shortening
// transport observation or changing the identity of the original message.
func WithSystemDispatchDeadline(ctx context.Context, deadline time.Time, now func() time.Time) context.Context {
	if deadline.IsZero() {
		return ctx
	}
	return context.WithValue(ctx, systemDispatchDeadlineKey{}, func() time.Duration { return deadline.Sub(now()) })
}

func SystemDispatchExpired(ctx context.Context) bool {
	left, ok := SystemDispatchTimeLeft(ctx)
	return ok && left <= 0
}

// SystemDispatchTimeLeft bounds waiting for transport admission.
func SystemDispatchTimeLeft(ctx context.Context) (time.Duration, bool) {
	remaining, ok := ctx.Value(systemDispatchDeadlineKey{}).(func() time.Duration)
	if !ok {
		return 0, false
	}
	return remaining(), true
}

// BusinessWake classifies known resident work for observation only. Unknown
// legacy provenance and maintenance invitations cannot supply work evidence.
func (s SystemSource) BusinessWake() bool {
	switch s {
	case SystemWorkerResult, SystemWorkerApproval, SystemWorkerQuestion, SystemReminder, SystemCallback, SystemCommandResult:
		return true
	}
	return false
}
