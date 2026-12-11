package desktop

import (
	"database/sql"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/app"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/diagnosticlog"
	"github.com/caelis-labs/caelis-bot/internal/notebook"
)

func TestExplicitDataDirectoryCannotFallBackToDailyProfile(t *testing.T) {
	for _, invalid := range []string{"", "relative-profile"} {
		t.Setenv("CAELIS_BOT_DATA_DIR", invalid)
		if _, err := applicationDataDirectory(); err == nil {
			t.Fatal("invalid explicit profile accepted")
		}
	}
	root := filepath.Join(t.TempDir(), "isolated")
	t.Setenv("CAELIS_BOT_DATA_DIR", root)
	got, err := applicationDataDirectory()
	if err != nil || got != root {
		t.Fatal("profile did not remain isolated", err)
	}
}

func TestExplicitProfileStartsNotebookArchiveAndRecoversOnReopen(t *testing.T) {
	synctest.Test(t, testExplicitProfileNotebookArchive)
}

func testExplicitProfileNotebookArchive(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "isolated")
	t.Setenv("CAELIS_BOT_DATA_DIR", profile)
	root, err := applicationDataDirectory()
	if err != nil || root != profile {
		t.Fatalf("explicit profile resolution: %q, %v", root, err)
	}
	open := func() *productAssembly {
		t.Helper()
		product, err := newProductAssembly(root, []string{"en"}, func(*Service, *diagnosticlog.Logger) app.Host { return app.Host{} })
		if err != nil {
			t.Fatal(err)
		}
		// Mount the unrelated Worker Peer handler without starting a listener
		// that would keep the synctest bubble active.
		product.Core.WorkerPeerHandler(http.NotFoundHandler(), "192.0.2.1:1")
		t.Cleanup(product.Diagnostics.Close)
		t.Cleanup(func() { _ = product.Core.Close() })
		return product
	}
	date := time.Date(2026, 11, 24, 12, 0, 0, 0, time.Local)
	archived := func(date time.Time) string {
		return filepath.Join(root, notebook.DirectoryName, notebook.HistoryDirectory, filepath.FromSlash(date.Format("2006/01/02")+".log"))
	}
	first, next := archived(date), archived(date.AddDate(0, 0, 1))
	checkText := func(path, marker string) {
		t.Helper()
		body, err := os.ReadFile(path)
		if marker == "" && errors.Is(err, os.ErrNotExist) || marker != "" && err == nil && strings.Contains(string(body), marker) {
			return
		}
		t.Fatalf("expected %q at %q: %v", marker, path, err)
	}
	start := func(product *productAssembly) {
		t.Helper()
		if err := product.StartForLaunch(true); err != nil {
			t.Fatal(err)
		}
		// Observe the startup batch after the projector returns to its timer.
		synctest.Wait()
	}
	product := open()
	product.Core.Backend.ObserveChat(api.Snapshot{Items: []api.Item{{ID: "original", Kind: "assistant", Status: "completed", Text: "first fixture", SeenAt: date.UnixMicro()}}})
	start(product)
	checkText(first, "first fixture")
	checkText(filepath.Join(root, notebook.DirectoryName, "MEMORY.md"), "# Memory")
	if info, err := os.Lstat(filepath.Join(root, notebook.DirectoryName, notebook.HistoryDirectory)); err != nil || !info.IsDir() {
		t.Fatalf("archive is not a real Notebook directory: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(root, notebook.HistoryDirectory)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("fresh profile unexpectedly created a sibling archive: %v", err)
	}
	if err := product.Core.Close(); err != nil {
		t.Fatal(err)
	}
	legacy := prepareLegacyDesktopArchive(t, root, first, date)
	rules := filepath.Join(root, notebook.DirectoryName, "AGENTS.md")
	const userRules = "A private preference in the isolated fixture.\n"
	if err := os.WriteFile(rules, []byte(userRules), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(next, 0700); err != nil {
		t.Fatal(err)
	}
	product = open()
	product.Core.Backend.ObserveChat(api.Snapshot{Items: []api.Item{
		{ID: "next", Kind: "assistant", Status: "completed", Text: "queued fixture", SeenAt: date.AddDate(0, 0, 1).UnixMicro()},
		{ID: "third", Kind: "assistant", Status: "completed", Text: "independent fixture", SeenAt: date.AddDate(0, 0, 2).UnixMicro()},
	}})
	start(product)
	checkText(archived(date.AddDate(0, 0, 2)), "independent fixture")
	checkText(first, "first fixture")
	if err := product.Core.Close(); err != nil {
		t.Fatal(err)
	}
	checkText(legacy, "first fixture")
	if err := os.Remove(next); err != nil {
		t.Fatal(err)
	}
	product = open()
	start(product)
	checkText(next, "queued fixture")
	checkText(first, "first fixture")
	checkText(legacy, "")
	body, err := os.ReadFile(rules)
	if err != nil || string(body) != userRules {
		t.Fatalf("custom Notebook rules did not survive archive reopen: %v", err)
	}
}

func prepareLegacyDesktopArchive(t *testing.T, root, current string, date time.Time) string {
	t.Helper()
	legacy := filepath.Join(root, notebook.HistoryDirectory, filepath.FromSlash(date.Format("2006/01/02")+".log"))
	body, err := os.ReadFile(current)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(legacy), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacy, body, 0400); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(current, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(current); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(root, "chat.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	day := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, time.UTC).UnixMicro()
	if _, err := db.Exec(`INSERT INTO chat_archive_files(day, calendar) SELECT ?, substr(calendar, 10) FROM chat_archive_calendar;
		UPDATE chat_archive_calendar SET calendar=substr(calendar, 10);
		DELETE FROM chat_archive_dirty;
		DROP TABLE chat_archive_notebook_files;
		DROP TABLE chat_archive_notebook_retired;`, day); err != nil {
		t.Fatal(err)
	}
	return legacy
}
