package headless

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/app"
	"github.com/caelis-labs/caelis-bot/internal/managedupdate"
)

func TestManagedAdmissionAllowsOpenSSEButDrainsWrites(t *testing.T) {
	h := &managedHost{ready: true}
	for _, method := range []string{"GET", "POST"} {
		entered, finish, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
		handler := h.handler(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { close(entered); <-finish }))
		go func() {
			handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(method, "http://localhost/events", nil))
			close(done)
		}()
		<-entered
		locked := h.gate.TryLock()
		if locked {
			h.gate.Unlock()
		}
		close(finish)
		<-done
		if locked != (method == "GET") {
			t.Fatal("wrong update admission", method)
		}
	}
	h.frozen = true
	w := httptest.NewRecorder()
	h.handler(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("frozen write reached service") })).ServeHTTP(w, httptest.NewRequest("POST", "http://localhost/command", nil))
	if w.Code != 503 {
		t.Fatal(w.Code)
	}
}

type handoffApp struct {
	manual, idle int
	err          error
}

func (a *handoffApp) PrepareManualUpdate() error { a.manual++; return a.err }
func (a *handoffApp) PrepareIdleUpdate() error   { a.idle++; return a.err }

type handoffSurface struct {
	idle       bool
	checkpoint error
}

func (s handoffSurface) UpdateQuiescent() bool      { return s.idle }
func (s handoffSurface) CheckpointForUpdate() error { return s.checkpoint }

func TestManagedHandoffPreservesInstallIntent(t *testing.T) {
	legacy := managedupdate.Status{
		Mode: "managed", State: "waiting_idle", BootID: "current-boot", TransactionID: "original-install",
	}
	for _, test := range []struct {
		name, when, reason string
		status             managedupdate.Status
		view               handoffSurface
		coreErr            error
		manual, idle       int
	}{
		{name: "manual accepts original unknowns", when: managedupdate.InstallNow, manual: 1},
		{name: "idle waits for unknowns", when: managedupdate.InstallIdle, reason: "operation_unconfirmed"},
		{name: "idle uses stricter application guard", when: managedupdate.InstallIdle, view: handoffSurface{idle: true}, idle: 1},
		{name: "manual requires durable checkpoint", when: managedupdate.InstallNow, view: handoffSurface{checkpoint: errors.New("disk full")}, reason: "operation_unconfirmed"},
		{name: "manual still hands off channels", when: managedupdate.InstallNow, coreErr: app.ErrManagedChannelHandoff, reason: "channel_handoff_required", manual: 1},
		{name: "legacy manual transaction", status: legacy, manual: 1},
		{name: "legacy scheduled transaction", status: managedupdate.Status{Mode: legacy.Mode, State: legacy.State, BootID: legacy.BootID, TransactionID: legacy.TransactionID, Scheduled: true}, reason: "operation_unconfirmed"},
		{name: "legacy mismatched transaction", status: managedupdate.Status{Mode: legacy.Mode, State: legacy.State, BootID: legacy.BootID, TransactionID: "different"}, reason: "operation_unconfirmed"},
	} {
		t.Run(test.name, func(t *testing.T) {
			core := &handoffApp{err: test.coreErr}
			request := managedupdate.Handoff{When: test.when, BootID: legacy.BootID, TransactionID: legacy.TransactionID}
			reason := prepareManagedHandoff(request, func() managedupdate.Status { return test.status }, core, test.view)
			if reason != test.reason || core.manual != test.manual || core.idle != test.idle {
				t.Fatal(reason, *core)
			}
		})
	}
}
