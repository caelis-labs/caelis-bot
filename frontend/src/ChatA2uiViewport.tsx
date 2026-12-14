import {createContext, startTransition, useContext, useLayoutEffect, useRef, useState, type ReactNode} from 'react';
import './chat-a2ui-viewport.css';

// One observation root per History. Keep Markdown in normal flow, including
// paragraphs, files and multiple independently sized cards in a single message.
const neighbors = 12, margin = 2000;
type Slot = {node: HTMLElement; show: (mounted: boolean) => void};
export class CardViewport {
 private slots = new Map<Element, Slot>();
 private nearby = new Set<Slot>();
 private mounted = new Set<Slot>();
 private intersections?: IntersectionObserver;
 private measurements?: ResizeObserver;

 observe(node: HTMLElement, setMounted: Slot['show']) {
  const slot = {node, show(mounted: boolean) {
   // A newly mounted neighbor may leave before its first resize delivery.
   if (!mounted && node.firstElementChild && !node.style.getPropertyValue('--card-height')) {
    const height = node.getBoundingClientRect().height;
    if (height) node.style.setProperty('--card-height', `${height}px`);
   }
   // WebKit can clamp scrollTop while React swaps a placeholder and its
   // surface, before :empty and the new contents agree. Reserve the last
   // measured height until the commit, or clear it if the swap is canceled.
   node.style.minHeight = !!node.firstElementChild === mounted ? '' : 'var(--card-height, 160px)';
   setMounted(mounted);
  }};
  this.slots.set(node, slot);
  this.intersections?.observe(node);
  this.measurements?.observe(node);
  return () => {
   this.intersections?.unobserve(node);
   this.measurements?.unobserve(node);
   node.style.minHeight = '';
   this.slots.delete(node);
   this.nearby.delete(slot);
   this.mounted.delete(slot);
  };
 }

 connect(root: HTMLElement, layout: () => void) {
  const update = () => {
   if (!this.nearby.size && !this.mounted.size) return;
   // Intersection delivery can precede the scroll event that leaves the
   // tail. Capture the new reading position before any placeholder changes
   // size, including on a jump to a completely different set of cards.
   if (root.hasAttribute('data-following')) layout();
   const bounds = root.getBoundingClientRect();
   const visible = new Set<Slot>();
   const before: [number, Slot][] = [], after: [number, Slot][] = [];
   for (const slot of this.nearby) {
    const rect = slot.node.getBoundingClientRect();
    if (rect.bottom < bounds.top - margin || rect.top > bounds.bottom + margin) continue;
    if (rect.bottom < bounds.top) before.push([bounds.top - rect.bottom, slot]);
    else if (rect.top > bounds.bottom) after.push([rect.top - bounds.bottom, slot]);
    else visible.add(slot);
   }
   const next = new Set(visible);
   for (const side of [before, after]) {
    side.sort(([a], [b]) => a - b);
    for (const [, slot] of side.slice(0, neighbors)) next.add(slot);
   }
   // Keep the active editor and selection endpoints even during a fast jump.
   const selection = root.ownerDocument.getSelection();
   for (const slot of this.mounted) {
    if (next.has(slot)) continue;
    const {node} = slot;
    if (node.contains(root.ownerDocument.activeElement) || selection && !selection.isCollapsed &&
        (node.contains(selection.anchorNode) || node.contains(selection.focusNode))) next.add(slot);
    else slot.show(false);
   }
   for (const slot of visible) if (!this.mounted.has(slot)) slot.show(true);
   const entering = [...next].filter(slot => !visible.has(slot) && !this.mounted.has(slot));
   if (entering.length) startTransition(() => { for (const slot of entering) slot.show(true); });
   this.mounted = next;
  };
  this.intersections = new IntersectionObserver(entries => {
   for (const entry of entries) {
    const slot = this.slots.get(entry.target);
    if (!slot) continue;
    // A saved Form may already be mounted when the window reopens. Include
    // it in eviction even if the window opened at a different position.
    if (slot.node.firstElementChild) this.mounted.add(slot);
    if (entry.isIntersecting) this.nearby.add(slot);
    else this.nearby.delete(slot);
   }
   update();
  }, {root, rootMargin: `${margin}px 0px`});
  // A surface is committed between frames, before the next resize delivery.
  // Reconcile the whole React batch once. Keep the message's intrinsic width
  // stable when the last wide chart or fixed-width form leaves the window.
  const commits = new MutationObserver(records => {
   const changed = new Set<HTMLElement>();
   for (const record of records) {
    const slot = this.slots.get(record.target as Element);
    if (!slot) continue;
    const {node} = slot;
    changed.add(node);
    if (node.querySelector('.chat-a2ui-form')) node.dataset.form = '';
    if (node.querySelector('.chat-a2ui-chart, [data-a2ui-width="fill"], .chat-a2ui-row :is(.chat-a2ui-column, .chat-a2ui-card, .chat-a2ui-field, .chat-a2ui-table)')) node.dataset.a2uiWidth = 'fill';
   }
   if (!changed.size) return;
   // Resolve the batch with the space reserved, then reconcile the actual
   // heights before paint, even when the new content is shorter.
   void root.scrollHeight;
   for (const node of changed) node.style.minHeight = '';
   layout();
  });
  commits.observe(root, {childList:true, subtree:true});
  this.measurements = new ResizeObserver(entries => {
   for (const {target, contentRect} of entries) {
    const slot = this.slots.get(target);
    if (!slot || !target.firstElementChild || !contentRect.height) continue;
    // Reuse these dimensions for placeholders and pending surface swaps.
    slot.node.style.setProperty('--card-height', `${contentRect.height}px`);
    slot.node.style.setProperty('--card-width', `${contentRect.width}px`);
   }
   layout();
   update();
  });
  for (const node of this.slots.keys()) {
   this.intersections.observe(node);
   this.measurements.observe(node);
  }
  root.addEventListener('scroll', update, {passive: true});
  root.ownerDocument.addEventListener('focusin', update);
  root.ownerDocument.addEventListener('selectionchange', update);
  return () => {
   root.removeEventListener('scroll', update);
   root.ownerDocument.removeEventListener('focusin', update);
   root.ownerDocument.removeEventListener('selectionchange', update);
   commits.disconnect();
   this.intersections?.disconnect();
   this.measurements?.disconnect();
   this.intersections = this.measurements = undefined;
   this.nearby.clear();
   this.mounted.clear();
  };
 }
}

export const ChatCardViewport = createContext<CardViewport | null>(null);

// Keep edits and the request lookup key in the source-keyed slot. The SDK
// view and authoritative submission outcome both have separate lifetimes.
export type CardDraft = {
 data?: unknown;
 controls?: Map<string, string | number>;
 form?: {origin?: {replyKey: string; key: string}; checked?: boolean; tooLong?: boolean};
};
export const ChatCardDraft = createContext<CardDraft | null>(null);

export function CardSlot({active, children}: {active: boolean; children: ReactNode}) {
 const viewport = useContext(ChatCardViewport);
 const root = useRef<HTMLDivElement>(null);
 const [mounted, setMounted] = useState(false);
 const [draft] = useState<CardDraft>(() => ({}));
 useLayoutEffect(() => {
  if (!active) {
   // Native hide keeps existing root Form editors, but releases temporary
   // controls. Ordinary viewport eviction preserves both kinds of edits.
   if (draft.form) return;
   draft.data = undefined;
   draft.controls = undefined;
   setMounted(false);
   return;
  }
  if (viewport && root.current) return viewport.observe(root.current, setMounted);
 }, [active, viewport, draft]);
 if (!viewport) return children;
 return <div className="chat-a2ui-slot" ref={root}>
  {mounted && (active || draft.form) && <ChatCardDraft.Provider value={draft}>
   <ChatCardViewport.Provider value={null}>{children}</ChatCardViewport.Provider>
  </ChatCardDraft.Provider>}
 </div>;
}
