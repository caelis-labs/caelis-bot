package acp

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestLiveAntigravityCatalog(t *testing.T) {
	binary := os.Getenv("CAELIS_BOT_TEST_AGY")
	if binary == "" {
		t.Skip("set CAELIS_BOT_TEST_AGY to the local isolated Antigravity launcher")
	}
	root := t.TempDir()
	e, err := New(Options{Agent: AntigravityAgent(binary), Directory: root, Notebook: filepath.Join(root, "Notebook")}, false)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close(t.Context())
	if err = e.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	catalog, err := e.Models(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, model := range catalog {
		t.Logf("%s %s default=%t effort=%s options=%v", api.WorkerProfileID(Antigravity, model.Model), model.Model, model.Default, model.DefaultEffort, model.Efforts)
	}
	if len(catalog) == 0 {
		t.Fatal("agent returned no models")
	}
}
