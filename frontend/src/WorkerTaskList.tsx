import {useId,useLayoutEffect,useRef,useState} from 'react';
import {CaretRightIcon} from '@phosphor-icons/react/dist/csr/CaretRight';
import type {Task} from './backend/contract';
import {useI18n} from './i18n';
import {knownWorkerTaskStatusKey} from './WorkerOutput';
import {WorkerDetails,activity} from './WorkerDetails';
import {WorkerSpinner} from './WorkerTools';

function stateOf(task:Task){
 return task.awaitingInput||task.status==='waiting_input'?'chat.statusAttention':
  knownWorkerTaskStatusKey(task.status)??'chat.statusUnknown';
}

const day=24*60*60*1000;
const target=8;

// WorkerTasks is the complete activity-ordered projection. Apply the target
// only after considering every task, including old Workers with open requests.
function shortlist(tasks:Task[],now:number){
 const active:Task[]=[],recent:Task[]=[];
 for(const task of tasks){
  switch(stateOf(task)){
   case 'native.taskRunning':case 'native.taskApproval':case 'chat.statusAttention':
   case 'chat.statusInProgress':case 'chat.statusInterrupting':
    active.push(task);
    break;
   case 'native.taskFinished':{
    const age=now-activity(task);
    if(age>=0&&age<=day&&(!task.outcome||task.outcome==='accepted'))recent.push(task);
   }
  }
 }
 return [...active,...recent.slice(0,Math.max(0,target-active.length))];
}

function TaskTip({task,anchor,id,keyboard,leave}:{task:Task;anchor:HTMLButtonElement;id:string;keyboard:boolean;leave:()=>void}){
 const ref=useRef<HTMLDivElement>(null);
 useLayoutEffect(()=>{
  const tip=ref.current!,list=anchor.closest('.desktop-worker-list'),scroll=anchor.parentElement;
  if(!list||!scroll){tip.hidden=true;return;}
  const place=()=>{
   const row=anchor.getBoundingClientRect(),box=list.getBoundingClientRect(),clip=scroll.getBoundingClientRect();
   tip.hidden=row.bottom<=clip.top||row.top>=clip.bottom;
   const above=row.top-box.top,below=box.bottom-row.bottom;
   const up=below<tip.offsetHeight+36&&above>below;
   tip.toggleAttribute('data-above',up);
   tip.style.top=(up?above-tip.offsetHeight:row.bottom-box.top)+'px';
  };
  const observer=new ResizeObserver(place);
  observer.observe(list);observer.observe(tip);
  scroll.addEventListener('scroll',place);
  place();
  return ()=>{observer.disconnect();scroll.removeEventListener('scroll',place);};
 },[anchor,task]);
 return <div ref={ref} className="worker-row-tip" role="tooltip" id={id}
  onMouseLeave={event=>{if(!(event.relatedTarget instanceof Node&&anchor.contains(event.relatedTarget)))leave();}}>
  <WorkerDetails task={task} title={task.title} keyboard={keyboard}/>
 </div>;
}

type Anchor={id:string;button:HTMLButtonElement};

export function WorkerTaskList({tasks,open,select}:{tasks:Task[];open:(id:string)=>boolean;select:(id:string)=>void}){
 const {t,locale}=useI18n(),tipID=useId();
 const [all,setAll]=useState(false);
 const [hover,setHover]=useState<Anchor>(),[focus,setFocus]=useState<Anchor>();
 const now=Date.now(),recent=shortlist(tasks,now),rows=all?tasks:recent;
 // Don't put the interactive card in the pointer's way while crossing rows.
 const [preview,setPreview]=useState<Anchor>();
 useLayoutEffect(()=>{
  if(!hover)return;
  const timer=window.setTimeout(()=>setPreview(hover),180);
  return ()=>{window.clearTimeout(timer);setPreview(undefined);};
 },[hover]);
 const anchor=hover?preview:focus,task=anchor&&rows.find(row=>row.id===anchor.id);
 const toggle=tasks.length>recent.length&&<button type="button" className="worker-history-toggle"
  aria-expanded={all} onClick={event=>{event.currentTarget.parentElement!.scrollTop=0;setAll(!all);}}>{t(all?'chat.workerRecent':'chat.workerAll')}</button>;
 const clock=new Intl.DateTimeFormat(locale,{hour:'2-digit',minute:'2-digit',hourCycle:'h23'});
 const date=new Intl.DateTimeFormat(locale,{month:'numeric',day:'numeric'});
 const today=new Date(now).toDateString();
 return <>
  {toggle}
  {rows.map(row=>{
   const id=row.id,state=stateOf(row),at=activity(row);
   const machine=row.machine?row.machineName?.trim()||t('chat.splitRemote'):'';
   return <button type="button" className="desktop-worker-row" key={id} data-open={open(id)||undefined}
    aria-describedby={anchor?.id===id?tipID:undefined} onClick={()=>select(id)}
    onMouseEnter={event=>{
     const button=event.currentTarget;
     setHover(current=>current?.button===button?current:{id,button});
    }} onMouseLeave={event=>{
     if(!(event.relatedTarget instanceof Element&&event.relatedTarget.closest('.worker-row-tip')?.id===tipID))setHover(undefined);
    }}
    onFocus={event=>{setHover(undefined);setFocus({id,button:event.currentTarget});}} onBlur={()=>setFocus(undefined)}
    onKeyDown={event=>{if(event.key==='Escape'){event.stopPropagation();setFocus(undefined);setHover(undefined);}}}>
    <span className="desktop-worker-row-title">
     <strong>{row.title||t('chat.taskTitle')}</strong>
     {machine&&<span className="source-badge desktop-worker-machine">{machine}</span>}
    </span>
    <span className="desktop-worker-row-state">
     {state==='native.taskRunning'||state==='chat.statusInProgress'?<WorkerSpinner label={t(state)}/>:t(state)}
    </span>
    <time>{Number.isFinite(at)?(new Date(at).toDateString()===today?clock:date).format(at):'—'}</time>
    <CaretRightIcon size={14} aria-hidden="true"/>
   </button>;
  })}
  {task&&anchor&&<TaskTip task={task} anchor={anchor.button} id={tipID} keyboard={focus?.id===task.id&&!hover} leave={()=>setHover(undefined)}/>}
 </>;
}
