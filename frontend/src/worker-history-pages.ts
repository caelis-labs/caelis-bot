import type {Item,TaskConversation} from './backend/contract';
import {workerItemIdentity,workerTurnStart} from './worker-messages.ts';

export type WorkerHistoryPages={
 latest:TaskConversation;
 earlier:TaskConversation[];
 remaining:TaskConversation[];
 before:string;
};

export function workerHistoryPageKey(page:TaskConversation){
 const first=page.history?.items[0];
 return first?workerItemIdentity(first):page.messages[0]?.id;
}

function selectItems(conversation:TaskConversation,items:Item[]):TaskConversation{
 const ids=new Set(items.map(workerItemIdentity));
 return {...conversation,messages:conversation.messages.filter(message=>ids.has(message.id)),
  history:{...conversation.history,items}};
}

// A native cursor can bisect a turn. Join only the matching boundary rows
// before applying observations, leaving the reader's pages and cursors intact.
export function workerDisplayPages(earlier:TaskConversation[]=[],latest?:TaskConversation){
 const pages:TaskConversation[]=[];
 for(let page of latest?[...earlier,latest]:earlier){
  const previous=pages.at(-1),left=previous?.history,right=page.history;
  const key=right?.items[0]?.turnKey;
  if(previous&&left&&right&&key&&left.items.at(-1)?.turnKey===key){
   const start=workerTurnStart(left.items,left.items.length-1);
   const items=left.items.slice(start);
   const tail=selectItems(previous,items);
   pages.pop();
   if(start)pages.push(selectItems(previous,left.items.slice(0,start)));
   page={...page,messages:[...tail.messages,...page.messages],history:{...right,
    items:[...items,...right.items],
    elapsedMs:{...left.elapsedMs,...right.elapsedMs},
    turnStatuses:{...left.turnStatuses,...right.turnStatuses}}};
  }
  pages.push(page);
 }
 return {latest:latest?pages.pop():undefined,earlier:pages};
}

// An older peer can still return a single transcript. Slice once per read,
// preserving its original order and turn boundaries.
function legacyPages(conversation:TaskConversation,shown:number):WorkerHistoryPages{
 const items=conversation.history?.items;
 const rows=items??conversation.messages;
 const pages:TaskConversation[]=[];
 let end=rows.length;
 while(end>0){
  const start=workerTurnStart(rows,Math.max(0,end-40));
  pages.push(items?selectItems(conversation,items.slice(start,end)):{...conversation,messages:conversation.messages.slice(start,end)});
  end=start;
 }
 const latest=pages.shift()??conversation;
 return {latest,earlier:pages.splice(0,shown).reverse(),remaining:pages,before:''};
}

export function updateWorkerHistory(previous:WorkerHistoryPages|undefined,next:TaskConversation,bridge:TaskConversation[]=[]):WorkerHistoryPages{
 if(!next.history?.paged)return legacyPages(next,previous?.earlier.length??0);
 if(!previous?.latest.history?.paged||!previous.latest.history.items.length)return {latest:next,earlier:[],remaining:[],before:next.history.before??''};
 if(bridge.length){
  const refreshed=new Set(bridge.flatMap(page=>page.history?.items.map(workerItemIdentity)??[]));
  const earlier:TaskConversation[]=[];
  // The bridge rereads a contiguous suffix. Its first page can start inside
  // a turn, so only a shared row establishes where to replace cached history.
  for(const page of [...previous.earlier,previous.latest]){
   const items=page.history?.items;
   const overlap=items?.findIndex(item=>refreshed.has(workerItemIdentity(item)))??-1;
   if(overlap<0){earlier.push(page);continue;}
   if(overlap>0&&items)earlier.push(selectItems(page,items.slice(0,overlap)));
   break;
  }
  return {...previous,earlier:[...earlier,...bridge],latest:next};
 }
 const firstIncoming=workerHistoryPageKey(next);
 const oldItems=previous.latest.history.items;
 const firstOverlap=oldItems.findIndex(item=>workerItemIdentity(item)===firstIncoming);
 // The native cursor of the initial head still precedes all retained pages.
 const nextIDs=new Set(next.history.items.map(workerItemIdentity));
 const prefix=firstOverlap>=0?oldItems.slice(0,firstOverlap):oldItems.filter(item=>!nextIDs.has(workerItemIdentity(item)));
 const displaced=prefix.length?[selectItems(previous.latest,prefix)]:[];
 // A native read can grow back to a wider window after an oversized page.
 const expanded=firstOverlap<0&&oldItems.some(item=>nextIDs.has(workerItemIdentity(item)));
 const earlier=expanded?previous.earlier.flatMap(page=>{
  const items=page.history?.items;
  if(!items)return [page];
  const kept=items.filter(item=>!nextIDs.has(workerItemIdentity(item)));
  if(kept.length===items.length)return [page];
  return kept.length?[selectItems(page,kept)]:[];
 }):previous.earlier;
 return {...previous,earlier:[...earlier,...displaced],latest:next,
  before:expanded&&!earlier.length?next.history.before??'':previous.before};
}

export function isEarlierWorkerHistoryAvailable(pages?:WorkerHistoryPages){
 return !!(pages?.before||pages?.remaining.length);
}

export function prependWorkerHistory(pages:WorkerHistoryPages,page:TaskConversation):WorkerHistoryPages{
 return {...pages,earlier:workerHistoryPageKey(page)?[page,...pages.earlier]:pages.earlier,before:page.history?.before??'',remaining:pages.remaining.slice(1)};
}

// Native cursors can pass lifecycle-only turns. Skip empty presentation pages
// without exposing a dead end or treating a repeated cursor as progress.
export async function readWorkerHistoryPage(before:string,read:(before:string)=>Promise<TaskConversation>){
 const tried=new Set<string>();
 for(;;){
  if(tried.has(before))throw new Error('worker_history_boundary_changed');
  tried.add(before);
  const page=await read(before);
  if(before&&!page.history?.paged)throw new Error('worker_history_page_unavailable');
  const next=page.history?.before;
  if(next&&tried.has(next))throw new Error('worker_history_boundary_changed');
  if(!page.history?.paged||!next||workerHistoryPageKey(page))return page;
  before=next;
 }
}

// If a suspended reader missed more than a page of turns, follow the new
// cursor back to the old head before publishing a disconnected window.
export async function connectWorkerHistory(previous:TaskConversation|undefined,next:TaskConversation,read:(before:string)=>Promise<TaskConversation>){
 const known=previous?.history?.paged?previous.history.items.map(workerItemIdentity):undefined;
 if(!known?.length||!next.history?.paged)return [];
 const old=new Set(known),pages:TaskConversation[]=[];
 let page=next;
 const cursors=new Set<string>();
 while(page.history?.items.length&&!page.history.items.some(item=>old.has(workerItemIdentity(item)))){
  const before=page.history.before;
  if(!before||cursors.has(before))throw new Error('worker_history_boundary_changed');
  cursors.add(before);
  page=await read(before);
  if(!page.history?.paged)throw new Error('worker_history_boundary_changed');
  if(page.history.items.some(item=>old.has(workerItemIdentity(item)))){
   const items=page.history.items;
   let overlap=items.length-1;
   while(!old.has(workerItemIdentity(items[overlap])))overlap--;
   // A pending input and its settled version have the same ID. Replace the
   // overlapping turn from native history, including any retracted activity.
   const turn=items[overlap].turnKey;
   while(overlap>0&&turn&&items[overlap-1].turnKey===turn)overlap--;
   pages.unshift(selectItems(page,items.slice(overlap)));
   break;
  }
  pages.unshift(page);
 }
 return pages;
}
