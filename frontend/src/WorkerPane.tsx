import {useEffect,useLayoutEffect,useRef,useState} from 'react';
import {ArrowLeftIcon} from '@phosphor-icons/react/dist/csr/ArrowLeft';
import {CaretRightIcon} from '@phosphor-icons/react/dist/csr/CaretRight';
import {TerminalWindowIcon} from '@phosphor-icons/react/dist/csr/TerminalWindow';
import type {Task,TaskConversation,WorkerTaskObservation} from './backend/contract';
import {backend,desktop} from './desktop';
import {useI18n} from './i18n';
import {WorkerChat} from './WorkerChat';
import {knownWorkerTaskStatusKey,useWorkerOutput} from './WorkerOutput';
import {WorkerSpinner} from './WorkerTools';
import {displayedWorkerTask} from './worker-title';
import {workerTerminal} from './worker-output-read';

const recentTaskWindow=24*60*60*1000;
const isFinished=(task:Task)=>workerTerminal.has(task.status)&&!task.awaitingInput;

const readHistory=(id:string)=>backend<TaskConversation>('WorkerTaskConversation',id);
const readObservation=(id:string)=>backend<WorkerTaskObservation>('WorkerTaskObservation',id);

export function WorkerPane({taskID,list,select,showList,visible,native,canEdit}:{
 taskID:string;list:boolean;select:(id:string)=>void;showList:()=>void;visible:boolean;native:boolean;canEdit:boolean;
}){
 const {t}=useI18n();
 const [tasks,setTasks]=useState<Task[]>(),[failed,setFailed]=useState(false);
 const [history,setHistory]=useState(false),[now,setNow]=useState(Date.now);
 const scroller=useRef<HTMLDivElement>(null);
 const [retry,setRetry]=useState(0),[terminalTask,setTerminalTask]=useState(''),[terminalBusy,setTerminalBusy]=useState('');
 const [terminalError,setTerminalError]=useState('');
 const heading=useRef<HTMLHeadingElement>(null),back=useRef<HTMLButtonElement>(null);
 const focus=useRef<'detail'|'list'>(undefined);
 useLayoutEffect(()=>{
  if(!visible||focus.current!==(list?'list':'detail'))return;
  (list?heading.current:back.current)?.focus({preventScroll:true});
  focus.current=undefined;
 },[list,visible,taskID]);
 const reading=visible&&!list;
 const output=useWorkerOutput(taskID,reading,readHistory,readObservation,undefined,true);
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
 const launchTerminal=async()=>{
  if(terminalBusy||terminalTask!==taskID)return;
  setTerminalBusy(taskID);setTerminalError('');
  try{await desktop('OpenTaskTerminal',taskID);}
  catch{setTerminalError(taskID);}
  finally{setTerminalBusy('');}
 };
 const inProgress=list&&!history?tasks?.filter(task=>!isFinished(task)):undefined;
 const recent=list&&!history?tasks?.filter(task=>{
  const at=Date.parse(task.lastActivityAt??task.createdAt??'');
  return isFinished(task)&&at>=now-recentTaskWindow&&at<=now;
 }):undefined;
 const row=(task:Task)=>{
  const state=task.awaitingInput?'chat.splitTaskAwaitingInput':knownWorkerTaskStatusKey(task.status);
  return <button type="button" className="desktop-worker-row" key={task.id} aria-current={task.id===taskID?'true':undefined} onClick={()=>{focus.current='detail';select(task.id);}}>
   <span className="desktop-worker-row-title">
    <strong>{task.title||t('chat.taskTitle')}</strong>
    {task.machine&&<small>{task.machineName||t('chat.splitRemote')}</small>}
   </span>
   <span className="desktop-worker-row-end">
    {state&&
     <span className="desktop-worker-row-state" data-state={state==='native.taskApproval'?'approval':undefined}>
      {state==='native.taskRunning'?<WorkerSpinner label={t(state)}/>:t(state)}
     </span>}
    <CaretRightIcon size={15} aria-hidden="true"/>
   </span>
  </button>;
 };
 return <>
  <div className="desktop-worker-list" hidden={!list}>
   <div className="desktop-worker-list-header">
    <h2 ref={heading} tabIndex={-1} className="desktop-worker-list-heading">{t(history?'chat.splitTaskHistory':'chat.splitTasks')}</h2>
    <button type="button" className="text-action desktop-worker-history" onClick={()=>{
     setNow(Date.now());
     setHistory(value=>!value);
     if(scroller.current)scroller.current.scrollTop=0;
    }}>{t(history?'chat.splitBackToRecent':'chat.splitViewHistory')}</button>
   </div>
   <div ref={scroller} className="desktop-worker-list-scroll">
    {list&&(history?tasks?.map(row):!!tasks?.length&&<>
     <section aria-labelledby="worker-tasks-active" className="desktop-worker-list-section">
      <h3 id="worker-tasks-active">{t('chat.splitTasksActive')}</h3>
      {inProgress?.length?inProgress.map(row):<p>{t('chat.splitTasksActiveEmpty')}</p>}
     </section>
     <section aria-labelledby="worker-tasks-recent" className="desktop-worker-list-section">
      <h3 id="worker-tasks-recent">{t('chat.splitTasksRecent')}</h3>
      {recent?.length?recent.map(row):<p>{t('chat.splitTasksRecentEmpty')}</p>}
     </section>
    </>)}
    {failed?<p role="status">{t('chat.taskUpdateUnavailable')} <button type="button" className="text-action" onClick={()=>setRetry(value=>value+1)}>{t('chat.taskRetryRead')}</button></p>:
     !tasks?.length&&<p role="status">{t(tasks?'chat.splitEmpty':'common.loading')}</p>}
   </div>
  </div>
  <div className="desktop-worker-detail" hidden={list}>
   <WorkerChat id={taskID} task={current} active={reading} output={output} canEdit={canEdit}
    leading={<button ref={back} className="chat-settings" type="button" aria-label={t('chat.splitTaskList')} title={t('chat.splitTaskList')} onClick={()=>{focus.current='list';showList();}}><ArrowLeftIcon size={18} aria-hidden="true"/></button>}
    trailing={native&&!remote&&terminalTask===taskID&&!!taskID&&<button type="button" className="chat-settings" title={t('native.openTaskInTerminal')}
     aria-label={t('native.openTaskInTerminal')} disabled={!!terminalBusy} onClick={()=>void launchTerminal()}><TerminalWindowIcon size={19} aria-hidden="true"/></button>}/>
   {terminalError===taskID&&!!terminalError&&<p role="status" className="worker-chat-notice">{t('chat.taskUnavailable')}</p>}
  </div>
 </>;
}
