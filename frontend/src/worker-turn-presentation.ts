import type {TaskFailure} from './backend/contract';
import type {MessageKey} from './i18n/catalogs';
import type {Parameters} from './i18n/core';
import {workerInvocationKind,workerItemActive,type WorkerMessage,type WorkerTurn} from './worker-messages.ts';
import {commandState} from './worker-command.ts';
import {workerTerminal} from './worker-output-read.ts';

export type WorkerTranslator = (key: MessageKey, parameters?: Parameters) => string;

export type WorkerToolActionKind =
 | 'read'
 | 'edit'
 | 'execute'
 | 'search'
 | 'list'
 | 'web'
 | 'fetch'
 | 'delegate'
 | 'image'
 | 'plan'
 | 'script'
 | 'task'
 | 'compact'
 | 'other';

export type WorkerTurnTerminalState = 'completed' | 'failed' | 'cancelled';

export type WorkerTurnPartition = {
 input?: WorkerMessage;
 process: WorkerMessage[];
 finalReply?: WorkerMessage;
 running: boolean;
 terminalState?: WorkerTurnTerminalState;
};

const actionLabelKeys: Record<WorkerToolActionKind, MessageKey> = {
 read: 'chat.workbenchActionRead',
 edit: 'chat.workbenchActionEdit',
 execute: 'chat.workbenchActionExecute',
 search: 'chat.workbenchActionSearch',
 list: 'chat.workbenchActionList',
 web: 'chat.workbenchActionWeb',
 fetch: 'chat.workbenchActionFetch',
 delegate: 'chat.workbenchActionDelegate',
 image: 'chat.workbenchActionImage',
 plan: 'chat.workbenchActionPlan',
 script: 'chat.workbenchActionScript',
 task: 'chat.workbenchActionTask',
 compact: 'chat.workbenchActionCompact',
 other: 'chat.workbenchActionTool',
};

const ongoingKeys: Record<WorkerToolActionKind, MessageKey> = {
 read:'chat.activityRead', edit:'chat.activityEdit', execute:'chat.workbenchRunningCommands',
 search:'chat.workbenchSearching', list:'chat.activityList', web:'chat.activityWeb',
 fetch:'chat.activityFetch', delegate:'chat.activityDelegate', image:'chat.activityImage',
 plan:'chat.activityPlan', script:'chat.workbenchRunningScript', task:'chat.workbenchRunningTask',
 compact:'chat.activityCompact', other:'chat.activityTool',
};

// The title of an ACP tool is display text. Only a structured kind or
// the adapter's public activity can select a file operation.
export const targetedActions = {
 read: {heading:'chat.workbenchFileRead', done:'chat.workbenchReadDone', live:'chat.workbenchReadLive'},
 edit: {heading:'chat.workbenchFileEdit', done:'chat.workbenchEditDone', live:'chat.workbenchEditLive'},
 search: {heading:'chat.workbenchContentSearch', done:'chat.workbenchSearchDone', live:'chat.workbenchSearchLive'},
 list: {heading:'chat.workbenchDirectory', done:'chat.workbenchListDone', live:'chat.workbenchListLive'},
 web: {heading:'chat.workbenchWebSearch', done:'chat.workbenchSearchDone', live:'chat.workbenchSearchLive'},
 fetch: {heading:'chat.workbenchWebFetch', done:'chat.workbenchReadDone', live:'chat.workbenchReadLive'},
} as const;

export function isTargetedAction(kind: WorkerToolActionKind): kind is keyof typeof targetedActions {
 return Object.hasOwn(targetedActions, kind);
}

const failureReasonKeys: Record<string, MessageKey> = {
 serverOverloaded: 'chat.workbenchFailureServerOverloaded',
 rateLimitExceeded: 'chat.workbenchFailureRateLimit',
 usageLimitExceeded: 'chat.workbenchFailureUsageLimit',
 sessionBudgetExceeded: 'chat.workbenchFailureSessionBudget',
 contextWindowExceeded: 'chat.workbenchFailureContextWindow',
 unauthorized: 'chat.workbenchFailureUnauthorized',
 badRequest: 'chat.workbenchFailureBadRequest',
 internalServerError: 'chat.workbenchFailureInternal',
 httpConnectionFailed: 'chat.workbenchFailureConnection',
 responseStreamConnectionFailed: 'chat.workbenchFailureConnection',
 responseStreamDisconnected: 'chat.workbenchFailureDisconnected',
 responseTooManyFailedAttempts: 'chat.workbenchFailureRetriesExhausted',
 sandboxError: 'chat.workbenchFailureSandbox',
 cyberPolicy: 'chat.workbenchFailurePolicy',
 misalignmentPolicyViolation: 'chat.workbenchFailurePolicy',
 tooManyDenials: 'chat.workbenchFailurePolicy',
 flexUnavailable: 'chat.workbenchFailureFlexUnavailable',
 max_tokens: 'chat.workbenchFailureMaxTokens',
 max_turn_requests: 'chat.workbenchFailureMaxTurnRequests',
 refusal: 'chat.workbenchFailureRefusal',
};

const unknownFailureBoilerplate = 'The native turn failed; no reliable error category is available.';
const activeTaskStatuses = new Set(['running', 'working', 'approval', 'waiting_approval', 'awaiting_approval', 'sending', 'stopping', 'interrupting']);

export function normalizeWorkerToolKind(raw?: string): WorkerToolActionKind {
 switch (raw?.trim().toLowerCase()) {
  case 'read': return 'read';
  case 'edit': case 'move': case 'delete': case 'write': case 'patch': return 'edit';
  case 'execute': case 'terminal': case 'command': case 'shell': return 'execute';
  case 'search': case 'grep': case 'find': return 'search';
  case 'list': return 'list';
  case 'web': return 'web';
  case 'fetch': return 'fetch';
  case 'delegate': return 'delegate';
  case 'image': return 'image';
  case 'plan': case 'think': return 'plan';
  case 'compact': return 'compact';
  default: return 'other';
 }
}

export function workerToolActionKind(row: Pick<WorkerMessage, 'tool'>, runtime?: string): WorkerToolActionKind {
 if(runtime==='caelis'){
  switch(row.tool?.workerTool?.caelis?.action){
   case 'script': return 'script';
   case 'wait': case 'read': case 'write': case 'cancel': return 'task';
  }
  // The kernel also publishes Spawn as an execute-kind delegation.
  if(row.tool?.activity?.kind==='delegate'&&!row.tool.workerTool?.command)return 'delegate';
 }
 const item = row.tool;
 const toolKind = normalizeWorkerToolKind(item?.workerTool?.kind);
 const activityKind = normalizeWorkerToolKind(item?.activity?.kind);
 // Codex commandActions describe what a command may do. The Worker
 // invocation stays execute, including on updates with no command text.
 if (toolKind === 'execute' || toolKind === 'other' && item?.workerTool?.command) return 'execute';
 if (toolKind === 'search' && (activityKind === 'web' || activityKind === 'fetch')) return activityKind;
 return toolKind === 'other' ? activityKind : toolKind;
}

type ToolRow = Pick<WorkerMessage, 'tool' | 'status'>;

export function workerActionState(row:ToolRow,kind:WorkerToolActionKind) {
 const exitCode=kind==='execute'?row.tool?.workerTool?.exitCode:undefined;
 const state=commandState(row.status??row.tool?.status,exitCode);
 // A failed command ran, but a failed edit is not evidence the file changed.
 const done=state.phase==='success'||state.phase==='ended'&&kind==='execute';
 const tense=state.phase==='live'?'live':done?'done':'neutral';
 return {...state,exitCode,tense} as const;
}

function completedActions(kinds:WorkerToolActionKind[],t:WorkerTranslator) {
 const actions=kinds.map((kind,index)=>t(kind==='execute'&&index>0&&index===kinds.length-1
  ?'chat.workbenchActionExecuteLast':actionLabelKeys[kind]));
 const last=actions.at(-1)!;
 const text=actions.length===1?t('chat.workbenchActionSummaryOne',{action:last})
  :actions.length===2?t('chat.workbenchActionSummaryTwo',{first:actions[0],second:last})
  :t('chat.workbenchActionSummaryMany',{leading:actions.slice(0,-1).join(t('chat.workbenchActionSeparator')),last});
 return text.charAt(0).toUpperCase()+text.slice(1);
}

export function workerToolGroupRunning(
 rows: readonly Pick<WorkerMessage, 'status' | 'tool'>[],
 options?: {turnRunning?: boolean; historic?: boolean},
): boolean {
 if (options?.historic || options?.turnRunning === false) return false;
 return rows.some(row => workerItemActive(row.status || row.tool?.status));
}

export function isVisibleWorkerBoundaryMessage(row: WorkerMessage): boolean {
 if (row.tool) return false;
 if (row.role === 'user') {
  return row.text.trim().length > 0 || row.artifacts.length > 0 ||
   row.status === 'unknown' || row.status === 'rejected' || row.status === 'failed';
 }
 if (row.role === 'summary') {
  return row.text.trim().length > 0;
 }
 if (row.role === 'assistant') {
  return !!row.interactionNotice || row.text.trim().length > 0 || row.artifacts.length > 0;
 }
 return false;
}

// Keep live standalone details visible. Runs use an explicit disclosure.
export function workerToolGroupDefaultOpen(
 groups: readonly (readonly WorkerMessage[])[],
 index: number,
 options?: {turnRunning?: boolean; historic?: boolean},
): boolean {
 if (options?.historic || !options?.turnRunning) return false;
 if (!groups[index]?.[0]?.tool || groups[index].length > 1 || workerInvocationKind(groups[index][0])==='image') return false;
 for (let i = index + 1; i < groups.length; i++) {
  const first = groups[i]?.[0];
  if (first && isVisibleWorkerBoundaryMessage(first)) return false;
 }
 return true;
}

export function workerToolGroupActionKinds(rows:readonly ToolRow[],runtime?:string) {
 return [...new Set(rows.map(row=>workerToolActionKind(row,runtime)))];
}

export function workerRunSummary(rows:readonly WorkerMessage[],t:WorkerTranslator) {
 let commands=0,images=0;
 for(const row of rows){
  const kind=workerInvocationKind(row);
  if(kind==='command')commands++;
  if(kind==='image')images++;
 }
 const other=rows.length-commands-images;
 return [
  commands&&t('chat.workbenchCommands',{count:commands}),
  images&&t('chat.workbenchImages',{count:images}),
  other&&t('chat.workbenchToolCount',{count:other}),
 ].filter(Boolean).join(' · ');
}

export function workerToolGroupSummary(rows:readonly ToolRow[],t:WorkerTranslator,runtime?:string) {
 // Preserve first occurrence, giving an active call priority over earlier
 // calls of the same kind. Don't describe unfinished work in the past tense.
 const states=new Map<WorkerToolActionKind,ReturnType<typeof workerActionState>['tense']>();
 for(const row of rows){
  const kind=workerToolActionKind(row,runtime);
  const {tense:state}=workerActionState(row,kind);
  if(!states.has(kind)||state==='live'||states.get(kind)==='done')states.set(kind,state);
 }
 const done=[...states.keys()].filter(kind=>states.get(kind)==='done');
 const phrases=done.length?[completedActions(done,t)]:[];
 for(const [kind,state] of states){
  if(state==='live')phrases.push(t(ongoingKeys[kind]));
  if(state==='neutral')phrases.push(t(isTargetedAction(kind)?targetedActions[kind].heading
   :kind==='execute'?'chat.workbenchShellCommand':'chat.workbenchTool'));
 }
 return phrases.join(' · ');
}

export function formatWorkerTurnDuration(ms: number | undefined, t: WorkerTranslator): string | undefined {
 if (typeof ms !== 'number' || !Number.isSafeInteger(ms) || ms < 0) return undefined;
 const totalSeconds = Math.floor(ms / 1000);
 const minutes = Math.floor(totalSeconds / 60);
 const seconds = totalSeconds % 60;
 if (minutes > 0) return t('chat.workbenchDurationMinutesSeconds', {minutes, seconds});
 return t('chat.workbenchDurationSeconds', {seconds});
}

export function workerTurnProcessLabel(state: WorkerTurnTerminalState, ms: number | undefined, t: WorkerTranslator): string {
 const duration = formatWorkerTurnDuration(ms, t);
 if (state === 'failed') {
  return duration ? t('chat.workbenchTurnFailedDuration', {duration}) : t('chat.workbenchTurnFailed');
 }
 if (state === 'cancelled') {
  return duration ? t('chat.workbenchTurnCancelledDuration', {duration}) : t('chat.workbenchTurnCancelled');
 }
 return duration ? t('chat.workbenchTurnCompletedDuration', {duration}) : t('chat.workbenchTurnCompleted');
}

export function workerFailureReason(failure: TaskFailure | null | undefined, t: WorkerTranslator): string | undefined {
 if (!failure) return undefined;
 const mapped = failureReasonKeys[failure.code];
 if (mapped) return t(mapped);
 const reason = failure.reason?.trim();
 if (!reason) return undefined;
 if (failure.code === 'unknown' && reason === unknownFailureBoilerplate) return undefined;
 return reason;
}

export function classifyWorkerTerminalStatus(status?: string): WorkerTurnTerminalState | undefined {
 switch (status) {
  case 'completed': return 'completed';
  case 'failed': return 'failed';
  case 'cancelled': case 'canceled': case 'interrupted': case 'stopped': return 'cancelled';
  default: return undefined;
 }
}

function isReplyCandidate(row: WorkerMessage): boolean {
 const terminal = classifyWorkerTerminalStatus(row.status);
 return row.role === 'assistant' && !row.interactionNotice && !workerItemActive(row.status) &&
  (!terminal || terminal === 'completed') && (row.text.trim().length > 0 || row.artifacts.length > 0);
}

// Only a settled answer replaces progress. A live, interrupted or incomplete
// turn still needs its opening response and any streaming answer when folded.
export function collapsedWorkerProcess({input, process, finalReply}: WorkerTurnPartition): WorkerMessage[] {
 let awaitingReply = !!input;
 return process.filter(row => {
  if (row.interactionNotice) return !['accepted','answered','dismissed','expired','superseded','resolved'].includes(row.interactionNotice.status);
  if (row.role === 'user') {
   awaitingReply = true;
   return true;
  }
  if (finalReply || row.role !== 'assistant' || !(row.text.trim() || row.artifacts.length)) return false;
  const lead = awaitingReply;
  awaitingReply = false;
  return lead || row.phase === 'final_answer' && workerItemActive(row.status);
 });
}

export function partitionWorkerTurn(turn: WorkerTurn, options: {
 activeTurn?: string;
 taskStatus?: string;
 turnStatus?: string;
 isLatestTurn?: boolean;
 historic?: boolean;
}): WorkerTurnPartition {
 const input = turn.rows[0]?.role === 'user' ? turn.rows[0] : undefined;
 const rows = input ? turn.rows.slice(1) : turn.rows;

 const taskTerminal = options.isLatestTurn && !options.historic &&
   (!options.activeTurn || !turn.turnKey || options.activeTurn === turn.turnKey)
  ? classifyWorkerTerminalStatus(options.taskStatus)
  : undefined;
 const turnTerminal = classifyWorkerTerminalStatus(options.turnStatus);
 const terminalState = turnTerminal ?? taskTerminal;
 const latestActive = !!options.isLatestTurn && activeTaskStatuses.has(options.taskStatus ?? '');
 const unconfirmed = options.taskStatus === 'unknown' || options.taskStatus === 'unconfirmed' || options.taskStatus === 'unavailable';
 const running = !options.historic && !terminalState && (options.activeTurn
  ? turn.turnKey === options.activeTurn || (!turn.turnKey && latestActive)
  : !workerTerminal.has(options.taskStatus ?? '') && !unconfirmed && (latestActive || turn.rows.some(row => workerItemActive(row.status))));

 if (running) {
  return {input, process: rows, running: true};
 }

 // A terminal turn rules out a live tool, but does not tell us whether
 // that particular operation succeeded. Preserve the native evidence.
 const body = terminalState ? rows.map(row => row.tool && workerItemActive(row.status || row.tool.status)
  ? {...row, status: 'unknown'} : row) : rows;

 // A stopped execution can have no attributed output and no insertion
 // receipt. Only the original turn can settle this row's execution status.
 if (body.length === 0 && (input?.status === 'rejected' || (input?.status === 'unknown' && turnTerminal !== 'cancelled'))) {
  return {input, process: [], running: false};
 }

 if (terminalState === 'failed' || terminalState === 'cancelled') {
  return {input, process: body, running: false, terminalState};
 }

 let finalIndex = -1;
 for (let i = body.length - 1; i >= 0 && body[i].role !== 'user'; i--) {
  if (body[i].phase === 'final_answer' && isReplyCandidate(body[i])) {
   finalIndex = i;
   break;
  }
 }
 // An item's completion and the next input don't establish how the native
 // turn ended. Only a confirmed completed turn can promote a phase-less tail.
 if (finalIndex < 0 && terminalState === 'completed' && (turn.turnKey || input)) {
  const last = body.at(-1);
  if (last && !last.phase && last.status === 'completed' && isReplyCandidate(last)) {
   finalIndex = body.length - 1;
  }
 }

 if (finalIndex >= 0) {
  const finalReply = body[finalIndex];
  const process = body.filter((_, i) => i !== finalIndex);
  // Removing the answer from the process must not join commands across it.
  if (process[finalIndex]?.tool) process[finalIndex] = {...process[finalIndex], groupStart: true};
  return {input, process, finalReply, running: false, terminalState: 'completed'};
 }

 return {input, process: body, running: false, terminalState};
}
