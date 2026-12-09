import {useEffect,useLayoutEffect,useRef,useState} from 'react';
import {ArrowLeftIcon} from '@phosphor-icons/react/dist/csr/ArrowLeft';
import {CaretRightIcon} from '@phosphor-icons/react/dist/csr/CaretRight';
import {WorkerTerminalButton} from './WorkerTerminalButton';
import type {Task} from './backend/contract';
import {backend,desktop} from './desktop';
import {useI18n} from './i18n';
import {WorkerChat} from './WorkerChat';
import {useAutoHideScrollbar} from './use-auto-hide-scrollbar';
import {knownWorkerTaskStatusKey,type useWorkerOutput} from './WorkerOutput';
import {WorkerSpinner} from './WorkerTools';
import {displayedWorkerTask} from './worker-title';

const recentTaskWindow=24*60*60*1000;
// The original pet dock showed eight cards. Only completed work uses this budget.
const taskListTarget=8;
const isActive=(task:Task)=>{
 const state=knownWorkerTaskStatusKey(task.status);
 return state==='native.taskRunning'||state==='chat.statusSending'||task.canPromptWhileActive&&state==='native.taskApproval';
};

export function WorkerPane({taskID,list,select,showList,visible,native,canEdit,output}:{
 taskID:string;list:boolean;select:(id:string)=>void;showList:()=>void;visible:boolean;native:boolean;canEdit:boolean;output:ReturnType<typeof useWorkerOutput>;
}){
 const {t}=useI18n();
 const [tasks,setTasks]=useState<Task[]>(),[failed,setFailed]=useState(false);
 const [now,setNow]=useState(Date.now);
 const [retry,setRetry]=useState(0),[terminalTask,setTerminalTask]=useState('');
 const [terminalError,setTerminalError]=useState('');
 const heading=useRef<HTMLHeadingElement>(null),back=useRef<HTMLButtonElement>(null),listScroll=useRef<HTMLDivElement>(null);
 const thumb=useRef<HTMLDivElement>(null);
 useAutoHideScrollbar(listScroll,{thumb,enabled:visible&&list});
 const focus=useRef<'detail'|'list'>(undefined);
 useLayoutEffect(()=>{
  if(!visible||focus.current!==(list?'list':'detail'))return;
  (list?heading.current:back.current)?.focus({preventScroll:true});
  focus.current=undefined;
 },[list,visible,taskID]);
 const reading=visible&&!list;
 const listed=tasks?.find(task=>task.id===taskID);
 const observed=output.observation?.task;
 const current=displayedWorkerTask(observed,listed);
 const remote=!!current?.machine;
 const currentID=current?.id;
 const status=current?.status;
 useEffect(()=>{
  if(!visible)return;
  let live=true,timer:number;
  const read=async()=>{
   try{const tasks=await backend<Task[]>('WorkerTasks');if(live){setTasks(tasks);setFailed(false);}}
   catch{if(live)setFailed(true);}
   if(live&&list){
    setNow(Date.now());
    timer=window.setTimeout(()=>void read(),3000);
   }
  };
  timer=window.setTimeout(()=>void read(),0);
  return()=>{live=false;clearTimeout(timer);};
 },[visible,list,retry]);
 useEffect(()=>{
  setTerminalTask('');
  if(!native||!reading||!taskID||currentID!==taskID||remote||output.observationFailed)return;
  let live=true;
  void desktop<boolean>('WorkerTerminalAvailable',taskID).then(capable=>{if(live&&capable)setTerminalTask(taskID);}).catch(()=>{});
  return()=>{live=false;};
 },[native,taskID,currentID,reading,remote,status,output.observationFailed]);
 // WorkerTasks already orders by recorded activity, with a stable tie-break.
 const eligible=(list?tasks:undefined)?.filter(task=>!task.awaitingInput||task.canPromptWhileActive)??[];
 // A live turn can be running while its input receipt is still unresolved.
 const running=eligible.filter(isActive);
 const recent=eligible.filter(task=>{
  if(task.status!=='completed'||task.outcome==='unknown'||task.outcome==='unconfirmed')return false;
  const at=Date.parse(task.lastActivityAt??task.createdAt??'');
  return at>=now-recentTaskWindow&&at<=now;
 }).slice(0,Math.max(0,taskListTarget-running.length));
 const visibleTasks=[...running,...recent];
 const row=(task:Task)=>{
  const title=task.title||t('chat.taskTitle');
  const machine=task.machine?task.machineName||t('chat.splitRemote'):'';
  const state=knownWorkerTaskStatusKey(task.status)??'native.taskFinished';
  return <button type="button" className="desktop-worker-row" key={task.id} aria-current={task.id===taskID?'true':undefined} onClick={()=>{focus.current='detail';select(task.id);}}>
   <span className="desktop-worker-row-title">
    <strong title={title}>{title}</strong>
    {machine&&<span className="source-badge desktop-worker-machine" title={machine}>{machine}</span>}
   </span>
   <span className="desktop-worker-row-end">
    <span className="desktop-worker-row-state">
     {state==='native.taskRunning'||state==='chat.statusSending'?<WorkerSpinner label={t(state)}/>:t(state)}
    </span>
    <CaretRightIcon size={15} aria-hidden="true"/>
   </span>
  </button>;
 };
 return <>
  <div className="desktop-worker-list" hidden={!list}>
   <h2 ref={heading} tabIndex={-1} className="desktop-worker-list-heading">{t('chat.splitTasks')}</h2>
   <div className="desktop-worker-list-scroll" ref={listScroll}>
    {visibleTasks.map(row)}
    {failed?<p role="status">{t('chat.taskUpdateUnavailable')} <button type="button" className="text-action" onClick={()=>setRetry(value=>value+1)}>{t('chat.taskRetryRead')}</button></p>:
     !visibleTasks.length&&<p role="status">{t(tasks?'chat.splitEmpty':'common.loading')}</p>}
   </div>
   <div className="conversation-scroll-thumb" ref={thumb} hidden aria-hidden="true"/>
  </div>
  <div className="desktop-worker-detail" hidden={list}>
   <WorkerChat id={taskID} task={current} active={reading} output={output} canEdit={canEdit}
    leading={<button ref={back} className="chat-settings" type="button" aria-label={t('chat.splitTaskList')} title={t('chat.splitTaskList')} onClick={()=>{focus.current='list';showList();}}><ArrowLeftIcon size={18} aria-hidden="true"/></button>}
    trailing={reading&&native&&!remote&&terminalTask===taskID&&!!taskID&&
     <WorkerTerminalButton key={taskID} taskID={taskID} onError={failed=>setTerminalError(failed?taskID:'')}/>}/>
   {terminalError===taskID&&!!terminalError&&<p role="status" className="worker-chat-notice">{t('chat.taskUnavailable')}</p>}
  </div>
 </>;
}
