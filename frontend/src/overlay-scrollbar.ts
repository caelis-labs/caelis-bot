import {SCROLLBAR_IDLE_MS,type AutoHideScrollbarHandle} from './scrollbar-visibility.ts';

const edgeWidth=12;
const trackInset=2;
const minThumbHeight=24;
const scrollKeys=new Set(['ArrowUp','ArrowDown','PageUp','PageDown','Home','End',' ']);

export function overlayScrollbarGeometry(height:number,scrollHeight:number,scrollTop:number){
 const range=Math.max(0,scrollHeight-height);
 const track=Math.max(0,height-2*trackInset);
 if(range<=1||track<=minThumbHeight)return;
 const size=Math.max(minThumbHeight,track*height/scrollHeight);
 const travel=track-size;
 const offset=travel*Math.min(1,Math.max(0,scrollTop/range));
 return {size,offset,scrollPerPixel:range/travel};
}

export function attachOverlayScrollbar(
 viewport:HTMLElement,
 thumb:HTMLDivElement,
 isProgrammatic:()=>boolean,
 onUserScroll:()=>void,
):AutoHideScrollbarHandle{
 const controller=new AbortController();
 const {signal}=controller;
 let timer:ReturnType<typeof setTimeout>|undefined;
 let drag:{pointer:number;y:number;top:number;scrollPerPixel:number}|undefined;
 let suppressedUntil=0;

 const geometry=()=>overlayScrollbarGeometry(viewport.clientHeight,viewport.scrollHeight,viewport.scrollTop);
 const hide=()=>thumb.removeAttribute('data-visible');
 const clearDrag=()=>{
  const pointer=drag?.pointer;
  drag=undefined;
  thumb.removeAttribute('data-dragging');
  if(pointer!==undefined&&thumb.hasPointerCapture(pointer))thumb.releasePointerCapture(pointer);
 };
 const reveal=()=>{
  if(thumb.hidden)return;
  thumb.setAttribute('data-visible','');
  clearTimeout(timer);
  if(!drag)timer=setTimeout(hide,SCROLLBAR_IDLE_MS);
 };
 const sync=()=>{
  const bounds=geometry();
  thumb.hidden=!bounds;
  if(!bounds){clearDrag();hide();return;}
  thumb.style.top=viewport.offsetTop+trackInset+'px';
  thumb.style.height=bounds.size+'px';
  thumb.style.transform='translateY('+bounds.offset+'px)';
 };
 const scrollTo=(top:number)=>{
  const before=viewport.scrollTop;
  viewport.scrollTop=top;
  if(viewport.scrollTop!==before)onUserScroll();
  sync();
  reveal();
 };
 const finishDrag=(event:PointerEvent)=>{
  if(event.pointerId!==drag?.pointer)return;
  clearDrag();
  reveal();
 };

 viewport.addEventListener('scroll',()=>{
  sync();
  if(drag||Date.now()>suppressedUntil&&!isProgrammatic())reveal();
 },{passive:true,signal});
 viewport.addEventListener('wheel',event=>{
  if(!event.ctrlKey&&event.deltaY)reveal();
 },{passive:true,signal});
 viewport.addEventListener('touchmove',reveal,{passive:true,signal});
 viewport.addEventListener('keydown',event=>{
  if(scrollKeys.has(event.key)&&!(event.target instanceof Element&&event.target.closest('input,textarea,select,[contenteditable]')))reveal();
 },{passive:true,signal});
 viewport.addEventListener('pointermove',event=>{
  if(event.pointerType==='touch'||event.buttons)return;
  const bounds=viewport.getBoundingClientRect();
  const distance=getComputedStyle(viewport).direction==='rtl'?event.clientX-bounds.left:bounds.right-event.clientX;
  if(distance>=0&&distance<=edgeWidth)reveal();
 },{passive:true,signal});

 thumb.addEventListener('pointerdown',event=>{
  const bounds=geometry();
  if(event.button!==0||drag||!bounds)return;
  event.preventDefault();
  thumb.setPointerCapture(event.pointerId);
  drag={pointer:event.pointerId,y:event.clientY,top:viewport.scrollTop,scrollPerPixel:bounds.scrollPerPixel};
  thumb.setAttribute('data-dragging','');
  reveal();
 },{signal});
 thumb.addEventListener('pointermove',event=>{
  if(event.pointerId===drag?.pointer){
   scrollTo(drag.top+(event.clientY-drag.y)*drag.scrollPerPixel);
  }else if(!drag&&event.pointerType!=='touch'){
   reveal();
  }
 },{signal});
 for(const event of ['pointerup','pointercancel','lostpointercapture'] as const){
  thumb.addEventListener(event,finishDrag,{signal});
 }
 thumb.addEventListener('wheel',event=>{
  if(event.ctrlKey||!event.deltaY)return;
  event.preventDefault();
  const unit=event.deltaMode===1?16:event.deltaMode===2?viewport.clientHeight:1;
  scrollTo(viewport.scrollTop+event.deltaY*unit);
 },{signal});

 const observer=new ResizeObserver(sync);
 observer.observe(viewport);
 const listObserver=new MutationObserver(sync);
 listObserver.observe(viewport,{childList:true});
 sync();

 return {
  sync,
  suppress:(ms=120)=>{suppressedUntil=Math.max(suppressedUntil,Date.now()+ms);},
  dispose:()=>{
   controller.abort();
   observer.disconnect();
   listObserver.disconnect();
   clearTimeout(timer);
   clearDrag();
   thumb.hidden=true;
   hide();
  },
 };
}
