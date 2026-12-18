package desktop

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestDocumentReader(t *testing.T) {
	dir := t.TempDir()
	file := func(name string, data []byte) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	var path, opened string
	s := &Service{resolveArtifact: func(id string) (string, error) {
		if id != "owned" {
			return "", errors.New("not owned")
		}
		return path, nil
	}, openArtifactFile: func(p string) error { opened = p; return nil }, openArtifactPreview: func() {}}
	samples := map[string]ArtifactPreview{}
	preview := func(name string, b []byte, kind string) ArtifactPreview {
		t.Helper()
		path = file(name, b)
		wantReader := kind != "html"
		if err := s.ShowArtifactPreview("owned"); (err == nil) != wantReader {
			t.Fatalf("%s: want desktop reader %t, got %v", name, wantReader, err)
		}
		got, err := s.PreviewArtifact("owned")
		if err != nil || got.Kind != kind || opened != "" || got.Size != int64(len(b)) {
			t.Fatal(name, got.Kind, err)
		}
		samples[name] = got
		return got
	}
	img := image.NewRGBA(image.Rect(0, 0, 720, 250))
	for y := 0; y < 250; y++ {
		for x := 0; x < 720; x++ {
			c := color.RGBA{241, 246, 251, 255}
			h := []int{85, 115, 76, 128, 142, 96}[x/120]
			if x%120 >= 23 && x%120 < 97 && y >= 211-h && y < 211 {
				c = color.RGBA{48, 107, 161, 255}
				if x > 360 {
					c = color.RGBA{17, 132, 121, 255}
				}
			}
			img.Set(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	preview("trend.png", b.Bytes(), "image")
	// A second, incompressible inline PNG moves the conclusion well beyond
	// the old prefix. No customer reports or screenshots are involved.
	noise := image.NewRGBA(image.Rect(0, 0, 940, 760))
	state := uint32(4521)
	for i := range noise.Pix {
		state = 1664525*state + 1013904223
		noise.Pix[i] = byte(state >> 24)
	}
	var large bytes.Buffer
	if err := png.Encode(&large, noise); err != nil {
		t.Fatal(err)
	}
	report := "<!doctype html><html><head><style>body{margin:0;background:#f1f5f9;color:#163852;font:16px/1.55 system-ui}main{max-width:840px;margin:4vw auto;padding:4vw;background:white;border-radius:16px}small{color:#187e75;font-weight:650;letter-spacing:1.5px}h1{font-size:clamp(24px,4vw,34px);margin:6px 0 18px}section{display:flex;gap:10px}article{flex:1;padding:12px;background:#edf5f6;border-radius:8px}b{display:block;font-size:26px}img{margin-top:20px;width:100%}footer{border-top:1px solid #d4dfe8;padding-top:16px}p{color:#547087}</style></head><body><main><small>FIELD NOTES　 /　Q3</small><h1>季度数据核对报告</h1><section><article>七月<b>128</b></article><article>八月<b>142</b></article><article>九月<b>96</b></article></section><img alt='对比图' src='data:image/png;base64," + base64.StdEncoding.EncodeToString(b.Bytes()) + "'><p>前后三个月的记录对比，按编号去重。</p><details><summary>附录 · 合成图像样本</summary><img alt='内嵌样本' src='data:image/png;base64," + base64.StdEncoding.EncodeToString(large.Bytes()) + "'></details><footer>核对完成，第三季度合计 366 条。</footer></main></body></html>"
	got := preview("REPORT.html", []byte(report), "html")
	if len(report) < 3<<20 || got.Text != report || got.Truncated {
		t.Fatal("lost tail of multi-MB report")
	}
	if s.OpenArtifact("owned") == nil || opened != "" {
		t.Fatal("HTML reached the generic file association")
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Run("worker read retains bytes without opening the reader", func(t *testing.T) {
		task := api.Task{ID: "review", Workspace: filepath.Dir(real)}
		host := &Service{workerTasks: func() []api.Task { return []api.Task{task} }, openArtifactPreview: func() {}}
		file := host.registerWorkerRead(task, api.Item{ID: "read", TurnKey: "report", WorkerReadLocation: "REPORT.html"})
		if file == nil || host.ShowArtifactPreview(file.ID) == nil || host.artifactPreview.ID != "" {
			t.Fatal("unexpected Worker HTML reader selection")
		}
		if p, err := host.PreviewWorkerRead(file.ID); err != nil || p.Kind != "html" || p.Truncated || p.Text != report {
			t.Fatal("incomplete worker report", err)
		}
		if _, err := host.PreviewArtifact(file.ID); err == nil {
			t.Fatal("worker read exposed as a shared artifact")
		}
	})
	ref, ok := resolveLocalChatFile(real)
	if !ok {
		t.Fatal("location missing")
	}
	const local = "local-chat-file:report"
	s.localChat.files = map[string]localChatFile{local: ref}
	if err := s.ShowArtifactPreview(local); err == nil {
		t.Fatal("local HTML opened in reader")
	}
	if p, err := s.PreviewLocalDocument(local); err != nil || p.Text != report {
		t.Fatal("local file not readable")
	}
	if _, err := s.PreviewArtifact(local); err == nil {
		t.Fatal("Web opened local handle")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PreviewArtifact("owned"); err == nil {
		t.Fatal("read removed file")
	}
	if _, err := s.PreviewLocalDocument(local); err == nil {
		t.Fatal("stale local selection")
	}
	preview("interactive.htm", []byte(`<!doctype html>
<style>body{font:18px system-ui;margin:28px}button{font:inherit;padding:8px 18px;margin:10px}</style>
<h1>Reading list</h1><input id="filter" type="search"><div id="list"></div>
<dialog id="detail"><p></p><form method="dialog"><button>Close</button></form></dialog>
<script>
const byId = id => document.getElementById(id);
const rows = ['Alpha', 'Bravo', 'Charlie'];
let selected = localStorage.getItem('selection');
function render() {
  byId('list').innerHTML = rows.filter(label => label.includes(byId('filter').value))
    .map(label => '<button onclick="selectRow(this.textContent)">' + label + '</button>').join('');
}
function selectRow(label) {
  localStorage.setItem('selection', label);
  document.querySelector('#detail p').textContent = localStorage.getItem('selection');
  byId('detail').showModal();
}
byId('filter').oninput = render;
document.addEventListener('keydown', e => { if (e.key === 'Enter') { e.preventDefault(); selectRow('Keyboard'); } });
if (selected === null) render();
</script>`), "html")
	preview("notes.md", []byte("# 季度数据\n\n**共 366 条**\n\n![blocked](https://example.invalid/out)"), "markdown")
	preview("settings.toml", []byte("quarter = 3\nreports = true"), "text")
	preview("index.ts", []byte("export const quarter = 3;"), "text")
	preview("rows.csv", []byte("月份,数量,说明\r\n7,128,\"甲,乙\"\r\n8,142,\"跨\n行\"\r\n9,96,\"一条\"\"重复\"\"\""), "csv")
	preview("rows.tsv", []byte("month\tcount\nJuly\t128\nAugust\t142"), "tsv")
	preview("pages.pdf", samplePDF(), "pdf")
	for kind, parts := range map[string]map[string]string{
		"docx": {"word/document.xml": "<document><p><t>Quarter</t></p></document>"},
		"xlsx": {"xl/sharedStrings.xml": "<sst><si><t>Quarter</t></si></sst>", "xl/worksheets/sheet1.xml": "<sheet><row><c r=\"A1\" t=\"s\"><v>0</v></c><c r=\"B1\"><f>DO_NOT_EVALUATE</f><v>3</v></c></row></sheet>"},
		"pptx": {"ppt/slides/slide1.xml": "<slide><p><t>Quarter</t></p></slide>"},
	} {
		var raw bytes.Buffer
		z := zip.NewWriter(&raw)
		parts["unused.xml"] = "DO_NOT_EVALUATE"
		for name, content := range parts {
			w, err := z.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = w.Write([]byte(content)); err != nil {
				t.Fatal(err)
			}
		}
		if err = z.Close(); err != nil {
			t.Fatal(err)
		}
		text := preview("quarter."+kind, raw.Bytes(), "office").Text
		if !strings.Contains(text, "Quarter") || strings.Contains(text, "DO_NOT_EVALUATE") {
			t.Fatal(text)
		}
	}
	if root := os.Getenv("BOT_READER_PROFILE"); root != "" {
		for _, name := range []string{"REPORT.html", "interactive.htm", "pages.pdf", "trend.png", "rows.csv"} {
			data := []byte(samples[name].Text)
			if embedded := samples[name].Data; embedded != "" {
				_, raw, _ := strings.Cut(embedded, ",")
				var err error
				data, err = base64.StdEncoding.DecodeString(raw)
				if err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(root, name), data, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	if path := os.Getenv("BOT_READER_SAMPLES"); path != "" {
		data, err := json.Marshal(samples)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"large.html", "large.pdf", "large.png"} {
		path = file(name, []byte("start"))
		if err := os.Truncate(path, documentLimit+1); err != nil {
			t.Fatal(err)
		}
		got, err := s.PreviewArtifact("owned")
		if err != nil || !got.Truncated || got.Data != "" || len(got.Text) > artifactPreviewLimit {
			t.Fatal(name, err)
		}
	}
	for _, name := range []string{"run.exe", "start.sh", "bad.command", "installer.app", "shortcut.lnk", "go.url", "page.svg", "shell.js", "launch.desktop", "unsafe.docm", "fake.txt"} {
		path = file(name, []byte("#!/bin/sh"))
		if s.OpenArtifact("owned") == nil || opened != "" {
			t.Fatal("unapproved launch", name)
		}
	}
	if ordinaryDocument(file("renamed.pdf", []byte("MZ"))) || ordinaryDocument(file("renamed.doc", []byte("\x7fELF"))) {
		t.Fatal("renamed program passed")
	}
	if path = file("executable.txt", []byte("file")); os.Chmod(path, 0700) == nil {
		if info, err := os.Stat(path); err == nil && info.Mode().Perm()&0111 != 0 && ordinaryDocument(path) {
			t.Fatal("executable mode passed")
		}
	}
	if ordinaryDocument("https://example.invalid/file.txt") || ordinaryDocument("file:///file.pdf") {
		t.Fatal("scheme passed")
	}
	path = file("letter.rtf", []byte("{\\rtf1}"))
	if s.ShowArtifactPreview("owned") == nil || opened != "" {
		t.Fatal("implicit launch")
	}
	if s.OpenArtifact("owned") != nil || opened != path {
		t.Fatal("explicit document open failed")
	}
}

func samplePDF() []byte {
	var out bytes.Buffer
	fmt.Fprintln(&out, "%PDF-1.4")
	offsets := []int{}
	body := "0.10 0.45 0.55 rg 25 50 170 80 re f\n"
	for i, obj := range []string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 240 180] /Resources << >> /Contents 5 0 R >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 180 240] /Resources << >> /Contents 5 0 R >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(body), body)} {
		offsets = append(offsets, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", i+1, obj)
	}
	pos := out.Len()
	fmt.Fprint(&out, "xref\n0 6\n0000000000 65535 f \n")
	for _, offset := range offsets {
		fmt.Fprintf(&out, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size 6 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", pos)
	return out.Bytes()
}
