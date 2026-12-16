package acp

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	wire "github.com/caelis-labs/acp-go-sdk"
	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestUploadedReplyPrompt(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		offsets    []int
	}{
		{"plain", "甲乙", nil},
		{"middle", "甲乙", []int{3}},
		{"start", "甲乙", []int{0}},
		{"end", "甲乙", []int{6}},
		{"empty", "", []int{0}},
		{"invalid", "甲乙", []int{1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := fixtureEngine(t, fixtureOptions(t, "upload-input"), false)
			if err := e.Connect(t.Context()); err != nil {
				t.Fatal(err)
			}
			s := backend.NewService(e, nil, nil, nil, nil)
			backend.ConfigureWorkerInputs(s, t.TempDir())
			path := filepath.Join(t.TempDir(), "picture.png")
			var picture bytes.Buffer
			if err := png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, picture.Bytes(), 0600); err != nil {
				t.Fatal(err)
			}
			in := api.Submission{ID: "upload-reply", Text: tc.body, Quoted: &api.QuotedMessage{Text: "旧<文>", LocalID: "old", ImageID: "pic"}, AttachmentOffsets: tc.offsets}
			r, err := backend.SubmitRemote(t.Context(), s, in, []api.InputFile{{Name: "picture.png", Path: path}})
			if tc.name == "invalid" {
				if err == nil || r.Outcome != "rejected" || len(e.Snapshot().Items) != 0 {
					t.Fatal(r, err)
				}
				return
			}
			if err != nil || r.Outcome == "rejected" {
				t.Fatal(r, err)
			}
			v := waitFor(t, e, func(v api.Snapshot) bool { return v.Phase == "completed" && v.LastReceipt.ID == in.ID })
			var blocks []wire.ContentBlock
			visible := false
			for _, item := range v.Items {
				if item.Kind == "user" && item.RequestID == in.ID && item.Text == in.Text && item.Quoted != nil && item.Quoted.ImageID == "pic" {
					visible = true
				}
				if item.Kind == "assistant" {
					if err := json.Unmarshal([]byte(item.Text), &blocks); err != nil {
						t.Fatal(err)
					}
				}
			}
			var got string
			for _, b := range blocks {
				switch {
				case b.Text != nil:
					got += b.Text.Text
				case b.Image != nil:
					if b.Image.MimeType != "image/png" || b.Image.Data != base64.StdEncoding.EncodeToString(picture.Bytes()) {
						t.Fatal("image bytes changed")
					}
					got += "[image]"
				default:
					t.Fatal(b)
				}
			}
			t.Logf("prompt (%d text bytes) %s", len(got)-len("[image]"), got)
			body := in.Text
			if tc.offsets != nil {
				i := tc.offsets[0]
				body = body[:i] + "[image]" + body[i:]
			} else if !strings.HasSuffix(got, "[image]") {
				t.Fatal(got)
			}
			if !visible || v.LastReceipt.Outcome != "accepted" || !strings.HasPrefix(got, in.ModelQuotePrefix()+body+"\n\n<bot_uploaded_files>") || strings.Count(got, "<reference>") != 1 || strings.Count(got, "<bot_uploaded_files>") != 1 || strings.Count(got, "[image]") != 1 {
				t.Fatal("incorrect upload projection", visible)
			}
		})
	}
}

func TestQuotedOverrideIsAlreadyComplete(t *testing.T) {
	e := fixtureEngine(t, fixtureOptions(t, "resident-input"), false)
	if err := e.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	in := api.Submission{ID: "async-answer", Text: "/answer Q1 2", Quoted: &api.QuotedMessage{Text: "old"}, ModelInputOverride: "<answer>乙</answer>"}
	if r, err := e.Submit(t.Context(), in, nil); err != nil || r.Outcome == "rejected" {
		t.Fatal(r, err)
	}
	v := waitFor(t, e, func(v api.Snapshot) bool { return v.Phase == "completed" && v.LastReceipt.ID == in.ID })
	for _, item := range v.Items {
		if item.Kind == "assistant" && item.Text == in.ModelInputOverride {
			return
		}
	}
	t.Fatal(v.Items)
}
