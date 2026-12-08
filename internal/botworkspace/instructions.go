package botworkspace

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"os"
)

//go:embed personal-agent.md
var personalAgentRules []byte

const (
	notebookRulesFile = "AGENTS.md"
	rulesStart        = "<!-- Caelis Bot: managed rules begin -->"
	rulesEnd          = "<!-- Caelis Bot: managed rules end -->"
)

// EnsureNotebookRules publishes the Bot-managed rules before resident discovery.
// Only the bytes between the managed markers (including the markers' lines) belong to Bot.
func EnsureNotebookRules(notebook string) error {
	if err := os.MkdirAll(notebook, 0700); err != nil {
		return err
	}
	root, err := openNotebookRoot(notebook)
	if err != nil {
		return err
	}
	defer root.Close()
	lock, err := lockConfig(root)
	if err != nil {
		return err
	}
	defer lock.Close()
	prior, err := readRegular(root, notebookRulesFile)
	if err != nil {
		return err
	}
	next, err := mergeNotebookRules(prior, personalAgentRules)
	if err != nil || bytes.Equal(prior, next) {
		return err
	}
	return replace(root, notebookRulesFile, prior, next)
}

// ReadNotebookRules uses the same root document for ACP clients without native rule discovery.
func ReadNotebookRules(notebook string) (string, error) {
	root, err := openNotebookRoot(notebook)
	if err != nil {
		return "", err
	}
	defer root.Close()
	body, err := readRegular(root, notebookRulesFile)
	if err == nil && body == nil {
		err = fmt.Errorf("%s is missing", notebookRulesFile)
	}
	return string(body), err
}

func openNotebookRoot(notebook string) (*os.Root, error) {
	info, err := os.Lstat(notebook)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("Notebook must be a real directory")
	}
	root, err := os.OpenRoot(notebook)
	if err != nil {
		return nil, err
	}
	if opened, err := root.Stat("."); err != nil || !os.SameFile(info, opened) {
		root.Close()
		return nil, errors.New("Notebook changed while opening")
	}
	return root, nil
}

func mergeNotebookRules(prior, rules []byte) ([]byte, error) {
	const bom = "\xef\xbb\xbf"
	var merged bytes.Buffer
	if bytes.HasPrefix(prior, []byte(bom)) {
		prior = prior[len(bom):]
		merged.WriteString(bom)
	}
	prefixSize := merged.Len()
	writeRules := func(out *bytes.Buffer) {
		fmt.Fprintln(out, rulesStart)
		out.Write(rules)
		if len(rules) != 0 && rules[len(rules)-1] != '\n' {
			out.WriteByte('\n')
		}
		fmt.Fprintln(out, rulesEnd)
	}
	inside, installed := false, false
	for line := range bytes.SplitAfterSeq(prior, []byte("\n")) {
		switch string(bytes.TrimSuffix(bytes.TrimSuffix(line, []byte("\n")), []byte("\r"))) {
		case rulesStart:
			if inside {
				return nil, errors.New("nested Bot rule markers in AGENTS.md")
			}
			inside = true
		case rulesEnd:
			if !inside {
				return nil, errors.New("unmatched Bot rule marker in AGENTS.md")
			}
			if !installed {
				writeRules(&merged)
				installed = true
			}
			inside = false
		default:
			if !inside {
				merged.Write(line)
			}
		}
	}
	if inside {
		return nil, errors.New("unclosed Bot rule marker in AGENTS.md")
	}
	if !installed {
		// Keep the short managed rules ahead of user text so native document
		// budgets cannot silently trim the role from a large existing file.
		merged.Truncate(prefixSize)
		writeRules(&merged)
		merged.Write(prior)
	}
	return merged.Bytes(), nil
}
