import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { ChatScroll } from '../frontend/src/chat-scroll.ts';
import { overlayScrollbarGeometry } from '../frontend/src/overlay-scrollbar.ts';
import { attachAutoHideScrollbar } from '../frontend/src/scrollbar-visibility.ts';

function createFakeViewport({
 offsetWidth = 400,
 clientWidth = 387,
 scrollHeight = 1600,
 clientHeight = 500,
 scrollTop = 0,
 rect = { left: 0, top: 0, right: 400, bottom: 500 },
} = {}) {
 const attrs = new Set();
 const docEl = new EventTarget();
 const win = new EventTarget();
 const target = new EventTarget();
 const element = {
  offsetWidth,
  clientWidth,
  scrollHeight,
  clientHeight,
  scrollTop,
  ownerDocument: { defaultView: win, documentElement: docEl },
  getBoundingClientRect: () => rect,
  toggleAttribute(name, force) {
   const next = force === undefined ? !attrs.has(name) : Boolean(force);
   if (next) attrs.add(name);
   else attrs.delete(name);
   return next;
  },
  hasAttribute: (name) => attrs.has(name),
  addEventListener: target.addEventListener.bind(target),
  removeEventListener: target.removeEventListener.bind(target),
  dispatch: (type, props = {}) => {
   const ev = Object.assign(new Event(type), props);
   target.dispatchEvent(ev);
  },
  dispatchWindow: (type, props = {}) => {
   const ev = Object.assign(new Event(type), props);
   win.dispatchEvent(ev);
  },
  dispatchDocumentLeave: () => {
   docEl.dispatchEvent(new Event('mouseleave'));
  },
 };
 return element;
}

const wait = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

test('overlay scrollbars keep native behavior without toggling data-scrollbar-autohide', () => {
 const el = createFakeViewport({ offsetWidth: 400, clientWidth: 400 });
 const handle = attachAutoHideScrollbar(el, { idleDelayMs: 30 });
 assert.equal(el.hasAttribute('data-scrollbar-autohide'), false);
 assert.equal(el.hasAttribute('data-scrollbar-active'), false);
 el.scrollTop = 120;
 el.dispatch('scroll');
 assert.equal(el.hasAttribute('data-scrollbar-autohide'), false);
 assert.equal(el.hasAttribute('data-scrollbar-active'), false);
 handle.dispose();
});

test('reserved scrollbars stay hidden at idle, appear on scroll, and auto-hide after idle delay', async () => {
 const el = createFakeViewport({ offsetWidth: 400, clientWidth: 387 });
 const handle = attachAutoHideScrollbar(el, { idleDelayMs: 40 });
 assert.equal(el.hasAttribute('data-scrollbar-autohide'), true);
 assert.equal(el.hasAttribute('data-scrollbar-active'), false);

 // Wheel input + scroll reveal immediately.
 el.dispatch('wheel', { deltaY: 40, deltaX: 0, ctrlKey: false });
 assert.equal(el.hasAttribute('data-scrollbar-active'), true);
 el.scrollTop = 180;
 el.dispatch('scroll');
 assert.equal(el.hasAttribute('data-scrollbar-active'), true);

 // Auto-hides once scrolling settles.
 await wait(70);
 assert.equal(el.hasAttribute('data-scrollbar-active'), false);
 handle.dispose();
});

test('programmatic layout adjustments and suppressed restores do not flash the thumb', () => {
 let programmatic = true;
 const el = createFakeViewport({ offsetWidth: 400, clientWidth: 387 });
 const handle = attachAutoHideScrollbar(el, { idleDelayMs: 40, isProgrammatic: () => programmatic });

 el.scrollTop = 1000;
 el.dispatch('scroll');
 assert.equal(el.hasAttribute('data-scrollbar-active'), false);

 programmatic = false;
 el.scrollTop = 450;
 handle.suppress(100);
 el.dispatch('scroll');
 assert.equal(el.hasAttribute('data-scrollbar-active'), false);

 // Subsequent user-driven scroll still reveals.
 el.dispatch('keydown', { key: 'PageUp' });
 assert.equal(el.hasAttribute('data-scrollbar-active'), true);
 handle.dispose();
});

test('hovering the scrollbar edge and entering the native gutter keeps thumb draggable until leaving', async () => {
 const el = createFakeViewport({ offsetWidth: 400, clientWidth: 387 });
 const handle = attachAutoHideScrollbar(el, { idleDelayMs: 35 });

 // Moving inside message content does not reveal.
 el.dispatch('pointermove', { clientX: 200, clientY: 160, buttons: 0, pointerType: 'mouse' });
 assert.equal(el.hasAttribute('data-scrollbar-active'), false);
 assert.equal(el.hasAttribute('data-scrollbar-edge'), false);

 // Approaching the right scrollbar edge reveals with edge emphasis.
 el.dispatch('pointermove', { clientX: 382, clientY: 160, buttons: 0, pointerType: 'mouse' });
 assert.equal(el.hasAttribute('data-scrollbar-active'), true);
 assert.equal(el.hasAttribute('data-scrollbar-edge'), true);

 // Entering the native scrollbar gutter fires pointerleave with clientX in [387..400].
 el.dispatch('pointerleave', { clientX: 394, clientY: 160, buttons: 0, pointerType: 'mouse' });
 await wait(60);
 assert.equal(el.hasAttribute('data-scrollbar-active'), true);
 assert.equal(el.hasAttribute('data-scrollbar-edge'), true);

 // Dragging outside the horizontal gutter while holding mouse button keeps thumb visible.
 el.dispatchWindow('pointermove', { clientX: 300, clientY: 240, buttons: 1, pointerType: 'mouse' });
 await wait(60);
 assert.equal(el.hasAttribute('data-scrollbar-active'), true);

 // Releasing away from the edge schedules idle auto-hide.
 el.dispatchWindow('pointerup', { clientX: 300, clientY: 240, buttons: 0, pointerType: 'mouse' });
 assert.equal(el.hasAttribute('data-scrollbar-edge'), false);
 await wait(60);
 assert.equal(el.hasAttribute('data-scrollbar-active'), false);
 handle.dispose();
});

test('sync tracks dynamic overlay/legacy switches and non-scrollable content', () => {
 const el = createFakeViewport({ offsetWidth: 400, clientWidth: 387, scrollHeight: 1600, clientHeight: 500 });
 const handle = attachAutoHideScrollbar(el, { idleDelayMs: 40 });
 el.dispatch('wheel', { deltaY: 20, deltaX: 0, ctrlKey: false });
 assert.equal(el.hasAttribute('data-scrollbar-active'), true);

 // Content shrinks below viewport -> hides immediately.
 el.scrollHeight = 400;
 handle.sync();
 assert.equal(el.hasAttribute('data-scrollbar-active'), false);

 // OS switches to overlay scrollbars -> clears autohide attribute.
 el.scrollHeight = 1600;
 el.clientWidth = 400;
 handle.sync();
 assert.equal(el.hasAttribute('data-scrollbar-autohide'), false);
 handle.dispose();
});

test('ChatScroll programmatic tail-follow suppresses thumb flashes while user wheel input still reveals', () => {
 const prevRAF = globalThis.requestAnimationFrame;
 const prevCAF = globalThis.cancelAnimationFrame;
 let frameId = 0;
 globalThis.requestAnimationFrame = () => ++frameId;
 globalThis.cancelAnimationFrame = () => {};
 const el = createFakeViewport({ offsetWidth: 400, clientWidth: 387, scrollHeight: 1600, clientHeight: 500, scrollTop: 0 });
 const chatScroll = new ChatScroll(el);
 const stopInput = chatScroll.watchInput();
 const handle = attachAutoHideScrollbar(el, {
  idleDelayMs: 40,
  isProgrammatic: () => chatScroll.autoAdjusting,
 });
 try {
  // Streaming growth pins scrollTop to bottom without flashing the scrollbar.
  chatScroll.layout();
  assert.equal(el.scrollTop, 1100);
  assert.equal(chatScroll.autoAdjusting, true);
  el.dispatch('scroll');
  assert.equal(el.hasAttribute('data-scrollbar-active'), false);

  // Explicit user scroll clears autoAdjusting and reveals the thumb immediately.
  el.dispatch('wheel', { deltaY: -80, deltaX: 0, ctrlKey: false });
  assert.equal(chatScroll.autoAdjusting, false);
  assert.equal(el.hasAttribute('data-scrollbar-active'), true);
 } finally {
  stopInput();
  handle.dispose();
  globalThis.requestAnimationFrame = prevRAF;
  globalThis.cancelAnimationFrame = prevCAF;
 }
});

test('chat and worker workbench CSS enforce transparent tracks, stable gutters, and idle-hidden thumbs', () => {
 const base = readFileSync('frontend/src/styles/base.css', 'utf8');
 const chat = readFileSync('frontend/src/styles/chat.css', 'utf8');
 const surfaces = readFileSync('frontend/src/styles/desktop-surfaces.css', 'utf8');
 const split = readFileSync('frontend/src/styles/desktop-chat-split.css', 'utf8');
 const theme = readFileSync('frontend/src/theme/caelis.css', 'utf8');

 assert.match(theme, /--scrollbar-track:\s*transparent/);
 assert.match(base, /:is\(\.chat-scroll,\s*\.worker-chat-scroll,\s*\.desktop-worker-list-scroll\)\[data-scrollbar-autohide\]\s*\{[^}]*scrollbar-color:\s*transparent transparent/);
 assert.match(base, /:is\(\.chat-scroll,\s*\.worker-chat-scroll,\s*\.desktop-worker-list-scroll\)\[data-scrollbar-autohide\]\[data-scrollbar-active\]\s*\{[^}]*scrollbar-color:\s*var\(--scrollbar-thumb\)\s+var\(--scrollbar-track\)/);
 assert.match(base, /@supports not \(scrollbar-color: auto\)[\s\S]*::-webkit-scrollbar\s*\{[^}]*background:\s*transparent/);
 assert.match(chat, /\.chat-scroll\s*\{[^}]*scrollbar-gutter:\s*stable/);
 assert.match(surfaces, /\.worker-chat-scroll\s*\{[^}]*scrollbar-gutter:\s*stable/);
 assert.doesNotMatch(surfaces, /\.worker-chat-scroll\s*\{[^}]*scrollbar-color:/);
 assert.match(split, /\.desktop-worker-list-scroll\s*\{[^}]*scrollbar-gutter:\s*stable/);
});


test('macOS overlay thumb maps the full reading range without affecting scrollbar layout', () => {
 assert.equal(overlayScrollbarGeometry(300, 300, 0), undefined);
 assert.equal(overlayScrollbarGeometry(20, 200, 0), undefined);
 for (const [height, scrollHeight, size] of [[304, 608, 150], [304, 100000, 24]]) {
  const range = scrollHeight - height;
  const top = overlayScrollbarGeometry(height, scrollHeight, -12);
  const middle = overlayScrollbarGeometry(height, scrollHeight, range / 2);
  const bottom = overlayScrollbarGeometry(height, scrollHeight, range + 12);
  assert.equal(top.size, size);
  assert.equal(top.offset, 0);
  assert.equal(bottom.offset + size, height - 4);
  assert.equal(middle.offset, bottom.offset / 2);
  assert.equal(Math.round(bottom.offset * top.scrollPerPixel), range);
 }
});

test('a dragged overlay thumb detaches tail-follow and reaching the bottom resumes it', () => {
 const el = createFakeViewport({ scrollHeight: 3000, clientHeight: 500 });
 const chat = new ChatScroll(el);
 chat.layout();
 assert.equal(el.scrollTop, 2500);
 el.scrollTop = 1700;
 assert.equal(chat.scrollbarDragged(), false);
 el.scrollHeight = 3400;
 chat.layout();
 assert.equal(el.scrollTop, 1700);
 el.scrollTop = 2900;
 assert.equal(chat.scrollbarDragged(), true);
 el.scrollHeight = 3500;
 chat.layout();
 assert.equal(el.scrollTop, 3000);
});
