//go:build (darwin && cgo) || windows

package desktop

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

// Inspect the instances handed to Wails. The TS client is not an authority
// boundary: any exported method of the registered receiver is callable by name.
func TestRendererServicesKeepHostOperationsPrivate(t *testing.T) {
	core := backend.NewService(nil, nil, nil, nil, nil)
	if err := core.ConfigureDraft(filepath.Join(t.TempDir(), "draft.json")); err != nil {
		t.Fatal(err)
	}
	services := rendererServices(&Service{}, core)
	want := map[reflect.Type][]string{
		reflect.TypeFor[*Renderer]():         {"LocalChatSnapshot", "SurfaceReady"},
		reflect.TypeFor[*backend.Renderer](): {"Submit", "Decide", "OpenApprovalURL", "WorkerTaskObservation"},
	}
	for _, service := range services {
		receiver := service.Instance()
		typ := reflect.TypeOf(receiver)
		required, ok := want[typ]
		if !ok {
			t.Fatalf("unexpected or duplicate Wails receiver %T", receiver)
		}
		delete(want, typ)
		for _, name := range required {
			if _, ok := typ.MethodByName(name); !ok {
				t.Errorf("missing renderer operation %T.%s", receiver, name)
			}
		}
		for _, name := range []string{
			"Shutdown", "ShutdownForUpdate", "CancelRestart", "BindRuntime", "CurrentRuntimeBinding",
			"ConfigureDraft", "RequireSetup", "StartBotHistoryArchive", "ObserveChat",
			"ApprovalURL", "DecideWorkerApproval", "ConfigureNotifications", "ImportWebContent", "StageWebUpload",
		} {
			if _, ok := typ.MethodByName(name); ok {
				t.Errorf("host operation %T.%s exposed by native binding", receiver, name)
			}
		}
		if client, ok := receiver.(*backend.Renderer); ok {
			if _, err := client.SaveDraft(api.Draft{Text: "fixture"}); err != nil || core.Draft().Text != "fixture" {
				t.Fatal("renderer does not share the original draft owner", err)
			}
		} else if typ.NumMethod() != reflect.TypeFor[rendererMethods]().NumMethod() {
			t.Fatal("desktop receiver exports operations outside the renderer contract")
		}
	}
	if len(want) != 0 {
		t.Fatal("missing Wails receivers", want)
	}
}
