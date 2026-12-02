import {useCallback,useEffect,useLayoutEffect,useRef,useState,type KeyboardEvent,type PointerEvent} from 'react';
import {SidebarSimpleIcon} from '@phosphor-icons/react/dist/csr/SidebarSimple';
import {History} from './Panel';
import {ChatSettingsButton} from './ChatSettingsButton';
import {DesktopWorkers} from './DesktopWorkers';
import {useI18n} from './i18n';

const layoutKey='caelis.chat.split';
const compactQuery='(width < 760px)';
const clampRatio=(ratio:number)=>Math.max(.28,Math.min(.72,ratio));
type Layout={open:boolean;task:string;ratio:number};
function readLayout():Layout{
 try{
  const {open,task,ratio}=JSON.parse(localStorage.getItem(layoutKey)??'{}');
  return {open:open===true,task:typeof task==='string'?task:'',ratio:typeof ratio==='number'&&Number.isFinite(ratio)?clampRatio(ratio):.5};
 }catch{return {open:false,task:'',ratio:.5};}
}

export function ContextWindow(){
 const {t}=useI18n();
 const [layout,setLayout]=useState(readLayout);
 const [list,setList]=useState(false),[compact,setCompact]=useState(()=>window.matchMedia(compactQuery).matches);
 const [presented,setPresented]=useState(false);
 const split=useRef<HTMLDivElement>(null),toggle=useRef<HTMLButtonElement>(null),chat=useRef<HTMLDivElement>(null),divider=useRef<HTMLDivElement>(null);
 const drag=useRef<{pointer:number;ratio:number}>(undefined);
 const canAutoFocusChat=useCallback(()=>document.activeElement!==toggle.current,[]);
 const select=(task:string)=>{
  setLayout(value=>({...value,open:true,task}));
  setList(false);
 };
 useLayoutEffect(()=>{
  const query=window.matchMedia(compactQuery);
  const resize=()=>{
   if(query.matches&&layout.open&&(chat.current?.contains(document.activeElement)||document.activeElement===divider.current))toggle.current?.focus({preventScroll:true});
   setCompact(query.matches);
  };
  query.addEventListener('change',resize);
  return()=>query.removeEventListener('change',resize);
 },[layout.open]);
 useLayoutEffect(()=>{
  const opened=(event:Event)=>{
   const section=(event as CustomEvent<{section?:string}>).detail?.section;
   if(section?.startsWith('worker:')&&section.length>7){
    if(window.matchMedia(compactQuery).matches&&chat.current?.contains(document.activeElement))toggle.current?.focus({preventScroll:true});
    select(section.slice(7));
   }
  };
  window.addEventListener('history-open',opened);
  return()=>window.removeEventListener('history-open',opened);
 },[]);
 useEffect(()=>{try{localStorage.setItem(layoutKey,JSON.stringify(layout));}catch{}},[layout]);
 useLayoutEffect(()=>{split.current?.style.setProperty('--chat-share',`${layout.ratio*100}%`);},[layout.ratio]);

 const showChat=!layout.open||!compact;
 const showWorker=layout.open;
 const tasksLabel=t(!layout.open?'chat.splitOpenTasks':compact?'chat.splitReturnChat':'chat.closeTaskPanel');
 const toggleWorkers=()=>{
  toggle.current?.focus({preventScroll:true});
  setLayout(value=>({...value,open:!value.open}));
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
   <header className="desktop-chat-toolbar">
    {(layout.open||compact)&&<span className="desktop-chat-recipient">Caelis Bot</span>}
    <div className="chat-settings-entry">
     <button ref={toggle} type="button" className="chat-settings desktop-split-toggle" aria-label={tasksLabel} title={tasksLabel}
      aria-expanded={layout.open} aria-controls="desktop-worker-pane" onClick={toggleWorkers}><SidebarSimpleIcon size={20} aria-hidden="true"/></button>
     <ChatSettingsButton/>
    </div>
   </header>
   <div ref={split} className="desktop-chat-panels" data-split={layout.open&&!compact||undefined}>
    <div ref={chat} className="desktop-chat-pane" data-inactive={!showChat||undefined} inert={!showChat}>
     <History composerVisible={showChat} namedRecipient={compact||layout.open} canAutoFocusComposer={canAutoFocusChat} onPresentation={setPresented}/>
    </div>
    {layout.open&&!compact&&<div ref={divider} className="desktop-chat-divider" role="separator" tabIndex={0} aria-orientation="vertical" aria-label={t('chat.splitResize')} aria-controls="desktop-worker-pane"
     aria-valuemin={28} aria-valuemax={72} aria-valuenow={Math.round(layout.ratio*100)} onKeyDown={moveDividerByKey}
     onPointerDown={event=>{if(event.button!==0)return;event.preventDefault();event.currentTarget.focus();event.currentTarget.setPointerCapture(event.pointerId);drag.current={pointer:event.pointerId,ratio:layout.ratio};}}
     onPointerMove={moveDivider} onPointerUp={finishDivider} onPointerCancel={finishDivider} onLostPointerCapture={finishDivider}/>}
    <aside id="desktop-worker-pane" className="desktop-worker-pane" data-inactive={!showWorker||undefined} inert={!showWorker} aria-label={t('chat.splitTasks')}>
     <DesktopWorkers taskID={layout.task} list={list||!layout.task} select={select} showList={()=>setList(true)} visible={presented&&showWorker}/>
    </aside>
   </div>
  </div>
 </div>;
}
