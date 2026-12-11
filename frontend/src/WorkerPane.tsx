import {useEffect,useId,useLayoutEffect,useRef,useState} from 'react';
import {createPortal} from 'react-dom';
import {CaretRightIcon} from '@phosphor-icons/react/dist/csr/CaretRight';
import {WorkerTerminalButton} from './WorkerTerminalButton';
import type {Task} from './backend/contract';
import {backendRead,desktop} from './desktop';
import {useI18n} from './i18n';
import {WorkerChat} from './WorkerChat';
import {useAutoHideScrollbar} from './use-auto-hide-scrollbar';
import {knownWorkerTaskStatusKey,workerObservationStatusKey,type useWorkerOutput} from './WorkerOutput';
import {WorkerSpinner} from './WorkerTools';
import {displayedWorkerTask,workerTitleIdentity} from './worker-title';
import {workerReadFailure} from './worker-output-read';
import {WorkerTabStrip} from './WorkerTabStrip';
import type {WorkerTabs} from './worker-tabs';

const recentTaskWindow=24*60*60*1000;
// The original pet dock showed eight cards. Only completed work uses this budget.
const taskListTarget=8;
const isActive=(task:Task)=>{
 const state=knownWorkerTaskStatusKey(task.status);
 return state==='native.taskRunning'||state==='chat.statusSending'||task.canPromptWhileActive&&state==='native.taskApproval';
};

export function useWorkerTasks(visible:boolean,list:boolean){
 const [tasks,setTasks]=useState<Task[]>(),[failed,setFailed]=useState(false);
 const [current,setCurrent]=useState(false);
 const [now,setNow]=useState(Date.now);
 const retryList=useRef<()=>void>(undefined);
 useLayoutEffect(()=>{setCurrent(false);setFailed(false);},[visible,list]);
 useEffect(()=>{
  if(!visible)return;
  const controller=new AbortController();
  let live=true,reading=false,timer:number;
  const failure=workerReadFailure(setFailed);
  const read=async()=>{
   if(!live||reading)return;
   reading=true;clearTimeout(timer);
   try{
    const tasks=await backendRead<Task[]>(controller.signal,'WorkerTasks');
    if(!Array.isArray(tasks))throw new Error('worker_list_unavailable');
    if(live){setTasks(tasks);setCurrent(true);failure.recover();}
   }catch{if(live){setCurrent(false);failure.fail();}}
   finally{reading=false;}
   if(live&&list){
    setNow(Date.now());
    timer=window.setTimeout(()=>void read(),3000);
   }
  };
  const reconnect=()=>{if(list)void read();};
  retryList.current=reconnect;
  timer=window.setTimeout(()=>void read(),0);
  window.addEventListener('conversation-reset',reconnect);
  window.addEventListener('online',reconnect);
  return()=>{
   live=false;controller.abort();retryList.current=undefined;clearTimeout(timer);
   window.removeEventListener('conversation-reset',reconnect);
   window.removeEventListener('online',reconnect);
  };
 },[visible,list]);
 return {tasks,currentTasks:visible&&list&&current?tasks:undefined,failed,now,retry:()=>retryList.current?.()};
}

export function WorkerPane({tabs,focusRequest,selectTask,selectTab,closeTab,addTab,visible,showRequests,native,canEdit,output,taskList,terminalHost}:{
 tabs:WorkerTabs;focusRequest:number;selectTask:(task:string)=>void;selectTab:(id:number)=>void;
 closeTab:(id:number,restoreFocus:boolean)=>void;addTab:()=>void;visible:boolean;showRequests:boolean;native:boolean;canEdit:boolean;
 output:ReturnType<typeof useWorkerOutput>;taskList:ReturnType<typeof useWorkerTasks>;terminalHost:HTMLElement|null;
}){
 const {t}=useI18n();
 const {tasks,failed,now,retry}=taskList;
 const baseID=useId();
 const taskID=tabs.active?.task??'',list=!taskID;
 const [terminalTask,setTerminalTask]=useState('');
 const [terminalError,setTerminalError]=useState('');
 const listScroll=useRef<HTMLDivElement>(null),thumb=useRef<HTMLDivElement>(null);
 useAutoHideScrollbar(listScroll,{thumb,enabled:visible&&list});
 const reading=visible&&!list;
 const listed=tasks?.find(task=>task.id===taskID);
 const current=displayedWorkerTask(output.observation?.task,listed);
 const detailsFor=(id:string)=>{
  const listed=tasks?.find(task=>task.id===id);
  const observed=output.observations[id]?.task;
  const provider=observed?.modelProvider?.trim()||listed?.modelProvider?.trim();
  const model=workerTitleIdentity(observed).model||workerTitleIdentity(listed).model;
  const status=id===taskID&&output.currentObservation
   ?workerObservationStatusKey(output.currentObservation)
   :listed?.statusCurrent?knownWorkerTaskStatusKey(listed.status):undefined;
  return {
   title:observed?.title||listed?.title||t('chat.taskTitle'),provider,model,
   running:status==='native.taskRunning'||status==='chat.statusSending',
  };
 };
 const remote=!!current?.machine;
 const currentID=current?.id;
 const status=current?.status;
 useEffect(()=>{
  setTerminalTask('');
  if(!native||!reading||!taskID||currentID!==taskID||remote||output.observationUnavailable)return;
  let live=true;
  void desktop<boolean>('WorkerTerminalAvailable',taskID).then(capable=>{if(live&&capable)setTerminalTask(taskID);}).catch(()=>{});
  return()=>{live=false;};
 },[native,taskID,currentID,reading,remote,status,output.observationUnavailable]);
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
  return <button type="button" className="desktop-worker-row" key={task.id} data-open={tabs.tabs.some(tab=>tab.task===task.id)||undefined} onClick={()=>selectTask(task.id)}>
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
  <WorkerTabStrip state={tabs} baseID={baseID} visible={visible} focusRequest={focusRequest}
   detailsFor={detailsFor} select={selectTab} close={closeTab} add={addTab}/>
  {terminalHost&&reading&&native&&!remote&&terminalTask===taskID&&
   createPortal(<WorkerTerminalButton key={taskID} taskID={taskID} onError={failed=>setTerminalError(failed?taskID:'')}/>,terminalHost)}
  <div className="desktop-worker-content" id={baseID+'-panel'} role="tabpanel" aria-labelledby={tabs.active?baseID+'-tab-'+tabs.active.id:undefined}>
   <div className="desktop-worker-list" hidden={!list}>
    <h2 className="desktop-worker-list-heading">{t('chat.splitTasks')}</h2>
    <div className="desktop-worker-list-scroll" ref={listScroll}>
     {visibleTasks.map(row)}
     {failed?<p role="status">{t('chat.taskListUnavailable')} <button type="button" className="text-action" onClick={retry}>{t('chat.taskRetryRead')}</button></p>:
      !visibleTasks.length&&<p role="status">{t(tasks?'chat.splitEmpty':'common.loading')}</p>}
    </div>
    <div className="conversation-scroll-thumb" ref={thumb} hidden aria-hidden="true"/>
   </div>
   <div className="desktop-worker-detail" hidden={list}>
    <WorkerChat id={taskID} task={current} active={reading} output={output} canEdit={canEdit&&reading} showRequests={showRequests} showHeading={false}/>
    {terminalError===taskID&&!!terminalError&&<p role="status" className="worker-chat-notice">{t('chat.taskUnavailable')}</p>}
   </div>
  </div>
 </>;
}
