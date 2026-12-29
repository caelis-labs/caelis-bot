// Package contentpack owns inert appearance content, independently of Bot state.
package contentpack

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"
)

const MaxFile = 16 << 20
const MaxPack = 64 << 20
const MaxFiles = 128

var packPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,47}\.[a-z][a-z0-9-]{0,47}$`)
var versionPattern = regexp.MustCompile(`^(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})$`)
var pathPattern = regexp.MustCompile(`^[a-zA-Z0-9_./-]+$`)

// ZIP manifests describe the release and pin files. Only the GLB owns wearable metadata.
type Release struct {
	ID      string `json:"id"`
	Version string `json:"version"`
	Name    string `json:"name"`
	Author  string `json:"author"`
	License string `json:"license"`
}
type Manifest struct {
	Release
	Schema int    `json:"schema"`
	Files  []File `json:"files"`
	Items  []Item `json:"-"`
}
type Item struct {
	Release
	Schema int    `json:"schema"`
	Type   string `json:"type"`
	Slot   string `json:"slot"`
	Anchor string `json:"anchor"`
	Base   string `json:"base"`
	Path   string `json:"-"`
}
type File struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}
type Pack struct {
	Manifest Manifest
	Files    map[string][]byte
}

func Hash(b []byte) string { sum := sha256.Sum256(b); return hex.EncodeToString(sum[:]) }
func textOK(s string, max int) bool {
	return s != "" && len(s) <= max && utf8.ValidString(s) && !strings.ContainsAny(s, "\x00\r\n")
}
func validPath(s string) bool {
	if !pathPattern.MatchString(s) || len(s) > 160 || path.Clean(s) != s || strings.HasPrefix(s, "/") {
		return false
	}
	for _, p := range strings.Split(s, "/") {
		if p == "" || p == "." || p == ".." || strings.HasSuffix(p, ".") {
			return false
		}
		base := strings.ToUpper(strings.Split(p, ".")[0])
		if base == "CON" || base == "PRN" || base == "AUX" || base == "NUL" || regexp.MustCompile(`^(COM|LPT)[0-9]$`).MatchString(base) {
			return false
		}
	}
	return true
}

// StrictJSON rejects duplicate object keys in addition to unknown typed fields.
func StrictJSON(b []byte, out any) error {
	if !utf8.Valid(b) {
		return errors.New("invalid UTF-8")
	}
	d := json.NewDecoder(bytes.NewReader(b))
	var walk func(int) error
	walk = func(depth int) error {
		if depth > 64 {
			return errors.New("JSON nesting limit")
		}
		t, e := d.Token()
		if e != nil {
			return e
		}
		switch t {
		case json.Delim('{'):
			seen := map[string]bool{}
			for d.More() {
				k, e := d.Token()
				if e != nil {
					return e
				}
				key, ok := k.(string)
				if !ok || seen[key] || key == "__proto__" {
					return errors.New("duplicate or unsafe JSON key")
				}
				seen[key] = true
				if e = walk(depth + 1); e != nil {
					return e
				}
			}
			_, e = d.Token()
			return e
		case json.Delim('['):
			for d.More() {
				if e = walk(depth + 1); e != nil {
					return e
				}
			}
			_, e = d.Token()
			return e
		}
		return nil
	}
	if e := walk(0); e != nil {
		return e
	}
	if _, e := d.Token(); e != io.EOF {
		return errors.New("trailing JSON")
	}
	d = json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	return d.Decode(out)
}

func (r Release) valid() bool {
	return packPattern.MatchString(r.ID) && versionPattern.MatchString(r.Version) && textOK(r.Name, 100) && textOK(r.Author, 100) && textOK(r.License, 120)
}
func inspectItem(b []byte) (Item, error) {
	var item Item
	if err := validateGLB(b); err != nil {
		return item, err
	}
	raw := b[20 : 20+binary.LittleEndian.Uint32(b[12:])]
	var doc glbDocument
	if json.Unmarshal(raw, &doc) != nil || StrictJSON(doc.Extras.Caelis, &item) != nil || item.Schema != 1 || !item.Release.valid() {
		return item, errors.New("invalid extras.caelis")
	}
	if item.Type == "character" && item.Slot == "set" && item.Base == "self" && item.Anchor == "root" {
		return item, nil
	}
	rigid := item.Type == "rigid" && item.Anchor == "head" && item.Slot == "headwear" && len(doc.Skins) == 0
	skin := item.Type == "skinned" && item.Anchor == "root" && (item.Slot == "headwear" || item.Slot == "clothing") && len(doc.Skins) == 1
	if item.Base != "caelis-v1" || !(rigid || skin) || len(doc.Animations) > 0 {
		return item, errors.New("unsupported wearable")
	}
	if skin {
		// validateGLB has checked all references and byte ranges.
		spec := doc.Skins[0]
		if spec.InverseBindMatrices == nil {
			return item, errors.New("missing bind pose")
		}
		a := doc.Accessors[*spec.InverseBindMatrices]
		if a.Type != "MAT4" || a.ComponentType != 5126 || a.Count != len(spec.Joints) {
			return item, errors.New("invalid bind pose")
		}
		view := doc.BufferViews[*a.BufferView]
		stride := view.ByteStride
		if stride == 0 {
			stride = 64
		}
		start := 28 + len(raw) + view.ByteOffset + a.ByteOffset
		hash := sha256.New()
		for _, i := range spec.Joints {
			hash.Write([]byte(doc.Nodes[i].Name + "\x00"))
		}
		for i := range a.Count {
			at := start + i*stride
			hash.Write(b[at : at+64])
		}
		if hex.EncodeToString(hash.Sum(nil)) != wardrobeCatalog.Rig {
			return item, errors.New("incompatible bind pose")
		}
	}
	for _, n := range doc.Nodes {
		if n.Mesh != nil && (n.Skin != nil) != skin {
			return item, errors.New("invalid skin")
		}
	}
	for _, m := range doc.Meshes {
		for _, p := range m.Primitives {
			if skin {
				for _, key := range []string{"JOINTS_0", "WEIGHTS_0"} {
					i, ok := p.Attributes[key]
					if !ok || doc.Accessors[i].Type != "VEC4" || doc.Accessors[i].Count != doc.Accessors[p.Attributes["POSITION"]].Count {
						return item, errors.New("missing vertex binding")
					}
				}
			}
			if len(p.Targets) > 0 {
				return item, errors.New("wearable morphs forbidden")
			}
		}
	}
	return item, nil
}
func Verify(p *Pack) error {
	m := &p.Manifest
	if m.Schema != 1 || !m.Release.valid() || len(m.Files) == 0 || len(m.Files) > MaxFiles || len(p.Files) != len(m.Files) {
		return errors.New("invalid release")
	}
	seen := map[string]bool{}
	m.Items = nil
	for _, f := range m.Files {
		b := p.Files[f.Path]
		if !validPath(f.Path) || !strings.HasSuffix(f.Path, ".glb") || f.Size <= 0 || f.Size > MaxFile || int64(len(b)) != f.Size || Hash(b) != f.SHA256 {
			return fmt.Errorf("invalid asset: %s", f.Path)
		}
		item, err := inspectItem(b)
		if err != nil {
			return err
		}
		if seen[item.ID] {
			return errors.New("duplicate item")
		}
		seen[item.ID] = true
		item.Path = f.Path
		m.Items = append(m.Items, item)
	}
	return nil
}
