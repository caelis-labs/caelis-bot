import type {ExecutionSettings,LocalWorkerSettings,ModelOption,RuntimeSettings,SetupOverview,SetupState,WorkExecutionSettings} from '../../backend/contract';

type Call=<T>(method:string,...args:unknown[])=>Promise<T>;
export const runtimeIDs=['caelis','codex','antigravity'] as const;
export type RuntimeID=typeof runtimeIDs[number];
export type RuntimeView={profile:RuntimeSettings;state:SetupState;models:ModelOption[]};
export const encodeModel=(runtime:string,model:string)=>JSON.stringify([runtime,model]);
export const followConversationModel=encodeModel('conversation','');
export const followingWorkerModel:WorkExecutionSettings={model:followConversationModel,effort:'',serviceTier:''};

export function workerPickerValue(runtime:string,value:WorkExecutionSettings):WorkExecutionSettings {
 if(runtime==='conversation'||!runtime)return followingWorkerModel;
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

export async function refreshConnection(call:Call, id:RuntimeID, signal:AbortSignal,force=false):Promise<RuntimeView> {
 const started=performance.now();
 try {return await inspectConnection(call,id,force);}
 catch(error){
  signal.throwIfAborted();
  // A quick read failure gets one recovery attempt. A slow probe has already
  // spent its budget and can be checked again explicitly.
  if((error instanceof Error&&error.name==='TimeoutError')||performance.now()-started>=40000)throw error;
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
