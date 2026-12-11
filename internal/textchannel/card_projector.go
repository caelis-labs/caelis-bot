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

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/dop251/goja"
	"golang.org/x/text/currency"
	"golang.org/x/text/language"
	"golang.org/x/text/message"
)

const maxCardProjection = 64 << 10

// A full validated table and form can exceed 300 ms in instrumented Goja.
// Each model card still has a bounded call, independent of trusted boot.
const cardExecutionLimit = time.Second

// CardProjector runs the same pinned Express compiler and catalog as desktop, with
// no browser, file, network, agent, or action capabilities in its JavaScript VM.
type CardProjector struct {
	assets  fs.FS
	mu      sync.Mutex
	program *goja.Program
	vm      *goja.Runtime
	render  goja.Callable
	cache   map[[32]byte]string
	files   map[string]string
}

func NewCardProjector(assets fs.FS) *CardProjector {
	return &CardProjector{assets: assets}
}

func (p *CardProjector) project(source string, chinese bool) (string, bool) {
	return p.projectCard(source, chinese, false)
}

// The second result means the projection reached a deterministic outcome.
func (p *CardProjector) projectCard(source string, chinese, retryInterrupted bool) (string, bool) {
	if len(source) > api.MaxA2UISourceBytes || !utf8.ValidString(source) {
		return "", true
	}
	if p == nil || p.assets == nil {
		return "", false
	}
	keyInput := source + "\x00"
	if chinese {
		keyInput += "zh"
	}
	key := sha256.Sum256([]byte(keyInput))
	p.mu.Lock()
	defer p.mu.Unlock()
	if value, ok := p.cache[key]; ok {
		return value, true
	}
	if p.vm == nil && !p.load() {
		return "", false
	}
	value, complete := p.run(source, chinese)
	// An interrupt discards the VM. A file can be projected once more from
	// the same authorized bytes before the channel commits to a reply.
	if !complete && retryInterrupted && p.vm == nil && p.load() {
		value, complete = p.run(source, chinese)
	}
	if !complete {
		return "", false
	}
	if len(p.cache) >= 128 || p.cache == nil {
		p.cache = make(map[[32]byte]string)
	}
	p.cache[key] = value
	return value, true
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
// Catalog defaults to en-US. Text channels have no platform Intl runtime.
globalThis.Intl = {
NumberFormat: class {
 constructor(_locale, options = {}) {
  this.options = options;
  if (options.currency && !/^[A-Z]{3}$/.test(options.currency)) throw new RangeError('Invalid currency code');
 }
 format(value) {
  const {maximumFractionDigits, useGrouping} = this.options;
  const text = value.toFixed(maximumFractionDigits ?? 3);
  const parts = (maximumFractionDigits === undefined ? text.replace(/(\.\d*?)0+$/, '$1').replace(/\.$/, '') : text).split('.');
  if (useGrouping !== false) parts[0] = parts[0].replace(/\B(?=(\d{3})+(?!\d))/g, ',');
  const number = parts.join('.');
  const code = this.options.currency;
  if (!code) return number;
  const symbol = this.options.currencyDisplay === 'code' ? code : currencySymbol(code);
  const amount = (symbol === code ? symbol + '\u00a0' : symbol) + number.replace(/^-/, '');
  return number.startsWith('-') ? '-' + amount : amount;
 }
 formatToParts(value) {
  const number = this.format(value);
  const match = /^(-?)([A-Z]{3})(.*)$/.exec(number);
  return [{type:'literal', value:match[1]}, {type:'currency', value:match[2]}, {type:'literal', value:match[3]}];
 }
},
DateTimeFormat: class {
 constructor(_locale, options) { this.options = options; }
 format(date) {
  const {month, weekday} = this.options;
  const name = month
   ? 'January February March April May June July August September October November December'.split(' ')[date.getUTCMonth()]
   : 'Sunday Monday Tuesday Wednesday Thursday Friday Saturday'.split(' ')[date.getUTCDay()];
  return (month || weekday) === 'short' ? name.slice(0,3) : name;
 }
},
PluralRules: class {
 select(value) { return Math.abs(value) === 1 ? 'one' : 'other'; }
}
};
`

func (p *CardProjector) load() bool {
	program := p.program
	if program == nil {
		script, err := fs.ReadFile(p.assets, "a2ui-channel.js")
		if err != nil {
			return false
		}
		program, err = goja.Compile("a2ui-channel.js", string(script), false)
		if err != nil {
			return false
		}
	}
	// Bootstrap only the trusted product bundle before any model bytes enter
	// the VM. Charge the execution watchdog to model input, not catalog
	// initialization (which can take much longer under the race detector).
	vm := goja.New()
	printer := message.NewPrinter(language.AmericanEnglish)
	if err := vm.Set("currencySymbol", func(code string) string {
		unit, err := currency.ParseISO(code)
		if err != nil {
			return code
		}
		return printer.Sprintf("%v", currency.Symbol(unit))
	}); err != nil {
		return false
	}
	if _, err := vm.RunString(cardPrelude); err != nil {
		return false
	}
	if _, err := vm.RunProgram(program); err != nil {
		return false
	}
	module := vm.Get("A2uiChannel")
	if module == nil || goja.IsUndefined(module) || goja.IsNull(module) {
		return false
	}
	render, ok := goja.AssertFunction(module.ToObject(vm).Get("projectChannelCard"))
	if !ok {
		return false
	}
	p.program, p.vm, p.render = program, vm, render
	return true
}

func (p *CardProjector) run(source string, chinese bool) (string, bool) {
	vm := p.vm
	stopped := make(chan struct{})
	timer := time.AfterFunc(cardExecutionLimit, func() {
		vm.Interrupt("card projection timed out")
		close(stopped)
	})
	result, err := p.render(goja.Undefined(), vm.ToValue(source), vm.ToValue(chinese))
	timedOut := !timer.Stop()
	if timedOut {
		<-stopped
		vm.ClearInterrupt() // The watchdog can fire as the call returns.
	}
	if _, interrupted := err.(*goja.InterruptedError); interrupted || timedOut && err != nil {
		// An interrupted SDK call may leave internal state mid-mutation.
		p.vm, p.render = nil, nil
	}
	if err != nil || result == nil {
		return "", false
	}
	value, _ := result.Export().(string)
	if len(value) > maxCardProjection {
		return "", true
	}
	return value, true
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
	if err != nil || !info.Mode().IsRegular() || info.Size() > api.MaxA2UISourceBytes {
		return ""
	}
	data, err := io.ReadAll(io.LimitReader(f, api.MaxA2UISourceBytes+1))
	if err != nil || len(data) > api.MaxA2UISourceBytes {
		return ""
	}
	value, complete := p.projectCard(strings.TrimSpace(string(data)), chinese, true)
	if !complete {
		return ""
	}
	p.mu.Lock()
	if len(p.files) >= 64 || p.files == nil {
		p.files = make(map[string]string)
	}
	p.files[key] = value
	p.mu.Unlock()
	return value
}
