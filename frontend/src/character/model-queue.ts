// A fetch can be aborted, but GLTFLoader.parseAsync cannot. Keep the slot
// until parsing (including disposal on abort) finishes. Only the newest
// selection may wait for that slot.
export function modelQueue<T>() {
 let active:AbortController|undefined;
 let pending:{start:()=>void,cancel:()=>void}|undefined;
 function release(){active=undefined;pending?.start();}
 function cancel(){
  pending?.cancel();
  pending=undefined;
  active?.abort();
 }
 function run(load:(signal:AbortSignal)=>Promise<T>,settle=false):Promise<T>{
  cancel();
  return new Promise<T>((resolve,reject)=>{
   let ready=!settle;
   const start=()=>{
    if(!ready||active)return;
    pending=undefined;
    const controller=active=new AbortController();
    void (async()=>{
     try{resolve(await load(controller.signal));}
     catch(error){reject(error);}
     finally{release();}
    })();
   };
   // Keep the current actor moving through a burst of wardrobe clicks.
   // First mount and recovery do not wait for this quiet period.
   const timer=settle?setTimeout(()=>{ready=true;start();},80):undefined;
   pending={start,cancel(){clearTimeout(timer);reject(new DOMException('Superseded','AbortError'));}};
   start();
  });
 }
 return {run,cancel};
}
