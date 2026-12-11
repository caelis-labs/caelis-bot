package websurface

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"testing/fstest"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/desktop"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
	"github.com/caelis-labs/caelis-bot/internal/weixin"
)

func TestWeixinPauseWriteFailureKeepsOriginalWebReceipt(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("Web service requires Unix private filesystem; Windows uses WSL")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("XDG_DATA_HOME", home)

	root := t.TempDir()
	path := filepath.Join(root, "weixin.json")
	initial := json.RawMessage(`{"version":1,"enabled":true,"binding":"synthetic-pair","botId":"fixture-bot","ownerId":"fixture-owner","baseURL":"https://ilinkai.weixin.qq.com","inputs":{},"outputs":{}}`)
	if err := localstate.WriteConfirmed(path, initial); err != nil {
		t.Fatal(err)
	}

	open := func() (*Server, func()) {
		t.Helper()
		// Open the production services without starting the product or loading credentials.
		core, surface, err := desktop.NewHeadlessProduct(root, nil)
		if err != nil {
			t.Fatal(err)
		}
		s, err := New(Config{Directory: filepath.Join(root, "Web"), Origins: []string{testOrigin}},
			Services{Backend: backend.NewService(testEngine{}, func([]string) ([]api.InputFile, error) { return nil, nil }, nil, nil, nil), Surface: surface},
			fstest.MapFS{"web.html": {Data: []byte("Fixture")}})
		if err != nil {
			_ = core.Close()
			t.Fatal(err)
		}
		return s, func() {
			s.Close()
			if err := core.Close(); err != nil {
				t.Error(err)
			}
		}
	}
	s, closeProduct := open()
	defer func() { closeProduct() }()
	c := pairClient(t, s)
	status := func() weixin.Status {
		t.Helper()
		w := c.request("/api/v1/channels/weixin-status", actionRequest{})
		var body struct{ Value weixin.Status }
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &body) != nil || !body.Value.Paired {
			t.Fatalf("invalid Weixin status: %d %s", w.Code, w.Body)
		}
		return body.Value
	}
	if !status().Enabled {
		t.Fatal("fixture did not start enabled")
	}

	const pausePath = "/api/v1/channels/pause-weixin"
	failed := actionRequest{ID: "original-pause-write-failure"}
	assertUnconfirmed := func() {
		t.Helper()
		w := c.request(pausePath, failed)
		var body map[string]string
		if w.Code != http.StatusConflict || json.Unmarshal(w.Body.Bytes(), &body) != nil ||
			len(body) != 1 || body["error"] != "operation_unconfirmed" {
			t.Fatalf("original pause lost its sanitized unconfirmed response: %d %s", w.Code, w.Body)
		}
		receipt := operationResponse(t, c.s, c, failed.ID)
		if receipt["state"] != "complete" || receipt["error"] != "operation_unconfirmed" || receipt["value"] != nil {
			t.Fatalf("wrong original receipt: %v", receipt)
		}
	}

	// A directory at the destination deterministically rejects the atomic rename.
	savedPath := filepath.Join(root, "before-pause.json")
	if err := os.Rename(path, savedPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	assertUnconfirmed()
	afterFailure := status()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(savedPath, path); err != nil {
		t.Fatal(err)
	}
	reopened, err := weixin.Open(root, weixin.Host{})
	if err != nil {
		t.Fatal(err)
	}
	durable := reopened.Status()
	reopened.Close()
	t.Logf("failed pause: receipt=complete/operation_unconfirmed liveEnabled=%t reopenedEnabled=%t", afterFailure.Enabled, durable.Enabled)
	if !afterFailure.Enabled || !durable.Enabled || afterFailure.Phase != "connected" {
		t.Fatal("failed write changed the running channel while the persisted channel stayed enabled")
	}

	assertUnconfirmed()
	if !status().Enabled {
		t.Fatal("reusing the original ID after storage recovery paused the channel")
	}
	fresh := actionRequest{ID: "fresh-pause-after-recovery"}
	w := c.request(pausePath, fresh)
	receipt := operationResponse(t, s, c, fresh.ID)
	if w.Code != http.StatusOK || receipt["state"] != "complete" || receipt["error"] != "" {
		t.Fatalf("fresh pause did not succeed: %d %s, receipt=%v", w.Code, w.Body, receipt)
	}
	if paused := status(); paused.Enabled || paused.Phase != "paused" {
		t.Fatal("fresh pause did not stop the running channel")
	}

	closeProduct()
	s, closeProduct = open()
	c.s = s // Keep the original authenticated browser and request identity.
	if paused := status(); paused.Enabled || paused.Phase != "paused" {
		t.Fatal("fresh pause was lost after product and Web service reopen")
	}
	assertUnconfirmed()
	if settled := operationResponse(t, s, c, fresh.ID); settled["state"] != "complete" || settled["error"] != "" {
		t.Fatalf("fresh pause receipt was lost after reopen: %v", settled)
	}
	t.Log("recovered storage: original ID stayed unconfirmed without pausing; fresh ID succeeded and remained paused after reopen")
}
