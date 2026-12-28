import type {PortraitClip} from './avatar-presentation';
export type Frame=HTMLCanvasElement|ImageBitmap;
export function release(image:Frame){if('close' in image)image.close();}

export async function source(key:string,signal:AbortSignal){
 if(typeof OffscreenCanvas!=='undefined'&&typeof Worker!=='undefined'){
  try{return await workerSource(key,signal);}catch{signal.throwIfAborted();}
 }
 const module=await import('./character/portrait-renderer');
 signal.throwIfAborted();
 const renderer=await module.openPortrait(key,signal);
 if(signal.aborted){renderer.dispose();signal.throwIfAborted();}
 signal.addEventListener('abort',renderer.dispose,{once:true});
 return async(clip:PortraitClip,frame:number)=>renderer.render(clip,frame);
}

function workerSource(key:string,signal:AbortSignal){
 return new Promise<(clip:PortraitClip,frame:number)=>Promise<Frame>>((resolve,reject)=>{
  const worker=new Worker(new URL('./portrait-worker.ts',import.meta.url),{type:'module'});
  const pending=new Map<number,{resolve:(image:Frame)=>void;reject:()=>void}>();
  let serial=0,closed=false;
  const close=()=>{
   closed=true;clearTimeout(timer);worker.terminate();reject();
   for(const request of pending.values())request.reject();
   pending.clear();
  };
  const timer=setTimeout(close,5000);
  signal.addEventListener('abort',close,{once:true});
  worker.onerror=close;
  worker.onmessage=({data})=>{
   if(data.failed){close();return;}
   if(data.ready){
    clearTimeout(timer);
    resolve((clip,frame)=>new Promise((resolve,reject)=>{
     if(closed){reject();return;}
     const id=++serial;
     pending.set(id,{resolve,reject});worker.postMessage({id,clip,frame});
    }));
    return;
   }
   const request=pending.get(data.id);
   if(request)request.resolve(data.image);else release(data.image);
   pending.delete(data.id);
  };
  worker.postMessage({key});
 });
}
