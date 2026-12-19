import type {Artifact, ChatLink, Item, TaskConversation, TaskConversationMessage} from './backend/contract';

// Shared presentation. Turn identity groups rows and message identity joins
// versions of the same row.
export type WorkerMessage = {
 id:string;
 role:'user'|'assistant'|'tool'|'summary';
 turnKey?:string;
 requestId?:string;
 phase?:string;
 tool?:Item;
 interactionNotice?:Item;
 text:string;
 status?:string;
 groupStart?:boolean;
 incomplete?:boolean;
 artifacts:Artifact[];
 links?:ChatLink[];
};

// Existing Runtime observation bounds: Codex keeps 16,000 runes plus an
// ellipsis; Caelis keeps the final 128 KiB at a UTF-8 boundary. A full history
// row for the same native ID must not shrink back to that bounded projection.
export function historyCoversObservation(full:string,observed:string):boolean {
 if(full.startsWith(observed))return true;
 if(full.length>observed.length-1&&observed.endsWith('…')&&full.startsWith(observed.slice(0,-1))){
  if(Array.from(observed).length===16001)return true;
  const bytes=new TextEncoder().encode(observed.slice(0,-1)).length;
  if(bytes>=(32<<10)-3&&bytes<=32<<10)return true;
 }
 if(observed.length>=((128<<10)-3)/3&&full.endsWith(observed)){
  const bytes=new TextEncoder().encode(observed).length;
  return bytes>=(128<<10)-3&&bytes<=(128<<10);
 }
 return false;
}

function decodedLinkKey(destination:string):string {
 try { return decodeURIComponent(destination); } catch { return destination; }
}

function mergeWorkerLinks(stored?:ChatLink[],incoming?:ChatLink[]):ChatLink[]|undefined {
 if(!stored?.length&&!incoming?.length)return undefined;
 const merged=new Map<string,ChatLink>();
 for(const link of [...(stored??[]),...(incoming??[])]){
  const key=decodedLinkKey(link.destination);
  const prev=merged.get(key);
  if(!prev||(!prev.file.id&&link.file.id)||(!prev.image&&link.image))merged.set(key,link);
 }
 return [...merged.values()];
}

function historical(message:TaskConversationMessage):WorkerMessage[] {
 const chat=message.role==='user'||message.role==='assistant';
 return message.id && (chat||message.artifacts?.length)
  ?[{...message,role:chat?message.role as WorkerMessage['role']:'assistant',text:chat?message.text:'',status:'completed',artifacts:message.artifacts??[],...(message.links?.length?{links:message.links}:{})}]:[];
}

export const workerItemIdentity=(item:Item)=>item.historyId||`observed:${item.id}`;

export const exactWorkerInput=(item:Item)=>item.kind==='user'&&!!item.requestId&&item.requestId===item.id;
export const positionedWorkerInput=(item:Item)=>exactWorkerInput(item)&&item.status==='completed';

function projectItem(item:Item,stored?:WorkerMessage):WorkerMessage|undefined {
 if(!item.id)return;
 const id=workerItemIdentity(item);
 const artifacts=[...new Map([...(stored?.artifacts??[]),...(item.artifacts??[])].map(file=>[file.id,file])).values()];
 const links=mergeWorkerLinks(stored?.links,item.links);
 const base={id,turnKey:item.turnKey||stored?.turnKey,phase:item.workerPhase||stored?.phase,status:item.status||stored?.status,artifacts,...(links?.length?{links}:{})};
 if((item.kind==='activity'||item.kind==='tool')&&(item.workerTool||item.activity||item.text||item.details||artifacts.length)){
  const earlier=stored?.tool;
  // Only the current projection may grant a local reader selection.
  const workerTool=earlier?.workerTool?{...earlier.workerTool,...item.workerTool,readFile:item.workerTool?.readFile}:item.workerTool;
  const tool=earlier?{...item,activity:item.activity??earlier.activity,workerTool,text:item.text||earlier.text,details:item.details||earlier.details}:item;
  return {...base,role:'tool',text:'',tool};
 }
 if(item.kind==='reasoningSummary'&&item.text.trim())return {...base,role:'summary',text:item.text};
 if(item.kind==='user'||item.kind==='assistant'){
  const text=stored&&historyCoversObservation(stored.text,item.text)?stored.text:item.text;
  if(text||artifacts.length)return {...base,role:item.kind,text,...(exactWorkerInput(item)?{requestId:item.requestId}:{})};
 }
 if(artifacts.length)return {...base,role:'assistant',text:''};
}

// Keep canonical order. Insert rows seen only in observation before their next
// shared anchor, or append them if the observation extends the known history.
export function mergeWorkerOrder(history:string[],observation:string[]):string[] {
 const positions=new Map(history.map((id,index)=>[id,index]));
 const before=new Map<string,string[]>();
 let pending:string[]=[],last=-1;
 for(const id of observation){
  const position=positions.get(id);
  if(position===undefined){pending.push(id);continue;}
  // A late update to an older ID cannot anchor new rows before that ID.
  if(position<=last)continue;
  last=position;
  if(pending.length){before.set(id,pending);pending=[];}
 }
 return [...history.flatMap(id=>[...(before.get(id)??[]),id]),...pending];
}

const workerTurnID=(row:WorkerMessage)=>row.turnKey?`turn:${row.turnKey}`:`message:${row.id}`;

type WorkerTurnRow={turnKey?:string}&({role:string}|{kind:string});

// Older histories may omit native turn keys. A user input delimits those
// rows, while keyed steering messages remain in their original native turn.
function continuesWorkerTurn(previous:WorkerTurnRow,row:WorkerTurnRow):boolean {
 const role='role' in row?row.role:row.kind;
 return row.turnKey ? previous.turnKey===row.turnKey : !previous.turnKey&&role!=='user';
}

const workerHistoryIndex=new WeakMap<TaskConversation,Map<string,WorkerMessage>>();
function historyRows(conversation?:TaskConversation){
 const cached=conversation&&workerHistoryIndex.get(conversation);
 if(cached)return cached;
 const messages=new Map<string,WorkerMessage>();
 for(const message of conversation?.messages??[])for(const row of historical(message))messages.set(row.id,row);
 const history=new Map<string,WorkerMessage>();
 for(const item of conversation?.history?.items??[]){
  const stored=messages.get(item.historyId??'');
  const row=projectItem(item,stored);
  if(row)history.set(row.id,row);
 }
 // Older owners may return only the messages. Preserve their order and join
 // any observation with the same native ID.
 if(!conversation?.history)for(const [id,row] of messages)history.set(id,row);
 if(conversation)workerHistoryIndex.set(conversation,history);
 return history;
}

export function workerMessages(conversation?:TaskConversation,items:Item[]=[],windowStartsAt?:string):WorkerMessage[] {
 const history=historyRows(conversation);

 const observed=new Map<string,WorkerMessage>();
 const relocated=new Set<string>();
 for(const item of items){
  if(item.kind==='approvalNotice')continue;
  const id=workerItemIdentity(item),stored=history.get(id);
  if(stored?.turnKey&&item.turnKey&&stored.turnKey!==item.turnKey){
   if(!positionedWorkerInput(item)||stored.role!=='user')continue;
   relocated.add(id);
  }
  const row=projectItem(item,stored);
  if(!row)continue;
  // Bounded observations can arrive after a newer persisted completion.
  const settledInput=stored?.requestId&&stored.requestId===row.requestId&&stored.turnKey===row.turnKey&&
   (stored.status==='completed'||stored.status==='rejected')&&(row.status==='unknown'||row.status==='sent');
  if(settledInput||conversation?.history&&stored?.status&&!workerItemActive(stored.status)&&workerItemActive(row.status)){
   const links=mergeWorkerLinks(stored.links,row.links);
   observed.set(id,{...stored,artifacts:row.artifacts,...(links?.length?{links}:{})});
  }else{
   observed.set(id,row);
  }
 }
 // A late row can belong to an earlier turn without preceding the next
 // input in the observed stream. Only the persisted sequence can place it
 // earlier. An item update never supplies a new position for a known ID.
 let rows=mergeWorkerOrder([...history.keys()].filter(id=>!relocated.has(id)),[...observed.keys()])
  .map(id=>(observed.get(id)??history.get(id))!);
 // ACP v1 can show provisional activity while delivery is pending. Once its
 // exact input is rejected or becomes unconfirmed, discard cached output
 // from that turn while retaining the outgoing row and its original position.
 const unresolved=new Set(rows.filter(row=>row.turnKey&&row.role==='user'&&(row.status==='unknown'||row.status==='rejected')).map(row=>row.turnKey));
 // A rejected or uncertain steer cannot invalidate the original prompt's output.
 if(unresolved.size)for(const row of rows){
  if(row.role==='user'&&row.status!=='unknown'&&row.status!=='rejected')unresolved.delete(row.turnKey);
 }
 if(unresolved.size)rows=rows.filter(row=>row.role==='user'||!unresolved.has(row.turnKey));
 if(rows[0]?.tool)rows[0]={...rows[0],incomplete:true};
 const windowIndex=windowStartsAt&&!history.has(windowStartsAt)?rows.findIndex(row=>row.id===windowStartsAt):-1;
 if(windowIndex>=0){
  rows[windowIndex]={...rows[windowIndex],groupStart:true,incomplete:!!rows[windowIndex].tool};
  if(rows[windowIndex-1]?.tool)rows[windowIndex-1]={...rows[windowIndex-1],incomplete:true};
 }
 // Approvals live in the decision drawer. Respect their timeline anchors
 // without rendering a duplicate decision or treating it as a question.
 const notices=new Map<string,Item>();
 const boundaries=new Set<string>();
 for(const source of [conversation?.history?.items??[],items]){
  let previous:string|undefined;
  for(const item of source){
   if(item.kind!=='approvalNotice'){previous=workerItemIdentity(item);continue;}
   notices.set(item.id,item);
   const after=item.interactionAfter||previous;
   if(after)boundaries.add(after);
  }
 }
 if(!notices.size)return rows;
 const byID=new Map(rows.map(row=>[row.id,row]));
 const positions=new Map<string,WorkerMessage[]>();
 const start:WorkerMessage[]=[];
 for(const item of notices.values()){
  if(item.text!=='question')continue;
  const anchor=byID.get(item.interactionAfter??'');
  if(item.interactionAfter&&!anchor)continue;
  const entry:WorkerMessage={id:item.id,role:'assistant',text:'',artifacts:[],turnKey:anchor?.turnKey||item.turnKey,interactionNotice:item};
  if(!anchor){start.push(entry);continue;}
  const at=positions.get(anchor.id);
  if(at)at.push(entry);else positions.set(anchor.id,[entry]);
 }
 return [...start,...rows.flatMap((row,index)=>{
  const cut=row.tool&&index>0&&boundaries.has(rows[index-1].id);
  return [cut?{...row,groupStart:true}:row,...(positions.get(row.id)??[])];
 })];
}

export const workerItemActive=(status?:string)=>status==='working'||status==='running'||status==='inProgress'||status==='in_progress'||status==='pending';

export type WorkerTurn={key:string;turnKey:string;first:boolean;rows:WorkerMessage[]};

export function workerTurns(rows:WorkerMessage[]):WorkerTurn[] {
 const turns:WorkerTurn[]=[];
 const seen=new Set<string>();
 let current:WorkerTurn|undefined;
 for(const row of rows){
  if(!current||!continuesWorkerTurn(current.rows.at(-1)!,row)){
   const identity=workerTurnID(row),first=!seen.has(identity);
   current={key:first?identity:`segment:${row.id}`,turnKey:row.turnKey??'',first,rows:[]};
   turns.push(current);
   seen.add(identity);
  }
  current.rows.push(row);
 }
 return turns;
}

// Always start at a turn boundary, so a growing latest turn keeps the same
// disclosure key and the user can read the whole process they opened.
export function workerTurnStart(rows:readonly WorkerTurnRow[],start:number):number {
 if(!rows[start])return start;
 while(start>0&&continuesWorkerTurn(rows[start-1],rows[start]))start--;
 return start;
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


// A read can carry a registered link to the same image. Keep other artifacts,
// output and unresolved operations in their original tool row.
export function workerInvocationKind(row:WorkerMessage) {
 const item=row.tool;
 if(!item)return;
 const data=item.workerTool;
 const kind=(data?.kind||item.activity?.kind)?.trim().toLowerCase();
 if(kind==='plan'||kind==='think'||kind==='compact')return;
 if(kind==='image'&&row.status==='completed'&&!item.text&&!item.details&&
    row.artifacts.every(file=>file.name===item.activity?.target)&&
    !data?.output&&!data?.diffs?.length&&!data?.plan?.length&&data?.exitCode==null)return 'image';
 // A generic execute title may describe an ACP tool or a Caelis script.
 // Keep those mixed activity groups intact unless there is a command payload.
 if(!data?.caelis&&!data?.diffs?.length&&!data?.plan?.length){
  if(kind==='execute'&&data?.command||kind==='terminal'||kind==='command'||kind==='shell')return 'command';
 }
 return 'tool';
}

// Group adjacent like invocations only. A window cut, prose, input or request
// ends a run, even if the next command has the same native turn key.
export function groupWorkerTimeline(rows:WorkerMessage[]):WorkerMessage[][] {
 const groups:WorkerMessage[][]=[];
 let previousKind:ReturnType<typeof workerInvocationKind>,previousTurn:string|undefined;
 for(const row of rows){
  const kind=workerInvocationKind(row);
  const turn=row.turnKey||row.tool?.turnKey;
  if(kind&&kind===previousKind&&turn&&turn===previousTurn&&!row.groupStart)groups.at(-1)!.push(row);
  else groups.push([row]);
  previousKind=kind;
  previousTurn=turn;
 }
 return groups;
}
