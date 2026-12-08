package markdownfile

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveWorkspaceCitationsDecodesFileURIAndEnforcesBoundary(t *testing.T) {
	base := t.TempDir()
	workspace := filepath.Join(base, "Application Support", "Caelis Bot", "Tasks", "task-123")
	if err := os.MkdirAll(filepath.Join(workspace, "sub dir"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(workspace, ".attachments"), 0700); err != nil {
		t.Fatal(err)
	}
	shot := filepath.Join(workspace, "sub dir", "截图 01.png")
	if err := os.WriteFile(shot, []byte("png-placeholder"), 0600); err != nil {
		t.Fatal(err)
	}
	note := filepath.Join(workspace, "report.txt")
	if err := os.WriteFile(note, []byte("ok"), 0600); err != nil {
		t.Fatal(err)
	}
	privateAttachment := filepath.Join(workspace, ".attachments", "secret.png")
	if err := os.WriteFile(privateAttachment, []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(base, "external-brain", "outside.png")
	if err := os.MkdirAll(filepath.Dir(outside), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outside, []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	escapeLink := filepath.Join(workspace, "escape.png")
	if err := os.Symlink(outside, escapeLink); err != nil {
		t.Fatal(err)
	}

	shotURI := (&url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(filepath.ToSlash(shot), "/")}).String()
	outsideURI := (&url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(filepath.ToSlash(outside), "/")}).String()
	escapeURI := (&url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(filepath.ToSlash(escapeLink), "/")}).String()
	privateURI := (&url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(filepath.ToSlash(privateAttachment), "/")}).String()

	text := strings.Join([]string{
		"[清晰截图](" + shotURI + ")",
		"[报告](report.txt)",
		"[越权外链](" + outsideURI + ")",
		"[符号链接逃逸](" + escapeURI + ")",
		"[私有附件](" + privateURI + ")",
		"[缺失文件](missing.png)",
		"[远程图片](https://example.com/a.png)",
	}, "\n")

	citations := ResolveWorkspaceCitations(workspace, text)
	if len(citations) != 2 {
		t.Fatalf("expected exactly 2 workspace citations, got %+v", citations)
	}
	if !citations[0].Image || citations[0].Name != "截图 01.png" || citations[0].Destination != shotURI {
		t.Fatalf("unexpected image citation: %+v", citations[0])
	}
	if citations[1].Image || citations[1].Name != "report.txt" {
		t.Fatalf("unexpected text citation: %+v", citations[1])
	}

	f, realPath, err := OpenContainedFile(workspace, citations[0].RealPath)
	if err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if realPath != citations[0].RealPath {
		t.Fatalf("unexpected opened path: %q != %q", realPath, citations[0].RealPath)
	}
	if _, _, err := OpenContainedFile(workspace, outside); err == nil {
		t.Fatal("OpenContainedFile allowed external file")
	}
	if _, _, err := OpenContainedFile(workspace, escapeLink); err == nil {
		t.Fatal("OpenContainedFile allowed symlink escape")
	}
	if _, _, err := OpenContainedFile(workspace, privateAttachment); err == nil {
		t.Fatal("OpenContainedFile allowed .attachments file")
	}
}
