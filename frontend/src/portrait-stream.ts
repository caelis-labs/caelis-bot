import type {PortraitClip} from './avatar-presentation';
import {portraitClock} from './portrait-player';
import {source} from './portrait-source';
import {frameCache} from './portrait-cache';

type Paint=(image:HTMLCanvasElement,frame:number,elapsed:number)=>void;
type Subscriber={paint:Paint;fallback:()=>void};
const scheduler={request:(cb:FrameRequestCallback)=>requestAnimationFrame(cb),cancel:(id:number)=>cancelAnimationFrame(id)};

function session(key:string,hash:string){
 const groups=new Map<string,{listeners:Set<Subscriber>;clock:ReturnType<typeof portraitClock>}>();
 const canvas=document.createElement('canvas');
 canvas.width=canvas.height=128;
 const context=canvas.getContext('2d',{willReadFrequently:true})!;
 let retire:ReturnType<typeof setTimeout>|undefined;
 let handoff:ReturnType<typeof setTimeout>|undefined;
 let controller:AbortController|undefined,renderer:ReturnType<typeof source>|undefined;
 let pending=0;
 function release(){
  controller?.abort();controller=renderer=undefined;
 }
 async function generate(clip:PortraitClip,frame:number,active:()=>boolean){
  clearTimeout(retire);
  controller??=new AbortController();
  renderer??=source(key,controller.signal);
  pending++;
  try{
   const draw=await renderer;
   if(active())return await draw(clip,frame);
  }finally{
   if(!--pending)retire=setTimeout(release,750);
  }
 }
 function dispose(){
  clearTimeout(handoff);clearTimeout(retire);release();
  for(const group of groups.values()){
   group.clock.dispose();
   for(const listener of group.listeners)listener.fallback();
  }
  groups.clear();
  if(current===api)current=undefined;
 }
 const api={key,hash,dispose,subscribe(clip:PortraitClip,quiet:boolean,subscriber:Subscriber){
  clearTimeout(handoff);
  const id=clip+quiet;
  let group=groups.get(id);
  if(!group){
   const listeners=new Set<Subscriber>();
   const active=()=>groups.get(id)?.listeners===listeners;
   const cache=frameCache([key,hash,clip].join('/'));
   // Only visible clips have a working set. Fetch at most one pose per RAF
   // and at most four poses ahead of presentation, never the next clip.
   const frames:ImageData[]=[];
   let busy=false,next=quiet?60:0,shown=-1,start=0;
   async function fill(frame:number){
    busy=true;
    try{
     let image=await cache.read(frame);
     if(!active())return;
     if(!image){
      image=await generate(clip,frame,active);
      if(!active()||!image)return;
      void cache.write(frame,image);
     }
     frames[frame]=image;next++;
    }catch{if(active())dispose();}
    finally{busy=false;}
   }
   const clock=portraitClock(elapsed=>{
    if(!busy&&next<=(quiet?60:Math.min(119,shown+4)))void fill(next);
    if(shown<0)start=elapsed;
    const time=elapsed-start;
    const frame=quiet?60:Math.min(Math.floor(time*20)%120,next-1);
    if(!frames[frame]||(!quiet&&frame===shown))return;
    shown=frame;
    context.putImageData(frames[frame],0,0);
    for(const listener of listeners)listener.paint(canvas,frame,time);
   },scheduler,quiet?20:Infinity);
   group={listeners,clock};groups.set(id,group);
   void fill(next);
   clock.setRunning(true);
  }
  group.listeners.add(subscriber);
  return ()=>{
   if(!group.listeners.delete(subscriber))return;
   if(groups.get(id)!==group)return;
   if(!group.listeners.size){group.clock.dispose();groups.delete(id);}
   if(!groups.size)handoff=setTimeout(dispose,150);
  };
 }};
 return api;
}
let current:ReturnType<typeof session>|undefined;
export function subscribePortrait(key:string,hash:string,clip:PortraitClip,quiet:boolean,subscriber:Subscriber){
 if(current?.key!==key||current.hash!==hash){current?.dispose();current=session(key,hash);}
 return current.subscribe(clip,quiet,subscriber);
}
