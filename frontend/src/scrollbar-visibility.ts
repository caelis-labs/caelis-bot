export const SCROLLBAR_IDLE_MS=1000;
const EDGE_APPROACH_PX=10;
const USER_INPUT_WINDOW_MS=300;
const SCROLL_KEYS=new Set(['ArrowUp','ArrowDown','PageUp','PageDown','Home','End',' ']);

export type ScrollbarViewport=Pick<HTMLElement,
 'offsetWidth'|'clientWidth'|'scrollHeight'|'clientHeight'|'scrollTop'|
 'getBoundingClientRect'|'toggleAttribute'|'addEventListener'|'removeEventListener'
>&{ownerDocument?:Document|null};

export type AutoHideScrollbarOptions={
 idleDelayMs?:number;
 isProgrammatic?:()=>boolean;
};

export type AutoHideScrollbarHandle={
 sync:()=>void;
 suppress:(ms?:number)=>void;
 dispose:()=>void;
};

function isRTL(element:ScrollbarViewport):boolean{
 if(typeof getComputedStyle!=='function'||typeof Element!=='function'||!(element instanceof Element))return false;
 try{return getComputedStyle(element).direction==='rtl';}catch{return false;}
}

function pointInEdgeZone(
 element:ScrollbarViewport,
 clientX:number,
 clientY:number,
 extraPx:number,
):boolean{
 const gutter=element.offsetWidth-element.clientWidth;
 if(gutter<=0)return false;
 const rect=element.getBoundingClientRect();
 if(clientY<rect.top||clientY>rect.bottom)return false;
 const reach=gutter+extraPx;
 if(isRTL(element))return clientX>=rect.left-2&&clientX<=rect.left+reach;
 return clientX>=rect.right-reach&&clientX<=rect.right+2;
}

export function attachAutoHideScrollbar(
 element:ScrollbarViewport,
 options:AutoHideScrollbarOptions={},
):AutoHideScrollbarHandle{
 const idleDelayMs=options.idleDelayMs??SCROLLBAR_IDLE_MS;
 const doc=element.ownerDocument??(typeof document!=='undefined'?document:undefined);
 const win=doc?.defaultView??(typeof window!=='undefined'?window:undefined);
 const controller=new AbortController();
 const {signal}=controller;

 let autohide=false;
 let inEdge=false;
 let dragging=false;
 let hideTimer:ReturnType<typeof setTimeout>|undefined;
 let recentInputUntil=0;
 let suppressUntil=0;
 let lastScrollTop=element.scrollTop;

 const scrollable=()=>element.scrollHeight-element.clientHeight>1;
 const clearHideTimer=()=>{
  if(hideTimer!==undefined){clearTimeout(hideTimer);hideTimer=undefined;}
 };
 const setState=(active:boolean,edge:boolean)=>{
  element.toggleAttribute('data-scrollbar-active',active);
  element.toggleAttribute('data-scrollbar-edge',edge);
 };
 const hideNow=()=>{
  clearHideTimer();
  inEdge=false;
  dragging=false;
  setState(false,false);
 };
 const scheduleHide=()=>{
  clearHideTimer();
  if(!autohide||inEdge||dragging)return;
  hideTimer=setTimeout(()=>{
   hideTimer=undefined;
   if(!inEdge&&!dragging)setState(false,false);
  },idleDelayMs);
 };
 const reveal=(edge=inEdge)=>{
  if(!autohide||!scrollable()){
   hideNow();
   return;
  }
  setState(true,edge);
  if(edge||dragging)clearHideTimer();
  else scheduleHide();
 };
 const sync=()=>{
  const nextAutohide=element.offsetWidth-element.clientWidth>0;
  if(nextAutohide!==autohide){
   autohide=nextAutohide;
   element.toggleAttribute('data-scrollbar-autohide',autohide);
   if(!autohide)hideNow();
  }
  if(autohide&&!scrollable())hideNow();
 };
 const suppress=(ms=120)=>{
  suppressUntil=Math.max(suppressUntil,Date.now()+ms);
  lastScrollTop=element.scrollTop;
 };

 const noteUserInput=(event:Event)=>{
  if(!autohide||!scrollable())return;
  if(event.type==='wheel'){
   const wheel=event as WheelEvent;
   if(wheel.ctrlKey||(wheel.deltaY===0&&wheel.deltaX===0))return;
  }
  if(event.type==='keydown'&&!SCROLL_KEYS.has((event as KeyboardEvent).key))return;
  recentInputUntil=Date.now()+USER_INPUT_WINDOW_MS;
  reveal(inEdge);
 };

 const onScroll=()=>{
  const moved=Math.abs(element.scrollTop-lastScrollTop)>0.5;
  lastScrollTop=element.scrollTop;
  sync();
  if(!autohide||!scrollable())return;
  const now=Date.now();
  const userDriven=inEdge||dragging||now<=recentInputUntil;
  if(!userDriven&&(now<=suppressUntil||options.isProgrammatic?.()))return;
  if(!moved&&!userDriven)return;
  reveal(inEdge);
 };

 const onPointerMove=(event:Event)=>{
  if(!autohide||!scrollable())return;
  const pointer=event as PointerEvent;
  if(pointer.pointerType==='touch')return;
  const nearEdge=pointInEdgeZone(element,pointer.clientX,pointer.clientY,EDGE_APPROACH_PX);
  if(nearEdge){
   inEdge=true;
   reveal(true);
  }else if(inEdge&&!dragging&&(pointer.buttons&1)===0){
   inEdge=false;
   setState(true,false);
   scheduleHide();
  }
 };

 const onPointerLeave=(event:Event)=>{
  if(!autohide)return;
  const pointer=event as PointerEvent;
  if(pointer.pointerType==='touch')return;
  // Moving from content into the native scrollbar gutter fires pointerleave
  // with coordinates inside the gutter band; keep the thumb visible so it can
  // be hovered and dragged.
  if(scrollable()&&pointInEdgeZone(element,pointer.clientX,pointer.clientY,2)){
   inEdge=true;
   reveal(true);
   return;
  }
  if(!dragging&&(pointer.buttons&1)===0){
   if(inEdge){
    inEdge=false;
    setState(true,false);
    scheduleHide();
   }
  }
 };

 const onPointerDown=(event:Event)=>{
  if(!autohide||!scrollable())return;
  const pointer=event as PointerEvent;
  if(pointer.button!==0)return;
  if(pointInEdgeZone(element,pointer.clientX,pointer.clientY,2)){
   dragging=true;
   inEdge=true;
   reveal(true);
  }
 };

 const onWindowPointerMove=(event:Event)=>{
  if(!autohide||(!inEdge&&!dragging))return;
  const pointer=event as PointerEvent;
  if(pointer.pointerType==='touch')return;
  if((pointer.buttons&1)!==0){
   if(inEdge)dragging=true;
   return;
  }
  dragging=false;
  if(!scrollable()||!pointInEdgeZone(element,pointer.clientX,pointer.clientY,EDGE_APPROACH_PX)){
   inEdge=false;
   setState(true,false);
   scheduleHide();
  }
 };

 const onWindowPointerUp=(event:Event)=>{
  if(!autohide||(!inEdge&&!dragging))return;
  dragging=false;
  const pointer=event as PointerEvent;
  if(scrollable()&&typeof pointer.clientX==='number'&&typeof pointer.clientY==='number'&&
   pointInEdgeZone(element,pointer.clientX,pointer.clientY,EDGE_APPROACH_PX)){
   inEdge=true;
   reveal(true);
   return;
  }
  inEdge=false;
  setState(true,false);
  scheduleHide();
 };

 const onWindowLeave=()=>{
  if(!autohide||(!inEdge&&!dragging))return;
  inEdge=false;
  dragging=false;
  setState(true,false);
  scheduleHide();
 };

 element.addEventListener('wheel',noteUserInput,{passive:true,signal});
 element.addEventListener('touchmove',noteUserInput,{passive:true,signal});
 element.addEventListener('keydown',noteUserInput,{passive:true,signal});
 element.addEventListener('scroll',onScroll,{passive:true,signal});
 element.addEventListener('pointermove',onPointerMove,{passive:true,signal});
 element.addEventListener('pointerleave',onPointerLeave,{passive:true,signal});
 element.addEventListener('pointerdown',onPointerDown,{passive:true,signal});
 win?.addEventListener('pointermove',onWindowPointerMove,{passive:true,signal});
 win?.addEventListener('pointerup',onWindowPointerUp,{passive:true,signal});
 win?.addEventListener('pointercancel',onWindowPointerUp,{passive:true,signal});
 win?.addEventListener('mouseup',onWindowPointerUp,{passive:true,signal});
 win?.addEventListener('blur',onWindowLeave,{signal});
 doc?.documentElement?.addEventListener('mouseleave',onWindowLeave,{signal});

 let observer:ResizeObserver|undefined;
 if(typeof ResizeObserver==='function'&&typeof Element==='function'&&element instanceof Element){
  observer=new ResizeObserver(sync);
  observer.observe(element);
 }

 sync();

 return {
  sync,
  suppress,
  dispose:()=>{
   controller.abort();
   observer?.disconnect();
   clearHideTimer();
   element.toggleAttribute('data-scrollbar-autohide',false);
   element.toggleAttribute('data-scrollbar-active',false);
   element.toggleAttribute('data-scrollbar-edge',false);
  },
 };
}
