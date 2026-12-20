package botworkspace

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"

	"github.com/caelis-labs/caelis-bot/internal/dirlink"
)

const skillManifestRel = ".agents/skills/.caelis-bot-links.json"

var skillLinkNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)

// PluginSkillLinkName builds the managed link name in Notebook/.agents/skills
// for a verified plugin Skill root (<store>/versions/<package>/<version>/skills/<name>).
func PluginSkillLinkName(root string) string {
	pkg := filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(root))))
	return "plugin-" + pkg + "-" + filepath.Base(root)
}

func safeSkillLinkName(name string) bool {
	return skillLinkNamePattern.MatchString(name) && name != "." && name != ".." && filepath.Base(name) == name
}

func desiredSkillLinks(builtinRoots, pluginRoots []string) (map[string]string, error) {
	desired := make(map[string]string, len(builtinRoots)+len(pluginRoots))
	add := func(name, target string) error {
		if !safeSkillLinkName(name) || !filepath.IsAbs(target) {
			return errors.New("unsafe Bot Skill link")
		}
		if existing, exists := desired[name]; exists && existing != target {
			return errors.New("Bot skill link collision")
		}
		desired[name] = target
		return nil
	}
	for _, root := range builtinRoots {
		if err := add(filepath.Base(root), root); err != nil {
			return nil, err
		}
	}
	for _, root := range pluginRoots {
		if err := add(PluginSkillLinkName(root), root); err != nil {
			return nil, err
		}
	}
	return desired, nil
}

func ensureWorkspaceDir(path string) error {
	if err := os.MkdirAll(path, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("Bot project directory is not a real directory")
	}
	return nil
}

func checkOptionalRealDir(root *os.Root, rel string) (bool, error) {
	info, err := root.Lstat(rel)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return false, errors.New("Bot project directory is not a real directory")
	}
	return true, nil
}

func readSkillManifest(root *os.Root) (map[string]string, []byte, error) {
	raw, err := readRegular(root, filepath.FromSlash(skillManifestRel))
	if err != nil {
		return nil, nil, err
	}
	previous := map[string]string{}
	if raw != nil {
		if json.Unmarshal(raw, &previous) != nil {
			return nil, nil, errors.New("invalid Bot Skill link manifest")
		}
	}
	for name, target := range previous {
		if !safeSkillLinkName(name) || !filepath.IsAbs(target) {
			return nil, nil, errors.New("unsafe Bot Skill link manifest")
		}
	}
	return previous, raw, nil
}

func validateSkillState(skillDir string, previous, desired map[string]string) error {
	for name, target := range previous {
		if desired[name] == target {
			continue
		}
		actual, err := os.Readlink(filepath.Join(skillDir, name))
		if err != nil || actual != target {
			return errors.New("Bot skill link was changed externally")
		}
	}
	for name, target := range desired {
		link := filepath.Join(skillDir, name)
		if actual, err := os.Readlink(link); err == nil {
			if actual != target {
				// An installed plugin upgrade keeps the same discovery name but
				// moves its Skill to a new verified package generation. The old
				// link may be replaced only when the Bot manifest still owns it.
				if previous[name] != actual {
					return errors.New("Bot skill link collision")
				}
			}
			continue
		}
		if _, err := os.Lstat(link); err == nil {
			return errors.New("Bot skill path collision")
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// ValidateSkillLinks verifies that workspace/.agents/skills can safely project
// the requested links without touching existing configuration or user files.
func ValidateSkillLinks(workspace string, builtinRoots, pluginRoots []string) error {
	if workspace == "" {
		return nil
	}
	if !filepath.IsAbs(workspace) {
		return errors.New("Bot workspace must be absolute")
	}
	desired, err := desiredSkillLinks(builtinRoots, pluginRoots)
	if err != nil {
		return err
	}
	if err := ensureWorkspaceDir(workspace); err != nil {
		return err
	}
	root, err := os.OpenRoot(workspace)
	if err != nil {
		return err
	}
	defer root.Close()
	lock, err := lockConfig(root)
	if err != nil {
		return err
	}
	defer lock.Close()
	agentsExists, err := checkOptionalRealDir(root, ".agents")
	if err != nil {
		return err
	}
	if !agentsExists {
		return nil
	}
	skillsExists, err := checkOptionalRealDir(root, filepath.Join(".agents", "skills"))
	if err != nil {
		return err
	}
	if !skillsExists {
		return nil
	}
	previous, _, err := readSkillManifest(root)
	if err != nil {
		return err
	}
	return validateSkillState(filepath.Join(workspace, ".agents", "skills"), previous, desired)
}

// SyncSkillLinks reconciles managed Skill links under workspace/.agents/skills
// and updates .caelis-bot-links.json. User-created directories, files, and
// unmanaged links are preserved.
func SyncSkillLinks(workspace string, builtinRoots, pluginRoots []string) error {
	if workspace == "" {
		return nil
	}
	if !filepath.IsAbs(workspace) {
		return errors.New("Bot workspace must be absolute")
	}
	desired, err := desiredSkillLinks(builtinRoots, pluginRoots)
	if err != nil {
		return err
	}
	if err := ensureWorkspaceDir(workspace); err != nil {
		return err
	}
	root, err := os.OpenRoot(workspace)
	if err != nil {
		return err
	}
	defer root.Close()
	lock, err := lockConfig(root)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := ensureDir(root, ".agents"); err != nil {
		return err
	}
	if err := ensureDir(root, filepath.Join(".agents", "skills")); err != nil {
		return err
	}
	previous, priorRaw, err := readSkillManifest(root)
	if err != nil {
		return err
	}
	skillDir := filepath.Join(workspace, ".agents", "skills")
	if err := validateSkillState(skillDir, previous, desired); err != nil {
		return err
	}
	for name, target := range previous {
		if desired[name] == target {
			continue
		}
		link := filepath.Join(skillDir, name)
		actual, err := os.Readlink(link)
		if err != nil || actual != target {
			return errors.New("Bot skill link was changed externally")
		}
		if err := os.Remove(link); err != nil {
			return err
		}
	}
	for name, target := range desired {
		link := filepath.Join(skillDir, name)
		if actual, err := os.Readlink(link); err == nil {
			if actual != target {
				return errors.New("Bot skill link collision")
			}
			continue
		}
		if _, err := os.Lstat(link); err == nil {
			return errors.New("Bot skill path collision")
		}
		if err := dirlink.Create(target, link); err != nil {
			return err
		}
	}
	nextRaw, err := json.Marshal(desired)
	if err != nil {
		return err
	}
	if priorRaw != nil && string(priorRaw) == string(nextRaw) {
		return nil
	}
	return replace(root, filepath.FromSlash(skillManifestRel), priorRaw, nextRaw)
}
