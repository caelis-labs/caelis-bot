import { desktop } from './desktop';
const mounted=new Set<string>();
let pending:{surface:string;token:number;section?:string}|undefined;

function openPending(){
 if(!pending||!mounted.has(pending.surface))return;
 const {surface,section}=pending;
 window.dispatchEvent(new CustomEvent(surface==='chat'?'history-open':'settings-open',{detail:{preservePosition:true,section}}));
}

// Register after the renderer installs its listener. A hidden WebView can
// receive the request before React mounts, so deliver it on mount.
export function surfaceMounted(surface:string){
 mounted.add(surface);
 if(pending?.surface===surface)openPending();
 return()=>{mounted.delete(surface);};
}
if(typeof window!=='undefined')(window as unknown as {prepareSurface:(surface:string,token:number,section?:string)=>void}).prepareSurface=(surface,token,section)=>{
 pending={surface,token,section};
 openPending();
};
export function surfaceReady(surface:string) {
 const request=pending;
 if(!request||request.surface!==surface)return;
 // Hidden WKWebViews suspend animation frames. React effects run after the
 // commit; force layout, then acknowledge on a task without waiting for paint
 // in a window which cannot paint until AppKit presents it.
 window.setTimeout(()=>{
  if(pending!==request)return;
  document.documentElement.getBoundingClientRect();
  pending=undefined;
  void desktop('SurfaceReady',surface,request.token);
 },0);
}
