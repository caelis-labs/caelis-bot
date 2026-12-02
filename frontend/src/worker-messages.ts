import type {Artifact, Item, TaskConversation, TaskConversationMessage} from './backend/contract';

// Presentation protocol shared by both Worker surfaces. Only Runtime-provided
// message identities join history and observation; prose and TurnKey never do.
export type WorkerMessage = {
 id:string;
 role:'user'|'assistant'|'tool'|'summary';
 turnKey?:string;
 phase?:string;
 tool?:Item;
 text:string;
 status?:string;
 artifacts:Artifact[];
};

// Existing Runtime observation bounds: Codex keeps 16,000 runes plus an
// ellipsis; Caelis keeps the final 128 KiB at a UTF-8 boundary. A full history
// row for the same native ID must not shrink back to that bounded projection.
export function historyCoversObservation(full:string,observed:string):boolean {
 if(full.startsWith(observed))return true;
 if(full.length>observed.length-1&&observed.endsWith('…')&&Array.from(observed).length===16001&&full.startsWith(observed.slice(0,-1)))return true;
 if(observed.length>=((128<<10)-3)/3&&full.endsWith(observed)){
  const bytes=new TextEncoder().encode(observed).length;
  return bytes>=(128<<10)-3&&bytes<=(128<<10);
 }
 return false;
}

function historical(message:TaskConversationMessage):WorkerMessage[] {
 const chat=message.role==='user'||message.role==='assistant';
 return message.id && (chat||message.artifacts?.length)
  ?[{...message,role:chat?message.role as WorkerMessage['role']:'assistant',text:chat?message.text:'',status:'completed',artifacts:message.artifacts??[]}]:[];
}

export function workerMessages(conversation?:TaskConversation,items:Item[]=[],includeTools=false):WorkerMessage[] {
 const history=new Map<string,WorkerMessage>();
 for(const message of conversation?.messages??[])for(const row of historical(message))history.set(row.id,row);
 if(includeTools)return orderedWorkerMessages(history,items);
 const live=new Map<string,WorkerMessage>();
 for(const item of items){
  const message=['user','assistant'].includes(item.kind);
  // Tool/activity prose stays hidden, but its host-validated files are still
  // task output. Native history does not necessarily include these items.
  if(!item.id||!message&&!item.artifacts?.length)continue;
  const id=item.historyId||`observed:${item.id}`;
  const row:WorkerMessage={id,role:message?item.kind as WorkerMessage['role']:'assistant',text:message?item.text:'',status:item.status,artifacts:item.artifacts??[]};
  const final=history.get(id);
  // History supplies full completed text (the live window may be truncated).
  // A resumed native message may extend its previous completed history row.
  if(final){
   const growing=item.status==='inProgress'&&!historyCoversObservation(final.text,row.text);
   const extended=row.text!==final.text&&row.text.startsWith(final.text);
   row.artifacts=[...new Map([...final.artifacts,...row.artifacts].map(file=>[file.id,file])).values()];
   if(!growing&&!extended){history.set(id,{...final,artifacts:row.artifacts});continue;}
  }
  live.set(id,row);
 }
 // Live messages can be interleaved with completed history (e.g. a steering
 // user input after an unfinished reply). Place them before their next exact
 // native anchor rather than appending every live row after history.
 const before=new Map<string,WorkerMessage[]>();
 const tail:WorkerMessage[]=[];
 let pending:WorkerMessage[]=[];
 for(const item of items){
  const id=item.historyId||`observed:${item.id}`;
  if(history.has(id)){
   if(pending.length){before.set(id,[...(before.get(id)??[]),...pending]);pending=[];}
  }else if(live.has(id)){pending.push(live.get(id)!);live.delete(id);}
 }
 tail.push(...pending);
 const rows:WorkerMessage[]=[];
 for(const [id,message] of history){rows.push(...(before.get(id)??[]),live.get(id)??message);}
 return [...rows,...tail];
}

// The original observation owns the process order. History can contribute
// longer text and older rows through exact message identities, never by prose.
function orderedWorkerMessages(history:Map<string,WorkerMessage>,items:Item[]):WorkerMessage[] {
 const observed=new Map<string,WorkerMessage>();
 for(const item of items){
  if(!item.id)continue;
  const id=item.historyId||`observed:${item.id}`;
  const stored=history.get(id);
  const artifacts=[...new Map([...(stored?.artifacts??[]),...(item.artifacts??[])].map(file=>[file.id,file])).values()];
  const base={id,turnKey:item.turnKey,phase:item.workerPhase,status:item.status,artifacts};
  if((item.kind==='activity'||item.kind==='tool')&&(item.workerTool||item.activity||item.text||item.details||artifacts.length)){
   observed.set(id,{...base,role:'tool',text:'',tool:item});
  }else if(item.kind==='reasoningSummary'){
   if(item.text.trim())observed.set(id,{...base,role:'summary',text:item.text});
  }else if(item.kind==='user'||item.kind==='assistant'){
   const text=stored&&historyCoversObservation(stored.text,item.text)?stored.text:item.text;
   if(text||artifacts.length)observed.set(id,{...base,role:item.kind,text});
  }else if(artifacts.length){
   observed.set(id,{...base,role:'assistant',text:''});
  }
 }
 const before=new Map<string,WorkerMessage[]>();
 let pending:WorkerMessage[]=[],anchored=false;
 for(const row of history.values()){
  if(!observed.has(row.id)){pending.push(row);continue;}
  anchored=true;
  if(pending.length){before.set(row.id,pending);pending=[];}
 }
 // Unanchored older history from a host that didn't expose native keys
 // remains available as plain messages before the bounded observation.
 const rows=anchored?[]:[...pending];
 for(const row of observed.values())rows.push(...(before.get(row.id)??[]),row);
 return anchored?[...rows,...pending]:rows;
}

export const workerItemActive=(status?:string)=>status==='working'||status==='running'||status==='inProgress'||status==='in_progress'||status==='pending';

export type WorkerTurn={key:string;turnKey:string;user?:WorkerMessage;body:WorkerMessage[]};

export function workerTurns(rows:WorkerMessage[]):WorkerTurn[] {
 const turns:WorkerTurn[]=[];
 let current:WorkerTurn|undefined;
 for(const row of rows){
  if(!row.turnKey||!current||row.turnKey!==current.turnKey||row.role==='user'){
   current={key:row.id,turnKey:row.turnKey??'',body:[]};
   turns.push(current);
  }
  if(row.role==='user')current.user=row;
  else current.body.push(row);
 }
 return turns;
}

// Always start at a turn boundary, so a growing latest turn keeps the same
// disclosure key and the user can read the whole process they opened.
export function workerTurnStart(rows:WorkerMessage[],start:number):number {
 const turn=rows[start]?.turnKey;
 if(!turn)return start;
 while(start>0&&rows[start].role!=='user'&&rows[start-1].turnKey===turn)start--;
 return start;
}

export function workerTurnSections(turn:WorkerTurn,active:boolean):{process:WorkerMessage[];visible:WorkerMessage[]} {
 const final=turn.body.findIndex(row=>row.phase==='final_answer');
 if(final>=0)return {process:turn.body.slice(0,final),visible:turn.body.slice(final)};
 if(active||turn.body.some(row=>row.tool||row.role==='summary'||row.phase==='commentary')){
  // A legacy or interrupted reply can have no provider-proven final phase.
  // Leave its trailing unclassified prose accessible outside the disclosure.
  let boundary=turn.body.length;
  if(!active)while(boundary>0&&turn.body[boundary-1].role==='assistant'&&!turn.body[boundary-1].phase)boundary--;
  return {process:turn.body.slice(0,boundary),visible:turn.body.slice(boundary)};
 }
 return {process:[],visible:turn.body};
}

// While reading history, appending output must not slide the start of the
// rendered window. The anchor is an original message ID, never its text/index.
export function workerMessageStart(messages:Pick<WorkerMessage,'id'>[],limit:number,startID?:string):number {
 const anchored=startID?messages.findIndex(message=>message.id===startID):-1;
 return anchored>=0?anchored:Math.max(0,messages.length-limit);
}

// The first observation is already history. Pace only newly received prefixes
// after that baseline; terminal output and corrections always render directly.
export function workerLiveReplies(previous:readonly WorkerMessage[]|undefined,next:readonly WorkerMessage[],live:ReadonlySet<string>):Set<string> {
 const result=new Set<string>();
 if(!previous)return result;
 const before=new Map(previous.map(message=>[message.id,message]));
 for(const message of next){
  if(message.role!=='assistant'||message.status!=='inProgress')continue;
  const old=before.get(message.id);
  if(live.has(message.id)||!old||message.text.length>old.text.length&&message.text.startsWith(old.text))result.add(message.id);
 }
 return result;
}


// Adjacent invocations share a disclosure without moving them past prose or a
// turn boundary. The first item's original key keeps expansion stable on deltas.
export function groupWorkerTimeline(rows:WorkerMessage[]):WorkerMessage[][] {
 const groups:WorkerMessage[][]=[];
 for(const row of rows){
  const previous=groups.at(-1);
  const turn=row.turnKey||row.tool?.turnKey;
  if(row.tool&&turn&&previous?.[0].tool&&(previous[0].turnKey||previous[0].tool.turnKey)===turn&&toolInvocation(row)&&toolInvocation(previous[0]))previous.push(row);
  else groups.push([row]);
 }
 return groups;
}

function toolInvocation(row:WorkerMessage):boolean {
 const kind=row.tool?.workerTool?.kind||row.tool?.activity?.kind;
 return kind!=='plan'&&kind!=='terminal'&&kind!=='compact';
}
