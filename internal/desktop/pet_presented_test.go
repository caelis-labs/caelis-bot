package desktop

import (
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/contentpack"
)

type inputProbe struct {
	fakeDriver
	calls []contentpack.Appearance
}

func (d *inputProbe) petInput(a contentpack.Appearance) { d.calls = append(d.calls, a) }

func TestPetInputFollowsPresentedRevision(t *testing.T) {
	s := newService(&memoryStore{value: defaults()})
	var err error
	s.content, err = contentpack.NewRegistry(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	d := &inputProbe{fakeDriver: fakeDriver{displays: []Rect{{0, 0, 1440, 900}}}}
	s.start(d)
	initial, err := s.Appearance()
	if err != nil {
		t.Fatal(err)
	}
	s.SurfaceReady("pet", initial.Revision)
	next, err := s.SelectAppearance("builtin:ne10/prism", "follow")
	if err != nil {
		t.Fatal(err)
	}
	s.SurfaceReady("pet", initial.Revision)
	s.SurfaceReady("pet", next.Appearance.Revision+1)
	s.SurfaceReady("chat", next.Appearance.Revision)
	if len(d.calls) != 1 || d.calls[0].Key != initial.Key {
		t.Fatal("input policy changed before the new model was mounted")
	}
	s.SurfaceReady("pet", next.Appearance.Revision)
	if len(d.calls) != 2 || d.calls[1].Clothing.Base != "ne10-v1" || d.calls[1].Headwear.Base != "ne10-v1" {
		t.Fatal("mounted actor was not identified by the registry", d.calls)
	}
	back, err := s.SelectAppearance("builtin:whale-girl/maid", "follow")
	if err != nil {
		t.Fatal(err)
	}
	s.SurfaceReady("pet", back.Appearance.Revision)
	s.shutdown()
	s.SurfaceReady("pet", back.Appearance.Revision)
	if len(d.calls) != 3 || d.calls[2].Key != "builtin:whale-girl/maid" {
		t.Fatal("late receipt or incorrect appearance", d.calls)
	}
}
