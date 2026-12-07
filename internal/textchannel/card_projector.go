package textchannel

import (
	"crypto/sha256"
	"io"
	"io/fs"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/dop251/goja"
)

const maxCardSource = 8192
const maxCardProjection = 64 << 10

// CardProjector runs the same pinned Express compiler and catalog as desktop, with
// no browser, file, network, agent, or action capabilities in its JavaScript VM.
type CardProjector struct {
	assets fs.FS
	mu     sync.Mutex
	loaded bool
	vm     *goja.Runtime
	render goja.Callable
	cache  map[[32]byte]string
	files  map[string]string
}

func NewCardProjector(assets fs.FS) *CardProjector {
	return &CardProjector{assets: assets}
}

func (p *CardProjector) project(source string, chinese bool) string {
	if p == nil || p.assets == nil || len(source) > maxCardSource || !utf8.ValidString(source) {
		return ""
	}
	keyInput := source + "\x00"
	if chinese {
		keyInput += "zh"
	}
	key := sha256.Sum256([]byte(keyInput))
	p.mu.Lock()
	defer p.mu.Unlock()
	if value, ok := p.cache[key]; ok {
		return value
	}
	if !p.loaded {
		p.load()
	}
	value := p.run(source, chinese)
	if len(p.cache) >= 128 || p.cache == nil {
		p.cache = make(map[[32]byte]string)
	}
	p.cache[key] = value
	return value
}

// Supply the Web API subset used by synchronous compiler/catalog evaluation.
const cardPrelude = `
globalThis.TextEncoder = class {
 encode(text) { return {length: unescape(encodeURIComponent(text)).length}; }
};
globalThis.AbortController = class {
 constructor() {
  this.listeners = [];
  this.signal = {
   aborted: false,
   addEventListener: (event, listener) => { if (event === 'abort') this.listeners.push(listener); },
   removeEventListener: (_event, listener) => { this.listeners = this.listeners.filter(fn => fn !== listener); },
  };
 }
 abort() {
  if (this.signal.aborted) return;
  this.signal.aborted = true;
  for (const fn of this.listeners.splice(0)) fn();
 }
};
globalThis.Intl = {NumberFormat: class {
 constructor(_locale, options) { this.options = options; }
 format(value) {
  const {maximumFractionDigits, useGrouping} = this.options;
  const text = value.toFixed(maximumFractionDigits ?? 3);
  const parts = (maximumFractionDigits === undefined ? text.replace(/(\.\d*?)0+$/, '$1').replace(/\.$/, '') : text).split('.');
  if (useGrouping !== false) parts[0] = parts[0].replace(/\B(?=(\d{3})+(?!\d))/g, ',');
  return parts.join('.');
 }
}};
`

func (p *CardProjector) load() {
	p.loaded = true
	script, err := fs.ReadFile(p.assets, "a2ui-channel.js")
	if err != nil {
		return
	}
	vm := goja.New()
	timer := time.AfterFunc(5*time.Second, func() { vm.Interrupt("card projector initialization timed out") })
	defer timer.Stop()
	if _, err := vm.RunString(cardPrelude); err != nil {
		return
	}
	if _, err := vm.RunScript("a2ui-channel.js", string(script)); err != nil {
		return
	}
	module := vm.Get("A2uiChannel")
	if goja.IsUndefined(module) || module == nil {
		return
	}
	p.render, _ = goja.AssertFunction(module.ToObject(vm).Get("projectChannelCard"))
	p.vm = vm
}

func (p *CardProjector) run(source string, chinese bool) string {
	if p.render == nil {
		return ""
	}
	vm := p.vm
	stopped := make(chan struct{})
	timer := time.AfterFunc(300*time.Millisecond, func() {
		vm.Interrupt("card projection timed out")
		close(stopped)
	})
	result, err := p.render(goja.Undefined(), vm.ToValue(source), vm.ToValue(chinese))
	if !timer.Stop() {
		<-stopped
		vm.ClearInterrupt()
		// An interrupted SDK call may leave internal state mid-mutation.
		p.vm, p.render, p.loaded = nil, nil, false
	}
	if err != nil || result == nil {
		return ""
	}
	value, _ := result.Export().(string)
	if len(value) > maxCardProjection {
		return ""
	}
	return value
}

// Card files must come from existing owned artifact handles. The Markdown
// destination, title and suffix never confer file access.
func (p *CardProjector) projectFile(id string, resolve func(string) (string, error), chinese bool) string {
	if p == nil || id == "" || resolve == nil {
		return ""
	}
	key := id + "\x00"
	if chinese {
		key += "zh"
	}
	p.mu.Lock()
	value, ok := p.files[key]
	p.mu.Unlock()
	if ok {
		return value
	}
	path, err := resolve(id)
	if err != nil {
		return ""
	}
	// The owned resolver verifies the retained version/digest. Read from one
	// regular descriptor, and bound the file even if it changes after Stat.
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxCardSource {
		return ""
	}
	data, err := io.ReadAll(io.LimitReader(f, maxCardSource+1))
	if err != nil || len(data) > maxCardSource {
		return ""
	}
	value = p.project(strings.TrimSpace(string(data)), chinese)
	p.mu.Lock()
	if len(p.files) >= 64 || p.files == nil {
		p.files = make(map[string]string)
	}
	p.files[key] = value
	p.mu.Unlock()
	return value
}
