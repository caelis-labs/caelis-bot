import type { Item, Snapshot } from './backend/contract';

export function canSubmit(snapshot: Snapshot | null) {
 return !!(snapshot?.canSend || snapshot?.canSteer);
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

export function activeReplyID(snapshot: Snapshot | null): string | null {
 if(!snapshot||snapshot.quiet||snapshot.connection!=='ready'||!['sending','working'].includes(snapshot.phase)||snapshot.approvals.some(p=>p.status!=='resolved'&&belongsToTurn(p,snapshot.currentTurn)))return null;
 for(let n=snapshot.items.length-1;n>=0;n--){
  const i=snapshot.items[n];
  if(i.turnKey===snapshot.currentTurn&&i.kind==='assistant'&&i.text.trim()&&i.status==='inProgress')return i.id;
 }
 return null;
}
export function chatActivity(snapshot: Snapshot | null, outgoing: Item[] = []): ChatActivity | null {
 if(snapshot?.introductionPending)return 'thinking';
 if (!snapshot || snapshot.connection !== 'ready') return null;
 if (snapshot.phase === 'interrupting') return 'stopping';
 if (snapshot.approvals.some(p => p.status !== 'resolved' && belongsToTurn(p,snapshot.currentTurn))) return null;
 // The visible outbox can precede the first Runtime snapshot. A local send
 // belongs to the same waiting row, without inventing execution capabilities.
 const known=new Set(snapshot.items.filter(item=>item.kind==='user').map(item=>item.requestId));
 const awaitingObservation=outgoing.some(item=>item.status==='accepted'&&!known.has(item.requestId));
 const sending=awaitingObservation||withOutgoing(snapshot.items,outgoing).some(item=>item.kind==='user'&&item.status==='sending');
 if(sending&&!activeReplyID(snapshot))return 'thinking';
 if (snapshot.maintenance === 'dreaming' && snapshot.phase === 'working' && !snapshot.message) return 'dreaming';
 if (snapshot.quiet) return null;
 if (snapshot.phase === 'unknown') return 'recovering';
 if (snapshot.phase !== 'sending' && snapshot.phase !== 'working') return null;
 // An item may settle before the turn does. Keep explicit tool activity,
 // and do not restart the first-response indicator for the same turn.
 if (activeReplyID(snapshot)) return null;
 if (snapshot.activity) return 'tool';
 if (snapshot.currentTurn && snapshot.items.some(item =>
  item.turnKey === snapshot.currentTurn && item.kind === 'assistant' && item.text.trim()
 )) return null;
 return 'thinking';
}
