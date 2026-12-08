type Viewport = Pick<HTMLElement, 'scrollTop' | 'scrollHeight' | 'clientHeight'> &
 Partial<Pick<HTMLElement, 'toggleAttribute' | 'addEventListener'>>;
type Layout = {top:number;height:number;viewport:number};

// Browser layout can reset or clamp scrollTop before delivering either scroll
// or resize. Keep following through that adjustment unless the reader moved.
export class ChatScroll {
 private pinned = true;
 private preferQuestions = true;
 private previous?: Layout;
 private inputFrame = 0;
 private layoutFrame = 0;
 private watching = false;

 private readonly element: Viewport;
 private readonly questionStart?:()=>number|undefined;

 constructor(element: Viewport, questionStart?:()=>number|undefined) {
  this.element=element;
  this.questionStart=questionStart;
  this.following = true;
 }

 get following() { return this.pinned; }
 get autoAdjusting() { return this.inputFrame === 0 && this.layoutFrame !== 0; }
 set following(value: boolean) {
  this.pinned = value;
  this.element.toggleAttribute?.('data-following', value);
 }

 private target(bottom: number) {
  return Math.min(bottom,(this.preferQuestions?this.questionStart?.():undefined)??bottom);
 }

 private clearLayoutGuard() {
  if (!this.layoutFrame) return;
  cancelAnimationFrame(this.layoutFrame);
  this.layoutFrame=0;
 }

 private armLayoutGuard() {
  if (!this.watching || typeof requestAnimationFrame!=='function') return;
  // WebKit async overflow scrolling can deliver a stale pre-layout scrollTop
  // one frame after a resize or programmatic scrollTop write.
  this.clearLayoutGuard();
  this.layoutFrame=requestAnimationFrame(()=>{
   this.layoutFrame=requestAnimationFrame(()=>{this.layoutFrame=0;});
  });
 }

 watchInput() {
  this.watching=true;
  const controller=new AbortController();
  const options={capture:true,passive:true,signal:controller.signal};
  const note=(event:Event)=>{
   if(event.type==='wheel'&&((event as WheelEvent).ctrlKey||(event as WheelEvent).deltaY===0))return;
   if(event.type==='keydown'&&!['ArrowUp','ArrowDown','PageUp','PageDown','Home','End',' ','Tab'].includes((event as KeyboardEvent).key))return;
   // Input and the resulting native scroll can straddle a rendering update.
   this.clearLayoutGuard();
   cancelAnimationFrame(this.inputFrame);
   this.inputFrame=requestAnimationFrame(()=>{
    this.inputFrame=requestAnimationFrame(()=>{this.inputFrame=0;});
   });
  };
  for(const type of ['wheel','touchmove','pointerdown','keydown'])this.element.addEventListener?.(type,note,options);
  return ()=>{this.watching=false;controller.abort();cancelAnimationFrame(this.inputFrame);this.inputFrame=0;this.clearLayoutGuard();};
 }

 private measure():Layout {
  return {top:this.element.scrollTop,height:this.element.scrollHeight,viewport:this.element.clientHeight};
 }

 private moved(layout:Layout,bottom:number,allowLayoutless=true) {
  const old=this.previous;
  return !!old && (this.inputFrame!==0 || (allowLayoutless && this.layoutFrame===0 && layout.height===old.height && layout.viewport===old.viewport)) &&
   Math.abs(layout.top-Math.min(bottom,old.top))>1;
 }

 latest(readQuestions=false) {
  this.preferQuestions=readQuestions;
  this.previous=undefined;
  this.following=true;
  this.layout();
 }

 layout() {
  const layout=this.measure();
  if (!layout.viewport) return;
  const bottom=Math.max(0,layout.height-layout.viewport);
  const old=this.previous;
  const resized=!old || layout.height!==old.height || layout.viewport!==old.viewport;
  if (this.following) {
   // A transient DOM shrink/regrow during layout commit can clamp scrollTop
   // while leaving final height unchanged. Only treat a layout-pass offset
   // shift as a manual scroll when recent user input was observed.
   if (this.moved(layout,bottom,false)) this.following=false;
   else {
    const target=this.target(bottom);
    const adjusted=Math.abs(layout.top-target)>1;
    if (adjusted) this.element.scrollTop=target;
    if (adjusted || resized) this.armLayoutGuard();
   }
  }
  this.previous={...layout,top:this.element.scrollTop};
 }

 scrolled() {
  const layout=this.measure();
  if (!layout.viewport) return this.following;
  const bottom=Math.max(0,layout.height-layout.viewport);
  if (this.moved(layout,bottom,true)) this.following=false;
  if (this.following) {
   if (this.inputFrame===0 && this.layoutFrame!==0) {
    const target=this.target(bottom);
    if (Math.abs(layout.top-target)>1) this.element.scrollTop=target;
    this.previous={...layout,top:this.element.scrollTop};
   }
  } else {
   if (Math.abs(bottom-layout.top)<=1) {
    this.preferQuestions=false;
    this.following=true;
   } else if (Math.abs(this.target(bottom)-layout.top)<=1) this.following=true;
   this.previous=layout;
  }
  return this.following;
 }
}
