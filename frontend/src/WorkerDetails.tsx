import {MonitorIcon} from '@phosphor-icons/react/dist/csr/Monitor';
import type {Task} from './backend/contract';
import {workerActivityTime} from './worker-title';
import {useI18n} from './i18n';
import {ModelSourceIcon} from './settings/runtime/ModelSourceIcon';
import {getEffortName} from './settings/runtime/state';

export function activity(task:Task){
 const last=Date.parse(task.lastActivityAt??'');
 return Number.isFinite(last)?last:Date.parse(task.createdAt??'');
}

// Accept display labels, never endpoint-qualified routes, URLs or profile IDs.
function label(value?:string){
 const text=value?.trim();
 return text&&/^[\p{L}\p{N}][\p{L}\p{N} ._+()-]*(?:\/[\p{L}\p{N}._+-]+)*$/u.test(text)?text:undefined;
}

const sources=new Map([
 ['chatgpt','chatgpt'],['openai','codex'],['openai-codex','codex'],['codex','codex'],
 ['caelis','caelis'],['antigravity','antigravity'],
]);

function execution(task:Task){
 const selector=label(task.execution?.model)||label(task.modelSelector);
 const name=label(task.modelName)||selector;
 const prefix=name?.includes('/')?name.split('/')[0]:undefined;
 const route=selector?.includes('/')?selector.split('/')[0]:undefined;
 const runtime=label(task.runtime);
 const provider=label(task.modelProvider)||route||prefix||
  (runtime&&sources.has(runtime)?runtime:label(task.runtimeName)||runtime);
 const source=sources.get(provider?.toLowerCase()??'');
 const redundant=prefix&&(prefix===provider||source&&sources.get(prefix.toLowerCase())===source);
 const model=redundant?name?.slice(prefix.length+1):name;
 return {provider,source,model,effort:label(task.execution?.effort)};
}

export function WorkerDetails({task,title,keyboard}:{task?:Task;title:string;keyboard?:boolean}){
 const {t,locale}=useI18n();
 const heading=<strong>{title||t('chat.taskTitle')}</strong>;
 if(!task)return heading;
 const time=workerActivityTime(activity(task),locale);
 const machine=task.machine?task.machineName?.trim()||t('chat.splitRemote'):t('chat.taskLocalMachine');
 const {provider,source,model,effort}=execution(task);
 const level=effort&&getEffortName(effort,t);
 return <>
  {heading}
  <div className="worker-metadata">
   {(provider||model||level)&&<div className="worker-execution">
    {provider&&(source?<span role="img" aria-label={t('chat.workerTabProvider',{provider})}><ModelSourceIcon source={source}/></span>:<span>{provider}</span>)}
    {model&&<b aria-label={t('chat.workerTabModel',{model})}>{model}</b>}
    {level&&<small aria-label={t('chat.workerEffort',{effort:level})}>{level}</small>}
   </div>}
   <div className="worker-location">
    <MonitorIcon size={14} aria-hidden="true"/>
    <span>{machine}</span>
    {time&&<time aria-label={time.full}>· {time.short}
     <span className="worker-full-time" data-keyboard={keyboard||undefined}>{time.full}</span>
    </time>}
   </div>
  </div>
 </>;
}
