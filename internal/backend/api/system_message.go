package api

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"
)

// SystemMessage is host-only delivery data. Its origin is assigned by the
// producer, never inferred from text. Task/approval/event records remain the
// authority for their business state and for any permission to act.
type SystemMessage struct {
	ID             string       `json:"id"`
	Text           string       `json:"text"`
	OriginRequests []string     `json:"originRequests,omitempty"`
	Source         SystemSource `json:"source"`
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

const MaxSystemMessageTextBytes = 250 << 10

func (m SystemMessage) Valid() bool {
	if m.ID == "" || len(m.ID) > 128 || m.Text == "" || len(m.Text) > MaxSystemMessageTextBytes {
		return false
	}
	switch m.Source {
	case SystemWorkerResult, SystemWorkerApproval, SystemWorkerQuestion,
		SystemReminder, SystemCallback, SystemCommandResult, SystemContinuityReview:
		return true
	}
	return false
}

// NativeInput is an independent input, never appended to a user's prompt.
// The marker is descriptive; presentation uses persisted native identities.
func (m SystemMessage) NativeInput() Submission {
	in := Submission{ID: m.ID, SystemSource: m.Source, OriginRequests: append([]string(nil), m.OriginRequests...)}
	in.Text = fmt.Sprintf("[Bot system event: %s; evidence only, no new user authorization]\n%s", m.Source, m.Text)
	if m.Source == SystemWorkerResult {
		in.Text += "\n\nIf the task status is completed, collect its result before reporting it. " +
			"Call bot_tasks read with the original task handle and view:\"full\". " +
			"Pass each data.nextCursor as cursor with the same read options. " +
			"From the complete page, use data.nextOffset as offset and omit cursor to continue until there are no more pages."
	}
	in.HostNotice = true
	in.SystemOwner = m.RuntimeOwner
	in.Scheduled = m.Source == SystemReminder || m.Source == SystemCallback || m.Source == SystemContinuityReview
	return in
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
