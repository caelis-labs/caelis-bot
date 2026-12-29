package contentpack

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// Exercise actual distribution GLBs as new releases. No builtin alias or
// filename is used by the importer. A browser fixture may consume the exact
// bytes authorized by the registry in an isolated test directory.
func TestWearableDistribution(t *testing.T) {
	dir := "../../frontend/dist/models"
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		t.Skip("build frontend first")
	}
	r, _ := NewRegistry(t.TempDir())
	for _, slot := range []string{"clothing", "headwear"} {
		b, err := os.ReadFile(filepath.Join(dir, "sage-dress-"+slot+".glb"))
		if err != nil {
			t.Fatal(err)
		}
		b = mutateGLB(t, b, func(d map[string]any) {
			m := d["extras"].(map[string]any)["caelis"].(map[string]any)
			m["id"] = "demo." + slot
			m["version"] = "1.0.0"
			// Community GLBs use core PBR, without the embedded specular extension.
			delete(d, "extensionsUsed")
			for _, mat := range d["materials"].([]any) {
				delete(mat.(map[string]any), "extensions")
			}
		})
		bad := mutateGLB(t, b, func(d map[string]any) {
			for _, node := range d["nodes"].([]any) {
				n := node.(map[string]any)
				if n["name"] == "head" {
					n["name"] = "other"
				}
			}
		})
		if _, err = r.Install(sourceFile(t, bad)); err == nil {
			t.Fatal("accepted incompatible skeleton")
		}
		if _, err = r.Install(sourceFile(t, b)); err != nil {
			t.Fatal(slot, err)
		}
	}
	s, err := r.Select(Selection{"demo.clothing@1.0.0/demo.clothing+demo.headwear@1.0.0/demo.headwear", "follow"})
	if err != nil {
		t.Fatal(err)
	}
	hat, err := os.ReadFile("testdata/party-hat.glb")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.Install(sourceFile(t, bundle(t, hat, ""))); err != nil {
		t.Fatal(err)
	}
	rigid, err := r.Select(Selection{"builtin:caelis+test.bundle@1.0.0/demo.party-hat", "follow"})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []Choice{s.Appearance.Clothing, s.Appearance.Headwear, rigid.Appearance.Headwear} {
		w := httptest.NewRecorder()
		r.Handler(nil).ServeHTTP(w, httptest.NewRequest("GET", c.Model, nil))
		if w.Code != 200 {
			t.Fatal(w.Code)
		}
		if out := os.Getenv("CAELIS_TEST_WEARABLE_DIR"); out != "" {
			name := c.Slot
			if c.Kind == "rigid" {
				name = "rigid"
			}
			if err = os.WriteFile(filepath.Join(out, name+".glb"), w.Body.Bytes(), 0600); err != nil {
				t.Fatal(err)
			}
			data, _ := json.Marshal([]Appearance{s.Appearance, rigid.Appearance})
			if err = os.WriteFile(filepath.Join(out, "appearance.json"), data, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
}
