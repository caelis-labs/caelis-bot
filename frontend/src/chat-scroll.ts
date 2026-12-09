type Viewport = Pick<HTMLElement, 'scrollTop' | 'scrollHeight' | 'clientHeight'> &
 Partial<Pick<HTMLElement, 'toggleAttribute' | 'addEventListener' | 'ownerDocument'>>;
const scrollTolerance = 1;

export class ChatScroll {
 private pinned = true;
 private preferQuestions = true;
 private previousTop?: number;
 private inputDirection?: number;
 private inputFrame = 0;
 private autoAdjustedUntil = 0;
 private keyboardTimer?: ReturnType<typeof setTimeout>;
 private scrollbarPointer?: number;
 private readonly element: Viewport;
 private readonly questionStart?: () => number | undefined;

 constructor(element: Viewport, questionStart?: () => number | undefined) {
  this.element = element;
  this.questionStart = questionStart;
  this.following = true;
 }

 get following() { return this.pinned; }
 get autoAdjusting() {
  return this.inputDirection === undefined && this.scrollbarPointer === undefined && Date.now() <= this.autoAdjustedUntil;
 }
 set following(value: boolean) {
  this.pinned = value;
  this.element.toggleAttribute?.('data-following', value);
 }

 private target(bottom: number) {
  return Math.min(bottom, (this.preferQuestions ? this.questionStart?.() : undefined) ?? bottom);
 }

 private clearInput() {
  if (this.inputFrame) cancelAnimationFrame(this.inputFrame);
  clearTimeout(this.keyboardTimer);
  this.keyboardTimer = undefined;
  this.inputFrame = 0;
  this.inputDirection = undefined;
 }

 watchInput() {
  const controller = new AbortController();
  const options = {capture: true, passive: true, signal: controller.signal};
  const note = (direction: number, keyboard = false) => {
   this.autoAdjustedUntil = 0;
   this.clearInput();
   this.inputDirection = direction;
   // Keyboard scrolling starts with a smooth animation, whose first frames
   // can move by less than a CSS pixel.
   if (keyboard) {
    this.keyboardTimer = setTimeout(() => this.clearInput(), 250);
    return;
   }
   // The native scroll can arrive on the next rendering update.
   this.inputFrame = requestAnimationFrame(() => {
    this.inputFrame = requestAnimationFrame(() => this.clearInput());
   });
  };
  this.element.addEventListener?.('wheel', event => {
   if (!event.ctrlKey && event.deltaY) note(Math.sign(event.deltaY));
  }, options);
  this.element.addEventListener?.('keydown', event => {
   const target = event.target;
   if (event.defaultPrevented || event.isComposing ||
       target instanceof Element && target.closest('input, textarea, select, [contenteditable]')) return;
   switch (event.key) {
   case 'ArrowUp': case 'PageUp': case 'Home':
    note(-1, true);
    break;
   case 'ArrowDown': case 'PageDown': case 'End':
    note(1, true);
    break;
   case ' ':
    if (target === event.currentTarget) note(event.shiftKey ? -1 : 1, true);
    break;
   }
  }, options);

  let touchY: number | undefined;
  this.element.addEventListener?.('touchstart', event => {
   touchY = event.touches.length === 1 ? event.touches[0].clientY : undefined;
  }, options);
  this.element.addEventListener?.('touchmove', event => {
   const y = event.touches.length === 1 ? event.touches[0].clientY : undefined;
   if (y !== undefined && touchY !== undefined && y !== touchY) note(Math.sign(touchY - y));
   touchY = y;
  }, options);

  // A native scrollbar drag can span several frames without delivering a
  // pointermove to the document. Its pointerdown targets the scrollport.
  this.element.addEventListener?.('pointerdown', event => {
   if (event.button === 0 && event.pointerType === 'mouse' && event.target === event.currentTarget) {
    this.autoAdjustedUntil = 0;
    this.scrollbarPointer = event.pointerId;
   }
  }, options);
  const endDrag = (event: PointerEvent) => {
   if (this.scrollbarPointer !== event.pointerId) return;
   this.scrollbarPointer = undefined;
   note(0);
  };
  const view = this.element.ownerDocument?.defaultView;
  view?.addEventListener('pointerup', endDrag, options);
  view?.addEventListener('pointercancel', endDrag, options);
  view?.addEventListener('blur', event => {
   if (event.target !== view) return;
   this.scrollbarPointer = undefined;
   this.clearInput();
  }, options);
  return () => {
   controller.abort();
   this.scrollbarPointer = undefined;
   this.clearInput();
  };
 }

 latest(readQuestions = false) {
  this.preferQuestions = readQuestions;
  this.scrollbarPointer = undefined;
  this.clearInput();
  this.following = true;
  this.layout();
 }

 private update(scrolled: boolean, scrollbarDragged=false) {
  const height = this.element.clientHeight;
  if (!height) return this.following;
  const top = this.element.scrollTop;
  const bottom = Math.max(0, this.element.scrollHeight - height);
  const target = this.target(bottom);
  const atTarget = Math.abs(top - target) <= scrollTolerance;
  if (this.following && !atTarget) {
   // Layout can clamp or roll back scrollTop without changing the final
   // dimensions. Only matching input can turn that offset into a reading position.
   const direction = scrollbarDragged || this.scrollbarPointer !== undefined ? 0 : this.inputDirection;
   const movement = top - Math.min(bottom, this.previousTop ?? top);
   if (direction !== undefined && Math.abs(movement) > scrollTolerance &&
       (direction === 0 || Math.sign(movement) === direction)) {
    this.clearInput();
    this.following = false;
   } else {
    this.autoAdjustedUntil = Date.now() + 120;
    this.element.scrollTop = target;
   }
  } else if (!this.following && scrolled) {
   if (Math.abs(top - bottom) <= scrollTolerance) {
    this.preferQuestions = false;
    this.following = true;
   } else if (atTarget) {
    this.following = true;
   }
  }
  this.previousTop = this.following ? target : top;
  return this.following;
 }

 scrollbarDragged() {
  this.autoAdjustedUntil = 0;
  return this.update(true, true);
 }
 layout() { this.update(false); }
 scrolled() { return this.update(true); }
}
