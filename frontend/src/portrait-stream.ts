import type {PortraitClip} from './avatar-presentation';
import {portraitClock} from './portrait-player';
import {source,release,type Frame} from "./portrait-source";
type Paint=(image:Frame,frame:number,elapsed:number)=>void;
type Subscriber={paint:Paint;fallback:()=>void};
type Renderer=Awaited<ReturnType<typeof source>>;
const scheduler={request:(cb:FrameRequestCallback)=>requestAnimationFrame(cb),cancel:(id:number)=>cancelAnimationFrame(id)};

function session(key:string){
 const controller=new AbortController();
 const groups=new Map<string,{listeners:Set<Subscriber>;clock:ReturnType<typeof portraitClock>}>();
 const frames=new Map<string,Frame>();
 let retire:ReturnType<typeof setTimeout>|undefined;
 let renderer:Renderer|undefined;
 function dispose(){
  clearTimeout(retire);controller.abort();
  for(const group of groups.values()){
   group.clock.dispose();
   for(const listener of group.listeners)listener.fallback();
  }
  groups.clear();for(const image of frames.values())release(image);frames.clear();renderer=undefined;
  if(current===api)current=undefined;
 }
 const api={key,dispose,subscribe(clip:PortraitClip,quiet:boolean,subscriber:Subscriber){
  clearTimeout(retire);
  const id=clip+quiet;
  let group=groups.get(id);
  if(!group){
   const listeners=new Set<Subscriber>();
   let busy=false;
   const clock=portraitClock(async elapsed=>{
    if(busy)return;
    const frame=quiet?60:Math.floor(elapsed*20)%120;
    const token=clip+frame;
    try{
     let image=frames.get(token);
     if(!image){
      busy=true;
      image=await renderer!(clip,frame);
      busy=false;
      if(!listeners.size||controller.signal.aborted){release(image);return;}
      // One six-second loop at most (120 x 128² RGBA, 7.5 MiB of pixels).
      frames.set(token,image);
      if(frames.size>120){const oldest=frames.keys().next().value!;release(frames.get(oldest)!);frames.delete(oldest);}
     }
     for(const listener of listeners)listener.paint(image,frame,elapsed);
    }catch{dispose();}
   },scheduler,quiet?20:30);
   group={listeners,clock};groups.set(id,group);
   if(renderer)clock.setRunning(true);
  }
  group.listeners.add(subscriber);
  return ()=>{
   group.listeners.delete(subscriber);
   if(!group.listeners.size){group.clock.dispose();groups.delete(id);}
   // The replacement row gets its first intersection after React cleanup.
   // No clock runs during this short handoff.
   if(!groups.size)retire=setTimeout(dispose,250);
  };
 }};
 const {signal}=controller;
 void source(key,signal).then(value=>{
  if(signal.aborted)return;
  renderer=value;
  for(const group of groups.values())group.clock.setRunning(true);
 }).catch(dispose);
 return api;
}
let current:ReturnType<typeof session>|undefined;
export function subscribePortrait(key:string,clip:PortraitClip,quiet:boolean,subscriber:Subscriber){
 if(current?.key!==key){current?.dispose();current=session(key);}
 return current.subscribe(clip,quiet,subscriber);
}
