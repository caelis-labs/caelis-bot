import type {Task} from './backend/contract';

export type WorkerTitleTask=Pick<Task,'machine'|'machineName'|'runtime'|'profile'|'execution'|'modelSelector'|'modelName'>;
const runtimeNames=new Map([['caelis','Caelis'],['codex','Codex'],['antigravity','Antigravity']]);

export function workerTitleIdentity(task?:WorkerTitleTask){
 const profile=task?.execution?.profile||task?.profile||'';
 const recordedHarness=/^(codex|caelis|acp:antigravity):[a-f\d]{16}$/.exec(profile)?.[1];
 const runtime=task?.runtime||recordedHarness?.replace(/^acp:/,'')||'';
 const selector=task?.modelSelector?.trim()||task?.execution?.model?.trim()||'';
 const relayAgent=runtime==='caelis'?/^acp:([^:]+):[a-f\d]{16}$/i.exec(selector)?.[1]:undefined;
 return {
  machine:task?.machine?task.machineName?.trim()||'':undefined,
  runtime,
  relay:!!relayAgent,
  model:task?.modelName?.trim()||relayAgent||selector,
 };
}

export function workerTitleDetails(task:WorkerTitleTask|undefined,t:(key:'chat.splitRemote'|'settings.acpViaCaelis')=>string){
 const {machine,runtime,relay,model}=workerTitleIdentity(task);
 return [machine===''?t('chat.splitRemote'):machine,relay?t('settings.acpViaCaelis'):runtimeNames.get(runtime),model].filter(Boolean).join(' · ');
}

export function displayedWorkerTask(observed?:Task,listed?:Task){
 if(!observed||listed?.id!==observed.id)return observed??listed;
 return {...observed,machine:observed.machine||listed.machine,machineName:observed.machineName||listed.machineName,runtime:observed.runtime||listed.runtime};
}
