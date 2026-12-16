package notebook

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestNotebookReferenceScan(t *testing.T) {
	referenced := DeliveryPrefix + strings.Repeat("a", 40)
	unrelated := DeliveryPrefix + strings.Repeat("b", 40)
	var encoded strings.Builder
	for _, b := range []byte(strings.ToUpper(referenced)) {
		fmt.Fprintf(&encoded, "%%%02X", b)
	}
	var buf referenceBuffer
	// Split the longest possible ID immediately before its last byte.
	// An unrelated literal percent must not invalidate the escape.
	for _, token := range []string{referenced, encoded.String()} {
		pending := map[string]*candidate{referenced: {}, unrelated: {}}
		prefix := "90% done: ../artifacts/2026/02/20/"
		body := strings.Repeat("x", len(buf)-len(prefix)-len(token)+1) + prefix + token + "/result.csv"
		if err := buf.scan(t.Context(), strings.NewReader(body), int64(len(body)), pending); err != nil {
			t.Fatal(err)
		}
		if len(pending) != 1 || pending[unrelated] == nil {
			t.Fatal("wrong protection across block boundary")
		}
	}
	pending := map[string]*candidate{unrelated: {}}
	if err := buf.scan(t.Context(), strings.NewReader("short"), 10, pending); !errors.Is(err, io.EOF) {
		t.Fatal("short read accepted", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := buf.scan(ctx, strings.NewReader("body"), 4, pending); !errors.Is(err, context.Canceled) {
		t.Fatal("ignored cancellation", err)
	}
}

func TestNotebookReferenceBeyondFileLimit(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	manifest := filepath.Join(dir, "references.unknown")
	f, err := os.Create(manifest)
	if err != nil {
		t.Fatal(err)
	}
	referenced := DeliveryPrefix + strings.Repeat("a", 40)
	unrelated := DeliveryPrefix + strings.Repeat("b", 40)
	if _, err := f.WriteAt([]byte("./artifacts/2026/02/20/"+referenced+"/result.csv"), api.MaxWorkFileBytes+1); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	pending := map[string]*candidate{referenced: {}, unrelated: {}}
	if err := protectReferences(t.Context(), root, pending); err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 || pending[unrelated] == nil {
		t.Fatal("large file blocked unrelated retirement or lost late reference")
	}
}
