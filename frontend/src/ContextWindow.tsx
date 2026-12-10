import {useCallback,useEffect,useLayoutEffect,useMemo,useRef,useState,type KeyboardEvent,type PointerEvent} from 'react';
import {SidebarSimpleIcon} from '@phosphor-icons/react/dist/csr/SidebarSimple';
import {History} from './Panel';
import {ChatSettingsButton} from './ChatSettingsButton';
import {useWorkerTasks,WorkerPane} from './WorkerPane';
import {knownWorkerTaskStatusKey,useWorkerOutput,workerObservationStatusKey} from './WorkerOutput';
import {backend} from './desktop';
import type {TaskConversation,WorkerTaskObservation} from './backend/contract';
import {useI18n} from './i18n';

const readHistory=(id:string,before:string)=>backend<TaskConversation>('WorkerTaskHistory',id,before);
const readObservation=(id:string)=>backend<WorkerTaskObservation>('WorkerTaskObservation',id);

const desktopLayoutKey='caelis.chat.split';
const webLayoutKey='caelis.web.chat.split';
const compactQuery='(width < 760px)';
const clampRatio=(ratio:number)=>Math.max(.28,Math.min(.72,ratio));
type Layout={open:boolean;task:string;ratio:number};
function readLayout(key:string):Layout{
 try{
  const {open,task,ratio}=JSON.parse(localStorage.getItem(key)??'{}');
  return {open:open===true,task:typeof task==='string'?task:'',ratio:typeof ratio==='number'&&Number.isFinite(ratio)?clampRatio(ratio):.5};
 }catch{return {open:false,task:'',ratio:.5};}
}

type WebSplit={
 open:boolean;task?:string;covered:boolean;editing:boolean;editorGeneration:number;
 toggle:()=>void;select:(id:string)=>void;showList:()=>void;
};

export function ContextWindow({web}:{web?:WebSplit}={}){
 const {t}=useI18n();
 const isWeb=!!web;
 const key=isWeb?webLayoutKey:desktopLayoutKey;
 const [layout,setLayout]=useState(()=>readLayout(key));
 const open=web?.open??layout.open;
 const taskID=web?.task??layout.task;
 const [list,setList]=useState(false),[compact,setCompact]=useState(()=>window.matchMedia(compactQuery).matches);
 const [presented,setPresented]=useState(false);
 const [dragging,setDragging]=useState(false);
 const split=useRef<HTMLDivElement>(null),toggle=useRef<HTMLButtonElement>(null),chat=useRef<HTMLDivElement>(null),worker=useRef<HTMLElement>(null),divider=useRef<HTMLDivElement>(null);
 const drag=useRef<{pointer:number;ratio:number}>(undefined);
 const canAutoFocusChat=useCallback(()=>document.activeElement!==toggle.current,[]);
 const select=(task:string)=>{
  if(web){
   if(compact&&chat.current?.contains(document.activeElement))toggle.current?.focus({preventScroll:true});
   web.select(task);return;
  }
  setLayout(value=>({...value,open:true,task}));
  setList(false);
 };
 useLayoutEffect(()=>{
  const query=window.matchMedia(compactQuery);
  const resize=()=>{
   if(query.matches&&open&&(chat.current?.contains(document.activeElement)||document.activeElement===divider.current))toggle.current?.focus({preventScroll:true});
   setCompact(query.matches);
  };
  query.addEventListener('change',resize);
  return()=>query.removeEventListener('change',resize);
 },[open]);
 useLayoutEffect(()=>{
  if(isWeb)return;
  const opened=(event:Event)=>{
   const section=(event as CustomEvent<{section?:string}>).detail?.section;
   const prefix=section?.startsWith('toggle-worker:')?'toggle-worker:':'worker:';
   const task=section?.startsWith(prefix)?section.slice(prefix.length):'';
   if(task){
    if(window.matchMedia(compactQuery).matches&&
     (chat.current?.contains(document.activeElement)||worker.current?.contains(document.activeElement)))toggle.current?.focus({preventScroll:true});
    const collapse=prefix==='toggle-worker:'&&!list;
    setLayout(value=>({...value,open:!(collapse&&value.open&&value.task===task),task}));
    setList(false);
   }
  };
  window.addEventListener('history-open',opened);
  return()=>window.removeEventListener('history-open',opened);
 },[isWeb,list]);
 const routeTask=web?.task;
 useEffect(()=>{
  if(routeTask)setLayout(value=>value.task===routeTask?value:{...value,task:routeTask});
 },[routeTask]);
 useEffect(()=>{try{localStorage.setItem(key,JSON.stringify(layout));}catch{}},[key,layout]);
 useLayoutEffect(()=>{split.current?.style.setProperty('--chat-share',`${layout.ratio*100}%`);},[layout.ratio]);
 useLayoutEffect(()=>{
  if(!open||compact){drag.current=undefined;setDragging(false);}
 },[open,compact]);

 const showChat=!open||!compact;
 const showWorker=open;
 const workerList=web?!web.task:list||!taskID;
 const workerVisible=presented&&showWorker&&!web?.covered;
 const readingWorker=workerVisible&&!workerList;
 const output=useWorkerOutput(taskID,readingWorker,readHistory,readObservation,undefined,true);
 const taskList=useWorkerTasks(workerVisible,workerList);
 const currentWorker=output.currentObservation;
 // Chat only reads statuses already supplied by the visible workbench.
 const workerStatuses=useMemo(()=>{
  const statuses=new Map<string,ReturnType<typeof workerObservationStatusKey>>();
  for(const task of taskList.currentTasks??[]){
   if(task.outcome==='unknown'||task.outcome==='unconfirmed')continue;
   statuses.set(task.id,task.awaitingInput?'chat.statusAttention':knownWorkerTaskStatusKey(task.status));
  }
  if(currentWorker)statuses.set(currentWorker.task.id,workerObservationStatusKey(currentWorker));
  return statuses;
 },[currentWorker,taskList.currentTasks]);
 useLayoutEffect(()=>{
  if(!isWeb||!compact||document.activeElement!==document.body)return;
  // A hash navigation can make the previous pane inert before it can move focus.
  toggle.current?.focus({preventScroll:true});
 },[isWeb,compact,open]);
 const tasksLabel=t(!open?'chat.splitOpenTasks':compact?'chat.splitReturnChat':'chat.closeTaskPanel');
 const toggleWorkers=()=>{
  toggle.current?.focus({preventScroll:true});
  if(web)web.toggle();
  else setLayout(value=>({...value,open:!value.open}));
 };
 const moveDivider=(event:PointerEvent<HTMLDivElement>)=>{
  if(drag.current?.pointer!==event.pointerId||!split.current)return;
  const bounds=split.current.getBoundingClientRect(),minimum=342/bounds.width;
  drag.current.ratio=clampRatio(Math.max(minimum,Math.min(1-minimum,(event.clientX-bounds.left)/bounds.width)));
  split.current.style.setProperty('--chat-share',`${drag.current.ratio*100}%`);
 };
 const finishDivider=(event:PointerEvent<HTMLDivElement>)=>{
  if(drag.current?.pointer!==event.pointerId)return;
  const {ratio}=drag.current;drag.current=undefined;
  setDragging(false);
  setLayout(old=>({...old,ratio}));
 };
 const moveDividerByKey=(event:KeyboardEvent<HTMLDivElement>)=>{
  if(!['ArrowLeft','ArrowRight','Home','End'].includes(event.key))return;
  event.preventDefault();
  const minimum=342/(split.current?.clientWidth||760);
  setLayout(old=>{
   const ratio=event.key==='Home'?minimum:event.key==='End'?1-minimum:old.ratio+(event.key==='ArrowLeft'?-.025:.025);
   return {...old,ratio:clampRatio(Math.max(minimum,Math.min(1-minimum,ratio)))};
  });
 };
 return <div className="context-window" data-view="chat">
  <div className="context-view desktop-chat">
   <div className="desktop-window-tools">
    <button ref={toggle} type="button" className="chat-settings desktop-split-toggle" aria-label={tasksLabel} title={tasksLabel}
     aria-expanded={open} aria-controls="desktop-worker-pane" onClick={toggleWorkers}><SidebarSimpleIcon size={20} aria-hidden="true"/></button>
    <ChatSettingsButton/>
   </div>
   <div ref={split} className="desktop-chat-panels" data-split={open&&!compact||undefined}>
    <div ref={chat} className="desktop-chat-pane" data-inactive={!showChat||undefined} inert={!showChat}>
     <div className="desktop-chat-toolbar" aria-hidden="true"/>
     <History composerGeneration={web?.editorGeneration} composerVisible={showChat&&!web?.covered} namedRecipient={compact||open} interactionVisible={showChat&&!web?.covered} workerStatuses={workerStatuses}
      workerQuestions={readingWorker?output.observation?.questions:undefined} workerQuestionsUnavailable={output.observationUnavailable}
      workerQuestionsReadOnly={web?.editing===false} refreshWorker={output.refresh} canAutoFocusComposer={canAutoFocusChat} onPresentation={setPresented}/>
    </div>
    {open&&!compact&&<div ref={divider} className="desktop-chat-divider" role="separator" tabIndex={0} aria-orientation="vertical" aria-label={t('chat.splitResize')} aria-controls="desktop-worker-pane"
     aria-valuemin={28} aria-valuemax={72} aria-valuenow={Math.round(layout.ratio*100)} data-dragging={dragging||undefined} onKeyDown={moveDividerByKey}
     onPointerDown={event=>{
      if(event.button!==0||drag.current)return;
      event.preventDefault();event.currentTarget.focus({preventScroll:true});event.currentTarget.setPointerCapture(event.pointerId);
      drag.current={pointer:event.pointerId,ratio:layout.ratio};setDragging(true);
     }}
     onPointerMove={moveDivider} onPointerUp={finishDivider} onPointerCancel={finishDivider} onLostPointerCapture={finishDivider}/>}
    <aside ref={worker} id="desktop-worker-pane" className="desktop-worker-pane" data-inactive={!showWorker||undefined} inert={!showWorker} aria-label={t('chat.splitTasks')}>
     <WorkerPane taskID={taskID} list={workerList} select={select} output={output} taskList={taskList}
      showList={web?.showList??(()=>setList(true))} visible={workerVisible} showRequests={compact} native={!web} canEdit={web?.editing??true}/>
    </aside>
   </div>
  </div>
 </div>;
}
