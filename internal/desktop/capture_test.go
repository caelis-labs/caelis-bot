package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/screeninput"
)

type captureBoundaryProbe struct {
	captureFake
	notify func()
}

func (d *captureBoundaryProbe) captureCommand(int)      { d.notify() }
func (d *captureBoundaryProbe) captureAvailability(any) { d.notify() }
func (d *captureBoundaryProbe) captureReceipt(any)      { d.notify() }

func TestCaptureNativeDeliveryCannotHoldProductState(t *testing.T) {
	for _, operation := range []string{"command", "availability", "receipt"} {
		t.Run(operation, func(t *testing.T) {
			s := newService(&memoryStore{value: defaults()})
			if err := s.configureCapture(filepath.Join(t.TempDir(), "Captures")); err != nil {
				t.Fatal(err)
			}
			s.capture.preferences.Enabled = true
			entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
			d := &captureBoundaryProbe{notify: func() { close(entered); <-release }}
			s.native = d
			go func() {
				switch operation {
				case "command":
					s.CaptureScreen()
				case "availability":
					s.refreshCapture()
				case "receipt":
					s.publishCaptureReceipt("original", "unknown", "native.capture.unknown")
				}
				close(done)
			}()
			defer func() { close(release); <-done }()
			<-entered
			read := make(chan CapturePreferences, 1)
			go func() { read <- s.CapturePreferences() }()
			select {
			case v := <-read:
				if !v.Enabled {
					t.Fatal("capture delivery changed the feature preference")
				}
			case <-time.After(time.Second):
				t.Fatal("blocked native capture delivery froze unrelated product state")
			}
		})
	}
}

type captureFake struct {
	fakeDriver
	keys         [2]Shortcut
	receipts     []map[string]string
	restored     []screeninput.Record
	availability string
	commands     []int
	enabled      bool
	includeBot   bool
	failKind     int
}

func (d *captureFake) registerCaptureShortcut(v Shortcut, k int) error {
	if d.failKind == k+1 {
		d.failKind = 0
		return errors.New("registration failed")
	}
	d.keys[k] = v
	return nil
}
func (d *captureFake) captureCommand(k int)                   { d.commands = append(d.commands, k) }
func (d *captureFake) captureEnabled(v bool)                  { d.enabled = v }
func (d *captureFake) captureIncludeBot(v bool)               { d.includeBot = v }
func (d *captureFake) captureAvailability(v any)              { d.availability = v.(map[string]string)["state"] }
func (d *captureFake) captureReceipt(v any)                   { d.receipts = append(d.receipts, v.(map[string]string)) }
func (d *captureFake) restoreCaptures(v []screeninput.Record) { d.restored = v }
func captureFixture(t *testing.T) (*Service, *captureFake, string) {
	t.Helper()
	s := newService(&memoryStore{value: defaults()})
	root := filepath.Join(t.TempDir(), "Captures")
	if err := s.configureCapture(root); err != nil {
		t.Fatal(err)
	}
	d := &captureFake{fakeDriver: fakeDriver{displays: []Rect{{0, 0, 1440, 900}}}}
	if s.capture.preferences.Enabled != (runtime.GOOS != "windows") {
		t.Fatal("unexpected capture default")
	}
	s.start(d)
	if !s.CapturePreferences().Enabled {
		if _, err := s.SetCaptureEnabled(true); err != nil {
			t.Fatal(err)
		}
	}
	id := "capture-fixture-1"
	dir := filepath.Join(root, id)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(screeninput.Snapshot{ID: id, Version: 1, Source: "clipboard"})
	if err := os.WriteFile(filepath.Join(dir, "capture.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, "selection.png"))
	if err != nil {
		t.Fatal(err)
	}
	if err = png.Encode(f, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	f.Close()
	return s, d, id
}
func TestCaptureDefaultsAndShortcutCollisions(t *testing.T) {
	s, d, _ := captureFixture(t)
	if d.keys[0].Key != "F1" || d.keys[1].Key != "F3" {
		t.Fatal("wrong screenshot defaults")
	}
	if _, err := s.SavePasteShortcut(d.keys[0]); err == nil {
		t.Fatal("paste displaced screenshot shortcut")
	}
	for _, v := range []Shortcut{{Key: "KeyA"}, {Key: "KeyA", Shift: true}, {Key: ""}, {Key: "F13"}} {
		if validateCaptureShortcut(v) == nil {
			t.Fatal("unsafe shortcut", v)
		}
	}
	if validateCaptureShortcut(Shortcut{Key: "F1"}) != nil {
		t.Fatal("function key rejected")
	}
	old := d.keys[0]
	blocker := filepath.Join(t.TempDir(), "file")
	os.WriteFile(blocker, nil, 0600)
	s.capture.files[0] = filepath.Join(blocker, "settings.json")
	if _, err := s.SaveCaptureShortcut(Shortcut{Enabled: true, Key: "F2"}); err == nil || d.keys[0] != old {
		t.Fatal("failed preference save displaced shortcut")
	}
}
func TestCaptureFeatureGatePersistsAndRetainsHistory(t *testing.T) {
	s, d, id := captureFixture(t)
	if !s.CapturePreferences().Enabled {
		t.Fatal("fixture did not enable capture")
	}
	s.CaptureScreen()
	s.PasteImage()
	s.ToggleImagePins()
	if len(d.commands) != 3 {
		t.Fatal("enabled commands missing", d.commands)
	}
	if _, err := s.SetCaptureEnabled(false); err != nil {
		t.Fatal(err)
	}
	if d.enabled || d.keys[0].Enabled || d.keys[1].Enabled || s.CapturePreferences().Enabled {
		t.Fatal("native capture still enabled")
	}
	s.CaptureScreen()
	s.PasteImage()
	s.ToggleImagePins()
	if len(d.commands) != 3 {
		t.Fatal("disabled command reached native")
	}
	s.capture.submit = func(context.Context, api.Submission, []api.InputFile) (api.Receipt, error) {
		t.Fatal("disabled capture dispatched")
		return api.Receipt{}, nil
	}
	s.sendCapture(id)
	if _, err := os.Stat(filepath.Join(s.capture.root, id)); err != nil {
		t.Fatal("unsent document removed", err)
	}
	if _, err := s.SaveCaptureShortcut(Shortcut{Enabled: true, Key: "F2"}); err != nil {
		t.Fatal(err)
	}
	if d.keys[0].Enabled {
		t.Fatal("shortcut reactivated through editor")
	}
	restarted := newService(&memoryStore{value: defaults()})
	if err := restarted.configureCapture(s.capture.root); err != nil {
		t.Fatal(err)
	}
	next := &captureFake{fakeDriver: fakeDriver{displays: []Rect{{0, 0, 1440, 900}}}}
	restarted.start(next)
	if restarted.CapturePreferences().Enabled || next.keys[0].Enabled || next.keys[1].Enabled {
		t.Fatal("disabled restart restored entry")
	}
	if _, err := restarted.SetCaptureEnabled(true); err != nil {
		t.Fatal(err)
	}
	if !next.enabled || !next.keys[0].Enabled || !next.keys[1].Enabled || next.keys[0].Key != "F2" {
		t.Fatal("reopen did not restore saved shortcuts", next.keys)
	}
}
func TestCaptureEnableFailureRollsBack(t *testing.T) {
	s, d, _ := captureFixture(t)
	if _, err := s.SetCaptureEnabled(false); err != nil {
		t.Fatal(err)
	}
	d.failKind = 2
	if _, err := s.SetCaptureEnabled(true); err == nil {
		t.Fatal("expected native registration failure")
	}
	if s.CapturePreferences().Enabled || d.keys[0].Enabled || d.keys[1].Enabled {
		t.Fatal("failed enable leaked registration")
	}
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0600); err != nil {
		t.Fatal(err)
	}
	s.capture.preferenceFile = filepath.Join(blocker, "settings.json")
	if _, err := s.SetCaptureEnabled(true); err == nil {
		t.Fatal("expected durable save failure")
	}
	if s.CapturePreferences().Enabled || d.keys[0].Enabled || d.keys[1].Enabled {
		t.Fatal("failed save enabled capture")
	}
}
func TestCaptureDisableCancelsAdmittedSendWithoutRetry(t *testing.T) {
	s, _, id := captureFixture(t)
	s.capture.capability = func(context.Context) (api.ImageInputCapability, error) {
		return api.ImageInputCapability{State: "supported"}, nil
	}
	entered := make(chan struct{})
	done := make(chan struct{})
	calls := 0
	s.capture.submit = func(ctx context.Context, in api.Submission, _ []api.InputFile) (api.Receipt, error) {
		calls++
		close(entered)
		<-ctx.Done()
		return api.Receipt{ID: in.ID, Outcome: "unknown"}, ctx.Err()
	}
	go func() { s.sendCapture(id); close(done) }()
	<-entered
	if _, err := s.SetCaptureEnabled(false); err != nil {
		t.Fatal(err)
	}
	<-done
	r, err := screeninput.Load(s.capture.root, id)
	if err != nil || r.Outcome != "unknown" || r.RequestID == "" {
		t.Fatal("cancelled remote write lost its uncertain receipt", r, err)
	}
	s.sendCapture(id)
	if calls != 1 {
		t.Fatal("disabled send replayed uncertain write", calls)
	}
}
func TestCaptureLegacyPreferenceRetainsEnablement(t *testing.T) {
	s, _, _ := captureFixture(t)
	if err := os.WriteFile(s.capture.preferenceFile, []byte(`{"includeBackground":false}`), 0600); err != nil {
		t.Fatal(err)
	}
	restored := newService(&memoryStore{value: defaults()})
	if err := restored.configureCapture(s.capture.root); err != nil {
		t.Fatal(err)
	}
	if restored.CapturePreferences().Enabled != (runtime.GOOS != "windows") || restored.CapturePreferences().IncludeBot {
		t.Fatal("legacy preference changed", restored.CapturePreferences())
	}
}
func TestCaptureIncludeBotDefaultsPersistsAndRollsBack(t *testing.T) {
	s, d, _ := captureFixture(t)
	if s.CapturePreferences().IncludeBot || d.includeBot {
		t.Fatal("new install should exclude Bot windows by default")
	}
	prefs, err := s.SetCaptureIncludeBot(true)
	if err != nil || !prefs.IncludeBot || !d.includeBot {
		t.Fatalf("SetCaptureIncludeBot(true) = (%+v, %v), driver=%v", prefs, err, d.includeBot)
	}
	// Toggling capture off and back on must preserve IncludeBot.
	if _, err := s.SetCaptureEnabled(false); err != nil {
		t.Fatal(err)
	}
	if !s.CapturePreferences().IncludeBot {
		t.Fatal("SetCaptureEnabled(false) cleared IncludeBot")
	}
	if _, err := s.SetCaptureEnabled(true); err != nil {
		t.Fatal(err)
	}
	// Restart must reload persisted IncludeBot.
	restarted := newService(&memoryStore{value: defaults()})
	if err := restarted.configureCapture(s.capture.root); err != nil {
		t.Fatal(err)
	}
	if !restarted.CapturePreferences().IncludeBot {
		t.Fatal("restarted service lost IncludeBot preference")
	}
	// Failed persistence must roll back without notifying native driver.
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0600); err != nil {
		t.Fatal(err)
	}
	s.capture.preferenceFile = filepath.Join(blocker, "screen-input.json")
	if _, err := s.SetCaptureIncludeBot(false); err == nil {
		t.Fatal("expected durable save failure")
	}
	if !s.CapturePreferences().IncludeBot || !d.includeBot {
		t.Fatal("failed save mutated IncludeBot state")
	}
}
func TestCaptureUnknownNeverResendsAndReconcilesExactIdentity(t *testing.T) {
	s, d, id := captureFixture(t)
	calls := 0
	request := ""
	s.capture.capability = func(context.Context) (api.ImageInputCapability, error) {
		return api.ImageInputCapability{State: "supported"}, nil
	}
	s.capture.submit = func(_ context.Context, in api.Submission, files []api.InputFile) (api.Receipt, error) {
		calls++
		request = in.ID
		if !in.ScreenInput || len(files) != 1 {
			t.Fatal("wrong capture envelope")
		}
		return api.Receipt{ID: in.ID, Outcome: "unknown"}, nil
	}
	s.sendCapture(id)
	s.sendCapture(id)
	if calls != 1 {
		t.Fatal("uncertain input replayed")
	}
	s.discardCapture(id)
	if _, err := screeninput.Load(s.capture.root, id); err != nil {
		t.Fatal("uncertainty discarded")
	}
	s.capture.receipt = func(string) api.Receipt { return api.Receipt{ID: "unrelated", Outcome: "accepted"} }
	s.refreshCapture()
	if len(screeninput.Pending(s.capture.root)) != 1 || d.availability != "supported" {
		t.Fatal("unrelated receipt consumed capture")
	}
	s.capture.receipt = func(string) api.Receipt { return api.Receipt{ID: request, Outcome: "accepted"} }
	s.refreshCapture()
	if _, err := os.Stat(filepath.Join(s.capture.root, id)); !os.IsNotExist(err) {
		t.Fatal("confirmed capture not cleaned", err)
	}
	if d.receipts[len(d.receipts)-1]["outcome"] != "accepted" {
		t.Fatal("late acceptance not presented")
	}
}
func TestCaptureLateTimeoutCannotDowngradeAcceptance(t *testing.T) {
	s, d, id := captureFixture(t)
	s.capture.submit = func(_ context.Context, in api.Submission, _ []api.InputFile) (api.Receipt, error) {
		r, err := screeninput.Load(s.capture.root, id)
		if err != nil || r.RequestID != in.ID {
			t.Fatal("dispatch without durable receipt", err)
		}
		s.finishCapture(r, "accepted") // Native event arrives before call timeout.
		return api.Receipt{ID: in.ID, Outcome: "unknown"}, nil
	}
	s.sendCapture(id)
	if _, err := os.Stat(filepath.Join(s.capture.root, id)); !os.IsNotExist(err) {
		t.Fatal("sender left confirmed image files", err)
	}
	for _, r := range d.receipts {
		if r["outcome"] != "accepted" {
			t.Fatal("late timeout downgraded confirmation")
		}
	}
}
func TestCaptureRejectedRetryAndRestartRetainImages(t *testing.T) {
	s, _, id := captureFixture(t)
	ids := []string{}
	s.capture.submit = func(_ context.Context, in api.Submission, _ []api.InputFile) (api.Receipt, error) {
		ids = append(ids, in.ID)
		return api.Receipt{ID: in.ID, Outcome: "rejected"}, nil
	}
	s.sendCapture(id)
	if len(screeninput.Pending(s.capture.root)) != 1 {
		t.Fatal("rejected draft lost")
	}
	next := newService(&memoryStore{value: defaults()})
	if err := next.configureCapture(s.capture.root); err != nil {
		t.Fatal(err)
	}
	d := &captureFake{fakeDriver: fakeDriver{displays: []Rect{{0, 0, 1440, 900}}}}
	next.start(d)
	if len(d.restored) != 1 || d.restored[0].Outcome != "rejected" || len(ids) != 1 {
		t.Fatal("restore sent or lost input")
	}
	s.sendCapture(id)
	if len(ids) != 2 || ids[0] == ids[1] {
		t.Fatal("explicit retry reused rejected identity")
	}
	s.discardCapture(id)
	if _, err := os.Stat(filepath.Join(s.capture.root, id)); !os.IsNotExist(err) {
		t.Fatal("discard failed")
	}
}

func TestCaptureStorageFailureDoesNotRemoveLocalShortcuts(t *testing.T) {
	root := filepath.Join(t.TempDir(), "blocked")
	if err := os.WriteFile(root, nil, 0600); err != nil {
		t.Fatal(err)
	}
	s := newService(&memoryStore{value: defaults()})
	if err := s.configureCapture(root); err == nil {
		t.Fatal("expected capture storage failure")
	}
	if s.capture.shortcuts[0].Shortcut.Key != "F1" || s.capture.shortcuts[1].Shortcut.Key != "F3" {
		t.Fatal("Ask Bot storage failure disabled capture/clipboard")
	}
}

// Exercise the same backend wiring as the native product, including its outbox.
type captureRuntime struct {
	api.Engine
	snapshot api.Snapshot
	submit   func(api.Submission) api.Receipt
}

func (e *captureRuntime) Snapshot() api.Snapshot { return e.snapshot }
func (e *captureRuntime) ImageInput(context.Context) (api.ImageInputCapability, error) {
	return api.ImageInputCapability{State: "supported"}, nil
}
func (e *captureRuntime) Submit(_ context.Context, in api.Submission, _ []api.InputFile) (api.Receipt, error) {
	return e.submit(in), nil
}

type captureReceiptRuntime struct {
	captureRuntime
	receipt api.Receipt
}

func (e *captureReceiptRuntime) ReadSubmissionReceipt(id string) api.Receipt {
	if id == e.receipt.ID {
		return e.receipt
	}
	return api.Receipt{}
}

func TestCaptureRecoveryReadsOriginalReceiptAfterRestart(t *testing.T) {
	for _, outcome := range []string{"accepted", "rejected"} {
		t.Run(outcome, func(t *testing.T) {
			s, _, id := captureFixture(t)
			var request string
			s.capture.submit = func(_ context.Context, in api.Submission, _ []api.InputFile) (api.Receipt, error) {
				request = in.ID
				return api.Receipt{ID: "unrelated", Outcome: outcome}, nil
			}
			s.sendCapture(id)
			engine := &captureReceiptRuntime{}
			engine.snapshot.LastReceipt = api.Receipt{ID: "later", Outcome: "accepted"}
			engine.submit = func(api.Submission) api.Receipt {
				t.Fatal("restoration replayed the capture")
				return api.Receipt{}
			}
			next := newService(&memoryStore{value: defaults()})
			if err := next.configureCapture(s.capture.root); err != nil {
				t.Fatal(err)
			}
			next.configureCaptureBackend(backend.NewService(engine, nil, nil, nil, nil))
			d := &captureFake{fakeDriver: fakeDriver{displays: []Rect{{0, 0, 1440, 900}}}}
			next.start(d)
			if len(d.restored) != 1 || d.restored[0].Outcome != "unknown" || d.restored[0].RequestID != request || request == "" {
				t.Fatal("mismatched submission receipt settled or replaced the original request")
			}
			for _, receipt := range []api.Receipt{{}, {ID: request, Outcome: "unknown", Pending: true}, {ID: request, Outcome: outcome, Pending: true}} {
				engine.receipt = receipt
				next.refreshCapture()
				r, err := screeninput.Load(s.capture.root, id)
				if err != nil || r.Outcome != "unknown" || r.RequestID != request || len(d.receipts) != 0 {
					t.Fatal("missing or pending evidence changed an uncertain capture", err)
				}
			}
			engine.receipt = api.Receipt{ID: request, ChatOwner: "original", Outcome: outcome}
			next.refreshCapture()
			next.refreshCapture()
			if len(d.receipts) != 1 || d.receipts[0]["outcome"] != outcome {
				t.Fatal("original receipt did not settle exactly once", d.receipts)
			}
			if outcome == "accepted" {
				if _, err := os.Stat(filepath.Join(s.capture.root, id)); !os.IsNotExist(err) {
					t.Fatal("confirmed capture still present", err)
				}
			} else if pending := screeninput.Pending(s.capture.root); len(pending) != 1 || pending[0].Outcome != "rejected" || pending[0].RequestID != request {
				t.Fatal("rejected capture lost its original receipt or image")
			}
		})
	}
}

func TestCaptureReconciliationIgnoresBackendOutbox(t *testing.T) {
	for _, outcome := range []string{"unknown", "rejected"} {
		t.Run(outcome, func(t *testing.T) {
			s, d, id := captureFixture(t)
			engine := &captureRuntime{}
			back := backend.NewService(engine, nil, nil, nil, nil)
			s.configureCaptureBackend(back)
			var request string
			checkKept := func(want string) {
				t.Helper()
				r, err := screeninput.Load(s.capture.root, id)
				if err != nil || r.Outcome != want {
					t.Fatalf("capture lost authority boundary: %+v %v, want %s", r, err, want)
				}
				for _, receipt := range d.receipts {
					if receipt["outcome"] == "accepted" {
						t.Fatal("optimistic item closed capture")
					}
				}
			}
			engine.submit = func(in api.Submission) api.Receipt {
				request = in.ID
				projected := back.Snapshot()
				if len(projected.Items) != 1 || projected.Items[0].ID != "outgoing:"+in.ID || projected.Items[0].Status != "sending" {
					t.Fatal("fixture missed real staged outbox", projected.Items)
				}
				s.refreshCapture()
				checkKept("unknown")
				return api.Receipt{ID: in.ID, Outcome: outcome}
			}
			s.sendCapture(id)
			checkKept(outcome)
			s.refreshCapture()
			checkKept(outcome)
			if outcome == "unknown" {
				engine.snapshot.Items = []api.Item{{ID: "native-input", Kind: "user", RequestID: request}}
				s.refreshCapture()
				if _, err := os.Stat(filepath.Join(s.capture.root, id)); !os.IsNotExist(err) {
					t.Fatal("native acceptance did not clean capture", err)
				}
				if d.receipts[len(d.receipts)-1]["outcome"] != "accepted" {
					t.Fatal("native acceptance not presented")
				}
			}
		})
	}
}

func TestCaptureInvalidExportReturnsEditableDraft(t *testing.T) {
	for _, invalid := range []string{"note", "image"} {
		for _, receipt := range []string{"", "unknown", "corrupt"} {
			t.Run(invalid+"/"+receipt, func(t *testing.T) {
				s, d, id := captureFixture(t)
				dir := filepath.Join(s.capture.root, id)
				if receipt != "" {
					data := []byte(`{"requestId":"screen-uncertain","outcome":"unknown"}`)
					if receipt == "corrupt" {
						data = []byte("corrupt")
					}
					if err := os.WriteFile(filepath.Join(dir, "receipt.json"), data, 0600); err != nil {
						t.Fatal(err)
					}
				}
				if invalid == "note" {
					data, _ := json.Marshal(screeninput.Snapshot{Version: 1, ID: id, Source: "clipboard", Note: strings.Repeat("汉", 1366)})
					if err := os.WriteFile(filepath.Join(dir, "capture.json"), data, 0600); err != nil {
						t.Fatal(err)
					}
				} else if err := os.Remove(filepath.Join(dir, "selection.png")); err != nil {
					t.Fatal(err)
				}
				s.capture.submit = func(context.Context, api.Submission, []api.InputFile) (api.Receipt, error) {
					t.Fatal("invalid or uncertain capture dispatched")
					return api.Receipt{}, nil
				}
				s.sendCapture(id)
				want := "draft"
				if receipt != "" {
					want = "unknown"
				}
				if len(d.receipts) != 1 || d.receipts[0]["outcome"] != want {
					t.Fatalf("receipt = %v, want %s", d.receipts, want)
				}
				s.discardCapture(id)
				_, err := os.Stat(dir)
				if receipt == "" && !os.IsNotExist(err) || receipt != "" && err != nil {
					t.Fatal("wrong invalid-export retention", err)
				}
			})
		}
	}
}

func TestDiscardInvalidUnsubmittedCapture(t *testing.T) {
	s, _, id := captureFixture(t)
	dir := filepath.Join(s.capture.root, id)
	if err := os.WriteFile(filepath.Join(dir, "capture.json"), []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	s.discardCapture(id)
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("invalid unsubmitted export orphaned", err)
	}
}

func TestCaptureIgnoresRetiredPreferencesAndFailsClosed(t *testing.T) {
	s, _, _ := captureFixture(t)
	for _, old := range []string{`{"includeBackground":true}`, `{"enabled":false,"includeBackground":true}`} {
		if err := os.WriteFile(s.capture.preferenceFile, []byte(old), 0600); err != nil {
			t.Fatal(err)
		}
		restored := newService(&memoryStore{value: defaults()})
		if err := restored.configureCapture(s.capture.root); err != nil {
			t.Fatal(err)
		}
		preferences := restored.CapturePreferences()
		if preferences.Enabled != (runtime.GOOS != "windows" && !strings.Contains(old, `"enabled":false`)) {
			t.Fatal("feature gate changed", preferences)
		}
		data, _ := json.Marshal(preferences)
		if strings.Contains(string(data), "includeBackground") {
			t.Fatal("retired preference exposed", string(data))
		}
	}
	if err := os.WriteFile(s.capture.preferenceFile, []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.configureCapture(s.capture.root); err != nil {
		t.Fatal(err)
	}
	if v := s.CapturePreferences(); v.Enabled || v.Notice == "" {
		t.Fatal("unreadable preference did not fail closed", v)
	}
}

func TestCaptureDisabledBeforeAdmissionReturnsEditableDraft(t *testing.T) {
	s, d, id := captureFixture(t)
	s.capture.submit = func(context.Context, api.Submission, []api.InputFile) (api.Receipt, error) {
		t.Fatal("disabled capture dispatched")
		return api.Receipt{}, nil
	}
	if _, err := s.SetCaptureEnabled(false); err != nil {
		t.Fatal(err)
	}
	s.sendCapture(id)
	record, err := screeninput.Load(s.capture.root, id)
	if err != nil || record.Outcome != "draft" || record.RequestID != "" {
		t.Fatal(record, err)
	}
	if len(d.receipts) != 1 || d.receipts[0]["outcome"] != "draft" {
		t.Fatal("editor left pending", d.receipts)
	}
	if _, err := s.SetCaptureEnabled(true); err != nil {
		t.Fatal(err)
	}
	s.capture.submit = func(_ context.Context, in api.Submission, _ []api.InputFile) (api.Receipt, error) {
		return api.Receipt{ID: in.ID, Outcome: "accepted"}, nil
	}
	s.sendCapture(id)
	if d.receipts[len(d.receipts)-1]["outcome"] != "accepted" {
		t.Fatal("restored capture unusable", d.receipts)
	}
}

func TestCaptureMenuObservesCommittedGateBeforeSaveReturns(t *testing.T) {
	s, d, _ := captureFixture(t)
	var observed []bool
	s.captureMenuChanged = func() { observed = append(observed, s.CapturePreferences().Enabled) }
	for _, enabled := range []bool{false, true} {
		if _, err := s.SetCaptureEnabled(enabled); err != nil {
			t.Fatal(err)
		}
		if observed[len(observed)-1] != enabled || d.enabled != enabled {
			t.Fatal("menu did not receive committed feature gate", observed)
		}
	}
	d.failKind = 1
	if _, err := s.SetCaptureEnabled(false); err == nil {
		t.Fatal("fixture should fail shortcut registration")
	}
	if !observed[len(observed)-1] {
		t.Fatal("failed save hid enabled capture menu")
	}
	if d.keys[0].Key != "F1" || d.keys[1].Key != "F3" {
		t.Fatal("menu changed shortcut preferences")
	}
}
