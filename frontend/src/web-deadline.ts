// Runtime setup includes local discovery and a handshake behind host admission.
const setupProbeMethods=new Set(['backend.InspectSavedSetup','backend.RefreshSavedSetup','backend.InspectSetup','backend.SetupModels']);
export const webReadDeadline=(key:string)=>setupProbeMethods.has(key)?45000:key==='backend.ModelSourceQuota'?25000:8000;
export async function withinWebDeadline<T>(read:(signal:AbortSignal)=>Promise<T>, timeout:number, caller?:AbortSignal):Promise<T> {
 caller?.throwIfAborted();
 const deadline=new AbortController();
 const timer=setTimeout(()=>deadline.abort(new DOMException('Read deadline exceeded','TimeoutError')),timeout);
 const signal=caller?AbortSignal.any([caller,deadline.signal]):deadline.signal;
 try{const value=await read(signal);signal.throwIfAborted();return value;}
 catch(error){signal.throwIfAborted();throw error;}
 finally{clearTimeout(timer);}
}
