package desktop

import (
	"context"
	"errors"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/taskterminal"
)

type taskFakeDriver struct {
	*fakeDriver
	updates             int
	failure, opening    string
	confirmationPrompts int
	dismissed           []string
}

func (d *taskFakeDriver) tasks(string)                        { d.updates++ }
func (d *taskFakeDriver) notify(string, string, string, bool) {}
func (d *taskFakeDriver) dismissNotification(id string)       { d.dismissed = append(d.dismissed, id) }
func (d *taskFakeDriver) notificationStatus() string          { return "authorized" }
func (d *taskFakeDriver) configureNotifications()             {}
func (d *taskFakeDriver) taskFailure(message string)          { d.failure = message }
func (d *taskFakeDriver) taskOpening(id, message string) {
	d.opening = id
	if id != "" && message != "" {
		d.confirmationPrompts++
	}
}

type taskControllerStub struct {
	click   func(context.Context, string) error
	choice  func(context.Context, string, string) error
	cancels int
}

func (w *taskControllerStub) Click(ctx context.Context, id string) error { return w.click(ctx, id) }
func (w *taskControllerStub) ClickWithTerminal(ctx context.Context, id, terminal string) error {
	return w.choice(ctx, id, terminal)
}
func (w *taskControllerStub) CancelAll() { w.cancels++ }

func taskService(t *testing.T) (*Service, *taskFakeDriver) {
	t.Helper()
	s := newService(&memoryStore{value: defaults()})
	d := &taskFakeDriver{fakeDriver: &fakeDriver{displays: []Rect{{0, 40, 1440, 860}}}}
	s.start(d)
	t.Cleanup(s.shutdown)
	return s, d
}
func TestTaskBubblesArePassiveAndDispatchOnlyOwnedTarget(t *testing.T) {
	s, d := taskService(t)
	clicks := 0
	w := &taskControllerStub{click: func(_ context.Context, id string) error {
		clicks++
		if id != "owned" {
			t.Fatal("foreign task dispatched")
		}
		return nil
	}}
	s.taskWindows = w
	previews := []api.TaskPreview{{ID: "owned", Prompt: "Private task"}}
	s.observeTasks(previews)
	s.observeTasks(previews)
	if d.updates != 1 || clicks != 0 {
		t.Fatal("passive projection dispatched work")
	}
	if s.openTask(t.Context(), "foreign") == nil || clicks != 0 {
		t.Fatal("unowned task accepted")
	}
	if err := s.OpenTaskTerminal("owned"); err != nil || clicks != 1 {
		t.Fatal(err, clicks)
	}
	s.taskWindows.CancelAll()
	if w.cancels != 1 {
		t.Fatal("cancellation not sent to controller")
	}
	s.shutdown()
	if s.openTask(t.Context(), "owned") == nil || clicks != 1 {
		t.Fatal("stopped app dispatched work")
	}
}

func TestTaskUnknownNotificationClearsWhenOriginalStatusRecovers(t *testing.T) {
	s, d := taskService(t)
	s.observeTasks([]api.TaskPreview{{ID: "original", Status: "unknown"}})
	s.observeTasks([]api.TaskPreview{{ID: "original", Status: "working"}})
	s.observeTasks([]api.TaskPreview{{ID: "original", Status: "completed"}})
	if len(d.dismissed) != 1 || d.dismissed[0] != "task-unknown-original" {
		t.Fatal("stale unknown notice remained", d.dismissed)
	}
}
func TestTaskUnknownNotificationClearsOnNewExecutionButNotOldOutcome(t *testing.T) {
	s, d := taskService(t)
	a := api.TaskPreview{ID: "original", Status: "unknown", NoticeGeneration: "generation-A", NoticeClaimed: true}
	b := api.TaskPreview{ID: "original", Status: "unknown", NoticeGeneration: "generation-B"}
	s.observeTasks([]api.TaskPreview{a})
	s.observeTasks([]api.TaskPreview{b}) // Same visible status, new original execution.
	if len(d.dismissed) != 1 || d.dismissed[0] != "task-unknown-original" {
		t.Fatal("old generation notice remained", d.dismissed)
	}
	s.observeTasks([]api.TaskPreview{b}) // A late A native outcome is fenced upstream.
	if len(d.dismissed) != 1 {
		t.Fatal("same generation dismissed twice", d.dismissed)
	}
	b.Status = "completed"
	s.observeTasks([]api.TaskPreview{b})
	if len(d.dismissed) != 2 || d.dismissed[1] != "task-unknown-original" {
		t.Fatal("current generation recovery did not clear notice", d.dismissed)
	}
}
func TestTaskUnknownNotificationClearsStalePriorGenerationOnRestart(t *testing.T) {
	s, d := taskService(t)
	s.observeTasks([]api.TaskPreview{{ID: "original", Status: "unknown", NoticeGeneration: "generation-B"}})
	if len(d.dismissed) != 1 || d.dismissed[0] != "task-unknown-original" {
		t.Fatal("prior process notice remained during B grace", d.dismissed)
	}
}
func TestWindowFailureProjectionKeepsPrivateDetailsOutOfPrompt(t *testing.T) {
	s, d := taskService(t)
	cause := errors.New("private runtime detail")
	reports := 0
	s.taskError = func(_ string, err error) {
		if err != cause {
			t.Fatal(err)
		}
		reports++
	}
	s.taskWindowChanged("owned", taskterminal.WindowEvent{Revision: 1, Phase: taskterminal.WindowUncertain, Err: cause})
	if reports != 1 || d.failure == "" || d.failure == cause.Error() {
		t.Fatal("private failure projection", reports, d.failure)
	}
}
