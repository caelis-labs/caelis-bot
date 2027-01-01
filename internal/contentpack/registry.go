package contentpack

import (
	"bytes"
	"errors"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/localstate"
)

type Selection struct {
	Character string `json:"character"`
	Avatar    string `json:"avatar"`
}
type Appearance struct {
	Clothing  Choice    `json:"clothing"`
	Headwear  Choice    `json:"headwear"`
	Revision  uint64    `json:"revision"`
	Selection Selection `json:"selection"`
	Model     string    `json:"model"`
	Avatar    string    `json:"avatar"`
	Key       string    `json:"key"`
}
type Choice struct {
	Base   string `json:"base,omitempty"`
	Slot   string `json:"slot,omitempty"`
	Kind   string `json:"type,omitempty"`
	Model  string `json:"model,omitempty"`
	Poster string `json:"poster,omitempty"`
	ID     string `json:"id"`
	Name   string `json:"name"`
	Pack   string `json:"pack"`
	Group  string `json:"group"`
}
type Installed struct {
	Enabled bool     `json:"enabled"`
	Items   []string `json:"items"`
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Author  string   `json:"author"`
	Version string   `json:"version"`
	License string   `json:"license"`
	Active  bool     `json:"active"`
}
type State struct {
	Appearance Appearance  `json:"appearance"`
	Characters []Choice    `json:"characters"`
	Packs      []Installed `json:"packs"`
	Notice     string      `json:"notice"`
}
type entry struct {
	Disabled bool
	Digest   string
	Manifest Manifest
	Size     int64
}
type Registry struct {
	loadErr    error
	retryAt    time.Time
	cacheMu    sync.Mutex
	cache      map[string]*Pack
	cacheOrder []string

	mu        sync.Mutex
	root      string
	entries   map[string]entry
	selection Selection
	revision  uint64
	notice    string
}

// Product presentation can always use built-in resources. Reopen only this
// original store after a transient failure; no selection/write is replayed.
func NewRecoveringRegistry(root string) *Registry {
	r, err := NewRegistry(root)
	if err == nil {
		return r
	}
	return &Registry{root: root, entries: map[string]entry{}, selection: defaultSelection(), revision: 1, notice: "外观存储暂不可用，已使用内置形象；将自动重试", loadErr: err}
}

func defaultSelection() Selection { return Selection{Character: defaultCharacter, Avatar: "follow"} }
func NewRegistry(root string) (*Registry, error) {
	if e := os.MkdirAll(root, 0700); e != nil {
		return nil, e
	}
	r := &Registry{root: root, entries: map[string]entry{}, selection: defaultSelection(), revision: 1}
	files, e := os.ReadDir(root)
	if e != nil {
		return nil, e
	}
	var total int64
	for _, f := range files {
		disabled := strings.HasSuffix(f.Name(), ".asset.off")
		if !disabled && !strings.HasSuffix(f.Name(), ".asset") {
			continue
		}
		if len(r.entries) >= 32 {
			r.notice = "内容扩展数量已达到上限"
			break
		}
		p, b, e := ReadFile(filepath.Join(root, f.Name()))
		if e != nil || strings.TrimSuffix(f.Name(), ".off") != Hash(b)+".asset" {
			r.notice = "部分内容扩展无法读取，已使用可用外观"
			continue
		}
		total += int64(len(b))
		if total > 256<<20 {
			r.notice = "内容扩展总量已达到上限"
			break
		}
		key := packageKey(p.Manifest)
		if _, ok := r.entries[key]; ok {
			r.notice = "已忽略重复版本的内容扩展"
			continue
		}
		r.entries[key] = entry{disabled, Hash(b), p.Manifest, int64(len(b))}
	}
	if b, e := readRegular(filepath.Join(root, "selection.json"), 4096); e == nil {
		var s Selection
		if StrictJSON(b, &s) == nil {
			s.Avatar = "follow"
			r.selection = resolveBuiltinSelection(s)
		}
	}
	choices, _ := r.catalog()
	if a, ok := resolve(r.selection, choices); !ok {
		// Missing or damaged bytes only invalidate the affected slot. Preserve
		// the original preference on disk in case storage becomes readable again.
		r.selection = pairedSelection(a.Clothing.ID, a.Headwear.ID)
		r.notice = "原外观不可用，已恢复内置形象"
	}
	return r, nil
}
func pairedSelection(body, head string) Selection {
	if body == "" {
		body = defaultCharacter
	}
	if head == "" {
		head = defaultCharacter
	}
	if body != head {
		body += "+" + head
	}
	return Selection{Character: body, Avatar: "follow"}
}

func packageKey(m Manifest) string { return m.ID + "@" + m.Version }

func (e entry) filename() string {
	name := e.Digest + ".asset"
	if e.Disabled {
		return name + ".off"
	}
	return name
}
func uses(s Selection, key string) bool {
	for _, id := range strings.Split(s.Character, "+") {
		if strings.HasPrefix(id, key+"/") {
			return true
		}
	}
	return false
}
func (r *Registry) catalog() ([]Choice, []Installed) {
	var choices []Choice
	for _, f := range builtinFigures {
		if !f.hidden {
			choices = append(choices, f.choice)
		}
	}
	keys := make([]string, 0, len(r.entries))
	for key := range r.entries {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	packs := []Installed{}
	for _, key := range keys {
		e := r.entries[key]
		m := e.Manifest
		pack := Installed{ID: key, Name: m.Name, Author: m.Author, Version: m.Version, License: m.License, Active: uses(r.selection, key), Enabled: !e.Disabled}
		for _, a := range m.Items {
			pack.Items = append(pack.Items, a.Name)
			if !e.Disabled {
				choices = append(choices, Choice{ID: key + "/" + a.ID, Name: a.Name, Base: a.Base, Slot: a.Slot, Kind: a.Type, Pack: key, Group: m.Name + " · " + m.Version, Model: "/content/" + e.Digest + "/" + a.Path})
			}
		}
		packs = append(packs, pack)
	}
	return choices, packs
}

// Resolve exactly two slots without materializing the product of the catalogs.
func resolve(s Selection, choices []Choice) (Appearance, bool) {
	a := Appearance{Key: s.Character, Selection: s}
	if s.Avatar != "follow" {
		return a, false
	}
	body, head, mixed := strings.Cut(s.Character, "+")
	if !mixed {
		for _, f := range builtinFigures {
			if !f.hidden && f.choice.ID == body {
				if set, ok := wardrobeCatalog.Sets[body]; ok {
					a.Clothing = set.Clothing
					a.Headwear = set.Headwear
				}
				a.Model = f.model
				a.Avatar = f.avatar
				return a, true
			}
		}
		for _, c := range choices {
			if c.ID == body && c.Slot == "set" {
				a.Model = c.Model
				return a, true
			}
		}
		return a, false
	}
	if body == head {
		return a, false
	}
	for _, c := range choices {
		if c.Base != "caelis-v1" && !(c.Base == "ne10-v1" && c.Pack == "") {
			continue
		}
		if c.ID == body && (c.Slot == "clothing" || c.Pack == "") {
			a.Clothing = c
			if set, ok := wardrobeCatalog.Sets[c.ID]; ok {
				a.Clothing.Model = set.Clothing.Model
			}
		}
		if c.ID == head && (c.Slot == "headwear" || c.Pack == "") {
			a.Headwear = c
			if set, ok := wardrobeCatalog.Sets[c.ID]; ok {
				a.Headwear.Model = set.Headwear.Model
			}
		}
	}
	if a.Clothing.ID == "" || a.Headwear.ID == "" || a.Clothing.Base != a.Headwear.Base {
		return a, false
	}
	if a.Clothing.Base == "ne10-v1" {
		portrait := head
		if wardrobeCatalog.Sets[body].Headwear.Model == a.Headwear.Model {
			portrait = body
		}
		for _, f := range builtinFigures {
			if !f.hidden && f.choice.ID == portrait {
				a.Avatar = f.avatar
				break
			}
		}
	}
	return a, true
}
func (r *Registry) validSelection(s Selection) bool {
	choices, _ := r.catalog()
	_, ok := resolve(s, choices)
	return ok
}
func (r *Registry) snapshot() State {
	choices, packs := r.catalog()
	a, _ := resolve(r.selection, choices)
	a.Revision = r.revision
	return State{Appearance: a, Characters: choices, Packs: packs, Notice: r.notice}
}
func (r *Registry) BotState() State { return r.State() }
func (r *Registry) retryStorage() {
	if r.loadErr != nil && time.Now().After(r.retryAt) {
		r.retryAt = time.Now().Add(5 * time.Second)
		if restored, err := NewRegistry(r.root); err == nil {
			r.entries, r.selection, r.notice = restored.entries, restored.selection, restored.notice
			r.loadErr = nil
			r.revision++
		}
	}
}
func (r *Registry) State() State {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.retryStorage()
	return r.snapshot()
}
func (r *Registry) read(e entry) (*Pack, error) {
	r.cacheMu.Lock()
	defer r.cacheMu.Unlock()
	if p := r.cache[e.Digest]; p != nil {
		return p, nil
	}
	p, b, err := ReadFile(filepath.Join(r.root, e.filename()))
	if err == nil && Hash(b) != e.Digest {
		err = errors.New("installed content changed")
	}
	if err == nil {
		if r.cache == nil {
			r.cache = map[string]*Pack{}
		}
		if len(r.cacheOrder) == 2 {
			delete(r.cache, r.cacheOrder[0])
			r.cacheOrder = r.cacheOrder[1:]
		}
		r.cache[e.Digest] = p
		r.cacheOrder = append(r.cacheOrder, e.Digest)
	}
	return p, err
}

// ErrSelectionRejected certifies that the saved selection was not replaced.
// A timeout during replacement must remain unconfirmed.
var ErrSelectionRejected = errors.New("selection rejected")

func (r *Registry) Select(s Selection) (State, error) {
	s = resolveBuiltinSelection(s)
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.validSelection(s) {
		return r.snapshot(), errors.Join(ErrSelectionRejected, errors.New("外观不存在，请重新选择"))
	}
	for key, e := range r.entries {
		if uses(s, key) {
			if _, err := r.read(e); err != nil {
				return r.snapshot(), errors.Join(ErrSelectionRejected, errors.New("内容扩展已损坏，请重新导入"))
			}
		}
	}
	return r.save(s)
}
func (r *Registry) save(s Selection) (State, error) {
	if err := localstate.WriteAdmission(filepath.Join(r.root, "selection.json"), s); err != nil {
		var failure *localstate.WriteError
		if errors.As(err, &failure) && !failure.MayHavePublished {
			return r.snapshot(), errors.Join(ErrSelectionRejected, err)
		}
		return r.snapshot(), err
	}
	r.selection = s
	r.revision++
	r.notice = ""
	return r.snapshot(), nil
}

// Fallback is fenced by the snapshot which actually failed in the renderer.
func (r *Registry) Fallback(revision uint64) (State, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if revision != r.revision {
		return r.snapshot(), nil
	}
	s := defaultSelection()
	r.notice = "外观加载失败，已恢复内置形象"
	if err := localstate.Write(filepath.Join(r.root, "selection.json"), s); err != nil {
		r.notice = "已临时恢复内置形象，但无法保存此选择"
	}
	r.selection = s
	r.revision++
	return r.snapshot(), nil
}
func (r *Registry) Install(name string) (State, error) {
	// Parsing stays outside the registry lock; requests are bounded by MaxPack.
	p, b, err := ReadFile(name)
	if err != nil {
		return r.State(), err
	}
	digest := Hash(b)
	key := packageKey(p.Manifest)
	r.mu.Lock()
	defer r.mu.Unlock()
	oldEntry, replacing := r.entries[key]
	next := entry{oldEntry.Disabled, digest, p.Manifest, int64(len(b))}
	if old, ok := r.entries[key]; ok {
		if old.Digest != digest {
			return r.snapshot(), errors.New("同一版本已有不同内容，请让作者提升版本号")
		}
		if stored, e := readRegular(filepath.Join(r.root, old.filename()), MaxPack); e == nil && Hash(stored) == old.Digest {
			return r.snapshot(), nil
		}
	}
	total := int64(len(b))
	for existing, e := range r.entries {
		if existing != key {
			total += e.Size
		}
	}
	if (!replacing && len(r.entries) >= 32) || total > 256<<20 {
		return r.snapshot(), errors.New("内容扩展存储上限为 32 个版本 / 256 MiB")
	}
	f, err := os.CreateTemp(r.root, ".install-*")
	if err != nil {
		return r.snapshot(), err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	closed := f.Close()
	if err == nil {
		err = closed
	}
	if err == nil {
		err = os.Rename(f.Name(), filepath.Join(r.root, next.filename()))
	}
	if err != nil {
		return r.snapshot(), err
	}
	r.entries[key] = next
	r.revision++
	r.notice = ""
	return r.snapshot(), nil
}
func (r *Registry) Remove(key string) (State, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.entries[key]
	if !ok {
		return r.snapshot(), errors.New("内容扩展不存在")
	}
	if uses(r.selection, key) {
		return r.snapshot(), errors.New("disable before removal")
	}
	if err := os.Remove(filepath.Join(r.root, e.filename())); err != nil && !os.IsNotExist(err) {
		return r.snapshot(), err
	}
	delete(r.entries, key)
	r.revision++
	return r.snapshot(), nil
}

// Handler exposes validated inert bytes only. It never serves arbitrary paths,
// archives, licenses as HTML, directory listings, or caller-supplied URLs.
func (r *Registry) Handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if !strings.HasPrefix(q.URL.Path, "/content/") {
			next.ServeHTTP(w, q)
			return
		}
		if q.Method != "GET" && q.Method != "HEAD" {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		parts := strings.SplitN(strings.TrimPrefix(q.URL.Path, "/content/"), "/", 2)
		if len(parts) != 2 || !validPath(parts[1]) {
			http.NotFound(w, q)
			return
		}
		r.mu.Lock()
		var found entry
		for _, e := range r.entries {
			if !e.Disabled && e.Digest == parts[0] {
				found = e
				break
			}
		}
		r.mu.Unlock()
		if found.Digest == "" {
			http.NotFound(w, q)
			return
		}
		p, err := r.read(found)
		if err != nil {
			http.NotFound(w, q)
			return
		}
		b, ok := p.Files[parts[1]]
		if !ok {
			http.NotFound(w, q)
			return
		}
		kind := ""
		switch path.Ext(parts[1]) {
		case ".glb":
			kind = "model/gltf-binary"
		default:
			http.NotFound(w, q)
			return
		}
		w.Header().Set("Content-Type", kind)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
		w.Header().Set("Cache-Control", "no-store")
		http.ServeContent(w, q, parts[1], time.Time{}, bytes.NewReader(b))
	})
}

// Never detach bytes until the replacement selection is durably admitted.
func (r *Registry) SetEnabled(key string, enabled bool) (State, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.entries[key]
	if !ok {
		return r.snapshot(), errors.New("unknown extension")
	}
	if enabled == !e.Disabled {
		return r.snapshot(), nil
	}
	if uses(r.selection, key) {
		next := defaultSelection()
		body, head, mixed := strings.Cut(r.selection.Character, "+")
		if mixed {
			if strings.HasPrefix(body, key+"/") {
				body = defaultCharacter
			}
			if strings.HasPrefix(head, key+"/") {
				head = defaultCharacter
			}
			next = pairedSelection(body, head)
		}
		if _, err := r.save(next); err != nil {
			return r.snapshot(), err
		}
	}
	old := e.filename()
	e.Disabled = !enabled
	if err := os.Rename(filepath.Join(r.root, old), filepath.Join(r.root, e.filename())); err != nil {
		return r.snapshot(), err
	}
	r.entries[key] = e
	r.revision++
	return r.snapshot(), nil
}
