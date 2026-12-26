import type {BackendMethod,ExecutionSettings,LocalWorkerSettings,ModelOption,RuntimeSettings,SetupOverview,SetupState,WorkExecutionSettings} from '../../backend/contract';

type Call=<T>(method:BackendMethod,...args:unknown[])=>Promise<T>;
export const runtimeIDs=['caelis','codex','antigravity'] as const;
export type RuntimeID=typeof runtimeIDs[number];
export type RuntimeView={profile:RuntimeSettings;state:SetupState;models:ModelOption[]};
export const encodeModel=(runtime:string,model:string)=>JSON.stringify([runtime,model]);

export function workerPickerValue(runtime:string,value:WorkExecutionSettings):WorkExecutionSettings {
 if(runtime==='conversation'||!runtime)return {model:'',effort:'',serviceTier:''};
 return {...value,model:value.profile||encodeModel(runtime,value.model)};
}

// Inspection already carries negotiated model parameters. An older adapter may
// omit them; only that case needs the separate catalog fallback.
export function inspectedModels(state:SetupState):ModelOption[]|null {
 if(state.state!=='ready')return [];
 const available=state.models.filter(m=>!m.noAuth);
 return available.every(m=>m.parameters)?available.map(m=>m.parameters!):null;
}

async function inspectConnection(call:Call, id:RuntimeID,force:boolean):Promise<RuntimeView> {
 const state=await call<SetupState>(force?'RefreshSavedSetup':'InspectSavedSetup',id);
 const models=inspectedModels(state)??await call<ModelOption[]>('SetupModels',id);
 return {profile:state.settings,state,models};
}

export async function refreshConnection(call:Call, id:RuntimeID, signal:AbortSignal,force=false,preview?:(view:RuntimeView)=>void):Promise<RuntimeView> {
 const started=performance.now();
 try {
  const result=await inspectConnection(call,id,force);
  if(!result.state.catalogRefreshing)return result;
  signal.throwIfAborted();
  preview?.(result);
  // Join the source flight once. No polling and no second forced refresh.
  const state=await call<SetupState>('InspectSetup',result.profile);
  return {profile:state.settings,state,models:inspectedModels(state)??[]};
 }
 catch(error){
  signal.throwIfAborted();
  // A quick read failure gets one recovery attempt. A slow probe has already
  // spent its budget and can be checked again explicitly.
  if(force||(error instanceof Error&&error.name==='TimeoutError')||performance.now()-started>=40000)throw error;
  return await inspectConnection(call,id,force);
 }
}

type SelectionReads=[PromiseSettledResult<SetupOverview>?,PromiseSettledResult<ExecutionSettings>?,PromiseSettledResult<LocalWorkerSettings>?];
export async function readSelections(call:Call,notify:(values:SelectionReads)=>void) {
 const current:SelectionReads=[];
 const requests=[call<SetupOverview>('SetupOverview'),call<ExecutionSettings>('SavedExecutionSettings'),call<LocalWorkerSettings>('LocalWorkerSelection')] as const;
 await Promise.all(requests.map(async(request,index)=>{
  const result=await Promise.allSettled([request]);
  Object.assign(current,{[index]:result[0]});
  notify([...current]);
 }));
 return current;
}
