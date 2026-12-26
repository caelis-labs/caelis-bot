import type {Item,TaskConversation,WorkerTaskObservation} from './backend/contract';
import {exactWorkerInput,historyCoversObservation,mergeWorkerOrder,positionedWorkerInput,workerItemActive,workerItemIdentity} from './worker-messages.ts';
import {workerTitleIdentity} from './worker-title.ts';

// A renderer-only marker for a bounded legacy view without an ordered transcript.
export type WorkerObservation=WorkerTaskObservation&{windowStartsAt?:string};

// Existing poll cadences provide the retry delay. One missed read stays silent.
export function workerReadFailure(report:(failed:boolean)=>void){
 let failures=0;
 return {
  fail(){if(failures<2&&++failures===2)report(true);},
  recover(){failures=0;report(false);},
 };
}

export const workerTerminal=new Set(['completed','failed','cancelled','canceled','interrupted','stopped']);

// A missing collection from an older host must not crash polling or erase text
// already observed. An explicit empty array remains an authoritative empty view.
function normalizeWorkerObservation(value:WorkerTaskObservation,lastRows:Item[]=[]):WorkerTaskObservation {
 if(!value?.task||typeof value.task.status!=='string')throw new Error('worker_observation_unavailable');
 return {...value,items:Array.isArray(value.items)?value.items:lastRows};
}

// This is a bounded presentation cache, not an event log or execution fact.
// History replaces an observed message only through its exact native key.
export function retainWorkerOutput(previous:Item[],current:Item[],history?:TaskConversation,preserveOrder=false):Item[] {
 const read=new Map((history?.messages??[]).map(message=>[message.id,message]));
 const merged=new Map<string,Item>();
 for(const item of preserveOrder?reconcileWorkerWindow(previous,current):[...previous,...current]){
  const final=item.historyId?read.get(item.historyId):undefined;
  const filesCovered=!(item.artifacts??[]).some(file=>!final?.artifacts?.some(stored=>stored.id===file.id));
  if(!preserveOrder&&!item.workerTool&&(!item.activity||item.kind==='assistant')&&final&&filesCovered&&historyCoversObservation(final.text,item.text)){merged.delete(item.id);continue;}
  if(!preserveOrder&&!item.workerTool&&!item.activity&&final&&filesCovered&&item.status!=='inProgress'&&!item.text.startsWith(final.text)){merged.delete(item.id);continue;}
  merged.set(item.id,item);
 }
 const notices=[...merged.values()].filter(item=>item.kind==='approvalNotice');
 let bytes=0;
 const bounded:Item[]=[];
 for(const item of [...merged.values()].reverse()){
  if(item.kind==='approvalNotice')continue;
  const size=new TextEncoder().encode(JSON.stringify(item)).length;
  if(size>512*1024)continue;
  if(bounded.length>=200||bytes+size>512*1024)break;
  bytes+=size;bounded.push(item);
 }
 return [...bounded.reverse(),...notices];
}

function reconcileWorkerWindow(previous:Item[],current:Item[]):Item[] {
 const items=new Map(previous.map(item=>[item.id,item]));
 const relocated=new Set<string>();
 for(const item of current){
  const prior=items.get(item.id);
  if(prior?.turnKey&&item.turnKey&&prior.turnKey!==item.turnKey){
   if(!positionedWorkerInput(item)||prior.kind!=='user')continue;
   relocated.add(item.id);
  }
  if(prior&&exactWorkerInput(prior)&&exactWorkerInput(item)&&prior.turnKey===item.turnKey&&
   (prior.status==='completed'||prior.status==='rejected')&&item.status==='unknown')continue;
  if(prior?.status&&!workerItemActive(prior.status)&&workerItemActive(item.status))continue;
  items.set(item.id,item);
 }
 return mergeWorkerOrder(previous.filter(item=>!relocated.has(item.id)).map(item=>item.id),[...new Set(current.map(item=>item.id))])
  .map(id=>items.get(id)!);
}

// A native page scopes the hot overlay. Older observations can overlap many
// pages and are not entitled to introduce a second copy of their turns.
export function observationForHistory(items:Item[],history?:TaskConversation,activeTurn?:string){
 const page=history?.history;
 if(!page?.paged||!page.items.length)return items;
 const turns=new Set(page.items.map(item=>item.turnKey).filter(Boolean));
 const members=new Set(page.items.map(workerItemIdentity));
 return items.filter(item=>item.kind==='approvalNotice'||members.has(workerItemIdentity(item))||
  !!item.turnKey&&(turns.has(item.turnKey)||item.turnKey===activeTurn)||
  exactWorkerInput(item)&&['pending','unknown','rejected'].includes(item.status));
}

function needsTimelineRead(previous:Item[],current:Item[],retained:Item[],history?:TaskConversation){
 const originalRows=(items:Item[])=>items.filter(item=>item.id&&item.kind!=='approvalNotice');
 const persisted=new Map((history?.history?.items??[]).map(item=>[workerItemIdentity(item),item]));
 const retainedIDs=new Set(retained.map(workerItemIdentity));
 const before=originalRows(previous),incoming=originalRows(current);
 const covered=(item:Item)=>{
  const original=persisted.get(workerItemIdentity(item));
  if(!original||item.turnKey&&original.turnKey&&item.turnKey!==original.turnKey)return false;
  if(workerItemActive(item.status)&&!workerItemActive(original.status)&&original.status)return true;
  const content=item.workerTool?.output||item.text;
  return item.status===original.status&&(!content||historyCoversObservation(original.workerTool?.output||original.text||'',content));
 };
 if(reconcileWorkerWindow(before,incoming).some(item=>!retainedIDs.has(workerItemIdentity(item))&&!covered(item)))return true;
 // Non-overlapping windows can skip an unseen tool or message boundary.
 if(!before.length||!incoming.length)return false;
 const previousIDs=new Set(before.map(workerItemIdentity));
 return !incoming.some(item=>previousIDs.has(workerItemIdentity(item))||persisted.has(workerItemIdentity(item)));
}

type PendingTimeline={before:Item[];current:Item[];projection:WorkerObservation};

function settledRows(items:Item[]){
 return JSON.stringify(items.flatMap(item=>{
  if((item.kind==='user'||item.kind==='assistant')&&item.status==='completed')return [[item.id,item.text,item.artifacts]];
  // A native command can settle after its turn. Reload the persisted order
  // when that result appears, while ordinary output deltas stay live-only.
  if((item.kind==='tool'||item.kind==='activity')&&(workerTerminal.has(item.status)||item.status==='declined'))return [[item.id,item.status]];
  return [];
 }));
}

// One reader belongs to one mounted task view. Reads are bounded by transport;
// failures retain the caller's last successful projection and always free the
// in-flight guard so the next scheduled read can recover.
export function createWorkerOutputReader(io:{
 id:string;
 readHistory:(id:string)=>Promise<TaskConversation>;
 readObservation:(id:string)=>Promise<WorkerTaskObservation>;
 observation:(value:WorkerObservation)=>void;
 history:(value:TaskConversation)=>void;
 environmentUnavailable?:(unavailable:boolean)=>void;
 observationFailed:(failed:boolean)=>void;
 observationStale?:(stale:boolean)=>void;
 historyFailed:(failed:boolean)=>void;
 initialObservation?:WorkerObservation;
 initialHistory?:TaskConversation;
 now?:()=>number;
 stableReads?:boolean;
}) {
 let live=true,observing=false,historySettled=false,lastHistory=-Infinity,completedRevision='',status='';
 let previous=io.initialObservation,lastTranscript=io.initialHistory,unavailable=false,visibleRevision="",historyRequestedFor="";
 let observedRows:Item[]|undefined;
 let pendingTimeline:PendingTimeline|undefined;
 let readingHistory:Promise<boolean>|undefined;
 let historyRefresh=0,refreshedHistory=0;
 let historyReadFailed=false,timelineFailed=false;
 const observationFailure=workerReadFailure(io.observationFailed);
 const historyFailure=workerReadFailure(failed=>{historyReadFailed=failed;io.historyFailed(failed||timelineFailed);});
 const timelineFailure=workerReadFailure(failed=>{timelineFailed=failed;io.historyFailed(failed||historyReadFailed);});
 const historyContains=(id:string)=>lastTranscript?.history?.items?.some(item=>workerItemIdentity(item)===id);
 const unavailableError=(error:unknown)=>{
  if(!(error instanceof Error)||error.message!=='original_machine_unavailable')return false;
  unavailable=true;io.environmentUnavailable?.(true);
  return true;
 };
 const acceptObservation=()=>{
  io.environmentUnavailable?.(false);
  io.observationStale?.(false);
  observationFailure.recover();
 };
 const publishTimeline=(next:WorkerObservation)=>{
  pendingTimeline=undefined;
  timelineFailure.recover();
  const completed=settledRows(next.items);
  if(completedRevision&&completedRevision!==completed)historySettled=false;
  completedRevision=completed;
  if(!workerTerminal.has(next.task.status)||status!==next.task.status)historySettled=false;
  status=next.task.status;previous=next;
  io.observation(next);
 };
 // Only the newest observation may fill a gap. A history read can span
 // multiple polls, so never capture one poll's controls in its continuation.
 const reconcileTimeline=()=>{
  if(!pendingTimeline)return;
  const {before,current,projection}=pendingTimeline;
  if(needsTimelineRead(before,current,projection.items,lastTranscript)){
   if(lastTranscript?.history){timelineFailure.fail();return;}
   // Older owners can supply a bounded observation and chat messages only.
   const first=projection.items.find(item=>item.kind!=='approvalNotice');
   if(first)projection.windowStartsAt=workerItemIdentity(first);
  }
  publishTimeline(projection);
 };
 // A poll may start a history read, but subsequent polls must never queue
 // behind it. The history owner reconciles the single pending projection.
 const requestTimeline=async()=>{if(!readingHistory)await history(true);};
 const observe=async()=>{
  if(!live||observing||unavailable)return;
  observing=true;
  try{
   const value=await io.readObservation(io.id);
   if(!live||unavailable)return;
   // Only native rows can establish overlap. Reusing the merged projection
   // here would manufacture an anchor on a controls-only observation.
   const next=normalizeWorkerObservation(value,observedRows??previous?.items);
   if(next.task.id!==io.id)throw new Error('worker_observation_identity_changed');
   observedRows=next.items;
   const fingerprint=io.stableReads&&next.revision?JSON.stringify([next.revision,next.task.status,next.task.statusCurrent,workerTitleIdentity(next.task),next.activeTurnKey,next.approvals,next.questions,next.canContinue,next.steerToken,next.task.canPromptWhileActive,next.stopToken,next.pendingFollowup,next.followupReceipt,next.items.filter(item=>item.kind==='approvalNotice').map(item=>[item.id,item.status])]):'';
   // A continuation can start and finish between observations. In that case
   // the active-turn overlay is absent and the old page still looks complete.
   const latestInput=next.items.filter(item=>item.kind==='user'&&item.historyId).at(-1);
   const missingInput=io.stableReads&&latestInput&&lastTranscript?.history?.paged&&!historyContains(workerItemIdentity(latestInput));
   if(fingerprint&&fingerprint===visibleRevision){
    acceptObservation();
    if(pendingTimeline)return requestTimeline();
    if(missingInput||previous?.windowStartsAt&&lastTranscript?.history&&!historyContains(previous.windowStartsAt))void history(true);
    timelineFailure.recover();
    return;
   }
   const before=observationForHistory(previous?.items??[],lastTranscript,previous?.activeTurnKey),current=observationForHistory(next.items,lastTranscript,next.activeTurnKey);
   const retained=retainWorkerOutput(before,current,lastTranscript,io.stableReads);
   const first=retained.find(item=>item.kind!=='approvalNotice');
   let windowStartsAt=previous?.windowStartsAt;
   if(!before.length&&first&&(first.kind==='tool'||first.kind==='activity'))windowStartsAt=workerItemIdentity(first);
   if(windowStartsAt&&historyContains(windowStartsAt))windowStartsAt=undefined;
   const needsHistory=io.stableReads&&needsTimelineRead(before,current,retained,lastTranscript);
   const projection={...next,items:retained,windowStartsAt};
   visibleRevision=fingerprint;
   acceptObservation();
   if(needsHistory){
    // Keep the last ordered timeline during a pending, failed or throttled
    // history read. Controls still receive the current native observation.
    pendingTimeline={before,current,projection};
    io.observation({...next,items:before,windowStartsAt:previous?.windowStartsAt});
    return requestTimeline();
   }
   if(missingInput||windowStartsAt&&lastTranscript?.history){
    // The first live window can arrive before a canonical read covers its edge.
    void history(true);
   }
   publishTimeline(projection);
  }catch(error){
   if(live&&!unavailable){
    io.observationStale?.(true);
    if(unavailableError(error))io.observationFailed(true);
    else observationFailure.fail();
   }
  }finally{observing=false;}
 };
 const historyGeneration=()=>workerTerminal.has(status)?status+':'+completedRevision:previous?.activeTurnKey??'active';
 const history=(refreshWindow=false):Promise<boolean>=>{
  if(readingHistory)return refreshWindow?readingHistory:Promise.resolve(false);
  const now=(io.now??Date.now)();
  const generation=historyGeneration();
  const refresh=historyRefresh;
  if(!live||unavailable||now-lastHistory<2500||!refreshWindow&&refresh===refreshedHistory&&
   (historySettled||io.stableReads&&historyRequestedFor===generation))return Promise.resolve(false);
  lastHistory=now;
  const read=async()=>{
   try{
    const value=await io.readHistory(io.id);
    if(!live||unavailable)return false;
    if(!value||!Array.isArray(value.messages))throw new Error('worker_history_unavailable');
    lastTranscript=value;
    if(value.history?.paged||!io.stableReads||!workerTerminal.has(status)||workerTerminal.has(value.status)){
     // Observation may have identified the active turn while this page was
     // in flight. A page already containing it needs no second startup read.
     const active=previous?.activeTurnKey;
     historyRequestedFor=active&&value.history?.paged&&value.history.items.some(item=>item.turnKey===active)?historyGeneration():generation;
    }
    io.history(value);
    refreshedHistory=refresh;
    io.environmentUnavailable?.(false);
    historyFailure.recover();
    historySettled=generation===historyGeneration()&&(value.history?.paged||workerTerminal.has(value.status))&&workerTerminal.has(status);
    reconcileTimeline();
    return true;
   }catch(error){
    if(live&&!unavailable){
     if(unavailableError(error))io.historyFailed(true);
     else{
      // A failed forced read invalidates the last successful generation too.
      // An unchanged live observation cannot satisfy that history read.
      historyRefresh++;
      if(lastTranscript)historyFailure.fail();
      else {historyReadFailed=true;io.historyFailed(true);}
     }
    }
    return false;
   }
  };
  readingHistory=read().finally(()=>{readingHistory=undefined;});
  return readingHistory;
 };
 // History can traverse several native pages. It must not hold live updates
 // behind that read, and neither channel may overlap its own previous request.
 const read=async()=>{
  const opening=lastHistory===-Infinity;
  const [,loaded]=await Promise.all([observe(),history()]);
  if(!live||unavailable||!opening||!loaded||!io.stableReads||!workerTerminal.has(status)||
   lastTranscript?.status!==status||!lastTranscript.history?.paged||!observedRows)return;
  // The first parallel read starts before observation establishes a generation.
  // The latest page can omit older turns when it has a cursor for them.
  // Rows from a new continuation must still trigger a read.
  const newestInput=lastTranscript.history.before?observedRows.filter(row=>row.kind==='user'&&row.turnKey&&row.historyId).at(-1):undefined;
  const currentRows=newestInput?observedRows.slice(observedRows.indexOf(newestInput)):observedRows;
  if((!lastTranscript.history.items.length||currentRows.some(row=>row.kind!=='approvalNotice'))&&
   !needsTimelineRead([],currentRows,[],lastTranscript)){
   historyRequestedFor=historyGeneration();
   historySettled=true;
  }
 };
 const reconnect=()=>{
  // A stream can reconnect while an older read is still in flight. Preserve
  // this refresh until a read started after the reconnect actually succeeds.
  historyRefresh++;
  return read();
 };
 return {read,refresh:observe,reconnect,close:()=>{live=false;}};
}
