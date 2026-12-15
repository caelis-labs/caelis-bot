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

export function workerActivityTime(at:number,locale:string,now=new Date()){
 const date=new Date(at);
 if(!Number.isFinite(date.getTime()))return;
 const clock={hour:'2-digit',minute:'2-digit',hourCycle:'h23'} as const;
 const time=new Intl.DateTimeFormat(locale,clock).format(date);
 const calendar=new Intl.DateTimeFormat(locale,{year:'numeric',month:'short',day:'numeric'}).format(date);
 // Keep the numeric GMT offset after the clock, including in Chinese WebKit.
 const full=calendar+' '+new Intl.DateTimeFormat('en',{...clock,second:'2-digit',timeZoneName:'shortOffset'}).format(date);
 if(date.toDateString()===now.toDateString())return {short:time,full};
 // Calendar days can span 23 or 25 hours. Yesterday also takes precedence on Jan 1.
 const yesterday=new Date(now);
 yesterday.setDate(now.getDate()-1);
 if(date.toDateString()===yesterday.toDateString()){
  const day=new Intl.RelativeTimeFormat(locale,{numeric:'auto'}).format(-1,'day');
  return {short:day[0].toUpperCase()+day.slice(1)+' '+time,full};
 }
 if(date.getFullYear()!==now.getFullYear()){
  return {short:[date.getFullYear(),date.getMonth()+1,date.getDate()].join('/'),full};
 }
 const day=new Intl.DateTimeFormat(locale,{month:'short',day:'numeric'}).format(date);
 return {short:day+' '+time,full};
}
