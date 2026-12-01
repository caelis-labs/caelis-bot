type Viewport = Pick<HTMLElement, 'scrollTop' | 'scrollHeight' | 'clientHeight'> & Partial<Pick<HTMLElement, 'toggleAttribute'>>;

// Follow the current reply while pinned. A reader's first upward movement
// detaches, even if the next streamed line and its scroll event arrive together.
export class ChatScroll {
 private pinned = true;
 private preferQuestions = true;
 private lastTop: number | undefined;

 private readonly element: Viewport;
 private readonly questionStart?:()=>number|undefined;

 constructor(element: Viewport, questionStart?:()=>number|undefined) {
  this.element=element;
  this.questionStart=questionStart;
  this.following = true;
 }

 get following() { return this.pinned; }
 set following(value: boolean) {
  this.pinned = value;
  this.element.toggleAttribute?.('data-following', value);
 }

 private bottom() {
  return Math.max(0,this.element.scrollHeight-this.element.clientHeight);
 }

 private target(bottom: number) {
  return Math.min(bottom,(this.preferQuestions?this.questionStart?.():undefined)??bottom);
 }

 latest(readQuestions=false) {
  this.preferQuestions=readQuestions;
  this.lastTop=undefined;
  this.following=true;
  this.layout();
 }

 layout() {
  if (!this.following) return;
  const bottom=this.bottom();
  const top=this.element.scrollTop;
  // Layout can clamp a previous write when content shrinks. Any other change
  // before the scroll event is user movement, which takes precedence.
  if (this.lastTop!==undefined&&Math.abs(top-Math.min(bottom,this.lastTop))>1) {
   this.following=false;
   return;
  }
  const target=this.target(bottom);
  if (Math.abs(top-target)>1) this.element.scrollTop=target;
  this.lastTop=this.element.scrollTop;
 }

 scrolled() {
  const bottom=this.bottom(), top=this.element.scrollTop;
  if (this.following && this.lastTop!==undefined && Math.abs(top-Math.min(bottom,this.lastTop))>1) {
   this.following=false;
  }
  if (!this.following && Math.abs(this.target(bottom)-top)<=1) {
   this.following=true;
   this.lastTop=top;
  }
  return this.following;
 }
}
