import type {Artifact, Item, TaskConversation, TaskConversationMessage} from './backend/contract';

// Shared presentation. Turn identity groups rows and message identity joins
// versions of the same row.
export type WorkerMessage = {
 id:string;
 role:'user'|'assistant'|'tool'|'summary';
 turnKey?:string;
 phase?:string;
 tool?:Item;
 interactionNotice?:Item;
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

function projectItem(item:Item,stored?:WorkerMessage):WorkerMessage|undefined {
 if(!item.id)return;
 const id=item.historyId||`observed:${item.id}`;
 const artifacts=[...new Map([...(stored?.artifacts??[]),...(item.artifacts??[])].map(file=>[file.id,file])).values()];
 const base={id,turnKey:item.turnKey||stored?.turnKey,phase:item.workerPhase||stored?.phase,status:item.status||stored?.status,artifacts};
 if((item.kind==='activity'||item.kind==='tool')&&(item.workerTool||item.activity||item.text||item.details||artifacts.length)){
  const earlier=stored?.tool;
  const workerTool=item.workerTool&&earlier?.workerTool?{...earlier.workerTool,...item.workerTool}:item.workerTool??earlier?.workerTool;
  const tool=earlier?{...item,activity:item.activity??earlier.activity,workerTool,text:item.text||earlier.text,details:item.details||earlier.details}:item;
  return {...base,role:'tool',text:'',tool};
 }
 if(item.kind==='reasoningSummary'&&item.text.trim())return {...base,role:'summary',text:item.text};
 if(item.kind==='user'||item.kind==='assistant'){
  const text=stored&&historyCoversObservation(stored.text,item.text)?stored.text:item.text;
  if(text||artifacts.length)return {...base,role:item.kind,text};
 }
 if(artifacts.length)return {...base,role:'assistant',text:''};
}

// Keep canonical order. Insert rows seen only in observation before their next
// shared anchor, or append them if the observation extends the known history.
function mergeOrder(history:string[],observation:string[]):string[] {
 const known=new Set(history),before=new Map<string,string[]>();
 let pending:string[]=[];
 for(const id of observation){
  if(!known.has(id))pending.push(id);
  else if(pending.length){before.set(id,pending);pending=[];}
 }
 return [...history.flatMap(id=>[...(before.get(id)??[]),id]),...pending];
}

const workerTurnID=(row:WorkerMessage)=>row.turnKey?`turn:${row.turnKey}`:`message:${row.id}`;

function byTurn(rows:Iterable<WorkerMessage>,turnOf:(row:WorkerMessage)=>string):Map<string,string[]> {
 const groups=new Map<string,string[]>();
 for(const row of rows){
  const turn=turnOf(row),group=groups.get(turn);
  if(group)group.push(row.id);
  else groups.set(turn,[row.id]);
 }
 return groups;
}

export function workerMessages(conversation?:TaskConversation,items:Item[]=[]):WorkerMessage[] {
 const messages=new Map<string,WorkerMessage>();
 for(const message of conversation?.messages??[])for(const row of historical(message))messages.set(row.id,row);
 const history=new Map<string,WorkerMessage>();
 for(const item of conversation?.history?.items??[]){
  const row=projectItem(item,messages.get(item.historyId??''));
  if(row)history.set(row.id,row);
 }
 // Older owners may return only the messages. Preserve their order and join
 // any observation with the same native ID.
 if(!conversation?.history)for(const [id,row] of messages)history.set(id,row);

 const observed=new Map<string,WorkerMessage>();
 for(const item of items){
  if(item.kind==='approvalNotice')continue;
  const id=item.historyId||`observed:${item.id}`,stored=history.get(id);
  const row=projectItem(item,stored);
  if(!row)continue;
  // Bounded observations can arrive after a newer persisted completion.
  if(conversation?.history&&stored?.status&&!workerItemActive(stored.status)&&workerItemActive(row.status)){
   observed.set(id,{...stored,artifacts:row.artifacts});
  }else{
   observed.set(id,row);
  }
 }
 const turnOf=(row:WorkerMessage)=>{
  const stored=history.get(row.id);
  return workerTurnID(stored?.turnKey?stored:observed.get(row.id)??row);
 };
 const canonical=byTurn(history.values(),turnOf),current=byTurn(observed.values(),turnOf);
 const order=mergeOrder([...canonical.keys()],[...current.keys()]);
 const rows=order.flatMap(turn=>mergeOrder(canonical.get(turn)??[],current.get(turn)??[])
  .map(id=>{
   const row=(observed.get(id)??history.get(id))!;
   const turnKey=history.get(id)?.turnKey;
   return turnKey&&row.turnKey!==turnKey?{...row,turnKey}:row;
  }));
 const byID=new Map(rows.map(row=>[row.id,row]));
 const positions=new Map<string,WorkerMessage[]>();
 const start:WorkerMessage[]=[];
 for(const item of items){
  if(item.kind!=='approvalNotice')continue;
  const anchor=byID.get(item.interactionAfter??'');
  if(item.interactionAfter&&!anchor)continue;
  const entry:WorkerMessage={id:item.id,role:'assistant',text:'',artifacts:[],turnKey:anchor?.turnKey||item.turnKey,interactionNotice:item};
  if(!anchor){start.push(entry);continue;}
  const at=positions.get(anchor.id);
  if(at)at.push(entry);else positions.set(anchor.id,[entry]);
 }
 return [...start,...rows.flatMap(row=>[row,...(positions.get(row.id)??[])])];
}

export const workerItemActive=(status?:string)=>status==='working'||status==='running'||status==='inProgress'||status==='in_progress'||status==='pending';

export type WorkerTurn={key:string;turnKey:string;user?:WorkerMessage;body:WorkerMessage[]};

export function workerTurns(rows:WorkerMessage[]):WorkerTurn[] {
 const turns:WorkerTurn[]=[];
 let current:WorkerTurn|undefined;
 for(const row of rows){
  const key=workerTurnID(row);
  if(!current||current.key!==key){
   current={key,turnKey:row.turnKey??'',body:[]};
   turns.push(current);
   if(row.role==='user'){current.user=row;continue;}
  }
  current.body.push(row);
 }
 return turns;
}

// Always start at a turn boundary, so a growing latest turn keeps the same
// disclosure key and the user can read the whole process they opened.
export function workerTurnStart(rows:WorkerMessage[],start:number):number {
 const turn=rows[start]?.turnKey;
 if(!turn)return start;
 while(start>0&&rows[start-1].turnKey===turn)start--;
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
