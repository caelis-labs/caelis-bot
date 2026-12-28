package desktop

import (
	"errors"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"

	"github.com/caelis-labs/caelis-bot/internal/contentpack"
)

func TestWardrobePublishesOnlySuccessfulSelection(t *testing.T) {
	r, err := contentpack.NewRegistry(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var published []contentpack.Appearance
	service := Service{content: r, contentChanged: func(a contentpack.Appearance) { published = append(published, a) }}
	const mixed = "builtin:caelis+builtin:caelis/sakura-tea"
	result, err := service.SelectAppearance(mixed, "follow")
	if err != nil || len(published) != 1 || published[0] != result.Appearance || published[0].Key != mixed || published[0].Avatar != "" {
		t.Fatal(result.Appearance, published, err)
	}
	var rejected *api.ActionRejectedError
	if _, err := service.SelectAppearance("builtin:whale-girl/maid+builtin:caelis", "follow"); !errors.As(err, &rejected) {
		t.Fatal("invalid look accepted")
	}
	after, err := service.Appearance()
	if err != nil || len(published) != 1 || after != result.Appearance {
		t.Fatal(after, published, err)
	}
}
