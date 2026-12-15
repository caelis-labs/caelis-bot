import {useCallback,useEffect,useLayoutEffect,useMemo,useRef,useState,type KeyboardEvent,type PointerEvent} from 'react';
import {SidebarSimpleIcon} from '@phosphor-icons/react/dist/csr/SidebarSimple';
import {History} from './Panel';
import {ChatSettingsButton} from './ChatSettingsButton';
import {useWorkerTasks,WorkerPane} from './WorkerPane';
import {useWorkerOutput} from './WorkerOutput';
import {backendRead} from './desktop';
import type {TaskConversation,WorkerTaskObservation} from './backend/contract';
import {useI18n} from './i18n';
import type {WebNavigation} from './web-navigation';
import {
 addWorkerTab,closeWorkerTab,initialWorkerTabs,moveWorkerTab,openWorkerTab,restoreWorkerTabs,selectWorkerList,selectWorkerTab,
 type CloseScope,type SavedWorkerTabs,type WorkerTabFocusRequest,type WorkerTabs,
} from './worker-tabs';

const readHistory=(id:string,before:string,signal:AbortSignal)=>backendRead<TaskConversation>(signal,'WorkerTaskHistory',id,before);
const readObservation=(id:string,signal:AbortSignal)=>backendRead<WorkerTaskObservation>(signal,'WorkerTaskObservation',id);

const desktopLayoutKey='caelis.chat.split';
const webLayoutKey='caelis.web.chat.split';
const compactQuery='(width < 760px)';
const clampRatio=(ratio:number)=>Math.max(.28,Math.min(.72,ratio));
type Layout={open:boolean;task:string;ratio:number;tabs?:SavedWorkerTabs};
function readLayout(key:string):Layout{
 try{
  const {open,task,ratio,tabs}=JSON.parse(localStorage.getItem(key)??'{}');
  const valid=typeof task==='string'&&Array.isArray(tabs?.order)&&tabs.order.every((id:unknown)=>typeof id==='string')&&
   Number.isInteger(tabs.index)&&tabs.order[tabs.index]===task;
  return {open:open===true,tabs:valid?tabs:undefined,task:typeof task==='string'?task:'',ratio:typeof ratio==='number'&&Number.isFinite(ratio)?clampRatio(ratio):.5};
 }catch{return {open:false,task:'',ratio:.5};}
}

type WebSplit={
 open:boolean;route:WebNavigation|null;covered:boolean;editing:boolean;editorGeneration:number;
 toggle:()=>void;navigate:(route:WebNavigation)=>void;
};

export function ContextWindow({web}:{web?:WebSplit}={}){
 const {t}=useI18n();
 const isWeb=!!web;
 const key=isWeb?webLayoutKey:desktopLayoutKey;
 const [layout,setLayout]=useState(()=>readLayout(key));
 const routeOpen=web?.open??layout.open;
 const route=web?.route;
 const [tabs,setTabs]=useState(()=>initialWorkerTabs(isWeb?route?.task:undefined,routeOpen));
 const [restore,setRestore]=useState(()=>isWeb?undefined:layout.tabs??(layout.task?{order:[layout.task],index:0}:undefined));
 const open=routeOpen&&!!tabs.active;
 const taskID=tabs.active?.task??'';
 const [tabFocus,setTabFocus]=useState<WorkerTabFocusRequest>();
 const pendingTabNavigation=useRef<{route:WebNavigation;tabs:WorkerTabs;focus?:WorkerTabFocusRequest}>(undefined);
 const [compact,setCompact]=useState(()=>window.matchMedia(compactQuery).matches);
 const [presented,setPresented]=useState(false);
 const [dragging,setDragging]=useState(false);
 const [terminalHost,setTerminalHost]=useState<HTMLDivElement|null>(null);
 const [workerStatuses,setWorkerStatuses]=useState<Readonly<Record<string,string>>>();
 const split=useRef<HTMLDivElement>(null),toggle=useRef<HTMLButtonElement>(null),chat=useRef<HTMLDivElement>(null),worker=useRef<HTMLElement>(null),divider=useRef<HTMLDivElement>(null);
 const drag=useRef<{pointer:number;ratio:number}>(undefined);
 const canAutoFocusChat=useCallback(()=>document.activeElement!==toggle.current&&!worker.current?.contains(document.activeElement),[]);
 const changeTabs=(next:WorkerTabs,focus?:WorkerTabFocusRequest)=>{
  const task=next.active?.task;
  const view=task?'task':next.active?'tasks':'chat';
  if(web&&(route?.view!==view||route?.task!==task||pendingTabNavigation.current)){
   const target:WebNavigation=task?{view,task}:{view};
   // Apply the local tab edit only when Web navigation commits this route.
   pendingTabNavigation.current={route:target,tabs:next,focus};
   web.navigate(target);
   return;
  }
  if(!isWeb)setRestore(undefined);
  setTabs(next);
  if(focus)setTabFocus(focus);
 };
 const moveTab=(id:number,to:number)=>{
  // A drag changes no route. Keep an already guarded Web selection in
  // flight and apply the same move to the tabs it will commit.
  const pending=pendingTabNavigation.current;
  if(pending){
   const index=pending.tabs.tabs.findIndex(tab=>tab.id===tabs.tabs[to].id);
   pending.tabs=moveWorkerTab(pending.tabs,id,index);
  }
  setTabs(moveWorkerTab(tabs,id,to));
 };
 const closeTab=(id:number,focused:boolean,scope?:CloseScope)=>{
  const next=closeWorkerTab(tabs,id,scope);
  if(next===tabs)return;
  if(!next.active){
   toggle.current?.focus({preventScroll:true});
   changeTabs(next);
   if(web)setTabs(next); // Collapse now while the Web route completes its guard.
   else setLayout(value=>({...value,open:false,task:''}));
   return;
  }
  changeTabs(next,focused||next.active!==tabs.active?{keyboard:false}:undefined);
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
   if(!task)return;
   setRestore(undefined);
   if(prefix==='toggle-worker:'&&open&&task===taskID){
    if(worker.current?.contains(document.activeElement))toggle.current?.focus({preventScroll:true});
    setLayout(value=>({...value,open:false}));
    return;
   }
   setTabs(value=>openWorkerTab(value,task));
   setLayout(value=>({...value,open:true}));
   setTabFocus({keyboard:false});
  };
  window.addEventListener('history-open',opened);
  return()=>window.removeEventListener('history-open',opened);
 },[isWeb,open,taskID]);
 useLayoutEffect(()=>{
  if(!route)return;
  const pending=pendingTabNavigation.current;
  pendingTabNavigation.current=undefined;
  if(pending?.route===route){
   setTabs(pending.tabs);
   if(pending.focus)setTabFocus(pending.focus);
  }else if(route.view==='task'&&route.task){
   const task=route.task;
   setTabs(value=>openWorkerTab(value,task));
   setTabFocus({keyboard:false});
  }else if(route.view==='tasks'){
   setTabs(selectWorkerList);
  }
 },[route]);
 useEffect(()=>{
  const saved=isWeb||restore?layout:{...layout,task:taskID,tabs:tabs.active?{
   order:tabs.tabs.map(tab=>tab.task??''),index:tabs.tabs.indexOf(tabs.active),
  }:undefined};
  try{localStorage.setItem(key,JSON.stringify(saved));}catch{}
 },[key,isWeb,layout,restore,tabs,taskID]);
 useLayoutEffect(()=>{split.current?.style.setProperty('--chat-share',`${layout.ratio*100}%`);},[layout.ratio]);
 useLayoutEffect(()=>{
  if(!open||compact){drag.current=undefined;setDragging(false);}
 },[open,compact]);

 const showChat=!open||!compact;
 const showWorker=open;
 const workerVisible=presented&&showWorker&&!web?.covered;
 const readingWorker=workerVisible&&!!taskID;
 const openTasks=useMemo(()=>tabs.tabs.flatMap(tab=>tab.task?[tab.task]:[]),[tabs.tabs]);
 const output=useWorkerOutput(taskID,readingWorker,readHistory,readObservation,undefined,true,openTasks);
 const taskList=useWorkerTasks(workerVisible,!taskID);
 useEffect(()=>{
  const tasks=taskList.tasks;
  if(!restore||!workerVisible||!tasks)return;
  setTabs(value=>restoreWorkerTabs(restore,tasks,value.nextID));
  setRestore(undefined);
 },[restore,taskList.tasks,workerVisible]);
 useLayoutEffect(()=>{
  if(!isWeb||!compact||document.activeElement!==document.body)return;
  // A hash navigation can make the previous pane inert before it can move focus.
  toggle.current?.focus({preventScroll:true});
 },[isWeb,compact,open]);
 const tasksLabel=t(!open?'chat.splitOpenTasks':compact?'chat.splitReturnChat':'chat.closeTaskPanel');
 const toggleWorkers=()=>{
  toggle.current?.focus({preventScroll:true});
  if(web){
   if(!open&&!tabs.active)web.navigate({view:'tasks'});
   else web.toggle();
  }else{
   if(!open&&!tabs.active)setTabs(selectWorkerList);
   setLayout(value=>({...value,open:!value.open}));
  }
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
    <div className="worker-terminal-slot" ref={setTerminalHost}/>
    <button ref={toggle} type="button" className="chat-settings desktop-split-toggle" aria-label={tasksLabel} title={tasksLabel}
     aria-expanded={open} aria-controls="desktop-worker-pane" onClick={toggleWorkers}><SidebarSimpleIcon size={20} aria-hidden="true"/></button>
    <ChatSettingsButton/>
   </div>
   <div ref={split} className="desktop-chat-panels" data-split={open&&!compact||undefined}>
    <div ref={chat} className="desktop-chat-pane" data-inactive={!showChat||undefined} inert={!showChat}>
     <div className="desktop-chat-toolbar" aria-hidden="true"/>
     <History composerGeneration={web?.editorGeneration} composerVisible={showChat&&!web?.covered} namedRecipient={compact||open} interactionVisible={showChat&&!web?.covered} onWorkerStatuses={setWorkerStatuses}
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
     <WorkerPane tabs={tabs} focusRequest={tabFocus} output={output} taskList={taskList} visible={workerVisible} showRequests={compact} native={!web} canEdit={web?.editing??true} terminalHost={terminalHost} workerStatuses={workerStatuses}
      selectTask={task=>changeTabs(openWorkerTab(tabs,task),{keyboard:false})}
      selectTab={(id,keyboard=false)=>changeTabs(selectWorkerTab(tabs,id),{keyboard})}
      closeTab={closeTab} moveTab={moveTab}
      addTab={()=>changeTabs(addWorkerTab(tabs),{keyboard:false})}/>
    </aside>
   </div>
  </div>
 </div>;
}
