import type { Item, QuestionCard, Snapshot } from './backend/contract';
import { questionExpiredInQueue } from './interaction-queue.ts';

export function canSubmit(snapshot: Snapshot | null, originalConversation = false) {
 return !!snapshot && snapshot.connectionIssue!=='setup_required' && (originalConversation || snapshot.canSend || snapshot.canSteer);
}

export function shouldCloseHistoryOnKey(
 key: string,
 metaKey: boolean,
 active: boolean,
 defaultPrevented: boolean,
 isComposing: boolean,
 hasOpenOverlay: boolean,
 webSurface: boolean
): boolean {
 if (webSurface || !active || defaultPrevented || isComposing) return false;
 if (key === 'Escape') return !hasOpenOverlay;
 return metaKey && key === 'w';
}

export function withOutgoing(items: Item[], outgoing: Item[]): Item[] {
 const known = new Set(items.map(item => item.requestId).filter(Boolean));
 const staged = new Map(outgoing.filter(item=>item.requestId).map(item=>[item.requestId,item]));
 // A very fast acknowledgement can arrive before the optimistic row commits.
 // Retain its local display time while all authoritative content/status wins.
 const confirmed=items.map(item=>{
  const local=staged.get(item.requestId);
  return local?.seenAt?{...item,seenAt:local.seenAt}:item;
 });
 return [...confirmed, ...outgoing.filter(item => !known.has(item.requestId))];
}

// Older stored projections can still say inProgress after their turn ended.
// Only identify an orphaned assistant item; do not relabel the whole turn.
export function incompleteAssistant(item: Item, snapshot: Snapshot | null): boolean {
 if(item.kind !== 'assistant' || !snapshot) return false;
 if(item.status === 'incomplete') return true;
 if(item.id.startsWith('chat:')) return false;
 return item.status === 'inProgress' && !!item.turnKey && item.turnKey !== snapshot.currentTurn &&
  (!!snapshot.currentTurn || ['completed','failed','interrupted','idle'].includes(snapshot.phase));
}

// Presentation follows backend capabilities; typing never grants permission to
// steer a run that is awaiting approval or recovering its connection.
export function composerAction(snapshot: Snapshot | null, hasContent: boolean) {
 return snapshot?.canInterrupt && !hasContent ? 'stop' : 'send';
}

export type ChatActivity = 'thinking' | 'stopping' | 'tool' | 'dreaming' | 'recovering';
// Older adapter snapshots may omit turnKey. Native Codex projections always
// provide it, so a Worker decision cannot preempt the resident reply.
export function belongsToTurn(value: {turnKey?: string}, turn: string) { return !value.turnKey || value.turnKey === turn; }

// Only observed in-progress replies may accrue a reveal backlog. Completion
// removes the identity immediately, including replies first seen after finishing.
export function liveReplyIDs(previous: Snapshot | null, next: Snapshot, live: ReadonlySet<string>, latestOnly=false): Set<string> {
 const result = new Set<string>();
 if (!previous || previous.connection !== 'ready' || next.connection !== 'ready') return result;
 const before = new Map(previous.items.map(item => [item.id, item]));
 const tail = previous.items.at(-1);
 // Native acceptance can replace an optimistic user item between polls.
 // Match its exact request identity, just as the transcript does.
 const anchor = tail ? next.items.findIndex(item => item.id === tail.id ||
  tail.kind === 'user' && !!tail.requestId && item.kind === 'user' && item.requestId === tail.requestId) : -1;
 for (const [index,item] of next.items.entries()) {
  if (item.kind !== 'assistant' || item.status !== 'inProgress' || incompleteAssistant(item,next)) continue;
  const old = before.get(item.id);
  // Pet snapshots intentionally retain only the latest item of each kind.
  const appended = !old && (latestOnly || !tail || anchor >= 0 && index > anchor);
  const extended = old && (old.status === '' || old.status === 'inProgress' || item.status === 'inProgress') && item.text.length > old.text.length && item.text.startsWith(old.text);
  if (live.has(item.id) || appended || extended) result.add(item.id);
 }
 return result;
}

function pendingConversationApproval(snapshot: Snapshot): boolean {
 return snapshot.approvals.some(p =>
  p.status !== 'resolved' &&
  !p.historyOnly &&
  p.owner !== 'task' &&
  p.owner !== 'previousConversation' &&
  belongsToTurn(p, snapshot.currentTurn)
 );
}

function pendingConversationQuestion(snapshot: Snapshot): boolean {
 const cards: readonly QuestionCard[] = snapshot.interactionQuestions != null
  ? snapshot.interactionQuestions
  : snapshot.currentTurn
   ? snapshot.items.flatMap(item => item.turnKey === snapshot.currentTurn ? item.questionCards ?? [] : [])
   : [];
 return cards.some(card =>
  !!card.shortId &&
  !!card.binding &&
  !card.workerSource &&
  (card.state === '' || card.state === 'dispatching') &&
  !questionExpiredInQueue(card)
 );
}

// Only explicit protocol phase marks a completed message as the turn's final
// answer before the turn-level terminal event arrives. Progress/commentary and
// unmarked segments remain resumable while the resident turn is working.
function hasCompletedFinalAnswer(snapshot: Snapshot): boolean {
 if (!snapshot.currentTurn || snapshot.activity) return false;
 for (let i = snapshot.items.length - 1; i >= 0; i--) {
  const item = snapshot.items[i];
  if (item.turnKey !== snapshot.currentTurn) continue;
  if (item.kind === 'user') return false;
  if (item.kind === 'assistant' && !item.task?.id && !item.questionCards?.length && !item.questionReply) {
   return item.status === 'completed' && item.workerPhase === 'final_answer' && visibleAssistant(item);
  }
 }
 return false;
}

export function activeReplyID(snapshot: Snapshot | null): string | null {
 if(!snapshot||snapshot.quiet||snapshot.connection!=='ready'||!['sending','working'].includes(snapshot.phase)||pendingConversationApproval(snapshot))return null;
 for(let n=snapshot.items.length-1;n>=0;n--){
  const i=snapshot.items[n];
  if(i.turnKey===snapshot.currentTurn&&i.kind==='assistant'&&!i.task?.id&&!i.questionCards?.length&&!i.questionReply&&i.text.trim()&&(i.status==='inProgress'||i.status==='running'))return i.id;
 }
 return null;
}
export function visibleAssistant(item: Item) {
 return item.kind === 'assistant' && !!(item.text.trim() || item.artifacts?.length || item.questionCards?.length);
}

// Main Chat retires a resident turn's waiting row only when that turn ends.
// Visible progress text, settled message segments, tools, and Worker receipts
// do not prove that the turn has ended.
export function settledChatWaitingTurn(previous: Snapshot | null, next: Snapshot, settled: string): string {
 const sameEpoch = previous?.processEpoch === next.processEpoch;
 const turn = next.currentTurn || (sameEpoch ? previous?.currentTurn : '');
 const returnedToIdle = next.phase === 'idle' && sameEpoch && previous?.currentTurn === turn &&
  (previous?.phase === 'working' || previous?.phase === 'interrupting');
 if (turn && (returnedToIdle || ['completed', 'interrupted', 'failed'].includes(next.phase))) return turn;
 return sameEpoch ? settled : '';
}

// Main Chat supplies the settled turn from its full, ordered observations.
// The pet's bounded preview has its own streaming presentation.
export function chatActivity(snapshot: Snapshot | null, outgoing: Item[] = [], settledTurn?: string): ChatActivity | null {
 if (!snapshot || snapshot.connection !== 'ready') return null;
 const settled = !!snapshot.currentTurn && snapshot.currentTurn === settledTurn;
 if (snapshot.phase === 'interrupting') return settled ? null : 'stopping';
 if (pendingConversationApproval(snapshot) || pendingConversationQuestion(snapshot)) return null;
 // The visible outbox can precede the first Runtime snapshot. A local send
 // belongs to the same waiting row, without inventing execution capabilities.
 const known=new Set(snapshot.items.filter(item=>item.kind==='user').map(item=>item.requestId));
 const awaitingObservation=outgoing.some(item=>item.status==='accepted'&&!known.has(item.requestId));
 const sending=awaitingObservation||withOutgoing(snapshot.items,outgoing).some(item=>
  item.kind==='user'&&item.status==='sending'&&(!item.turnKey||item.turnKey!==settledTurn));
 if (sending && (settledTurn === undefined ? !activeReplyID(snapshot) :
  snapshot.phase !== 'working' && !(settled && snapshot.canInterrupt))) return 'thinking';
 if (snapshot.maintenance === 'dreaming' && snapshot.phase === 'working' && !snapshot.message) return 'dreaming';
 if (snapshot.quiet || settled) return null;
 if (snapshot.phase === 'unknown') return 'recovering';
 if (snapshot.phase !== 'sending' && snapshot.phase !== 'working') return null;
 if (settledTurn !== undefined) {
  // Aggregate Runtime work can include child execution without a resident turn.
  if (snapshot.phase === 'working' && !snapshot.currentTurn) return null;
  if (activeReplyID(snapshot)) return null;
  if (snapshot.activity) return 'tool';
  if (!sending && hasCompletedFinalAnswer(snapshot)) return null;
  return 'thinking';
 }
 // An item may settle before the turn does. Keep explicit tool activity,
 // and do not restart the first-response indicator for the same turn.
 if (activeReplyID(snapshot)) return null;
 if (snapshot.activity) return 'tool';
 if (snapshot.currentTurn && snapshot.items.some(item =>
  item.turnKey === snapshot.currentTurn && item.kind === 'assistant' && item.text.trim()
 )) return null;
 return 'thinking';
}
