package contentpack

import (
	"encoding/json"
	"strings"

	"github.com/caelis-labs/caelis-bot/resources"
)

type figure struct {
	model, avatar string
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
		var sage, witch bool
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
			if character.ID == "caelis" && variant.Model != "" {
				switch variant.ID {
				case "sage-dress":
					sage = true
				case "star-witch":
					witch = true
				}
			}
			model := publicURL(variant.Model)
			if character.ID == pack.DefaultCharacter && variant.ID == pack.DefaultVariant {
				id = defaultKey
				model = "" // The renderer resolves the default and its animated portrait from this manifest.
			}
			figures = append(figures, builtinFigure{Choice{id, name, "", "内置"}, figure{model, publicURL(variant.Avatar)}, character.Hidden})
		}
		// Persist the user's choice, never a clock-driven change. Each surface
		// resolves the two bundled models using its current local time.
		if sage && witch && !character.Hidden && defaultKey == "builtin:caelis" && pack.DefaultVariant == "sage-dress" {
			figures = append(figures, builtinFigure{choice: Choice{"builtin:caelis/local-time", "Caelis · Day & night", "", "内置"}})
		}
	}
	// Recognize the former recovery-model choice on profile upgrade.
	return append(figures, builtinFigure{Choice{"builtin:stick", "Stick", "", "内置"}, figure{model: publicURL(pack.FallbackModel)}, true}), defaultKey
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
