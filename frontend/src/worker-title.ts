import type {Task} from './backend/contract';

export type WorkerTitleTask=Pick<Task,'machine'|'machineName'|'runtime'|'profile'|'execution'|'modelSelector'|'modelName'|'modelProvider'|'runtimeName'|'modelEndpointOverride'>;
const runtimeNames=new Map([['caelis','Caelis'],['codex','Codex'],['antigravity','Antigravity']]);

export function workerTitleIdentity(task?:WorkerTitleTask){
 const profile=task?.execution?.profile||task?.profile||'';
 const recordedHarness=/^(codex|caelis|acp:antigravity):[a-f\d]{16}$/.exec(profile)?.[1];
 const runtime=task?.runtime||recordedHarness?.replace(/^acp:/,'')||'';
 const nativeModel=task?.execution?.model?.trim()||'';
 const provider=runtime==='codex'?task?.modelProvider?.trim():undefined;
 // The native openai ID is shared by subscription, API and endpoint overrides.
 const needsProviderPrefix=provider&&provider!=='openai'&&nativeModel&&!nativeModel.startsWith(`${provider}/`);
 const selector=task?.modelSelector?.trim()||(needsProviderPrefix?`${provider}/${nativeModel}`:nativeModel);
 const relayAgent=runtime==='caelis'?/^acp:([^:]+):[a-f\d]{16}$/i.exec(selector)?.[1]:undefined;
 return {
  machine:task?.machine?task.machineName?.trim()||'':undefined,
  runtimeName:task?.runtimeName?.trim()||runtimeNames.get(runtime),
  endpointOverride:task?.modelEndpointOverride,
  relay:!!relayAgent,
  model:task?.modelName?.trim()||relayAgent||selector,
 };
}

export function workerTitleDetails(task:WorkerTitleTask|undefined,t:(key:'chat.splitRemote'|'chat.modelCustomEndpoint'|'settings.acpViaCaelis')=>string){
 const {machine,runtimeName,relay,model,endpointOverride}=workerTitleIdentity(task);
 return [machine===''?t('chat.splitRemote'):machine,relay?t('settings.acpViaCaelis'):runtimeName,model,endpointOverride&&t('chat.modelCustomEndpoint')].filter(Boolean).join(' · ');
}

export function displayedWorkerTask(observed?:Task,listed?:Task){
 if(!observed||listed?.id!==observed.id)return observed??listed;
 return {...observed,machine:observed.machine||listed.machine,machineName:observed.machineName||listed.machineName,runtime:observed.runtime||listed.runtime};
}
