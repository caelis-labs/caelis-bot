package contentpack

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/resources"
)

func TestUnavailableContentStoreUsesBuiltinAndRecoversOriginalStore(t *testing.T) {
	root := filepath.Join(t.TempDir(), "blocked")
	if err := os.WriteFile(root, []byte("obstruction"), 0600); err != nil {
		t.Fatal(err)
	}
	r := NewRecoveringRegistry(root)
	if state := r.State(); state.Appearance.Selection.Character != "builtin:caelis" || state.Notice == "" {
		t.Fatal("missing available builtin fallback", state)
	}
	if err := os.Remove(root); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	r.retryAt = time.Time{}
	r.mu.Unlock()
	if state := r.State(); r.loadErr != nil || state.Notice != "" || state.Appearance.Revision <= 1 {
		t.Fatal("original content store did not recover", state)
	}
}

func testPack(t *testing.T) *Pack {
	t.Helper()
	model, e := os.ReadFile("testdata/basic.glb")
	if e != nil {
		t.Fatal(e)
	}
	var avatar bytes.Buffer
	img := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	for y := range 32 {
		for x := range 32 {
			img.Set(x, y, color.NRGBA{40, 180, 200, 255})
		}
	}
	if e = png.Encode(&avatar, img); e != nil {
		t.Fatal(e)
	}
	return &Pack{Files: map[string][]byte{"model.glb": model, "avatar.png": avatar.Bytes()}}
}
func sample(t *testing.T, id, version, kind, slot, base, anchor string) []byte {
	return mutateGLB(t, testPack(t).Files["model.glb"], func(d map[string]any) {
		d["extras"] = map[string]any{"caelis": Item{Release: Release{id, version, "Orbit", "Test", "MIT"}, Schema: 1, Type: kind, Slot: slot, Base: base, Anchor: anchor}}
	})
}
func sourceFile(t *testing.T, b []byte) string {
	name := filepath.Join(t.TempDir(), "model.glb")
	if err := os.WriteFile(name, b, 0600); err != nil {
		t.Fatal(err)
	}
	return name
}
func characterFile(t *testing.T) string {
	return sourceFile(t, sample(t, "test.orbit", "1.0.0", "character", "set", "self", "root"))
}
func bundle(t *testing.T, b []byte, extra string) []byte {
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	m := Manifest{Release: Release{"test.bundle", "1.0.0", "Kit", "Tester", "MIT"}, Schema: 1, Files: []File{{"cap.glb", Hash(b), int64(len(b))}}}
	j, _ := json.Marshal(m)
	for path, data := range map[string][]byte{"manifest.json": j, "cap.glb": b, extra: b} {
		if path != "" {
			w, _ := z.Create(path)
			w.Write(data)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
func TestExtensions(t *testing.T) {
	root := t.TempDir()
	r, _ := NewRegistry(root)
	hat := sample(t, "test.cap", "1.0.0", "rigid", "headwear", "caelis-v1", "head")
	for _, bad := range [][]byte{testPack(t).Files["model.glb"], sample(t, "test.cap", "1.0.0", "rigid", "headwear", "other", "head"), bundle(t, hat, "../bad"), bundle(t, hat, "script.js"), bundle(t, hat, "CAP.glb"), []byte("bad")} {
		if _, err := r.Install(sourceFile(t, bad)); err == nil {
			t.Fatal("unsafe import")
		}
	}
	for _, b := range [][]byte{hat, hat, bundle(t, hat, ""), sample(t, "test.cap", "1.1.0", "rigid", "headwear", "caelis-v1", "head")} {
		if _, err := r.Install(sourceFile(t, b)); err != nil {
			t.Fatal(err)
		}
	}
	if len(r.State().Packs) != 3 {
		t.Fatal("version isolation")
	}
	if _, err := r.Install(sourceFile(t, sample(t, "test.cap", "1.0.0", "character", "set", "self", "root"))); err == nil {
		t.Fatal("overwritten")
	}
	const pack = "test.bundle@1.0.0"
	const body = "builtin:caelis/star-witch"
	sel := Selection{body + "+" + pack + "/test.cap", "follow"}
	s, err := r.Select(sel)
	if err != nil {
		t.Fatal(err)
	}
	url := s.Appearance.Headwear.Model
	r, _ = NewRegistry(root)
	if r.State().Appearance.Selection != sel {
		t.Fatal("restart")
	}
	check := func(code int) {
		w := httptest.NewRecorder()
		r.Handler(nil).ServeHTTP(w, httptest.NewRequest("GET", url, nil))
		if w.Code != code || code == 200 && !bytes.Equal(w.Body.Bytes(), hat) {
			t.Fatal(w.Code)
		}
	}
	check(200)
	if _, err = r.Remove(pack); err == nil {
		t.Fatal("removed active item")
	}
	s, err = r.SetEnabled(pack, false)
	if err != nil || s.Appearance.Key != body+"+builtin:caelis" {
		t.Fatal(s, err)
	}
	check(404)
	r, _ = NewRegistry(root)
	check(404)
	if _, err = r.Select(sel); err == nil {
		t.Fatal("selected disabled item")
	}
	if _, err = r.SetEnabled(pack, true); err != nil {
		t.Fatal(err)
	}
	check(200)
	if _, err = r.Remove(pack); err != nil {
		t.Fatal(err)
	}
	check(404)
	if s, err = r.Fallback(1); err != nil || s.Appearance.Key != body+"+builtin:caelis" {
		t.Fatal("stale fallback")
	}
}
func mutateGLB(t *testing.T, b []byte, change func(map[string]any)) []byte {
	t.Helper()
	n := int(binary.LittleEndian.Uint32(b[12:]))
	var d map[string]any
	if e := json.Unmarshal(b[20:20+n], &d); e != nil {
		t.Fatal(e)
	}
	change(d)
	j, _ := json.Marshal(d)
	for len(j)%4 != 0 {
		j = append(j, ' ')
	}
	out := append([]byte(nil), b[:20]...)
	binary.LittleEndian.PutUint32(out[12:], uint32(len(j)))
	out = append(out, j...)
	out = append(out, b[20+n:]...)
	binary.LittleEndian.PutUint32(out[8:], uint32(len(out)))
	return out
}
func TestGLBTrustAndBudget(t *testing.T) {
	b := testPack(t).Files["model.glb"]
	if e := validateGLB(b); e != nil {
		t.Fatal(e)
	}
	cases := []func(map[string]any){func(d map[string]any) { d["buffers"].([]any)[0].(map[string]any)["uri"] = "file:///secret" }, func(d map[string]any) { d["extensionsRequired"] = []string{"KHR_draco_mesh_compression"} }, func(d map[string]any) { d["nodes"].([]any)[0].(map[string]any)["children"] = []int{0} }, func(d map[string]any) { d["accessors"].([]any)[0].(map[string]any)["count"] = 1e9 }, func(d map[string]any) { d["bufferViews"].([]any)[0].(map[string]any)["byteLength"] = 1e12 }}
	for i, change := range cases {
		if e := validateGLB(mutateGLB(t, b, change)); e == nil {
			t.Fatalf("accepted case %d", i)
		}
	}
}

func TestImageRejectsAnimationAndTruncatedPixels(t *testing.T) {
	b := testPack(t).Files["avatar.png"]
	if err := validateImage(b, "png"); err != nil {
		t.Fatal(err)
	}
	// Keep a valid IHDR, so header-only inspection would incorrectly accept it.
	if err := validateImage(b[:33], "png"); err == nil {
		t.Fatal("accepted missing pixels")
	}
	chunk := make([]byte, 20)
	binary.BigEndian.PutUint32(chunk, 8)
	copy(chunk[4:], "acTL")
	animated := append(append(append([]byte{}, b[:33]...), chunk...), b[33:]...)
	if err := validateImage(animated, "png"); err == nil || !strings.Contains(err.Error(), "animated PNG") {
		t.Fatal("accepted animation", err)
	}
}

func TestReimportRepairsStoredBytesAndFallbackSurvivesSaveFailure(t *testing.T) {
	root := t.TempDir()
	r, err := NewRegistry(root)
	if err != nil {
		t.Fatal(err)
	}
	source := characterFile(t)
	if _, err = r.Install(source); err != nil {
		t.Fatal(err)
	}
	entry := r.entries["test.orbit@1.0.0"]
	stored := filepath.Join(root, entry.Digest+".asset")
	if err = os.WriteFile(stored, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = r.Install(source); err != nil {
		t.Fatal(err)
	}
	if _, b, err := ReadFile(stored); err != nil || Hash(b) != entry.Digest {
		t.Fatal("not repaired", err)
	}
	s, err := r.Select(Selection{"test.orbit@1.0.0/test.orbit", "follow"})
	if err != nil {
		t.Fatal(err)
	}
	// A directory at the persisted selection path makes rename fail even as root.
	if err = os.Remove(filepath.Join(root, "selection.json")); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(filepath.Join(root, "selection.json"), 0700); err != nil {
		t.Fatal(err)
	}
	fallback, err := r.Fallback(s.Appearance.Revision)
	if err != nil || fallback.Appearance.Selection != defaultSelection() || fallback.Appearance.Revision <= s.Appearance.Revision || !strings.Contains(fallback.Notice, "无法保存") {
		t.Fatal("failed to recover in memory", fallback, err)
	}
}

func TestRetiredStickResolvesBeforeSelectionAndOnUpgrade(t *testing.T) {
	const id = "builtin:stick"
	root := t.TempDir()
	selectionPath := filepath.Join(root, "selection.json")
	legacy := Selection{id, "follow"}
	body, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(selectionPath, body, 0600); err != nil {
		t.Fatal(err)
	}
	registry, err := NewRegistry(root)
	if err != nil {
		t.Fatal(err)
	}
	assertDefault := func(state State) {
		t.Helper()
		a := state.Appearance
		if a.Selection != defaultSelection() || a.Key != defaultSelection().Character || a.Model != "" || a.Avatar != "" {
			t.Fatalf("default appearance not fully resolved: %+v", a)
		}
		for _, choice := range state.Characters {
			if choice.ID == id {
				t.Fatalf("hidden choice surfaced: %+v", choice)
			}
		}
	}
	assertDefault(registry.BotState())
	got, err := os.ReadFile(selectionPath)
	if err != nil || !bytes.Equal(got, body) {
		t.Fatalf("upgrade rewrote the original profile: %v", err)
	}

	if _, err = registry.Install(characterFile(t)); err != nil {
		t.Fatal(err)
	}
	external := Selection{"test.orbit@1.0.0/test.orbit", "follow"}
	if _, err = registry.Select(external); err != nil {
		t.Fatal(err)
	}
	state, err := registry.Select(legacy)
	if err != nil {
		t.Fatal(err)
	}
	assertDefault(state)
	got, err = os.ReadFile(selectionPath)
	var saved Selection
	if err != nil || json.Unmarshal(got, &saved) != nil || saved != defaultSelection() {
		t.Fatalf("direct selection did not save the resolved default: %+v, %v", saved, err)
	}
}

func TestWhaleGirlCatalogSelectionAndRestore(t *testing.T) {
	const id = "builtin:whale-girl/maid"
	find := func(figures []builtinFigure) builtinFigure {
		t.Helper()
		for _, figure := range figures {
			if figure.choice.ID == id {
				return figure
			}
		}
		t.Fatal("bundled figure missing")
		return builtinFigure{}
	}
	current := find(builtinFigures)
	if current.hidden || current.choice.Name != "鲸鱼娘" || current.model == "" || current.avatar == "" {
		t.Fatal(current)
	}

	var pack struct {
		Characters []map[string]json.RawMessage
	}
	var manifest map[string]json.RawMessage
	if err := json.Unmarshal([]byte(resources.CharacterPack), &pack); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(resources.CharacterPack), &manifest); err != nil {
		t.Fatal(err)
	}
	for _, character := range pack.Characters {
		if string(character["id"]) == `"whale-girl"` {
			character["hidden"] = json.RawMessage("true")
		}
	}
	manifest["characters"], _ = json.Marshal(pack.Characters)
	body, _ := json.Marshal(manifest)
	figures, _ := readBuiltinFigures(string(body))
	hidden := find(figures)
	if !hidden.hidden || hidden.figure != current.figure || hidden.choice != current.choice {
		t.Fatal(hidden)
	}

	root := t.TempDir()
	registry, err := NewRegistry(root)
	if err != nil {
		t.Fatal(err)
	}
	initial := registry.BotState()
	if initial.Appearance.Selection != defaultSelection() || !slices.Contains(initial.Characters, current.choice) {
		t.Fatal(initial)
	}
	selection := Selection{Character: id, Avatar: "follow"}
	if _, err := registry.Select(selection); err != nil {
		t.Fatal(err)
	}
	check := func(state State) {
		t.Helper()
		a := state.Appearance
		if a.Selection != selection || a.Key != id || a.Model != current.model || a.Avatar != current.avatar || state.Notice != "" {
			t.Fatalf("whale model and portrait must stay together: %+v", state)
		}
	}
	check(registry.BotState())
	restored, err := NewRegistry(root)
	if err != nil {
		t.Fatal(err)
	}
	check(restored.BotState())
	for _, url := range []string{current.model, current.avatar} {
		data, err := os.ReadFile(filepath.Join("../../frontend/public", url))
		if err != nil {
			t.Fatal(err)
		}
		if url == current.model {
			err = validateGLB(data)
		} else {
			err = validateImage(data, "png")
		}
		if err != nil {
			t.Fatal(url, err)
		}
	}
}

func TestBuiltinDefaultFollowsManifest(t *testing.T) {
	figures, key := readBuiltinFigures(`{"defaultCharacter":"fern","defaultVariant":"green",
		"characters":[{"id":"fern","variants":[{"id":"green","model":"frontend/public/models/garden.glb"}]}]}`)
	if key != "builtin:fern" || figures[0].choice.ID != key || figures[0].model != "" {
		t.Fatal(key, figures)
	}
	if defaultSelection().Character != "builtin:caelis" {
		t.Fatal("existing default selection must still load")
	}
}

func TestImportedManifestKeepsIndependentLimits(t *testing.T) {
	if MaxFile != 16<<20 || MaxPack != 64<<20 || MaxFiles != 128 {
		t.Fatal("import limits changed")
	}
}
func TestWardrobeSelectionRoundTrip(t *testing.T) {
	root := t.TempDir()
	r, err := NewRegistry(root)
	if err != nil {
		t.Fatal(err)
	}
	choices := r.BotState().Characters
	if len(choices) != 7 {
		t.Fatalf("unexpected catalog %v", choices)
	}
	if len(wardrobeCatalog.Sets) != 6 {
		t.Fatal("incomplete wardrobe")
	}
	prism := wardrobeCatalog.Sets["builtin:ne10/prism"]
	sailor := wardrobeCatalog.Sets["builtin:ne10/sailor"]
	if sailor.Clothing.Base != "ne10-v1" || sailor.Clothing.Model == prism.Clothing.Model ||
		sailor.Headwear != prism.Headwear || sailor.Headwear.Model == "" {
		t.Fatalf("expected separate garments with one star clip: %+v %+v", prism, sailor)
	}
	for body, outfit := range wardrobeCatalog.Sets {
		for head, hat := range wardrobeCatalog.Sets {
			key := body
			if body != head {
				key += "+" + head
			}
			before := r.BotState().Appearance
			s, err := r.Select(Selection{key, "follow"})
			if outfit.Clothing.Base != hat.Headwear.Base {
				if err == nil || s.Appearance != before {
					t.Fatalf("cross-actor look changed the selection %s", key)
				}
				continue
			}
			avatar := ""
			if outfit.Clothing.Base == "ne10-v1" {
				avatar = "/portraits/ne10-" + strings.TrimPrefix(body, "builtin:ne10/") + "-v1/poster.png"
			}
			if err != nil || s.Appearance.Key != key || s.Appearance.Revision != before.Revision+1 || s.Appearance.Avatar != avatar ||
				s.Appearance.Model != "" || s.Appearance.Clothing.Model != outfit.Clothing.Model || s.Appearance.Headwear.Model != hat.Headwear.Model {
				t.Fatalf("%s: %v %v", key, s.Appearance, err)
			}
			data, err := os.ReadFile(filepath.Join(root, "selection.json"))
			if err != nil {
				t.Fatal(err)
			}
			reopened, err := NewRegistry(root)
			if err != nil {
				t.Fatal(err)
			}
			next := reopened.BotState()
			if next.Appearance.Key != key || next.Appearance.Model != s.Appearance.Model || next.Appearance.Avatar != avatar ||
				next.Appearance.Clothing != s.Appearance.Clothing || next.Appearance.Headwear != s.Appearance.Headwear || !slices.Equal(next.Characters, choices) {
				t.Fatal(next)
			}
			after, err := os.ReadFile(filepath.Join(root, "selection.json"))
			if err != nil || !bytes.Equal(data, after) {
				t.Fatal("startup rewrote selection")
			}
		}
	}
	whale := "builtin:whale-girl/maid"
	good, err := r.Select(Selection{whale, "follow"})
	if err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{whale + "+" + defaultCharacter, defaultCharacter + "+" + whale, defaultCharacter + "+" + defaultCharacter, defaultCharacter + "+example.pack/hat"} {
		if got, err := r.Select(Selection{invalid, "follow"}); err == nil || got.Appearance != good.Appearance {
			t.Fatal(invalid, err)
		}
	}
	// Force an atomic replace failure independently of running as root.
	if err := os.Remove(filepath.Join(root, "selection.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "selection.json"), 0700); err != nil {
		t.Fatal(err)
	}
	if got, err := r.Select(defaultSelection()); err == nil || got.Appearance != good.Appearance || r.BotState().Appearance != good.Appearance {
		t.Fatal("failed write changed live selection")
	}
}

func TestDocumentedBundle(t *testing.T) {
	doc, err := os.ReadFile("../../docs/content-packs.md")
	if err != nil {
		t.Fatal(err)
	}
	examples := strings.Split(string(doc), "```json")
	if len(examples) < 3 {
		t.Fatal("missing examples")
	}
	hat, err := os.ReadFile("testdata/party-hat.glb")
	if err != nil {
		t.Fatal(err)
	}
	manifest := strings.Split(examples[2], "```")[0]
	var buf bytes.Buffer
	archive := zip.NewWriter(&buf)
	for path, data := range map[string][]byte{"manifest.json": []byte(manifest), "party-hat.glb": hat} {
		w, err := archive.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err = archive.Close(); err != nil {
		t.Fatal(err)
	}
	pack, err := ReadArchive(buf.Bytes())
	if err != nil || len(pack.Manifest.Items) != 1 {
		t.Fatal(err)
	}
}
func TestDisableFailedSaveKeepsActiveAsset(t *testing.T) {
	root := t.TempDir()
	r, err := NewRegistry(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.Install("testdata/party-hat.glb"); err != nil {
		t.Fatal(err)
	}
	const key = "demo.party-hat@1.0.0"
	before, err := r.Select(Selection{"builtin:caelis+" + key + "/demo.party-hat", "follow"})
	if err != nil {
		t.Fatal(err)
	}
	index := filepath.Join(root, "selection.json")
	if err = os.Rename(index, index+".bak"); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(index, 0700); err != nil {
		t.Fatal(err)
	}
	got, err := r.SetEnabled(key, false)
	if err == nil || !got.Packs[0].Enabled || got.Appearance != before.Appearance {
		t.Fatal("detached on failed save")
	}
}

func TestMissingWearablePreservesOtherSlot(t *testing.T) {
	root := t.TempDir()
	r, _ := NewRegistry(root)
	hat := sample(t, "test.cap", "1.0.0", "rigid", "headwear", "caelis-v1", "head")
	if _, err := r.Install(sourceFile(t, hat)); err != nil {
		t.Fatal(err)
	}
	const body = "builtin:caelis/star-witch"
	sel := Selection{body + "+test.cap@1.0.0/test.cap", "follow"}
	if _, err := r.Select(sel); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, Hash(hat)+".asset")); err != nil {
		t.Fatal(err)
	}
	r, err := NewRegistry(root)
	if err != nil || r.State().Appearance.Key != body+"+builtin:caelis" {
		t.Fatal(err, r.State())
	}
	data, err := os.ReadFile(filepath.Join(root, "selection.json"))
	if err != nil || !bytes.Contains(data, []byte(sel.Character)) {
		t.Fatal("overwrote preference")
	}
}
