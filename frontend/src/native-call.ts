// Deadlines bound host work, not the time a person spends in a native sheet.
// An unknown result never retries the original operation.
export async function nativeCall<T>(service:string,method:string,invoke:()=>Promise<T>,args:unknown[]=[]):Promise<T> {
 const captureSave=method==='ExportWindowsCapture'&&typeof args[0]==='object'&&args[0]!==null&&'action' in args[0]&&args[0].action==='save';
 // Only native dialog paths wait for a person. Capture send/copy/pin retain
 // their effect deadline and must never be replayed after an unknown result.
 if(service==='desktop'&&(['PickFiles','PickRuntimeCLI','ImportContent','ExportDiagnostics','SaveArtifactAs','SaveLocalChatFileAs','SaveChatImageAs','SaveScreenImageAs'].includes(method)||captureSave)||service==='backend'&&method==='ApplySetup')return invoke();
 // Capture reads and the native fenced, idempotent Ready claim must recover
 // before the hidden presentation expires. Other effects retain their deadline.
 const capturePreparation=service==='desktop'&&['WindowsCaptureDocument','WindowsCaptureReady'].includes(method);
 const reading=/Snapshot$|Preferences$|Status$/.test(method)||['PetSnapshotUpdate','Draft','DraftFiles','DraftImage','DraftImagePreview','HistoryVisible'].includes(method);
 let timer:ReturnType<typeof setTimeout>|undefined;
 try {
  return await Promise.race([
   invoke(),
   new Promise<T>((_,reject)=>{timer=setTimeout(()=>reject(new Error('The operation has not been confirmed yet. Its original request is retained.')),capturePreparation?3000:reading?5000:40000);}),
  ]);
 }finally{if(timer!==undefined)clearTimeout(timer);}
}
