// Package botskills packages application-only guidance, never global user skills.
package botskills

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/caelis-labs/caelis-bot/internal/plugins"
)

//go:embed skills
var files embed.FS

const visualSkill = "caelis-visualization"

// Install replaces the host-managed skills. Other entries
// under app-skills, Notebook, plugin packages, and custom skills are untouched.
func Install(root string) (string, error) {
	return InstallWithAuthoring(root, nil)
}

func InstallWithAuthoring(root string, authoring fs.FS) (string, error) {
	appRoot := filepath.Join(root, "app-skills")
	if err := os.MkdirAll(appRoot, 0700); err != nil {
		return "", err
	}
	info, err := os.Lstat(appRoot)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("app-skills must be a real directory")
	}
	installed, err := installSkills(appRoot, "bot-core", authoring, false, os.Rename)
	if err != nil {
		return "", err
	}
	for _, old := range []string{"caelis-bot-memory", "caelis-dream", "bot-dream"} {
		if err := os.RemoveAll(filepath.Join(appRoot, old)); err != nil {
			return "", err
		}
	}
	// A previous Runtime's confirmed directory is not evidence for this one.
	if err := os.Remove(filepath.Join(appRoot, "mcp-tools.json")); err != nil && !os.IsNotExist(err) {
		return "", err
	}
	return installed, nil
}

func installSkills(appRoot, directory string, authoring fs.FS, project bool, rename func(string, string) error) (_ string, err error) {
	const marker = ".caelis-bot-bundled-skill"
	// Check both destinations before publishing either guide. The private
	// bot-core predates ownership markers. The new entry has no legacy path.
	names := []string{"bot-core", visualSkill}
	targets := []string{filepath.Join(appRoot, directory), filepath.Join(appRoot, visualSkill)}
	existing := make([]bool, len(targets))
	for i, target := range targets {
		info, err := os.Lstat(target)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("Bot Skill destination must be a real directory")
		}
		existing[i] = true
		if project || names[i] == visualSkill {
			file, err := os.Lstat(filepath.Join(target, marker))
			if err != nil || !file.Mode().IsRegular() {
				return "", fmt.Errorf("Bot Skill destination contains a user-managed Skill")
			}
		}
	}
	stage, err := os.MkdirTemp(appRoot, ".bundle-*")
	if err != nil {
		return "", err
	}
	keepStage := false
	defer func() {
		if !keepStage {
			_ = os.RemoveAll(stage)
		}
	}()
	err = fs.WalkDir(files, "skills", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		body, err := files.ReadFile(name)
		if err != nil {
			return err
		}
		return installFile(filepath.Join(stage, filepath.FromSlash(strings.TrimPrefix(name, "skills/"))), body)
	})
	if err != nil {
		return "", err
	}
	if authoring != nil {
		for _, name := range []string{"a2ui-check.mjs", "a2ui-preview.html"} {
			body, err := fs.ReadFile(authoring, name)
			if err != nil {
				return "", err
			}
			if err := installFile(filepath.Join(stage, visualSkill, "assets", name), body); err != nil {
				return "", err
			}
		}
	}
	catalog, err := plugins.ReviewedCatalog()
	if err != nil {
		return "", err
	}
	body, err := json.Marshal(catalog)
	if err != nil {
		return "", err
	}
	if err := installFile(filepath.Join(stage, "bot-core", "assets", "plugin-catalog.json"), body); err != nil {
		return "", err
	}
	for _, name := range names {
		if err := installFile(filepath.Join(stage, name, marker), []byte("Caelis Bot bundled skill\n")); err != nil {
			return "", err
		}
	}
	// Register each undo immediately after a successful move. Defers unwind in
	// reverse order, before stage cleanup, including on a later backup failure.
	for i, target := range targets {
		source := filepath.Join(stage, names[i])
		backup := filepath.Join(stage, ".previous-"+names[i])
		if existing[i] {
			if err := rename(target, backup); err != nil {
				return "", err
			}
		}
		published := false
		defer func() {
			if err == nil {
				return
			}
			// Move the new tree back even when this target had no predecessor.
			// Never overwrite it if that move fails. Preserve the recovery directory.
			var rollback error
			if published {
				rollback = rename(target, source)
			}
			if rollback == nil && existing[i] {
				rollback = rename(backup, target)
			}
			if rollback != nil {
				keepStage = true
				err = errors.Join(err, fmt.Errorf("restore %s (retained stage %s): %w", names[i], stage, rollback))
			}
		}()
		if err := rename(source, target); err != nil {
			return "", err
		}
		published = true
	}
	return filepath.Join(targets[0], "SKILL.md"), nil
}

func installFile(path string, body []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	// Replace an old bundle file without following a user-created symlink.
	f, err := os.CreateTemp(filepath.Dir(path), ".skill-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(body); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	return nil
}

// Instructions exposes bundled metadata to clients without native discovery.
// skillFile is the installed SKILL.md returned by the installer. Its parent
// directory may have a different name from the Skill's frontmatter identity.
func Instructions(skillFile string) string {
	var guide strings.Builder
	guide.WriteString("\n## Skills\n\nSkills provide instructions in SKILL.md files. Read a skill's file when its description applies, then follow linked references only as needed. Resolve relative references from that skill's directory.\n\n")
	for _, id := range []string{"bot-core", visualSkill} {
		body, err := files.ReadFile("skills/" + id + "/SKILL.md")
		if err != nil {
			panic(err)
		}
		name, description := metadata(string(body))
		path := skillFile
		if id == visualSkill {
			path = filepath.Join(filepath.Dir(filepath.Dir(skillFile)), id, "SKILL.md")
		}
		fmt.Fprintf(&guide, "- %s: %s (file: %s)\n", name, description, path)
	}
	return guide.String()
}

// The bundled frontmatter deliberately uses simple single-line scalar values.
// Keep its metadata in one source; bundle tests reject unsupported formatting.
func metadata(body string) (name, description string) {
	body = strings.ReplaceAll(body, "\r\n", "\n")
	_, front, ok := strings.Cut(body, "---\n")
	if !ok {
		return
	}
	front, _, _ = strings.Cut(front, "\n---")
	for line := range strings.SplitSeq(front, "\n") {
		key, value, _ := strings.Cut(line, ": ")
		switch key {
		case "name":
			name = value
		case "description":
			description = value
		}
	}
	return
}

// InstallProject uses the Notebook's native Skill directory. The stable path
// also preserves earlier Caelis installations of the Bot-owned entry.
func InstallProject(notebook string, authoring fs.FS) (string, error) {
	dir := notebook
	for _, name := range []string{".agents", "skills"} {
		dir = filepath.Join(dir, name)
		if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
			return "", err
		}
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("Notebook Skill directory must be a real directory")
		}
	}
	return installSkills(dir, "caelis-bot-core", authoring, true, os.Rename)
}
