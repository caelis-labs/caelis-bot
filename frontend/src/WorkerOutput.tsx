import {useCallback, useEffect, useLayoutEffect, useRef, useState} from 'react';
import type {TaskConversation, WorkerTaskChanges, WorkerTaskObservation} from './backend/contract';
import {backendRead} from './desktop';
import {createWorkerOutputReader,type WorkerObservation} from './worker-output-read';
import {connectWorkerHistory,isEarlierWorkerHistoryAvailable,prependWorkerHistory,readWorkerHistoryPage,updateWorkerHistory,workerHistoryPageKey,type WorkerHistoryPages} from './worker-history-pages';
import {questionExpiredInQueue} from './interaction-queue';

// Keep open tabs' loaded pages available for scroll restoration. Recently
// closed tasks still use the bounded cache shared with the standalone window.
const retain=<T,>(old:Record<string,T>,id:string,value:T,open:ReadonlySet<string>)=>{
 const entries=Object.entries(old).filter(([key])=>key!==id);
 const tabs=entries.filter(([key])=>open.has(key));
 const recent=entries.filter(([key])=>!open.has(key)).slice(-4);
 return Object.fromEntries([...tabs,...recent,[id,value]]);
};

export function useWorkerOutput(id:string,active:boolean,
 readHistory:(id:string,before:string,signal:AbortSignal)=>Promise<TaskConversation>,
 readObservation:(id:string,signal:AbortSignal)=>Promise<WorkerTaskObservation>,statusHint?:string,stableReads=false,openTasks?:readonly string[]){
 const open=useRef(new Set<string>());
 useLayoutEffect(()=>{open.current=new Set(openTasks);},[openTasks]);
 const [histories,setHistories]=useState<Record<string,WorkerHistoryPages>>({}),[observations,setObservations]=useState<Record<string,WorkerObservation>>({});
 const [environmentFailures,setEnvironmentFailures]=useState<Record<string,boolean>>({});
 const [currentObservationID,setCurrentObservationID]=useState('');
 const [historyFailures,setHistoryFailures]=useState<Record<string,boolean>>({}),[observationFailures,setObservationFailures]=useState<Record<string,boolean>>({});
 const readerRef=useRef<{
  id:string;reader:ReturnType<typeof createWorkerOutputReader>;
  loadEarlier:(beforeCommit:()=>void)=>Promise<boolean>;
 }>(undefined);
 const keep=<T,>(old:Record<string,T>,key:string,value:T)=>retain(old,key,value,open.current);
 const retainFlag=(old:Record<string,boolean>,key:string,value:boolean)=>(old[key]??false)===value?old:keep(old,key,value);
 // Cached output is useful immediately on reopen. Controls and current status
 // need a successful observation from this reader before using it.
 useLayoutEffect(()=>{
  setCurrentObservationID('');
  if(!active||!id)return;
  setHistoryFailures(old=>retainFlag(old,id,false));setObservationFailures(old=>retainFlag(old,id,false));
  setEnvironmentFailures(old=>retainFlag(old,id,false));
 },[id,active,readHistory,readObservation,statusHint,stableReads]);
 useEffect(()=>{
  if(!active||!id)return;
  const controller=new AbortController(),signal=controller.signal;
  let pages=histories[id],live=true,environmentUnavailable=false,readingEarlier=false,lastEarlier=-Infinity;
  let wantedEarlier:{before:string;beforeCommit:()=>void}|undefined;
  let bridge:TaskConversation[]=[];
  const readPage=(cursor:string)=>readWorkerHistoryPage(cursor,before=>{
   if(!live)throw new Error('worker_history_reader_closed');
   return readHistory(id,before,signal);
  });
  const publish=(next:WorkerHistoryPages)=>{pages=next;setHistories(old=>keep(old,id,next));};
  const readEarlier=async()=>{
   if(!wantedEarlier||!pages||!live||environmentUnavailable||readingEarlier||Date.now()-lastEarlier<2500)return false;
   const {before,beforeCommit}=wantedEarlier;
   if(pages.before!==before){
    wantedEarlier=undefined;
    return false;
   }
   readingEarlier=true;lastEarlier=Date.now();
   try{
    const next=before?await readPage(before):pages.remaining[0];
    if(!live||environmentUnavailable)return false;
    wantedEarlier=undefined;lastEarlier=-Infinity;
    if(!pages||pages.before!==before)return false;
    if(workerHistoryPageKey(next))beforeCommit();
    publish(prependWorkerHistory(pages,next));
    return true;
   }catch{return false;}
   finally{readingEarlier=false;}
  };
  const loadEarlier=(beforeCommit:()=>void)=>{
   if(!pages||!isEarlierWorkerHistoryAvailable(pages))return Promise.resolve(false);
   if(!wantedEarlier)wantedEarlier={before:pages.before,beforeCommit};
   return readEarlier();
  };
  let rows=new Map<string,WorkerTaskObservation['items'][number]>();
  let checkpoint:Record<string,string>={};
  let incremental=true;
  const reader=createWorkerOutputReader({id,stableReads,
   readObservation:async()=>{
    if(!incremental)return readObservation(id,signal);
    const changes=await backendRead<WorkerTaskChanges>(signal,'WorkerTaskUpdates',id,checkpoint);
    if(!changes?.observation){
     incremental=false;
     return readObservation(id,signal);
    }
    // Never let a reply from a different task seed the next checkpoint.
    if(changes.observation.task?.id!==id)throw new Error('worker_observation_identity_changed');
    const updated=new Map(changes.observation.items.map(item=>[item.id,item]));
    const items=changes.rows.map(({id})=>updated.get(id)??rows.get(id));
    if(items.some(item=>!item)){
     rows.clear();checkpoint={};
     return readObservation(id,signal);
    }
    const original=items as WorkerTaskObservation['items'];
    rows=new Map(original.map(item=>[item.id,item]));
    checkpoint=Object.fromEntries(changes.rows.map(({id,revision})=>[id,revision]));
    return {...changes.observation,items:original};
   },
   readHistory:async()=>{
    const next=await readPage('');
    bridge=await connectWorkerHistory(pages?.latest,next,readPage);
    return next;
   },
   initialHistory:pages?.latest,initialObservation:observations[id],
   environmentUnavailable:value=>{
    environmentUnavailable=value;
    setEnvironmentFailures(old=>retainFlag(old,id,value));
   },
   observation:next=>setObservations(old=>keep(old,id,next)),history:next=>publish(updateWorkerHistory(pages,next,bridge)),
   observationStale:stale=>setCurrentObservationID(stale?'':id),
   observationFailed:failed=>setObservationFailures(old=>retainFlag(old,id,failed)),historyFailed:failed=>setHistoryFailures(old=>retainFlag(old,id,failed))});
  const tick=()=>{void reader.read();void readEarlier();};
  const reconnect=()=>{void reader.reconnect();void readEarlier();};
  readerRef.current={id,reader,loadEarlier};
  // Let a strict-mode setup/teardown release the reader before any I/O.
  const start=window.setTimeout(tick,0);
  const timer=window.setInterval(tick,1000);
  // Web SSE carries the main chat. Worker reads also run when it is offline.
  window.addEventListener('conversation-reset',reconnect);
  window.addEventListener('online',reconnect);
  return()=>{
   live=false;readerRef.current=undefined;reader.close();controller.abort();
   window.clearTimeout(start);window.clearInterval(timer);
   window.removeEventListener('conversation-reset',reconnect);
   window.removeEventListener('online',reconnect);
  };
 },[id,active,readHistory,readObservation,statusHint,stableReads]);
 const refresh=useCallback(()=>{
  const mounted=readerRef.current;
  if(active&&mounted?.id===id)void mounted.reader.refresh();
 },[active,id]);
 const loadEarlier=(beforeCommit:()=>void)=>{
  const mounted=readerRef.current;
  if(active&&mounted?.id===id)return mounted.loadEarlier(beforeCommit);
 };
 const pages=histories[id],environmentUnavailable=environmentFailures[id]??false;
 const observationCurrent=active&&currentObservationID===id&&!environmentUnavailable;
 return {earlier:pages?.earlier,hasEarlier:isEarlierWorkerHistoryAvailable(pages),loadEarlier,environmentUnavailable,
  conversation:pages?.latest,observation:observations[id],observations,historyFailed:!!historyFailures[id],
  currentObservation:observationCurrent?observations[id]:undefined,
  observationFailed:environmentUnavailable||!!observationFailures[id],
  observationUnavailable:!observationCurrent,refresh};
}

export function knownWorkerTaskStatusKey(status?:string){
 switch(status){
  case 'running':case 'working':return 'native.taskRunning';
  case 'completed':return 'native.taskFinished';
  case 'failed':return 'native.taskFailed';
  case 'cancelled':case 'canceled':case 'interrupted':case 'stopped':return 'native.taskInterrupted';
  case 'approval':case 'waiting_approval':case 'awaiting_approval':return 'native.taskApproval';
  case 'attention':return 'chat.statusAttention';
  case 'idle':return 'native.taskIdle';
  case 'sending':return 'chat.statusInProgress';
  case 'stopping':case 'interrupting':return 'chat.statusInterrupting';
 }
}

export function workerObservationStatusKey(observation?:WorkerTaskObservation){
 if(!observation?.task.statusCurrent)return;
 const state=knownWorkerTaskStatusKey(observation.task.status);
 if(state==='native.taskApproval'||observation.approvals?.some(approval=>approval.status==='pending'))return 'native.taskApproval';
 if(observation.questions?.some(card=>!card.state&&!questionExpiredInQueue(card))||
  observation.pendingFollowup&&!observation.followupReceipt?.pending&&observation.followupReceipt?.outcome!=='sent')return 'chat.statusAttention';
 return state;
}
