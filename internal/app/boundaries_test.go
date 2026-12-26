package app

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// Only the composition root binds a concrete adapter, a resident or the task
// manager. A package may use its own subpackages on any target platform.
var allowedImporters = map[string][]string{
	"backend/acp":    {"app"},
	"backend/caelis": {"app"},
	"backend/codex":  {"app"},
	"bot":            {"app"},
	"tasks":          {"app"},
	"app":            {"desktop", "headless"},
	"desktop":        {"websurface", "headless"},
	"websurface":     {"headless"},
	"headless":       {},
}

// Check the production tree, including files excluded by local build tags.
// ImportsOnly keeps this independent of toolchains for other operating systems.
func TestProductDependencyDirection(t *testing.T) {
	const module = "github.com/caelis-labs/caelis-bot/internal/"
	root := filepath.Join("..", "..", "internal")
	files := token.NewFileSet()
	err := filepath.WalkDir(root, func(filename string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := entry.Name()
		if entry.IsDir() {
			switch name {
			case "testdata", "vendor", "node_modules":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		dir, err := filepath.Rel(root, filepath.Dir(filename))
		if err != nil {
			return err
		}
		from := filepath.ToSlash(dir)
		file, err := parser.ParseFile(files, filename, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, spec := range file.Imports {
			path, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}
			if strings.HasPrefix(path, "github.com/caelis-labs/caelis/internal/") {
				t.Errorf("%s imports private sibling %s", files.Position(spec.Pos()), path)
			}
			to, local := strings.CutPrefix(path, module)
			if local && !allowedProductImport(from, to) {
				t.Errorf("%s imports %s outside its owning layer", files.Position(spec.Pos()), path)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func allowedProductImport(from, to string) bool {
	in := func(path, owner string) bool {
		return path == owner || strings.HasPrefix(path, owner+"/")
	}
	for owner, allowed := range allowedImporters {
		if in(to, owner) && !in(from, owner) {
			return slices.ContainsFunc(allowed, func(importer string) bool { return in(from, importer) })
		}
	}
	return true
}
