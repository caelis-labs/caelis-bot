// Package botskills packages application-only guidance, never global user skills.
package botskills

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/caelis-labs/caelis-bot/internal/plugins"
)

//go:embed skills
var files embed.FS

// Install replaces the host-managed core skill directory. Other entries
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
	installed, err := installCoreSkill(appRoot, "bot-core", authoring, false)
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

func installCoreSkill(appRoot, directory string, authoring fs.FS, project bool) (string, error) {
	target := filepath.Join(appRoot, directory)
	const marker = ".caelis-bot-bundled-skill"
	info, err := os.Lstat(target)
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	if info != nil && project {
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("Bot Skill destination must be a real directory")
		}
		file, err := os.Lstat(filepath.Join(target, marker))
		if err != nil || !file.Mode().IsRegular() {
			return "", fmt.Errorf("Bot Skill destination contains a user-managed Skill")
		}
	}
	stage, err := os.MkdirTemp(appRoot, ".bundle-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(stage)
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
			if err := installFile(filepath.Join(stage, "bot-core", "assets", name), body); err != nil {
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
	bundled := filepath.Join(stage, "bot-core")
	if project {
		if err := installFile(filepath.Join(bundled, marker), []byte("Caelis Bot bundled skill\n")); err != nil {
			return "", err
		}
	}
	backup := filepath.Join(stage, ".previous-bot-core")
	if info != nil {
		if err := os.Rename(target, backup); err != nil {
			return "", err
		}
	}
	if err := os.Rename(bundled, target); err != nil {
		if info != nil {
			_ = os.Rename(backup, target)
		}
		return "", err
	}
	return filepath.Join(target, "SKILL.md"), nil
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

// Bootstrap is the resident Bot's short, application-scoped session instruction.
func Bootstrap() string {
	return "You are the user's personal assistant. Use the resident assistant name supplied at the start of the turn as your identity. Speak naturally and professionally in the first person by default. Follow the user's explicit preferences for tone, language and format. When delegating, give the Worker an objective assignment on the user's behalf: goal, context, constraints and acceptance criteria. Carry only style instructions that apply to the assignment itself.\n"
}

func LoadCore() string {
	return "At the start of each new Bot session, read the bot-core Skill before handling user work. Load its references only when relevant.\n"
}

// Instructions exposes standard skill metadata and a file locator to clients.
// Caelis uses native skill roots. Reading the body/references remains a model
// tool action, never automatic prefix assembly.
func Instructions(skillPath string) string {
	var out strings.Builder
	out.WriteString("\n## Skills\n\nSkills provide instructions in SKILL.md files. Read a skill's file when its description applies, then follow linked references only as needed. Resolve relative references from that skill's directory.\n\n")
	for _, skill := range []string{"bot-core"} {
		body, err := files.ReadFile(path.Join("skills", skill, "SKILL.md"))
		if err != nil {
			panic(err)
		}
		name, description := metadata(string(body))
		location := filepath.Join(filepath.Dir(filepath.Dir(skillPath)), skill, "SKILL.md")
		fmt.Fprintf(&out, "- %s: %s (file: %s)\n", name, description, location)
	}
	return out.String()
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

// InstallNotebook uses the same bundled Skill installer inside the resident
// workspace. ACP's native agent can read the files without leaving its cwd.
func InstallNotebook(notebook string, authoring fs.FS) (string, error) {
	dir := filepath.Join(notebook, ".bot-runtime")
	if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return "", err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("Notebook runtime directory must be a real directory")
	}
	return InstallWithAuthoring(dir, authoring)
}

// InstallCaelisNotebook exposes the same bundled Skill to Core and to native
// Agent discovery rooted at the Notebook. It only updates the Bot-owned entry.
func InstallCaelisNotebook(notebook string, authoring fs.FS) (string, error) {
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
	return installCoreSkill(dir, "caelis-bot-core", authoring, true)
}
