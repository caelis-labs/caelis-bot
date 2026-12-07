import {useCallback, useEffect, useRef, useState} from 'react';
import type {TaskConversation, WorkerTaskObservation} from './backend/contract';
import {useI18n} from './i18n';
import {createWorkerOutputReader,type WorkerObservation} from './worker-output-read';

const retain=<T,>(old:Record<string,T>,id:string,value:T)=>Object.fromEntries([...Object.entries(old).filter(([key])=>key!==id).slice(-4),[id,value]]);

// Both surfaces read the original Manager route. A failed history read does not
// turn completed work into an empty successful transcript or erase cached text.
const retainFlag=(old:Record<string,boolean>,id:string,value:boolean)=>(old[id]??false)===value?old:retain(old,id,value);

export function useWorkerOutput(id:string,active:boolean,readHistory:(id:string)=>Promise<TaskConversation>,readObservation:(id:string)=>Promise<WorkerTaskObservation>,statusHint?:string,stableReads=false){
 const [histories,setHistories]=useState<Record<string,TaskConversation>>({}),[observations,setObservations]=useState<Record<string,WorkerObservation>>({});
 const [environmentFailures,setEnvironmentFailures]=useState<Record<string,boolean>>({});
 const [historyFailures,setHistoryFailures]=useState<Record<string,boolean>>({}),[observationFailures,setObservationFailures]=useState<Record<string,boolean>>({});
 const readerRef=useRef<ReturnType<typeof createWorkerOutputReader>>(undefined);
 useEffect(()=>{
  if(!active||!id)return;
  setHistoryFailures(old=>retainFlag(old,id,false));setObservationFailures(old=>retainFlag(old,id,false));
  const reader=createWorkerOutputReader({id,stableReads,readHistory,readObservation,initialHistory:histories[id],initialObservation:observations[id],
   environmentUnavailable:value=>setEnvironmentFailures(old=>retainFlag(old,id,value)),
   observation:next=>setObservations(old=>retain(old,id,next)),history:next=>setHistories(old=>retain(old,id,next)),
   observationFailed:failed=>setObservationFailures(old=>retainFlag(old,id,failed)),historyFailed:failed=>setHistoryFailures(old=>retainFlag(old,id,failed))});
  readerRef.current=reader;
  // Let a strict-mode setup/teardown release the reader before any I/O.
  const start=window.setTimeout(()=>void reader.read(),0);
  const timer=window.setInterval(()=>void reader.read(),1000);
  return()=>{readerRef.current=undefined;reader.close();window.clearTimeout(start);window.clearInterval(timer);};
 },[id,active,readHistory,readObservation,statusHint,stableReads]);
 const refresh=useCallback(()=>void readerRef.current?.refresh(),[]);
 return {environmentUnavailable:environmentFailures[id]??false,conversation:histories[id],observation:observations[id],historyFailed:historyFailures[id]??false,observationFailed:observationFailures[id]??false,retry:()=>void readerRef.current?.retry(),refresh};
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
