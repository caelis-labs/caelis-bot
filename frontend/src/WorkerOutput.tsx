import {useCallback, useEffect, useRef, useState} from 'react';
import type {TaskConversation, WorkerTaskChanges, WorkerTaskObservation} from './backend/contract';
import {backend} from './desktop';
import {useI18n} from './i18n';
import {createWorkerOutputReader,type WorkerObservation} from './worker-output-read';
import {connectWorkerHistory,isEarlierWorkerHistoryAvailable,prependWorkerHistory,updateWorkerHistory,workerHistoryPageKey,type WorkerHistoryPages} from './worker-history-pages';

const retain=<T,>(old:Record<string,T>,id:string,value:T)=>Object.fromEntries([...Object.entries(old).filter(([key])=>key!==id).slice(-4),[id,value]]);

// Both surfaces read the original Manager route. A failed history read does not
// turn completed work into an empty successful transcript or erase cached text.
const retainFlag=(old:Record<string,boolean>,id:string,value:boolean)=>(old[id]??false)===value?old:retain(old,id,value);

export function useWorkerOutput(id:string,active:boolean,readHistory:(id:string,before:string)=>Promise<TaskConversation>,readObservation:(id:string)=>Promise<WorkerTaskObservation>,statusHint?:string,stableReads=false){
 const [histories,setHistories]=useState<Record<string,WorkerHistoryPages>>({}),[observations,setObservations]=useState<Record<string,WorkerObservation>>({});
 const [environmentFailures,setEnvironmentFailures]=useState<Record<string,boolean>>({});
 const [historyFailures,setHistoryFailures]=useState<Record<string,boolean>>({}),[observationFailures,setObservationFailures]=useState<Record<string,boolean>>({});
 const readerRef=useRef<ReturnType<typeof createWorkerOutputReader>>(undefined);
 const earlierRef=useRef<(beforeCommit:()=>void)=>Promise<boolean>>(undefined);
 useEffect(()=>{
  if(!active||!id)return;
  setHistoryFailures(old=>retainFlag(old,id,false));setObservationFailures(old=>retainFlag(old,id,false));
  let pages=histories[id],live=true,readingEarlier=false;
  let bridge:TaskConversation[]=[];
  const publish=(next:WorkerHistoryPages)=>{pages=next;setHistories(old=>retain(old,id,next));};
  earlierRef.current=async beforeCommit=>{
   if(!pages||!live||readingEarlier||!isEarlierWorkerHistoryAvailable(pages))return false;
   readingEarlier=true;
   const before=pages.before;
   try{
    const next=before?await readHistory(id,before):pages.remaining[0];
    if(!live||!pages||pages.before!==before)return false;
    if(before&&(!next.history?.paged||next.history.before===before||!workerHistoryPageKey(next)&&next.history.before)){
     throw new Error('worker_history_page_unavailable');
    }
    beforeCommit();
    publish(prependWorkerHistory(pages,next));
    setHistoryFailures(old=>retainFlag(old,id,false));
    return true;
   }catch{
    if(live)setHistoryFailures(old=>retainFlag(old,id,true));
    return false;
   }finally{readingEarlier=false;}
  };
   let rows=new Map<string,WorkerTaskObservation['items'][number]>();
  let checkpoint:Record<string,string>={};
  let incremental=true;
  const reader=createWorkerOutputReader({id,stableReads,
   readObservation:async()=>{
    if(!incremental)return readObservation(id);
    const changes=await backend<WorkerTaskChanges>('WorkerTaskUpdates',id,checkpoint);
    if(!changes?.observation){
     incremental=false;
     return readObservation(id);
    }
    const updated=new Map(changes.observation.items.map(item=>[item.id,item]));
    const items=changes.rows.map(({id})=>updated.get(id)??rows.get(id));
    if(items.some(item=>!item)){
     rows.clear();checkpoint={};
     return readObservation(id);
    }
    const original=items as WorkerTaskObservation['items'];
    rows=new Map(original.map(item=>[item.id,item]));
    checkpoint=Object.fromEntries(changes.rows.map(({id,revision})=>[id,revision]));
    return {...changes.observation,items:original};
   },
   readHistory:async()=>{
    const next=await readHistory(id,'');
    bridge=await connectWorkerHistory(pages?.latest,next,before=>{
     if(!live)throw new Error('worker_history_reader_closed');
     return readHistory(id,before);
    });
    return next;
   },
   initialHistory:pages?.latest,initialObservation:observations[id],
   environmentUnavailable:value=>setEnvironmentFailures(old=>retainFlag(old,id,value)),
   observation:next=>setObservations(old=>retain(old,id,next)),history:next=>publish(updateWorkerHistory(pages,next,bridge)),
   observationFailed:failed=>setObservationFailures(old=>retainFlag(old,id,failed)),historyFailed:failed=>setHistoryFailures(old=>retainFlag(old,id,failed))});
  readerRef.current=reader;
  // Let a strict-mode setup/teardown release the reader before any I/O.
  const start=window.setTimeout(()=>void reader.read(),0);
  const timer=window.setInterval(()=>void reader.read(),1000);
  return()=>{live=false;earlierRef.current=undefined;readerRef.current=undefined;reader.close();window.clearTimeout(start);window.clearInterval(timer);};
 },[id,active,readHistory,readObservation,statusHint,stableReads]);
 const refresh=useCallback(()=>void readerRef.current?.refresh(),[]);
 const loadEarlier=useCallback((beforeCommit:()=>void)=>earlierRef.current?.(beforeCommit),[]);
 const pages=histories[id];
 return {earlier:pages?.earlier,hasEarlier:isEarlierWorkerHistoryAvailable(pages),loadEarlier,environmentUnavailable:environmentFailures[id]??false,conversation:pages?.latest,observation:observations[id],historyFailed:historyFailures[id]??false,observationFailed:observationFailures[id]??false,retry:()=>void readerRef.current?.retry(),refresh};
}

export function knownWorkerTaskStatusKey(status?:string){
 switch(status){
  case 'running':case 'working':return 'native.taskRunning';
  case 'completed':return 'native.taskFinished';
  case 'failed':return 'native.taskFailed';
  case 'cancelled':case 'canceled':case 'interrupted':case 'stopped':return 'native.taskInterrupted';
  case 'approval':case 'waiting_approval':case 'awaiting_approval':return 'native.taskApproval';
  case 'idle':return 'native.taskIdle';
  case 'sending':return 'chat.statusSending';
  case 'stopping':case 'interrupting':return 'chat.statusInterrupting';
  case 'unknown':return 'native.taskUnknown';
 }
}
export function workerTaskStatusKey(status?:string){
 return knownWorkerTaskStatusKey(status)??'native.taskUnknown';
}
export function WorkerTaskStatus({status}:{status?:string}){
 const {t}=useI18n();
 return <>{t(workerTaskStatusKey(status))}</>;
}
