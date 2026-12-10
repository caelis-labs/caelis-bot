package backend

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

type imageQuoteEngine struct {
	api.Engine
	owner       string
	submissions []api.Submission
	images      [][]byte
}

func (e *imageQuoteEngine) Close(context.Context) error { return nil }

func (e *imageQuoteEngine) Snapshot() api.Snapshot {
	return api.Snapshot{Connection: "ready", CanSend: true, RuntimeOwner: e.owner}
}
func (e *imageQuoteEngine) Submit(_ context.Context, in api.Submission, files []api.InputFile) (api.Receipt, error) {
	e.submissions = append(e.submissions, in)
	for _, file := range files {
		data, err := os.ReadFile(file.Path)
		if err != nil {
			return api.Receipt{}, err
		}
		e.images = append(e.images, data)
	}
	return api.Receipt{ID: in.ID, Outcome: "accepted"}, nil
}

func TestImageQuoteUsesTheOriginalItemAndSelectedAttachmentAfterReopen(t *testing.T) {
	root := t.TempDir()
	var paths []api.InputFile
	var want [][]byte
	for i, name := range []string{"first.png", "second.png"} {
		pngImage := image.NewRGBA(image.Rect(0, 0, 20, 10))
		pngImage.Set(2, 3, color.RGBA{R: uint8(50 * (i + 1)), A: 255})
		var encoded bytes.Buffer
		if err := png.Encode(&encoded, pngImage); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(root, name)
		if err := os.WriteFile(path, encoded.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, api.InputFile{Name: name, Path: path})
		want = append(want, encoded.Bytes())
	}

	original := &imageQuoteEngine{owner: "image-owner"}
	active := &imageQuoteEngine{owner: "active-owner"}
	open := func() *Service {
		s := NewService(active, func([]string) ([]api.InputFile, error) { return nil, nil }, nil, nil, nil)
		s.residentEngines = func() []api.Engine { return []api.Engine{original, active} }
		s.ConfigureChat(filepath.Join(root, "chat.sqlite"))
		if err := ConfigureMessageMedia(s, filepath.Join(root, "media")); err != nil {
			t.Fatal(err)
		}
		if err := s.ConfigureDraft(filepath.Join(root, "draft.json")); err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := open()
	if err := s.messageMedia.Save("upload", "", paths); err != nil {
		t.Fatal(err)
	}
	upload := s.messageMedia.Presentation("upload")
	imageSource := &api.ChatImageSource{Name: paths[0].Name, Open: func() (*os.File, error) { return os.Open(paths[0].Path) }}
	s.ObserveChat(api.Snapshot{RuntimeOwner: original.owner, Items: []api.Item{
		{ID: "generated", ChatOwner: original.owner, Kind: "tool", Status: "completed", ImageOutput: imageSource},
		{ID: "uploaded", RequestID: "upload", ChatOwner: original.owner, Kind: "user", Status: "completed", Media: upload},
	}})
	initial := s.ChatSnapshot(0, "", "").Snapshot.Items
	generatedIndex := slices.IndexFunc(initial, func(item api.Item) bool { return item.Kind == "tool" })
	if generatedIndex < 0 {
		t.Fatal("missing generated image")
	}
	generated := initial[generatedIndex]
	quote := &api.QuotedMessage{LocalID: api.ChatID(original.owner, "uploaded"), Role: "user", Text: "Image", ImageID: upload.Images[1].ID}
	if _, err := s.SaveDraft(api.Draft{Text: "Compare its colors", Quoted: quote}); err != nil {
		t.Fatal(err)
	}
	if err := s.Shutdown(); err != nil {
		t.Fatal(err)
	}
	s = open()
	defer func() { _ = s.Shutdown() }()
	draft := s.Draft()
	if draft.Quoted == nil || *draft.Quoted != *quote {
		t.Fatalf("draft lost the original attachment identity: %+v", draft.Quoted)
	}

	forged := *draft.Quoted
	forged.ImageID = generated.Media.Images[0].ID
	if receipt, err := s.Submit(t.Context(), api.Submission{ID: "wrong-image", Text: draft.Text, Quoted: &forged}); err != nil || receipt.Outcome != "rejected" || len(original.submissions) != 0 {
		t.Fatalf("cross-message attachment reached the native owner: %+v %v", receipt, err)
	}
	for i, q := range []*api.QuotedMessage{draft.Quoted, {LocalID: generated.ID, Role: "assistant", Text: "Image", ImageID: generated.Media.Images[0].ID}} {
		if receipt, err := s.Submit(t.Context(), api.Submission{ID: []string{"quoted-user", "quoted-generated"}[i], Text: draft.Text, Quoted: q}); err != nil || receipt.Outcome != "accepted" {
			t.Fatalf("reference not accepted: %+v %v", receipt, err)
		}
	}
	if len(active.submissions) != 0 || len(original.images) != 2 || !bytes.Equal(original.images[0], want[1]) || !bytes.Equal(original.images[1], want[0]) {
		t.Fatal("incorrect original owner or native image bytes")
	}
	if err := s.Shutdown(); err != nil {
		t.Fatal(err)
	}
	s = open()
	for i, id := range []string{"quoted-user", "quoted-generated"} {
		item, err := s.chat.Find(t.Context(), "outgoing:"+id)
		if err != nil || item.Media != nil || item.Text != draft.Text || item.Quoted == nil || item.Quoted.ImageID != original.submissions[i].Quoted.ImageID {
			t.Fatalf("sent quote or visible body missing for %s: %+v %v", id, item, err)
		}
	}
}
