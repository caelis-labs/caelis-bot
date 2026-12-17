// Runs entirely inside QuickJS. The sole import speaks strings and element
// numbers. No browser objects, URLs, file handles or transport enter this VM.
((dom) => {
 const elements = new Map();
 const listeners = new WeakMap();
 function storage() {
  const entries = new Map();
  return {
   get length() { return entries.size; },
   key: i => Array.from(entries.keys())[i] ?? null,
   getItem: key => entries.get(String(key)) ?? null,
   setItem: (key, value) => { entries.set(String(key), String(value)); },
   removeItem: key => { entries.delete(String(key)); },
   clear: () => entries.clear(),
  };
 }
 function on(type, fn) {
  if (typeof fn !== 'function') return;
  if (!listeners.has(this)) listeners.set(this, new Map());
  const events = listeners.get(this);
  if (!events.has(type)) events.set(type, new Set());
  events.get(type).add(fn);
 }
 function off(type, fn) { listeners.get(this)?.get(type)?.delete(fn); }

 function element(id) {
  if (!id) return null;
  if (elements.has(id)) return elements.get(id);
  const call = (op, ...args) => dom(op, id, ...args.map(String));
  const node = {
   addEventListener: on, removeEventListener: off,
   querySelector: css => element(call('query', css)),
   querySelectorAll: css => JSON.parse(call('queryAll', css)).map(element),
   insertAdjacentHTML: (where, html) => call('insert', where, html),
   focus: () => call('focus'), blur: () => call('blur'),
   showModal: () => call('showModal'), close: () => call('close'),
   scrollIntoView: () => call('scrollIntoView'),
   classList: {
    contains: name => call('contains', name) === '1',
    add: name => call('add', name), remove: name => call('remove', name),
    toggle: (name, force) => call('toggle', name, force) === '1',
   },
  };
  for (const key of ['textContent','innerHTML','value','className','id','scrollTop','open','checked','hidden','disabled']) {
   Object.defineProperty(node, key, {
    get() {
     const value = call('get', key);
     if (key === 'scrollTop') return Number(value);
     return ['open','checked','hidden','disabled'].includes(key) ? value === 'true' : value;
    },
    set(value) { call('set', key, value); },
   });
  }
  elements.set(id, node);
  return node;
 }
 const document = {
  getElementById: id => element(dom('find', '', String(id))),
  querySelector: css => element(dom('query', '', String(css))),
  querySelectorAll: css => JSON.parse(dom('queryAll', '', String(css))).map(element),
  get body() { return element(dom('body')); },
  get activeElement() { return element(dom('active')); },
  addEventListener: on, removeEventListener: off,
 };
 Object.assign(globalThis, {
  window: globalThis, self: globalThis, document,
  localStorage: storage(), sessionStorage: storage(),
  addEventListener: on, removeEventListener: off,
 });
 return ({type, path, ...fields}) => {
  let stopped = false, cancelled = false;
  const event = {
   type, ...fields, target: path.length ? element(path[0][0]) : document,
   stopPropagation() { stopped = true; },
   preventDefault() { cancelled = true; },
  };
  const targets = path.map(([id, inline]) => [element(id), inline]);
  targets.push([document], [globalThis]);
  for (const [target, inline] of targets) {
   event.currentTarget = target;
   const handler = target['on' + type] ?? (inline && new Function('event', inline));
   if (handler && handler.call(target, event) === false) cancelled = true;
   for (const fn of listeners.get(target)?.get(type) ?? []) fn.call(target, event);
   if (stopped) break;
  }
  return cancelled;
 };
})(globalThis.readerDOM)
