import {useLayoutEffect,useRef,useState,type MouseEvent,type PointerEvent} from 'react';
import type {WorkerTab} from './worker-tabs';

type Press={pointer:number;x:number;y:number;from:number;width:number;to?:number};
type Preview={from:number;to:number;offset:number};

// All tab slots have equal width. Preview with transforms so capture, focus
// and the Web route stay on their original owners until release.
export function useWorkerTabDrag(tabs:WorkerTab[],visible:boolean,move:(id:number,to:number)=>void){
 const press=useRef<Press>(undefined);
 const suppressClick=useRef(false);
 const [preview,setPreview]=useState<Preview>();
 useLayoutEffect(()=>{
  const cancel=()=>{press.current=undefined;setPreview(undefined);};
  const escape=(event:KeyboardEvent)=>{
   if(event.key!=='Escape'||!press.current)return;
   event.preventDefault();event.stopImmediatePropagation();
   suppressClick.current=true;
   cancel();
  };
  cancel();
  if(!visible)return;
  window.addEventListener('keydown',escape,true);
  window.addEventListener('blur',cancel);
  return()=>{
   window.removeEventListener('keydown',escape,true);
   window.removeEventListener('blur',cancel);
  };
 },[tabs,visible]);
 const update=(event:PointerEvent)=>{
  const start=press.current;
  if(!start||start.pointer!==event.pointerId)return;
  const dx=event.clientX-start.x;
  if(start.to===undefined&&Math.hypot(dx,event.clientY-start.y)<5)return;
  suppressClick.current=true;
  const {from,width}=start;
  const offset=Math.max(-from*width,Math.min(dx,(tabs.length-1-from)*width));
  const to=from+Math.round(offset/width);
  start.to=to;
  setPreview({from,to,offset});
 };
 const finish=(event:PointerEvent)=>{
  const start=press.current;
  if(!start||start.pointer!==event.pointerId)return;
  if(event.type==='pointerup')update(event);
  press.current=undefined;
  setPreview(undefined);
  if(event.type==='pointerup'&&start.to!==undefined&&start.to!==start.from)move(tabs[start.from].id,start.to);
 };
 const transform=(index:number)=>{
  if(!preview)return;
  const {from,to,offset}=preview;
  if(index===from)return 'translateX('+offset+'px)';
  if(index>from&&index<=to)return 'translateX(-100%)';
  if(index<from&&index>=to)return 'translateX(100%)';
 };
 return {
  dragging:!!preview,
  slot:(index:number)=>({
   'data-dragging':preview?.from===index||undefined,
   style:{transform:transform(index)},
  }),
  button:(index:number)=>({
   onPointerDown:(event:PointerEvent<HTMLButtonElement>)=>{
    if(event.button!==0||event.ctrlKey||!event.isPrimary)return;
    event.preventDefault();event.stopPropagation();
    event.currentTarget.setPointerCapture(event.pointerId);
    const width=event.currentTarget.parentElement!.getBoundingClientRect().width;
    press.current={pointer:event.pointerId,x:event.clientX,y:event.clientY,from:index,width};
   },
   onPointerMove:update,onPointerUp:finish,onPointerCancel:finish,onLostPointerCapture:finish,
  }),
  strip:{
   onPointerDownCapture:()=>{suppressClick.current=false;},
   onClickCapture:(event:MouseEvent)=>{
    if(event.detail&&suppressClick.current){event.preventDefault();event.stopPropagation();}
   },
  },
 };
}
