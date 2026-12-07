import type {Item,TaskConversation} from './backend/contract';
import {workerItemIdentity} from './worker-messages.ts';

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

// An older peer can still return a single transcript. Slice once per read,
// preserving its original order and turn boundaries.
function legacyPages(conversation:TaskConversation,shown:number):WorkerHistoryPages{
 const items=conversation.history?.items;
 const pages:TaskConversation[]=[];
 let end=items?.length??conversation.messages.length;
 while(end>0){
  let start=Math.max(0,end-40);
  if(items){
   const turn=items[start].turnKey;
   while(start>0&&turn&&items[start-1].turnKey===turn)start--;
  }
  pages.push(items?selectItems(conversation,items.slice(start,end)):{...conversation,messages:conversation.messages.slice(start,end)});
  end=start;
 }
 const latest=pages.shift()??conversation;
 return {latest,earlier:pages.splice(0,shown).reverse(),remaining:pages,before:''};
}

export function updateWorkerHistory(previous:WorkerHistoryPages|undefined,next:TaskConversation,bridge:TaskConversation[]=[]):WorkerHistoryPages{
 if(!next.history?.paged)return legacyPages(next,previous?.earlier.length??0);
 if(!previous?.latest.history?.paged||!previous.latest.history.items.length)return {latest:next,earlier:[],remaining:[],before:next.history.before??''};
 const firstIncoming=workerHistoryPageKey(next);
 const oldItems=previous.latest.history.items;
 const firstOverlap=oldItems.findIndex(item=>workerItemIdentity(item)===firstIncoming);
 // The native cursor of the initial head still precedes all retained pages.
 const nextIDs=new Set(next.history.items.map(workerItemIdentity));
 const prefix=firstOverlap>=0?oldItems.slice(0,firstOverlap):oldItems.filter(item=>!nextIDs.has(workerItemIdentity(item)));
 const displaced=prefix.length?[selectItems(previous.latest,prefix)]:[];
 // A native read can grow back to a wider window after an oversized page.
 const expanded=firstOverlap<0&&prefix.length<oldItems.length;
 const earlier=expanded?previous.earlier.flatMap(page=>{
  const items=page.history?.items;
  if(!items?.some(item=>nextIDs.has(workerItemIdentity(item))))return [page];
  const kept=items.filter(item=>!nextIDs.has(workerItemIdentity(item)));
  return kept.length?[selectItems(page,kept)]:[];
 }):previous.earlier;
 return {...previous,earlier:[...earlier,...displaced,...bridge],latest:next,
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
   let lastOverlap=page.history.items.length-1;
   while(!old.has(workerItemIdentity(page.history.items[lastOverlap])))lastOverlap--;
   const gap=page.history.items.slice(lastOverlap+1);
   if(gap.length)pages.unshift(selectItems(page,gap));
   break;
  }
  pages.unshift(page);
 }
 return pages;
}
