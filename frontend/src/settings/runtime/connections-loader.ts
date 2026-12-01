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

export async function loadConnections(call:Call, selections:(values:Awaited<ReturnType<typeof readSelections>>)=>void, runtime:(id:RuntimeID,result:RuntimeView|Error)=>void, inspect:boolean|RuntimeID=true) {
 // Publish each saved local selection before inspecting external Runtimes.
 // A slow preference or probe cannot hide another already-confirmed field.
 await readSelections(call,selections);
 if(!inspect)return;
 await Promise.all((typeof inspect==='string'?[inspect]:runtimeIDs).map(async id=>{
  try {
   const profile=await call<RuntimeSettings>('SetupProfile',id);
   const state=await call<SetupState>('InspectSetup',profile);
   const models=inspectedModels(state)??await call<ModelOption[]>('SetupModels',id);
   runtime(id,{profile,state,models});
  }catch(e){runtime(id,e instanceof Error?e:new Error(String(e)));}
 }));

}
type SelectionReads=[PromiseSettledResult<SetupOverview>?,PromiseSettledResult<ExecutionSettings>?,PromiseSettledResult<LocalWorkerSettings>?];
async function readSelections(call:Call,notify:(values:SelectionReads)=>void) {
 const current:SelectionReads=[];
 const requests=[call<SetupOverview>('SetupOverview'),call<ExecutionSettings>('ExecutionSettings'),call<LocalWorkerSettings>('LocalWorkerSelection')] as const;
 await Promise.all(requests.map(async(request,index)=>{
  const result=await Promise.allSettled([request]);
  Object.assign(current,{[index]:result[0]});
  notify([...current]);
 }));
 return current;
}
