package textchannel

import (
	"context"
	"crypto/sha256"
	"io"
	"io/fs"
	"os"
	"strings"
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

// CardProjectionBudget bounds an adapter observation, including admission,
// owned file reads, bootstrap waits and all model-card attempts.
const CardProjectionBudget = 5 * time.Second

// CardProjector runs the same pinned Express compiler and catalog as desktop, with
// no browser, file, network, agent, or action capabilities in its JavaScript VM.
type CardProjector struct {
	assets  fs.FS
	gate    chan struct{}
	read    chan struct{}
	boot    *cardBootstrap
	program *goja.Program
	vm      *goja.Runtime
	render  goja.Callable
	cache   map[[32]byte]string
	files   map[string]string
	pending map[string]fileCardInput
}

func NewCardProjector(assets fs.FS) *CardProjector {
	return &CardProjector{assets: assets, gate: make(chan struct{}, 1), read: make(chan struct{}, 1)}
}

func (p *CardProjector) project(source string, chinese bool) (string, bool) {
	return p.projectCard(context.Background(), source, chinese)
}

func (p *CardProjector) projectCard(ctx context.Context, source string, chinese bool) (string, bool) {
	if p == nil || p.assets == nil || !takeCardLease(ctx, p.gate) {
		return "", false
	}
	defer func() { <-p.gate }()
	return p.projectCardLocked(ctx, source, chinese, nil)
}

type fileCardInput struct {
	source string
	retry  bool
}

// A watchdog can authorize one fresh VM attempt. An observation deadline
// pauses that attempt without turning it into a fallback or reopening the file.
func (p *CardProjector) projectCardLocked(ctx context.Context, source string, chinese bool, file *fileCardInput) (string, bool) {
	if len(source) > api.MaxA2UISourceBytes || !utf8.ValidString(source) {
		return "", true
	}
	keyInput := source + "\x00"
	if chinese {
		keyInput += "zh"
	}
	key := sha256.Sum256([]byte(keyInput))
	if value, ok := p.cache[key]; ok {
		return value, true
	}
	if p.vm == nil && !p.load(ctx) {
		return "", ctx.Err() == nil
	}
	var prepare *time.Timer
	if file != nil && !file.retry && p.boot == nil {
		// Most cards finish quickly. Only a slow first attempt starts a clean
		// standby VM, so a watchdog need not pay for two serial catalog boots.
		boot := &cardBootstrap{done: make(chan struct{}), program: p.program}
		p.boot = boot
		prepare = time.AfterFunc(cardExecutionLimit/4, func() { boot.prepare(p.assets) })
	}
	value, complete := p.run(ctx, source, chinese)
	if prepare != nil && prepare.Stop() {
		p.boot = nil
	}
	if !complete && file != nil && !file.retry && ctx.Err() == nil && p.vm == nil {
		file.retry = true
		if !p.load(ctx) {
			return "", ctx.Err() == nil
		}
		value, complete = p.run(ctx, source, chinese)
	}
	if !complete {
		return "", ctx.Err() == nil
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

type cardBootstrap struct {
	done    chan struct{}
	program *goja.Program
	vm      *goja.Runtime
	render  goja.Callable
}

func takeCardLease(ctx context.Context, gate chan struct{}) bool {
	select {
	case <-ctx.Done():
		return false
	case gate <- struct{}{}:
		if ctx.Err() == nil {
			return true
		}
		<-gate
		return false
	}
}

// There is at most one trusted bootstrap in flight. The caller releases its
// lease on cancellation even if the compiler has yet to return. A later
// observation can use the finished catalog instead of restarting cold.
func (p *CardProjector) load(ctx context.Context) bool {
	if ctx.Err() != nil {
		return false
	}
	if p.boot == nil {
		boot := &cardBootstrap{done: make(chan struct{}), program: p.program}
		p.boot = boot
		go boot.prepare(p.assets)
	}
	select {
	case <-ctx.Done():
		return false
	case <-p.boot.done:
		p.program, p.vm, p.render = p.boot.program, p.boot.vm, p.boot.render
		p.boot = nil
		return p.vm != nil && ctx.Err() == nil
	}
}

func (boot *cardBootstrap) prepare(assets fs.FS) {
	defer close(boot.done)
	if boot.program == nil {
		script, err := fs.ReadFile(assets, "a2ui-channel.js")
		if err != nil {
			return
		}
		boot.program, err = goja.Compile("a2ui-channel.js", string(script), false)
		if err != nil {
			return
		}
	}
	vm := goja.New()
	printer := message.NewPrinter(language.AmericanEnglish)
	if err := vm.Set("currencySymbol", func(code string) string {
		unit, err := currency.ParseISO(code)
		if err != nil {
			return code
		}
		return printer.Sprintf("%v", currency.Symbol(unit))
	}); err != nil {
		return
	}
	if _, err := vm.RunString(cardPrelude); err != nil {
		return
	}
	// Trusted initialization has its own watchdog. Delivery has already
	// bounded its wait for this reusable bootstrap.
	stop := interruptCardVM(vm, time.Minute, context.Background())
	_, err := vm.RunProgram(boot.program)
	stop()
	if err != nil {
		return
	}
	module := vm.Get("A2uiChannel")
	if module == nil || goja.IsUndefined(module) || goja.IsNull(module) {
		return
	}
	if render, ok := goja.AssertFunction(module.ToObject(vm).Get("projectChannelCard")); ok {
		boot.vm, boot.render = vm, render
	}
}

func interruptCardVM(vm *goja.Runtime, limit time.Duration, ctx context.Context) func() bool {
	attempt, cancel := context.WithTimeout(ctx, limit)
	stopped := make(chan struct{})
	stop := context.AfterFunc(attempt, func() {
		vm.Interrupt("card projection interrupted")
		close(stopped)
	})
	return func() bool {
		interrupted := !stop()
		cancel()
		if interrupted {
			<-stopped
			vm.ClearInterrupt() // Cancellation can race with a successful return.
		}
		return interrupted
	}
}

func (p *CardProjector) run(ctx context.Context, source string, chinese bool) (string, bool) {
	if ctx.Err() != nil {
		return "", false
	}
	vm := p.vm
	stop := interruptCardVM(vm, cardExecutionLimit, ctx)
	if ctx.Err() != nil {
		stop()
		return "", false
	}
	result, err := p.render(goja.Undefined(), vm.ToValue(source), vm.ToValue(chinese))
	interrupted := stop()
	if _, abort := err.(*goja.InterruptedError); abort || interrupted && err != nil {
		// An interrupted SDK call may leave internal state mid-mutation.
		p.vm, p.render = nil, nil
	}
	if err != nil || result == nil || ctx.Err() != nil {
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
func (p *CardProjector) projectFile(ctx context.Context, id string, resolve func(string) (string, error), chinese bool) string {
	if p == nil || p.assets == nil || id == "" || resolve == nil {
		return ""
	}
	key := id + "\x00"
	if chinese {
		key += "zh"
	}
	if !takeCardLease(ctx, p.gate) {
		return ""
	}
	defer func() { <-p.gate }()
	if value, ok := p.files[key]; ok {
		return value
	}
	input, authorized := p.pending[key]
	if !authorized {
		data := p.readFile(ctx, id, resolve)
		if data == nil {
			return ""
		}
		input.source = strings.TrimSpace(string(data))
	}
	value, complete := p.projectCardLocked(ctx, input.source, chinese, &input)
	if !complete {
		if p.pending == nil {
			p.pending = make(map[string]fileCardInput)
		}
		if !authorized && len(p.pending) >= 64 {
			for old := range p.pending {
				delete(p.pending, old)
				break
			}
		}
		p.pending[key] = input
		return ""
	}
	delete(p.pending, key)
	// A timeout fallback is an outcome of this reply. A new reply referring to
	// the same handle can try again, as it could before projection was deferred.
	if value != "" {
		if len(p.files) >= 64 || p.files == nil {
			p.files = make(map[string]string)
		}
		p.files[key] = value
	}
	return value
}

func (p *CardProjector) readFile(ctx context.Context, id string, resolve func(string) (string, error)) []byte {
	if !takeCardLease(ctx, p.read) {
		return nil
	}
	ready := make(chan []byte, 1)
	go func() {
		defer func() { <-p.read }()
		if ctx.Err() == nil {
			ready <- readOwnedCard(id, resolve)
		}
	}()
	select {
	case data := <-ready:
		return data
	case <-ctx.Done():
		return nil
	}
}

func readOwnedCard(id string, resolve func(string) (string, error)) []byte {
	path, err := resolve(id)
	if err != nil {
		return nil
	}
	// Read from one regular descriptor and bound it even if it changes after Stat.
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > api.MaxA2UISourceBytes {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(f, api.MaxA2UISourceBytes+1))
	if err != nil || len(data) > api.MaxA2UISourceBytes {
		return nil
	}
	return data
}
