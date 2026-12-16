import type {TaskFailure} from './backend/contract';
import type {MessageKey} from './i18n/catalogs';
import type {Parameters} from './i18n/core';
import {workerItemActive,type WorkerMessage,type WorkerTurn} from './worker-messages.ts';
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
 }
 const item = row.tool;
 const toolKind = normalizeWorkerToolKind(item?.workerTool?.kind);
 const activityKind = normalizeWorkerToolKind(item?.activity?.kind);
 if (toolKind === 'execute' && activityKind !== 'other') return activityKind;
 if (toolKind !== 'other') return toolKind;
 return activityKind;
}

export function workerToolGroupActionKinds(rows: readonly Pick<WorkerMessage, 'tool'>[], runtime?: string): WorkerToolActionKind[] {
 const seen = new Set<WorkerToolActionKind>();
 const ordered: WorkerToolActionKind[] = [];
 for (const row of rows) {
  const kind = workerToolActionKind(row,runtime);
  if (!seen.has(kind)) {
   seen.add(kind);
   ordered.push(kind);
  }
 }
 return ordered;
}

function capitalizeLeading(text: string): string {
 return text ? text[0].toUpperCase() + text.slice(1) : text;
}

export function workerToolGroupSummary(rows: readonly Pick<WorkerMessage, 'tool'>[], t: WorkerTranslator, runtime?: string): string {
 const actions = workerToolGroupActionKinds(rows,runtime).map(kind => t(actionLabelKeys[kind]));
 if (actions.length === 0) {
  return capitalizeLeading(t('chat.workbenchActionSummaryOne', {action: t('chat.workbenchActionTool')}));
 }
 if (actions.length === 1) {
  return capitalizeLeading(t('chat.workbenchActionSummaryOne', {action: actions[0]}));
 }
 if (actions.length === 2) {
  return capitalizeLeading(t('chat.workbenchActionSummaryTwo', {first: actions[0], second: actions[1]}));
 }
 const leading = actions.slice(0, -1).join(t('chat.workbenchActionSeparator'));
 return capitalizeLeading(t('chat.workbenchActionSummaryMany', {leading, last: actions.at(-1)!}));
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
 const body = input ? turn.rows.slice(1) : turn.rows;

 const taskTerminal = options.isLatestTurn && !options.historic &&
   (!options.activeTurn || !turn.turnKey || options.activeTurn === turn.turnKey)
  ? classifyWorkerTerminalStatus(options.taskStatus)
  : undefined;
 const turnTerminal = classifyWorkerTerminalStatus(options.turnStatus);
 const terminalState = turnTerminal ?? taskTerminal;
 const latestActive = !!options.isLatestTurn && activeTaskStatuses.has(options.taskStatus ?? '');
 const running = !options.historic && !terminalState && (options.activeTurn
  ? turn.turnKey === options.activeTurn || (!turn.turnKey && latestActive)
  : !workerTerminal.has(options.taskStatus ?? '') && (latestActive || turn.rows.some(row => workerItemActive(row.status))));

 if (running) {
  return {input, process: body, running: true};
 }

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
