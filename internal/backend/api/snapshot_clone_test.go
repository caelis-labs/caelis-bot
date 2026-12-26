package api

import (
	"os"
	"reflect"
	"testing"
)

// Traverse the schema in tests so any future pointer, slice or map also has
// to be detached. Production polling uses the typed implementation.
func TestSnapshotCloneOwnsAllMutableFields(t *testing.T) {
	var original Snapshot
	var fill func(reflect.Value)
	fill = func(v reflect.Value) {
		switch v.Kind() {
		case reflect.Struct:
			for i := range v.NumField() {
				fill(v.Field(i))
			}
		case reflect.Pointer:
			v.Set(reflect.New(v.Type().Elem()))
			fill(v.Elem())
		case reflect.Slice:
			v.Set(reflect.MakeSlice(v.Type(), 1, 1))
			fill(v.Index(0))
		case reflect.Map:
			if v.Type() != reflect.TypeFor[map[string]string]() {
				t.Fatalf("cover nested map values for %s", v.Type())
			}
			v.Set(reflect.ValueOf(map[string]string{"key": "value"}))
		case reflect.String:
			v.SetString("original")
		case reflect.Bool:
			v.SetBool(true)
		case reflect.Int, reflect.Int64:
			v.SetInt(1)
		case reflect.Uint, reflect.Uint64:
			v.SetUint(1)
		case reflect.Func:
			// An image opener is a capability. Cloning must not invoke it.
		default:
			t.Fatalf("extend the snapshot fixture for %v", v.Type())
		}
	}
	fill(reflect.ValueOf(&original).Elem())
	cloned := original.Clone()
	if !reflect.DeepEqual(original, cloned) || !reflect.DeepEqual(Snapshot{}, Snapshot{}.Clone()) {
		t.Fatal("cloning changed native facts or nil/empty distinctions")
	}
	var check func(string, reflect.Value, reflect.Value)
	check = func(path string, a, b reflect.Value) {
		switch a.Kind() {
		case reflect.Struct:
			for i := range a.NumField() {
				check(path+"."+a.Type().Field(i).Name, a.Field(i), b.Field(i))
			}
		case reflect.Pointer, reflect.Map, reflect.Slice:
			if a.Pointer() == b.Pointer() {
				t.Errorf("shared mutable field %s", path)
				return
			}
			switch a.Kind() {
			case reflect.Pointer:
				check(path, a.Elem(), b.Elem())
			case reflect.Slice:
				check(path+"[]", a.Index(0), b.Index(0))
			}
		}
	}
	check("snapshot", reflect.ValueOf(original), reflect.ValueOf(cloned))
}

func TestRecentViewCannotOpenAttachments(t *testing.T) {
	source := &ChatImageSource{Open: func() (*os.File, error) {
		t.Fatal("copying a view opened the file")
		return nil, nil
	}}
	s := Snapshot{Items: []Item{{
		ID: "last", ImageOutput: source, Links: []ChatLink{{
			Destination: "image", Source: source, Image: &MediaImage{ID: "handle"},
		}},
	}}}
	item := s.RecentView().Items[0]
	if item.ImageOutput != nil || item.Links[0].Source != nil || item.Links[0].Image.ID != "handle" {
		t.Fatal("recent activity needs only the public image handle")
	}
	full := s.Clone().Items[0]
	if full.ImageOutput.Open == nil || full.Links[0].Source.Open == nil {
		t.Fatal("reading recent activity removed the host's file opener")
	}
}

func TestSnapshotViewsPreserveDifferentAuthority(t *testing.T) {
	s := Snapshot{RuntimeOwner: "owner", ChatOwner: "chat", CurrentTurn: "current",
		LastReceipt:     Receipt{ID: "original", Outcome: "unknown", ChatOwner: "chat", Replayed: true},
		InputSources:    []InputSource{{RequestID: "original"}},
		Items:           []Item{{ID: "early", Kind: "assistant", TurnKey: "early"}, {ID: "current", Kind: "user", TurnKey: "current"}},
		ChatLinkRepairs: []Item{{ID: "repair"}},
		Approvals: []Approval{
			{ID: "control", NativeID: "native", Status: "pending", Action: "private"},
			{ID: "worker", Owner: "task", TaskID: "task", Status: "pending"},
		},
	}
	recent := s.RecentView()
	if len(recent.Items) != 1 || recent.Items[0].ID != "current" || len(recent.ChatLinkRepairs) != 0 ||
		!reflect.DeepEqual(recent.InputSources, s.InputSources) || !reflect.DeepEqual(recent.Approvals, s.Approvals) || recent.LastReceipt != s.LastReceipt {
		t.Fatal("recent read lost native evidence or traversed history")
	}
	quick := s.ComposerView()
	if len(quick.Items) != 0 || len(quick.ChatLinkRepairs) != 0 || len(quick.InputSources) != 0 ||
		quick.RuntimeOwner != "" || quick.ChatOwner != "" || quick.LastReceipt != (Receipt{ID: "original", Outcome: "unknown"}) ||
		!reflect.DeepEqual(quick.Approvals, []Approval{{Status: "pending"}}) {
		t.Fatal("composer retained private data or lost the original outcome")
	}
}
