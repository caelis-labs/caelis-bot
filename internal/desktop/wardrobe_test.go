package desktop

import (
	"errors"
	"math"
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

func TestCharacterScalePreservesPreference(t *testing.T) {
	root := t.TempDir()
	store := &memoryStore{value: Placement{X: 600, Y: 200, Positioned: true, Visible: true, Scale: 1}}
	start := func() (*Service, *fakeDriver) {
		s := newService(store)
		s.content = contentpack.NewRecoveringRegistry(root)
		d := &fakeDriver{displays: []Rect{{0, 40, 1440, 860}}}
		s.start(d)
		return s, d
	}
	s, d := start()
	for _, scale := range []float64{MinScale, 1, MaxScale} {
		if err := s.PreviewScale(scale); err != nil {
			t.Fatal(err)
		}
		if err := s.CommitScale(); err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"builtin:ne10/prism", "builtin:ne10/sailor", "builtin:whale-girl/maid", "builtin:caelis", "builtin:ne10/prism"} {
			if _, err := s.SelectAppearance(key, "follow"); err != nil {
				t.Fatal(err)
			}
			want := scale
			if key == "builtin:ne10/prism" || key == "builtin:ne10/sailor" {
				want *= 1.3
			}
			p := d.placement
			if p.Scale != want || s.Placement().Scale != scale || store.value.Scale != scale || math.Abs(p.X+90*want-690) > 1e-6 || math.Abs(p.Y+44*want-244) > 1e-6 {
				t.Fatalf("%s at %v: %+v, saved %+v", key, scale, p, store.value)
			}
		}
	}
	s.moved(1400, 850)
	p := d.placement
	if p.X+BaseWidth*p.Scale > 1440 || p.Y+BaseHeight*p.Scale > 900 {
		t.Fatal(p)
	}
	s.shutdown()
	s, d = start()
	if d.placement != p || s.Placement().Scale != MaxScale {
		t.Fatal(d.placement)
	}
	d.displays = []Rect{{0, 0, 280, 360}}
	s.recoverDisplay()
	if d.placement.Scale != 1.5 || store.value.Scale != MaxScale {
		t.Fatal(d.placement)
	}
	d.displays = []Rect{{0, 40, 1440, 860}}
	s.recoverDisplay()
	if d.placement.Scale != MaxScale*1.3 {
		t.Fatal(d.placement)
	}
}
