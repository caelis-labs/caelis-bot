package desktop

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestPastedTextDraftPreservesOriginalAndOrder(t *testing.T) {
	root := t.TempDir()
	selection := filepath.Join(root, "draft-files.json")
	s, _, _ := setup()
	if err := s.configureSelection(selection); err != nil {
		t.Fatal(err)
	}
	ordinary := filepath.Join(root, "previous.txt")
	if err := os.WriteFile(ordinary, []byte("previous"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.stageFiles([]string{ordinary}); err != nil {
		t.Fatal(err)
	}

	const request = "8db40ca8-a816-49f4-8cdf-435128014297"
	original := "  原始段落 😀\r\n\r\n\t" + strings.Repeat("x\n", 2200) + "\t 尾部 \r\n"
	staged, err := s.StagePastedText(request, original)
	if err != nil || len(staged) != 2 || staged[0].Name != "previous.txt" || staged[1].Name != pastedTextName {
		t.Fatalf("invalid staged selection: %v, %v", len(staged), err)
	}
	retry, err := s.StagePastedText(request, original)
	if err != nil || !reflect.DeepEqual(retry, staged) {
		t.Fatal("lost response retry created a duplicate or changed the order")
	}
	if _, err := s.StagePastedText(request, original+"changed"); err == nil {
		t.Fatal("same paste identity accepted different bytes")
	}

	reopened, _, _ := setup()
	if err := reopened.configureSelection(selection); err != nil {
		t.Fatal(err)
	}
	id := staged[1].ID
	preview, err := reopened.DraftTextPreview(id)
	if err != nil || preview.Text != original || preview.Truncated {
		t.Fatal("draft preview changed the pasted text")
	}
	input, err := reopened.resolveDraftFiles([]string{staged[0].ID, id})
	if err != nil || len(input) != 2 || input[0].Path != ordinary || input[1].Name != pastedTextName {
		t.Fatal("submission resolution changed the selection")
	}
	if bytes, err := os.ReadFile(input[1].Path); err != nil || string(bytes) != original {
		t.Fatal("file handed to the submission path changed the original bytes")
	}

	nextSelection := filepath.Join(root, "other-runtime", "draft-files.json")
	if err := reopened.switchSelection(nextSelection, true); err != nil {
		t.Fatal(err)
	}
	preview, err = reopened.DraftTextPreview(id)
	if err != nil || preview.Text != original {
		t.Fatal("selection transfer lost the pasted text")
	}
	moved, err := reopened.resolveDraftFiles([]string{id})
	if err != nil || len(moved) != 1 {
		t.Fatal("transferred file unavailable")
	}
	if remaining, err := reopened.RemoveFile(id); err != nil || len(remaining) != 1 || remaining[0].ID != staged[0].ID {
		t.Fatal("removing the paste changed the other selection")
	}
	if _, err := os.Stat(moved[0].Path); !os.IsNotExist(err) {
		t.Fatal("removed paste left an owned file")
	}
}
