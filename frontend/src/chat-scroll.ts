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

 private target(bottom: number) {
  return Math.min(bottom,(this.preferQuestions?this.questionStart?.():undefined)??bottom);
 }

 watchInput() {
  const controller=new AbortController();
  const options={capture:true,passive:true,signal:controller.signal};
  const note=(event:Event)=>{
   if(event.type==='wheel'&&((event as WheelEvent).ctrlKey||(event as WheelEvent).deltaY===0))return;
   if(event.type==='keydown'&&!['ArrowUp','ArrowDown','PageUp','PageDown','Home','End',' ','Tab'].includes((event as KeyboardEvent).key))return;
   // Input and the resulting native scroll can straddle a rendering update.
   cancelAnimationFrame(this.inputFrame);
   this.inputFrame=requestAnimationFrame(()=>{
    this.inputFrame=requestAnimationFrame(()=>{this.inputFrame=0;});
   });
  };
  for(const type of ['wheel','touchmove','pointerdown','keydown'])this.element.addEventListener?.(type,note,options);
  return ()=>{controller.abort();cancelAnimationFrame(this.inputFrame);this.inputFrame=0;};
 }

 private measure():Layout {
  return {top:this.element.scrollTop,height:this.element.scrollHeight,viewport:this.element.clientHeight};
 }

 private moved(layout:Layout,bottom:number) {
  const old=this.previous;
  return !!old && (this.inputFrame!==0 || (layout.height===old.height&&layout.viewport===old.viewport)) &&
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
  if (this.following) {
   if (this.moved(layout,bottom)) this.following=false;
   else {
    const target=this.target(bottom);
    if (Math.abs(layout.top-target)>1) this.element.scrollTop=target;
   }
  }
  this.previous={...layout,top:this.element.scrollTop};
 }

 scrolled() {
  const layout=this.measure();
  if (!layout.viewport) return this.following;
  const bottom=Math.max(0,layout.height-layout.viewport);
  if (this.moved(layout,bottom)) this.following=false;
  if (!this.following) {
   if (Math.abs(bottom-layout.top)<=1) {
    this.preferQuestions=false;
    this.following=true;
   } else if (Math.abs(this.target(bottom)-layout.top)<=1) this.following=true;
   this.previous=layout;
  }
  return this.following;
 }
}
