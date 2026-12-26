package codex

import (
	"context"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/diagnosticlog"
)

func TestWorkerDispatchWithoutCaption(t *testing.T) {
	for _, name := range []string{"images", "document", "idle"} {
		t.Run(name, func(t *testing.T) {
			s, f, d, m := taskPair(t)
			var files []api.InputFile
			var previous api.Task
			switch name {
			case "images":
				sendSynthetic(t, s, "prior-user-input")
				previous = newTask(t, m, "prior-task-create")
				finishTask(s, f, previous.ID, "completed")
				finishRoot(f)
				awaitState(t, s, func(v api.Snapshot) bool { return v.CanSend && s.WorkStates()[0].Task.Status == "completed" })
				path := filepath.Join(t.TempDir(), "annotated.png")
				out, err := os.Create(path)
				if err != nil {
					t.Fatal(err)
				}
				if err = png.Encode(out, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
					t.Fatal(err)
				}
				if err = out.Close(); err != nil {
					t.Fatal(err)
				}
				for range 5 {
					files = append(files, api.InputFile{Name: filepath.Base(path), Path: path})
				}
			case "document":
				path := filepath.Join(t.TempDir(), "note.txt")
				if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
					t.Fatal(err)
				}
				files = []api.InputFile{{Name: filepath.Base(path), Path: path}}
			}
			if len(files) > 0 {
				r, err := s.Submit(testContext(t), api.Submission{ID: "caption-free-input"}, files)
				if err != nil || r.Outcome != "accepted" {
					t.Fatal(r, err)
				}
			}
			v := newTask(t, m, "caption-free-create")
			starts := 1
			if previous.ID != "" {
				v = previous
				starts++
			}
			in := api.TaskMessage{ID: v.ID, RequestID: "caption-free-send", Prompt: "Continue."}
			for range 2 {
				if got, err := m.SendTask(testContext(t), in); err != nil || got.Outcome != "accepted" {
					t.Fatal(got, err)
				}
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			if d.starts != starts || d.sends != starts+1 {
				t.Fatal(d.starts, d.sends)
			}
		})
	}
}

func TestWorkerDispatchBudget(t *testing.T) {
	s, _, _, _ := taskPair(t)
	for _, tc := range []struct {
		files  []api.InputFile
		budget time.Duration
	}{{nil, api.WorkerAdmissionTimeout}, {[]api.InputFile{{Name: "fixture"}}, api.WorkerAttachmentTimeout}} {
		before := time.Now()
		ctx, cancel := s.dispatchContext(t.Context(), tc.files)
		deadline, ok := ctx.Deadline()
		cancel()
		if !ok || deadline.Before(before.Add(tc.budget)) || deadline.After(time.Now().Add(tc.budget)) {
			t.Fatal("unexpected dispatch budget", deadline.Sub(before))
		}
		parent, stop := context.WithTimeout(t.Context(), time.Second)
		child, done := s.dispatchContext(parent, tc.files)
		want, _ := parent.Deadline()
		got, _ := child.Deadline()
		done()
		stop()
		if !got.Equal(want) {
			t.Fatal("caller deadline changed")
		}
	}
}

func TestWorkerDispatchLostReply(t *testing.T) {
	for _, method := range []string{"thread/start", "turn/start"} {
		t.Run(method, func(t *testing.T) {
			s, f, d, m := taskPair(t)
			dir := t.TempDir()
			s.opts.Diagnostics = diagnosticlog.New(dir)
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			seen := make(chan struct{})
			releaseReply := make(chan struct{})
			f.mu.Lock()
			handle := f.handle
			f.handle = func(msg wireMessage) (any, bool) {
				value, handled := handle(msg)
				if handled && msg.Method == method {
					close(seen)
					// A reply that races cancellation may legitimately win.
					// Keep it off the wire until the caller observes the loss.
					select {
					case <-releaseReply:
					case <-t.Context().Done():
					}
				}
				return value, handled
			}
			f.mu.Unlock()
			in := api.TaskStart{RequestID: "dispatch-timeout", Title: "Fixture", Prompt: "private fixture content"}
			v, err := m.StartTask(ctx, in)
			close(releaseReply)
			if !errors.Is(err, context.DeadlineExceeded) || v.ID == "" || v.Outcome != "unknown" {
				t.Fatal(v, err)
			}
			select {
			case <-seen:
			default:
				t.Fatal("deadline before native dispatch")
			}
			if method == "turn/start" {
				awaitState(t, s, func(api.Snapshot) bool {
					s.mu.Lock()
					defer s.mu.Unlock()
					return s.binding.Tasks[v.ID].Requests[in.RequestID].Outcome == "accepted"
				})
			}
			duplicate, err := m.StartTask(testContext(t), in)
			if err != nil || duplicate.ID != v.ID {
				t.Fatal(duplicate, err)
			}
			if method == "thread/start" && duplicate.Outcome != "unknown" {
				t.Fatal("unbound create was settled", duplicate)
			}
			f.mu.Lock()
			starts, sends := d.starts, d.sends
			f.mu.Unlock()
			if starts != 1 || method == "thread/start" && sends != 0 || method == "turn/start" && sends != 1 {
				t.Fatal(starts, sends)
			}
			data, err := os.ReadFile(filepath.Join(dir, "error.jsonl"))
			if err != nil || !strings.Contains(string(data), `"phase":"`+method+`"`) || !strings.Contains(string(data), `"reason":"deadline"`) || strings.Contains(string(data), in.Prompt) || strings.Contains(string(data), in.RequestID) {
				t.Fatal("missing or unsafe diagnostics", err)
			}
		})
	}
}
