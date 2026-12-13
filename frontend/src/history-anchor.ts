// The first visible paragraph or card can be hundreds of lines inside one
// reply. Search existing flow boxes without walking the entire transcript.
function firstAt(parent: Element, top: number) {
 const children = parent.children;
 let lo = 0, hi = children.length;
 while (lo < hi) {
  const mid = (lo + hi) >>> 1;
  if (children[mid].getBoundingClientRect().bottom <= top) lo = mid + 1;
  else hi = mid;
 }
 return children.item(lo);
}

export class HistoryAnchor {
 private current?: {node: Element; offset: number; scroll: number};

 // Measure in scroll coordinates. A wheel/drag during an asynchronous update
 // must contribute its own movement, never be undone by an old screen Y.
 layout(viewport: HTMLElement, following: boolean) {
  if (following) { this.current = undefined; return; }
  if (!viewport.clientHeight) return;
  const top = viewport.getBoundingClientRect().top;
  const previous = this.current;
  const offset = (node: Element) => node.getBoundingClientRect().top - top + viewport.scrollTop;
  if (previous && viewport.contains(previous.node)) {
   const delta = offset(previous.node) - previous.offset;
   if (Math.abs(delta) >= .5) {
    // When text unwraps the browser can clamp scrollTop before observer
    // delivery. Apply the change to the original reading coordinate once.
    const bottom = viewport.scrollHeight - viewport.clientHeight;
    const clamped = previous.scroll > bottom && viewport.scrollTop >= bottom - 1;
    viewport.scrollTop = (clamped ? previous.scroll : viewport.scrollTop) + delta;
   }
  }
  const messages = viewport.querySelector('.history-messages');
  const row = messages && firstAt(messages, top);
  const message = row?.querySelector('.message');
  const part = message && firstAt(message, top);
  const block = part?.matches('.markdown-body, .artifacts') ? firstAt(part, top) : part;
  const node = block ?? row;
  this.current = node ? {node, offset: offset(node), scroll: viewport.scrollTop} : undefined;
 }
}
