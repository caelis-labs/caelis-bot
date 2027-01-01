package contentpack

import (
	"encoding/json"
	"strings"

	"github.com/caelis-labs/caelis-bot/resources"
)

type builtinCatalog struct {
	Schema int
	Rig    string
	Sets   map[string]struct{ Clothing, Headwear Choice }
}

var wardrobeCatalog = func() builtinCatalog {
	var data builtinCatalog
	if json.Unmarshal([]byte(resources.Wardrobe), &data) != nil || data.Schema != 1 || len(data.Rig) != 64 {
		panic("invalid wardrobe catalog")
	}
	return data
}()

type figure struct {
	model, avatar string
	petScale      float64
}

type builtinFigure struct {
	choice Choice
	figure
	hidden bool
}

// The embedded manifest is verified at build time. Models and portraits live once
// in the packaged frontend. The persisted default key predates costume selection.
var builtinFigures, defaultCharacter = readBuiltinFigures(resources.CharacterPack)

func readBuiltinFigures(manifest string) ([]builtinFigure, string) {
	var pack struct {
		DefaultCharacter, DefaultVariant, FallbackModel string
		Characters                                      []struct {
			ID, Name string
			PetScale float64
			Hidden   bool
			Variants []struct {
				ID, Model, Avatar string
			}
		}
	}
	if err := json.Unmarshal([]byte(manifest), &pack); err != nil {
		panic(err)
	}
	publicURL := func(path string) string { return strings.TrimPrefix(path, "frontend/public") }
	defaultKey := "builtin:" + pack.DefaultCharacter
	var figures []builtinFigure
	for _, character := range pack.Characters {
		for _, variant := range character.Variants {
			name := character.Name
			if name == "" { // Built-in contracts v1–v3 have only a character ID.
				name = character.ID
				name = strings.ToUpper(name[:1]) + name[1:]
			}
			if len(character.Variants) > 1 {
				name += " · " + variant.ID
			}
			id := "builtin:" + character.ID + "/" + variant.ID
			model := publicURL(variant.Model)
			if character.ID == pack.DefaultCharacter && variant.ID == pack.DefaultVariant {
				id = defaultKey
				model = "" // The renderer resolves the default and its animated portrait from this manifest.
			}
			choice := Choice{ID: id, Name: name, Group: "内置", Slot: "set"}
			if set, ok := wardrobeCatalog.Sets[id]; ok {
				choice.Base = set.Clothing.Base
				model = ""
			}
			figures = append(figures, builtinFigure{choice, figure{model, publicURL(variant.Avatar), character.PetScale}, character.Hidden})
		}
	}
	// Recognize retired built-in selections on profile upgrade.
	return append(
		figures,
		builtinFigure{Choice{ID: "builtin:caelis/local-time", Group: "内置"}, figure{}, true},
		builtinFigure{Choice{ID: "builtin:stick", Name: "Stick", Group: "内置"}, figure{model: publicURL(pack.FallbackModel)}, true},
	), defaultKey
}

// PetScale follows the body of a mixed outfit, independent of its portrait.
func (a Appearance) PetScale() float64 {
	body, _, _ := strings.Cut(a.Selection.Character, "+")
	for _, f := range builtinFigures {
		if f.choice.ID == body && f.petScale > 0 {
			return f.petScale
		}
	}
	return 1
}

// Resolve retired selections at both admission and startup. Keep the original
// saved bytes on startup so the profile remains readable by older releases.
func resolveBuiltinSelection(s Selection) Selection {
	for _, builtin := range builtinFigures {
		if builtin.hidden && builtin.choice.ID == s.Character {
			return defaultSelection()
		}
	}
	return s
}
