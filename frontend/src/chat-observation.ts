import type { Item, Receipt, Snapshot, Submission } from './backend/contract';

// Revisions are ordered only within one service epoch. Outbox and status changes
// can share a revision; also fence request order and the visible-surface lifetime.
export class ConversationOrder {
 private generation = 0;
 private sequence = 0;
 private acceptedSequence = 0;
 private retiredEpochs = new Set<string>();
 revision = 0;
 processEpoch = '';
 reset() { this.generation++; this.acceptedSequence = 0; this.revision = 0; this.processEpoch = ''; this.retiredEpochs.clear(); }
 request() { return {generation:this.generation, sequence:++this.sequence}; }
 accept(ticket: ReturnType<ConversationOrder['request']>, revision: number, processEpoch = this.processEpoch) {
  if (ticket.generation !== this.generation || ticket.sequence < this.acceptedSequence) return false;
  // Fence every in-flight read from the previous epoch, including requests that
  // started later but may still return a response from the outgoing service.
  if (processEpoch !== this.processEpoch) {
   if (this.retiredEpochs.has(processEpoch)) return false;
   this.retiredEpochs.add(this.processEpoch);
   this.generation++; this.acceptedSequence = 0; this.revision = 0;
   this.processEpoch = processEpoch;
  }
  if (revision < this.revision) return false;
  this.acceptedSequence = ticket.sequence;
  this.revision = revision;
  return true;
 }
}

// A native selection event or direct picker result supersedes any older
// DraftFiles read, including one paired with a slow Draft read after a send.
export class FileObservationOrder {
 private sequence = 0;
 request() { return ++this.sequence; }
 accept(ticket: number) { return ticket === this.sequence; }
 reset() { this.sequence++; }
}

// Draft may finish an accepted cleanup. Read the native selection only after
// that operation so an older file list cannot reappear beside a cleared draft.
export async function readDraftAndFiles<D,F>(draft:()=>Promise<D>,files:()=>Promise<F>): Promise<[D,F]> {
 const next=await draft();
 return [next,await files()];
}

// Direct submission and polling can confirm the same request. Consume its draft
// once; a failed post-acceptance read must never turn an accepted send into unknown.
export class SubmissionProgress {
 outcome = 'sending';
 private completion: Promise<void> | null = null;
 observe(outcome: string) {
  if (this.outcome !== 'accepted' && this.outcome !== 'rejected') this.outcome = outcome || 'unknown';
  return this.outcome;
 }
 synchronize(action: () => Promise<void>) {
  if (this.outcome !== 'accepted') throw new Error('Submission is not accepted');
  if (!this.completion) {
   const attempt=Promise.resolve().then(action).catch(error=>{
    if(this.completion===attempt)this.completion=null;
    throw error;
   });
   this.completion=attempt;
  }
  return this.completion;
 }
}

// The backend journal either advances the draft or explicitly reports accepted
// cleanup pending with the exact consumed IDs. A concurrent DraftFiles result
// can be older than a native selection event and is never authority to resend.
export function acceptedDraftSettled(request: {text:string;fileIds:string[];referenceIds:string[]}, revision:number,
 next: {revision:number;text:string;referenceIds:string[];cleanupPending?:boolean;consumedFileIds?:string[]}): boolean {
 if(next.cleanupPending)return request.fileIds.every(id=>next.consumedFileIds?.includes(id));
 const sameDraft=next.text===request.text && next.referenceIds.length===request.referenceIds.length &&
  next.referenceIds.every((id,index)=>id===request.referenceIds[index]);
 return !sameDraft || next.revision>revision;
}

export function canRestoreDraft(submittedEdit:number,currentEdit:number,composing:boolean):boolean {
 return submittedEdit===currentEdit&&!composing;
}

// A late, inconclusive return must not add an earlier batch to the next draft.
// This only controls visibility. Native receipt handling owns file consumption.
export function finishFileBatch(sending:Map<string,string[]>,id:string,outcome:string,keepUnconfirmed:boolean) {
 if(keepUnconfirmed&&sending.get(id)?.length&&outcome!=='accepted'&&outcome!=='rejected')return;
 sending.delete(id);
}

export function visibleDraftFiles<T extends {id:string;reserved?:boolean}>(files: readonly T[], draft: {cleanupPending?:boolean;consumedFileIds?:string[]}, sending: Iterable<string[]> = []): T[] {
 const reserved=new Set(draft.cleanupPending?draft.consumedFileIds:[]);
 for(const batch of sending)for(const id of batch)reserved.add(id);
 return files.filter(file=>!file.reserved&&!reserved.has(file.id));
}

// The native selection also holds rejected batches. Only an explicit restore
// (or an unchanged original editor) may attach one to a new submission.
export function composerFiles<T extends {id:string;submitted?:boolean}>(selection:readonly T[],restored:readonly string[]) {
 const files:T[]=[],unsent:T[]=[];
 for(const file of selection){
  if(file.submitted&&!restored.includes(file.id))unsent.push(file);
  else files.push(file);
 }
 return {files,unsent};
}

// Only retry observations. Cancellation fences late results, and success stops
// the loop. Native sends, approvals and draft writes do not use this helper.
export function retryRead<T>(read:()=>Promise<T>,accept:(value:T)=>void,failed:()=>void=()=>{},delay=3000) {
 let active=true,attempts=0,timer:ReturnType<typeof setTimeout>|undefined;
 const attempt=async()=>{
  try{const value=await read();if(active)accept(value);}
  catch{if(active){failed();if(++attempts<3)timer=setTimeout(()=>void attempt(),delay);}}
 };
 void attempt();
 return()=>{active=false;if(timer!==undefined)clearTimeout(timer);};
}

export type ComposerAttempt = {
 request:Submission;progress:SubmissionProgress;processEpoch?:string;currentTurn?:string;editRevision:number;
};

// Only the host snapshot can prove that a queued input has been taken over.
// Local optimistic rows and ordinary history must never release the editor.
function sendingSteers(snapshot:Snapshot) {
 const ids:string[]=[];
 if(snapshot.canSteer&&snapshot.currentTurn)for(const item of snapshot.items){
  if(item.kind==='user'&&item.status==='sending'&&item.turnKey===snapshot.currentTurn&&
   item.requestId&&item.id===`outgoing:${item.requestId}`)ids.push(item.requestId);
 }
 return ids;
}

export function canComposeNextSteer(snapshot:Snapshot|null,attempt:ComposerAttempt|null,web:boolean):boolean {
 if(web||!snapshot?.canSteer||attempt?.progress.outcome!=='sending'||
  attempt.processEpoch!==snapshot.processEpoch||attempt.currentTurn!==snapshot.currentTurn)return false;
 const {id,quoted}=attempt.request;
 const receipt=snapshot.quotedReceipt?.id===id?snapshot.quotedReceipt:snapshot.lastReceipt;
 if(receipt.id===id)return receipt.outcome==='unknown'&&!!receipt.pending;
 // A quote can be bound to another owner. Only its exact receipt can release it.
 return !quoted?.localId&&!!attempt.processEpoch&&sendingSteers(snapshot).includes(id);
}

// Each rejection belongs to its own bubble. Only the first terminal observation
// of the current submission can touch the editor, even if the direct call is late.
export function observeRejection(attempt:ComposerAttempt,receipt:Receipt,current:ComposerAttempt|null) {
 if(receipt.id!==attempt.request.id||receipt.outcome!=='rejected')return null;
 const updateEditor=current===attempt&&attempt.progress.outcome!=='rejected';
 if(attempt.progress.observe('rejected')!=='rejected')return null;
 return {updateEditor,timedOut:receipt.rejection==='steer_reconcile_timeout'};
}

// A direct rejection may beat the snapshot that replaces its sending row.
export function userDelivery(item:Item,steerTimedOut=false) {
 if(item.kind!=='user'||item.questionReply)return null;
 if(steerTimedOut&&['sending','unknown','rejected'].includes(item.status))return {status:'rejected',label:'chat.steerReconcileTimeout'} as const;
 if(item.status==='rejected')return {status:'rejected',label:'chat.statusNotSent'} as const;
 if(item.status==='unknown')return {status:'unknown',label:'chat.statusUnknown'} as const;
 return null;
}

const sameReceipt=(a?:Receipt,b?:Receipt)=>a?.id===b?.id&&a?.outcome===b?.outcome&&!!a?.pending===!!b?.pending&&a?.rejection===b?.rejection;

// Compare only the editor's control facts. Streaming text still skips a render.
export function sameComposerSnapshot(a:Snapshot|null,b:Snapshot|null):boolean {
 if(a===b)return true;
 if(!a||!b)return false;
 return a.connection===b.connection&&a.connectionIssue===b.connectionIssue&&a.phase===b.phase&&a.maintenance===b.maintenance&&
  a.canSend===b.canSend&&a.canSteer===b.canSteer&&a.canInterrupt===b.canInterrupt&&
  a.processEpoch===b.processEpoch&&a.currentTurn===b.currentTurn&&
  a.predictionKey===b.predictionKey&&a.scheduled===b.scheduled&&
  sameReceipt(a.lastReceipt,b.lastReceipt)&&sameReceipt(a.quotedReceipt??undefined,b.quotedReceipt??undefined)&&
  JSON.stringify(sendingSteers(a))===JSON.stringify(sendingSteers(b))&&JSON.stringify(a.references)===JSON.stringify(b.references);
}

// Full replacements save after a quiet period or a bounded typing burst. The
// latest pending replacement wins while a write is in flight; flush is the
// send/switch barrier.
export class DraftQueue {
 private pending: (() => Promise<void>) | null = null;
 private writing: Promise<void> | null = null;
 private reading: Promise<void> | null = null;
 private timer: ReturnType<typeof setTimeout> | null = null;
 private maxTimer: ReturnType<typeof setTimeout> | null = null;
 private maxDue = false;
 private flushing = false;
 private failure: unknown = null;
 private waiters: Array<{resolve:()=>void;reject:(error:unknown)=>void}> = [];
 private readonly delay: number;
 private readonly maxDelay: number;
 constructor(delay=400,maxDelay=2000) {this.delay=delay;this.maxDelay=maxDelay;}
 enqueue(write: () => Promise<void>) {
  this.pending = write;
  if(this.timer!==null)clearTimeout(this.timer);
  if(!this.maxDue)this.timer=setTimeout(()=>{this.timer=null;this.start();},this.delay);
  if(this.maxTimer===null&&!this.maxDue)this.maxTimer=setTimeout(()=>{
   this.maxTimer=null;this.maxDue=true;
   if(this.timer!==null){clearTimeout(this.timer);this.timer=null;}
   this.start();
  },this.maxDelay);
 }
 // Wait for the active save, then reconcile the draft before queued writes
 // take their base revision. Edits can still replace the pending write.
 read(read: () => Promise<void>): Promise<void> {
  const previous=this.reading??this.writing;
  const reading=Promise.resolve(previous).catch(()=>{}).then(read);
  this.reading=reading;
  const done=()=>{
   if(this.reading!==reading)return;
   this.reading=null;
   this.advance();
  };
  void reading.then(done,done);
  return reading;
 }
 flush(): Promise<void> {
  if(this.timer!==null){clearTimeout(this.timer);this.timer=null;}
  if(this.maxTimer!==null){clearTimeout(this.maxTimer);this.maxTimer=null;}
  this.maxDue=false;
  this.flushing=true;
  this.start();
  if(!this.writing&&!this.reading&&!this.pending){this.flushing=false;const failure=this.failure;this.failure=null;return failure===null?Promise.resolve():Promise.reject(failure);}
  return new Promise((resolve,reject)=>this.waiters.push({resolve,reject}));
 }
 private start() {
  if(this.writing||this.reading||!this.pending)return;
  if(this.timer!==null){clearTimeout(this.timer);this.timer=null;}
  if(this.maxTimer!==null){clearTimeout(this.maxTimer);this.maxTimer=null;}
  this.maxDue=false;
  const write=this.pending;this.pending=null;
  this.writing=Promise.resolve().then(write).catch(error=>{this.failure=error;}).then(()=>{
   this.writing=null;
   this.advance();
  });
 }
 private advance() {
  if(this.writing||this.reading)return;
  if(this.pending&&(this.flushing||this.timer===null)){this.start();return;}
  if(this.pending)return;
  this.flushing=false;
  const waiters=this.waiters.splice(0),failure=this.failure;this.failure=null;
  for(const waiter of waiters)failure===null?waiter.resolve():waiter.reject(failure);
 }
}
