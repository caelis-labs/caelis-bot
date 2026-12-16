package botworkspace

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestNotebookRulesCreateUpgradeAndPreserveUserBytes(t *testing.T) {
	for _, scenario := range []struct {
		name   string
		prior  string
		custom string
	}{
		{name: "new Notebook"},
		{name: "unmanaged", prior: "\xef\xbb\xbfCustom rule.\r\n\r\nNo trailing newline", custom: "Custom rule.\r\n\r\nNo trailing newline"},
		{name: "upgrade", prior: "Custom before.\r\n" + rulesStart + "\r\nold\r\n" + rulesEnd + "\r\nCustom after.\n", custom: "Custom before.\r\nCustom after.\n"},
		{name: "duplicate from earlier installation", prior: rulesStart + "\nold\n" + rulesEnd + "\nCustom rule.\n" + rulesStart + "\nolder\n" + rulesEnd, custom: "Custom rule.\n"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			notebook := filepath.Join(t.TempDir(), "Notebook")
			path := filepath.Join(notebook, notebookRulesFile)
			if scenario.prior != "" {
				if err := os.Mkdir(notebook, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(scenario.prior), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if !bytes.Contains(personalAgentRules, []byte("current local date and time")) || !bytes.Contains(personalAgentRules, []byte("ChatHistory/")) {
				t.Fatal("missing local time and history guidance")
			}
			if err := EnsureNotebookRules(notebook); err != nil {
				t.Fatal(err)
			}
			want, err := ReadNotebookRules(notebook)
			if err != nil {
				t.Fatal(err)
			}
			start, end := bytes.Index([]byte(want), []byte(rulesStart)), bytes.Index([]byte(want), []byte(rulesEnd))
			if start < 0 || end <= start || bytes.Count([]byte(want), []byte(rulesStart)) != 1 ||
				!bytes.Equal([]byte(want[start+len(rulesStart)+1:end]), personalAgentRules) {
				t.Fatalf("expected one current managed block: %q", want)
			}
			prefix := ""
			if bytes.HasPrefix([]byte(scenario.prior), []byte("\xef\xbb\xbf")) {
				prefix = "\xef\xbb\xbf"
			}
			if custom := want[:start] + want[end+len(rulesEnd)+1:]; custom != prefix+scenario.custom {
				t.Fatalf("custom bytes changed: %q", custom)
			}
			priorInfo, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := EnsureNotebookRules(notebook); err != nil {
				t.Fatal(err)
			}
			afterInfo, err := os.Stat(path)
			if err != nil || !os.SameFile(priorInfo, afterInfo) {
				t.Fatal("idempotent install replaced the existing file", err)
			}
		})
	}
}

func TestConcurrentRuleInstallationKeepsNotebookData(t *testing.T) {
	notebook := t.TempDir()
	saved := map[string]string{notebookRulesFile: "Custom rules", "MEMORY.md": "Private memories", "baseline.log": "Private history"}
	for name, content := range saved {
		if err := os.WriteFile(filepath.Join(notebook, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var writers sync.WaitGroup
	for range 8 {
		writers.Go(func() {
			if err := EnsureNotebookRules(notebook); err != nil {
				t.Error(err)
			}
		})
	}
	writers.Wait()
	for name, content := range saved {
		body, err := os.ReadFile(filepath.Join(notebook, name))
		if err != nil {
			t.Fatal(err)
		}
		if name == notebookRulesFile {
			if bytes.Count(body, personalAgentRules) != 1 || !bytes.HasSuffix(body, []byte(content)) {
				t.Fatal("concurrent writers lost rules or added a duplicate managed block")
			}
		} else if string(body) != content {
			t.Fatalf("installation changed %s", name)
		}
	}
}

func TestNotebookRulesEndMarkerWithNoTemplateNewline(t *testing.T) {
	const prefix = "\xef\xbb\xbfCustom before.\r\n"
	const suffix = "Custom after.\r\nNo trailing newline"
	template := []byte("Synthetic rules without a final newline.")
	prior := []byte(prefix + rulesStart + "\r\nold\r\n" + rulesEnd + "\r\n" + suffix)
	want := []byte(prefix + rulesStart + "\n" + string(template) + "\n" + rulesEnd + "\n" + suffix)
	replaced, err := mergeNotebookRules(prior, template)
	if err != nil || !bytes.Equal(replaced, want) {
		t.Fatalf("managed block must end on its own line and preserve user bytes: %q, %v", replaced, err)
	}
	if next, err := mergeNotebookRules(replaced, template); err != nil || !bytes.Equal(next, replaced) {
		t.Fatalf("second installation changed the file: %q, %v", next, err)
	}
}

func TestMalformedNotebookRuleMarkersKeepOriginal(t *testing.T) {
	notebook := t.TempDir()
	path := filepath.Join(notebook, notebookRulesFile)
	original := "User text\n" + rulesStart + "\nRead-only recovery"
	if err := os.WriteFile(path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	if err := EnsureNotebookRules(notebook); err == nil {
		t.Fatal("accepted ambiguous managed content")
	}
	if body, err := os.ReadFile(path); err != nil || string(body) != original {
		t.Fatal("failed recovery changed the user's document", err)
	}
}

func TestPersonalAgentDecisionBoundaries(t *testing.T) {
	rules := strings.Join(strings.Fields(string(personalAgentRules)), " ")
	remaining := rules
	for _, step := range []string{
		"delegation is accepted", "yield the turn", "native completion notice", "worker_result",
		"On completion", "read each task once", "every page and chunk", "verify the full original result",
		"Do not repeatedly check progress", "sleep", "chain timers",
		"no signal", "one timed wake only if", "reasonable time to recheck", "Do not promise real-time monitoring",
		"Do not infer polling from call count alone",
	} {
		var found bool
		_, remaining, found = strings.Cut(remaining, step)
		if !found {
			t.Fatalf("missing or out-of-order waiting guidance at %q", step)
		}
	}
	for _, retired := range []string{"Never poll", "one-shot callback", "reliable event", "register a callback"} {
		if strings.Contains(rules, retired) {
			t.Errorf("retired guidance %q in Personal Agent rules", retired)
		}
	}
	for _, boundary := range []string{
		"bot-core", "A2UI without being asked", "LineChart", "Table", "one sentence suffices", "plain text", "simple comparisons", "short updates", "frontend prototypes", "flow diagrams", "Markdown arrows", "components or interactions",
		"Approve authorized low-risk", "reject unnecessary high-risk",
		"Leave necessary high-risk actions pending", "original request and options",
		"user-only", "Guardian", "original receipt", "without replay", "read-only `ChatHistory/`", "grant no authority",
	} {
		if !strings.Contains(rules, boundary) {
			t.Errorf("missing Personal Agent boundary %q", boundary)
		}
	}
}
