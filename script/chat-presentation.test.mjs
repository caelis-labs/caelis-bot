import { test } from 'node:test';
import assert from 'node:assert/strict';
import { activeReplyID, canSubmit, chatActivity, composerAction, incompleteAssistant, liveReplyIDs, settledChatWaitingTurn, shouldCloseHistoryOnKey, withOutgoing } from '../frontend/src/chat-presentation.ts';
import { ConversationOrder } from '../frontend/src/chat-observation.ts';
import { bubblePresentation, reduceBubbleNotice } from '../frontend/src/bubble-notice.ts';

const running = { connection:'ready', phase:'working', currentTurn:'current',
 canInterrupt:true, canSend:false, canSteer:true, items:[], approvals:[], reviews:[] };

test('only the visible pending bubble can target its original Worker',()=>{
 const show=(id,taskId)=>({type:'show',notice:{id,taskId,message:'Waiting for confirmation',pending:true}});
 const target=(notice,attention=false)=>bubblePresentation('Reply',true,attention,notice).taskId;
 const first=reduceBubbleNotice(null,show(1,'original'));
 assert.equal(target(first),'original');
 assert.equal(target(first,true),undefined);
 const second=reduceBubbleNotice(first,show(2,'next'));
 assert.equal(target(reduceBubbleNotice(second,{type:'dismiss',id:1})),'next');
 assert.equal(target(reduceBubbleNotice(second,{type:'clearPending'})),undefined);
 assert.equal(target({...second,pending:false}),undefined);
 for(const invalid of [undefined,null,17,'','   '])assert.equal(target(reduceBubbleNotice(second,show(3,invalid))),undefined);
});

test('Main Chat yields while streaming, resumes after progress, and retires only when the turn ends', () => {
 const order = new ConversationOrder();
 let snapshot = null, settled = '', revision = 0;
 const show = (patch, expected, rev = ++revision, outgoing = []) => {
  const next = {...running, ...snapshot, processEpoch:'first', ...patch};
  if (order.accept(order.request(),rev,next.processEpoch)) {
   settled = settledChatWaitingTurn(snapshot,next,settled);
   snapshot = next;
  }
  assert.equal(chatActivity(snapshot,outgoing,settled),expected);
 };
 const read = {kind:'read',target:'README.md'};
 const execute = {kind:'execute',target:'git status'};
 const taskCard = {id:'task-1',kind:'assistant',turnKey:'current',status:'inProgress',text:'Worker running',task:{id:'worker'}};
 const input = {id:'u-1',kind:'user',turnKey:'current',text:'One more thing'};
 const question = {id:'q-1',kind:'assistant',turnKey:'current',text:'Choose one',questionCards:[{}]};
 const toolResult = {id:'t-1',kind:'tool',turnKey:'current',text:'File',artifacts:[{}]};
 const progress = {id:'p-1',kind:'assistant',turnKey:'current',status:'inProgress',text:''};
 const old = {...progress,id:'old-1',turnKey:'earlier',text:'Previous turn'};
 const nonReplies = [old,input,taskCard,question,toolResult,progress];
 show({items:[old]},'thinking');
 show({activity:read},'tool');
 show({items:nonReplies},'tool');
 show({activity:null},'thinking');
 const visible = [...nonReplies.slice(0,-1),{...progress,text:'First progress'}];
 show({items:visible},null);
 // Settled progress text during an active turn resumes real tool/thinking states (0.38.1 regression).
 const settledProgress = [...visible.slice(0,-1),{...visible.at(-1),text:'First progress, streamed',status:'completed',workerPhase:'commentary'}];
 show({items:settledProgress,activity:execute},'tool');
 show({activity:null},'thinking');
 show({activity:read},'tool');
 // Unmarked completed prose while still working cannot prove the turn ended.
 show({items:[...settledProgress,{...progress,id:'p-2',text:'Another assistant message',status:'completed'}],activity:null},'thinking');
 show({activity:read},'tool');
 show({phase:'sending',items:[...settledProgress,{...input,status:'sending'}]},'thinking');
 show({phase:'interrupting'},'stopping');
 show({phase:'completed',currentTurn:'',canInterrupt:false},null);
 show({phase:'working',currentTurn:'current',activity:read,items:nonReplies},null,1);
 show({phase:'working',currentTurn:'current',activity:read,items:nonReplies},null);
 show({phase:'working',currentTurn:''},null);
 show({phase:'working',currentTurn:'next'},'tool');
 show({phase:'interrupting'},'stopping');
 show({phase:'interrupted',currentTurn:''},null);
 show({phase:'working',currentTurn:'next'},null);
 show({phase:'working',currentTurn:'last',activity:null},'thinking');
 show({phase:'failed',canInterrupt:false},null);
 show({},'thinking',++revision,[{kind:'user',requestId:'next-request',status:'sending',turnKey:''}]);
 show({phase:'working',currentTurn:'last',activity:read},null);
 show({phase:'idle',currentTurn:'ready'},null);
 show({phase:'working',currentTurn:'ready'},'tool');
 show({phase:'idle'},null);
 show({phase:'working'},null);
 show({processEpoch:'replacement',phase:'working',currentTurn:'last',activity:null},'thinking',1);
});

test('Main Chat distinguishes streaming, commentary, final_answer, ACP running, approvals, questions, and Worker-only state', () => {
 const runSequence = steps => {
  let snapshot = null, settled = '', revision = 0;
  for (const [label, patch, expected, outgoing = []] of steps) {
   const next = {...running, ...snapshot, processEpoch:'seq', ...patch, revision:++revision};
   settled = settledChatWaitingTurn(snapshot,next,settled);
   snapshot = next;
   assert.equal(chatActivity(snapshot,outgoing,settled),expected,label);
  }
 };
 const execute = {kind:'execute',target:'go test ./...'};
 const read = {kind:'read',target:'Panel.tsx'};
 const commentary = {id:'c-1',kind:'assistant',turnKey:'t1',status:'completed',workerPhase:'commentary',text:'Checking'};
 const finalAnswer = {id:'f-1',kind:'assistant',turnKey:'t1',status:'completed',workerPhase:'final_answer',text:'Done'};
 const future = Math.floor(Date.now()/1000)+3600;
 const residentQuestion = {shortId:'Q1',binding:'fp-1',state:'',workerSource:false,expiresAt:future};
 const workerQuestion = {shortId:'Q2',binding:'fp-2',state:'',workerSource:true,expiresAt:future};
 const expiredQuestion = {shortId:'Q3',binding:'fp-3',state:'',workerSource:false,expiresAt:Math.floor(Date.now()/1000)-10};

 // Codex-like turn: progress -> tool -> thinking -> tool -> final_answer -> completed -> late event.
 runSequence([
  ['turn starts', {currentTurn:'t1',activity:null,items:[]}, 'thinking'],
  ['progress streams', {items:[{...commentary,status:'inProgress'}]}, null],
  ['progress closes, still working', {items:[commentary],activity:null}, 'thinking'],
  ['execute tool starts', {activity:execute}, 'tool'],
  ['execute tool finishes', {activity:null}, 'thinking'],
  ['read tool starts', {activity:read}, 'tool'],
  ['concurrent streaming hides tool', {items:[commentary,{...finalAnswer,status:'inProgress'}]}, null],
  ['final_answer completes before turn/completed', {items:[commentary,finalAnswer],activity:null}, null],
  ['steer after final_answer resumes thinking', {items:[commentary,finalAnswer],activity:null}, 'thinking', [{id:'outgoing:s1',requestId:'s1',kind:'user',status:'sending',turnKey:''}]],
  ['tool after final_answer shows tool', {activity:read}, 'tool'],
  ['turn completes', {phase:'completed',currentTurn:'',canInterrupt:false,activity:null,workerStatuses:{w1:'working'}}, null],
  ['late working snapshot does not flash back', {phase:'working',currentTurn:'t1',canInterrupt:true,activity:execute}, null],
 ]);

 // Caelis-like turn with Worker approval (owner: 'task', empty turnKey) and resident approval/question handoff.
 runSequence([
  ['caelis turn starts', {currentTurn:'c1',activity:null,items:[],interactionQuestions:[]}, 'thinking'],
  ['worker approval does not hide resident work', {approvals:[{id:'wa',owner:'task',status:'pending',turnKey:''}]}, 'thinking'],
  ['worker question does not hide resident work', {approvals:[],interactionQuestions:[workerQuestion]}, 'thinking'],
  ['expired or unknown question does not hide work', {interactionQuestions:[expiredQuestion,{...residentQuestion,state:'unknown'}]}, 'thinking'],
  ['resident question card takes over', {interactionQuestions:[residentQuestion]}, null],
  ['dispatching question answer keeps card in charge', {interactionQuestions:[{...residentQuestion,state:'dispatching'}]}, null],
  ['answered question resumes active work', {interactionQuestions:[],activity:execute}, 'tool'],
  ['history-only and previous conversation approvals ignored', {approvals:[{id:'ha',status:'pending',historyOnly:true},{id:'pa',owner:'previousConversation',status:'pending',turnKey:''}]}, 'tool'],
  ['resident approval card takes over', {approvals:[{id:'ca',owner:'conversation',status:'pending',turnKey:''}]}, null],
  ['resolved approval resumes thinking', {approvals:[{id:'ca',owner:'conversation',status:'resolved',turnKey:''}],activity:null}, 'thinking'],
  ['background worker only never shows bubble', {phase:'working',currentTurn:'',activity:execute}, null],
  ['aggregate idle after completed hides bubble', {phase:'completed',currentTurn:'',workerStatuses:{w1:'working'},activity:null}, null],
 ]);

 // Fallback item.questionCards when interactionQuestions is omitted.
 runSequence([
  ['fallback active resident question hides bubble', {currentTurn:'q1',items:[{id:'qm',kind:'assistant',turnKey:'q1',status:'completed',text:'Pick one',questionCards:[residentQuestion]}]}, null],
  ['explicit empty interactionQuestions supersedes item card', {interactionQuestions:[]}, 'thinking'],
 ]);

 // ACP resident streaming status='running' hides bubble while active.
 runSequence([
  ['acp turn starts', {currentTurn:'a1',activity:null,items:[]}, 'thinking'],
  ['acp streaming reply hides waiting', {items:[{id:'a1/assistant',kind:'assistant',turnKey:'a1',status:'running',text:'Working on it'}]}, null],
  ['acp turn completes', {phase:'completed',currentTurn:'',items:[{id:'a1/assistant',kind:'assistant',turnKey:'a1',status:'completed',text:'Working on it'}]}, null],
 ]);
});

test('accepted input keeps waiting until the same request reaches the observed transcript',()=>{
 const input={id:'outgoing:original',requestId:'original',kind:'user',status:'accepted'};
 const before={...running,phase:'idle',currentTurn:'',canInterrupt:false};
 assert.equal(chatActivity(before,[input]),'thinking');
 assert.equal(chatActivity({...running,items:[{...input,id:'native'}]},[input]),'thinking');
 assert.equal(chatActivity({...running,phase:'completed',currentTurn:'',items:[input,{id:'reply',kind:'assistant',text:'done',status:'completed'}]},[input]),null);
 assert.equal(chatActivity(before,[{...input,status:'rejected'}]),null);
});

test('a prior partial is marked incomplete after its turn, while later completed text stays final',()=>{
 const partial={id:'partial',kind:'assistant',turnKey:'old',text:'已收到的片段',status:'inProgress'};
 const following={...partial,id:'following',text:'完整回复',status:'completed'};
 const done={...running,phase:'completed',currentTurn:'',items:[partial,following]};
 assert.equal(incompleteAssistant(partial,done),true);
 assert.equal(incompleteAssistant(following,done),false);
 assert.equal(incompleteAssistant({...partial,status:'incomplete'},done),true);
 assert.equal(incompleteAssistant({...partial,turnKey:'current'},running),false);
 assert.equal(incompleteAssistant({...partial,kind:'activity'},done),false);
 assert.equal(activeReplyID(done),null);
 assert.deepEqual([...liveReplyIDs(running,{...running,items:[partial,following]},new Set(['partial','following']))],[]);
 assert.deepEqual([...liveReplyIDs(running,{...running,items:[{...partial,turnKey:'current'},following]},new Set())],['partial']);
});

test('empty running input stops; text or attachments switch back to send without changing capability', () => {
 assert.equal(composerAction(running,false),'stop');
 assert.equal(composerAction(running,true),'send');
 assert.equal(composerAction({...running,canSteer:false},true),'send');
 assert.equal(composerAction({...running,canInterrupt:false},false),'send');
 assert.equal(composerAction(null,false),'send');
});

test('waiting excludes approvals, recovery and terminal states, even with a remaining interrupt capability', () => {
 assert.equal(chatActivity(running),'thinking');
 assert.equal(chatActivity({...running,phase:'sending'}),'thinking');
 for(const phase of ['completed','failed','interrupted','unconfirmed','attention']) {
  assert.equal(chatActivity({...running,phase}),null,phase);
 }
 assert.equal(chatActivity({...running,phase:'unknown',canSend:false,canSteer:false}),'recovering');
 assert.equal(chatActivity({...running,connection:'disconnected'}),null);
 for(const status of ['pending','sending','sent','unknown','unavailable']) {
  assert.equal(chatActivity({...running,approvals:[{status}]}),null,status);
 }
 assert.equal(chatActivity({...running,phase:'interrupting'}),'stopping');
 assert.equal(chatActivity({...running,reviews:[{status:'inProgress'}]}),'thinking');
});

test('worker and historical reviews never animate the current conversation',()=>{
 const active={...running,reviews:[{status:'inProgress',turnKey:'worker'}],approvals:[{status:'pending',turnKey:'worker'}]};
 assert.equal(chatActivity(active),'thinking');
 assert.equal(composerAction({...active,canInterrupt:false,canSend:true,currentTurn:''},false),'send');
 const replying={...active,items:[{id:'answer',kind:'assistant',turnKey:'current',text:'answer',status:'inProgress'}]};
 assert.equal(activeReplyID(replying),'answer');
 assert.equal(chatActivity(replying),null);
 assert.equal(chatActivity({...active,reviews:[{status:'inProgress',turnKey:'current'}]}),'thinking');
 assert.equal(chatActivity({...active,phase:'completed',currentTurn:''}),null);
});

test('the same turn does not return to first-response dots after any visible reply', () => {
 const item={id:'answer',kind:'assistant',turnKey:'current',text:'正在回复',status:'inProgress'};
 assert.equal(chatActivity({...running,items:[item]}),null);
 assert.equal(chatActivity({...running,items:[{...item,status:'inProgress'}]}),null);
 for(const change of [{text:''},{turnKey:'previous'},{kind:'activity'}]) {
  assert.equal(chatActivity({...running,items:[{...item,...change}]}),'thinking');
 }
 for(const status of ['completed','']) {
  assert.equal(chatActivity({...running,items:[{...item,status}]}),null);
 }
 assert.equal(chatActivity({...running,phase:'completed',items:[item]}),null);
 assert.equal(chatActivity({...running,currentTurn:'next',items:[item]}),'thinking');
});

test('only the latest streaming reply owns reply animation; control states and quiet work preempt it',()=>{
 const item={id:'first',kind:'assistant',turnKey:'current',text:'第一段',status:'inProgress'};
 const snapshot={...running,items:[item,{...item,id:'latest'}]};
 assert.equal(activeReplyID(snapshot),'latest');assert.equal(chatActivity(snapshot),null);
 for(const update of [{quiet:true},{phase:'interrupting'},{phase:'completed'},{connection:'disconnected'},{approvals:[{status:'pending'}]}])assert.equal(activeReplyID({...snapshot,...update}),null);
 assert.equal(activeReplyID({...snapshot,reviews:[{status:'inProgress'}]}),'latest');
 assert.equal(activeReplyID({...running,items:[{...item,turnKey:'previous'}]}),null);
});

test('automatic checks and silent completion do not add thinking rows',()=>{
 assert.equal(chatActivity({...running,scheduled:true,quiet:true}),null);
 assert.equal(chatActivity({...running,scheduled:true,quiet:false,phase:'interrupting'}),'stopping');
 assert.equal(chatActivity({...running,scheduled:true,quiet:false,phase:'failed'}),null);
});

test('streaming text hides tool waiting; completed commentary restores it; control states still win',()=>{
 const snapshot={...running,activity:{kind:'read',target:'README.md'},items:[{id:'answer',kind:'assistant',turnKey:'current',text:'I will check',status:'inProgress'}]};
 assert.equal(chatActivity(snapshot),null);
 assert.equal(chatActivity({...snapshot,items:[{...snapshot.items[0],status:'completed'}]}),'tool');
 // Recovery has no agentMessage status; old commentary is not proof of streaming.
 assert.equal(chatActivity({...snapshot,items:[{...snapshot.items[0],status:''}]}),'tool');
 assert.equal(chatActivity({...snapshot,items:[{...snapshot.items[0],text:''}]}),'tool');
 assert.equal(chatActivity({...snapshot,items:[{...snapshot.items[0],turnKey:'old'}]}),'tool');
 assert.equal(chatActivity({...snapshot,reviews:[{status:'inProgress'}]}),null);
 assert.equal(chatActivity({...snapshot,approvals:[{status:'pending'}]}),null);
 assert.equal(chatActivity({...snapshot,phase:'interrupting'}),'stopping');
 assert.equal(chatActivity({...snapshot,phase:'completed'}),null);
 assert.equal(chatActivity({...snapshot,connection:'offline'}),null);
});


test('chat editor uses native send/steer capability and optimistic inputs merge by identity',()=>{
 assert.equal(canSubmit(running),true);
 assert.equal(canSubmit({...running,canSend:false,canSteer:false}),false);
 assert.equal(canSubmit(null),false);
 assert.equal(canSubmit({...running,canSteer:false},true),true);
 for(const quoted of [false,true]){
  assert.equal(canSubmit({...running,canSend:true,connectionIssue:'setup_required'},quoted),false);
 }
 const first={id:'local-1',requestId:'one',kind:'user',text:'same',status:'sending'};
 const second={...first,id:'local-2',requestId:'two'};
 assert.deepEqual(withOutgoing([], [first]),[first]);
 const native={...first,id:'native-1',status:'completed'};
 assert.deepEqual(withOutgoing([native],[first,second]),[native,second]);
 assert.deepEqual(withOutgoing([{id:'foreign',text:'same'}],[first]),[{id:'foreign',text:'same'},first]);
});

test('the local outbox starts thinking before Runtime polling and yields to authoritative replies',()=>{
 const idle={...running,phase:'completed',currentTurn:'',canSend:true,canSteer:false,canInterrupt:false};
 const pending={id:'local',requestId:'original',kind:'user',text:'hello',status:'sending'};
 assert.equal(chatActivity(idle,[pending]),'thinking');
 assert.equal(chatActivity({...idle,items:[pending]}),'thinking','native outbox continues the same indicator');
 assert.equal(chatActivity({...idle,items:[{...pending,id:'native',status:'accepted'}]},[pending]),null,'native confirmation supersedes stale optimistic status');
 assert.equal(chatActivity({...idle,connection:'offline'},[pending]),null);
 assert.equal(chatActivity({...idle,approvals:[{status:'pending'}]},[pending]),null);
 assert.equal(chatActivity({...idle,phase:'interrupting'},[pending]),'stopping');
 const reply={id:'reply',turnKey:'current',kind:'assistant',text:'hello back',status:'inProgress'};
 assert.equal(chatActivity({...running,items:[reply]},[pending]),null,'streaming reply already communicates progress');
 for(const status of ['rejected','unknown'])assert.equal(chatActivity(idle,[{...pending,status}]),null,'receipt must end optimistic waiting: '+status);
 assert.equal(chatActivity(idle,[{...pending,status:'accepted'}]),'thinking','accepted receipt precedes transcript observation');
 assert.equal(idle.canInterrupt,false,'presentation never grants stop authority');
});


test('new completed replies are immediate even when no in-progress snapshot was observed',()=>{
 const history={...running,phase:'completed',currentTurn:'',items:[{id:'old',kind:'assistant',text:'历史',status:'completed'}]};
 const answer={id:'new',kind:'assistant',turnKey:'new-turn',text:'在两次轮询之间完成的新回复',status:'completed'};
 const next={...history,items:[...history.items,answer]};
 assert.deepEqual([...liveReplyIDs(null,history,new Set())],[]);
 const live=liveReplyIDs(history,next,new Set());
 assert.deepEqual([...live],[]);
 assert.equal(activeReplyID(next),null);
 assert.deepEqual([...liveReplyIDs(next,next,new Set(['new']))],[]);
});

test('initial/reopened/recovered history and prepended pages do not replay',()=>{
 const item={id:'latest',kind:'assistant',text:'最新历史',status:'completed'};
 const snapshot={...running,items:[item]};
 assert.equal(liveReplyIDs(null,snapshot,new Set(['latest'])).size,0);
 assert.equal(liveReplyIDs({...snapshot,connection:'offline'},snapshot,new Set()).size,0);
 assert.equal(liveReplyIDs(snapshot,{...snapshot,items:[{...item,id:'earlier'},item]},new Set()).size,0);
 assert.equal(liveReplyIDs(snapshot,{...snapshot,items:[{...item,id:'replacement'}]},new Set()).size,0);
});

test('empty started items and extensions stay live only until final status',()=>{
 const item={id:'answer',kind:'assistant',turnKey:'current',text:'',status:'inProgress'};
 const started={...running,items:[item]};
 const completed={...running,phase:'completed',currentTurn:'',items:[{...item,text:'完整回复',status:'completed'}]};
 assert.deepEqual([...liveReplyIDs(started,completed,new Set(['answer']))],[]);
 const initial={...started,items:[{...item,text:'已有部分'}]};
 const extended={...started,items:[{...item,text:'已有部分，加上增量'}]};
 assert.deepEqual([...liveReplyIDs(initial,extended,new Set())],['answer']);
 const commentary={...initial,items:[{...initial.items[0],status:'completed'}]};
 assert.deepEqual([...liveReplyIDs(commentary,extended,new Set())],['answer'],'an ACP message can resume streaming after a tool boundary');
 const corrected={...completed,items:[{...completed.items[0],text:'完整回复，历史修正'}]};
 assert.equal(liveReplyIDs(completed,corrected,new Set()).size,0);
});

test('bounded pet snapshots may replace their previous tail with a new completed reply',()=>{
 const previous={...running,items:[{id:'old',kind:'assistant',text:'旧回复',status:'completed'}]};
 const next={...previous,phase:'completed',items:[{id:'new',kind:'assistant',text:'新回复',status:'completed'}]};
 assert.deepEqual([...liveReplyIDs(previous,next,new Set(['new']),true)],[]);
 assert.deepEqual([...liveReplyIDs(previous,{...next,phase:'working',items:[{...next.items[0],status:'inProgress'}]},new Set(),true)],['new']);
 assert.equal(liveReplyIDs(null,next,new Set(),true).size,0);
});

test('an accepted outbox replacement cannot animate a completed reply',()=>{
 const pending={id:'outgoing:request',requestId:'request',kind:'user',text:'你好',status:'sending'};
 const previous={...running,items:[pending]};
 const next={...running,phase:'completed',currentTurn:'',items:[{...pending,id:'native',status:'completed'},
  {id:'reply',kind:'assistant',text:'你好！',status:'completed'}]};
 assert.deepEqual([...liveReplyIDs(previous,next,new Set())],[]);
 // Identical prose from a different request cannot establish this boundary.
 assert.equal(liveReplyIDs(previous,{...next,items:[{...next.items[0],requestId:'other'},next.items[1]]},new Set()).size,0);
});

test('confirmed Dream has a quiet status that yields to attention and ends with the turn',()=>{
 const dreaming={...running,quiet:true,maintenance:'dreaming'};
 assert.equal(chatActivity(dreaming),'dreaming');
 assert.equal(chatActivity({...dreaming,maintenance:undefined}),null);
 assert.equal(chatActivity({...dreaming,approvals:[{status:'pending'}]}),null);
 assert.equal(chatActivity({...dreaming,phase:'interrupting'}),'stopping');
 for(const change of [{phase:'completed'},{phase:'unknown'},{connection:'offline'},{message:'Recovery required'}])assert.equal(chatActivity({...dreaming,...change}),null);
 assert.equal(canSubmit(dreaming),true,'new user input retains its native capability');
});


 import {approvalOperation,decisionNotDispatched,choiceStyle} from '../frontend/src/approval-presentation.ts';
 test('only structured owning-boundary rejection unlocks an approval',()=>{
  assert.equal(decisionNotDispatched({code:'operation_rejected'}),true);
  assert.equal(decisionNotDispatched({cause:{code:'decision_not_dispatched'}}),true);
  for(const error of [new Error('decision_not_dispatched'),{code:'operation_unconfirmed'},{cause:{Message:'required'}},null])assert.equal(decisionNotDispatched(error),false);
 });

 test('Escape does not close chat history while a menu or modal dialog is open',()=>{
  assert.equal(shouldCloseHistoryOnKey('Escape',false,true,false,false,true,false),false);
  assert.equal(shouldCloseHistoryOnKey('Escape',false,true,true,false,false,false),false);
  assert.equal(shouldCloseHistoryOnKey('Escape',false,true,false,true,false,false),false);
  assert.equal(shouldCloseHistoryOnKey('Escape',false,true,false,false,false,true),false);
  assert.equal(shouldCloseHistoryOnKey('Escape',false,true,false,false,false,false),true);
  assert.equal(shouldCloseHistoryOnKey('w',true,true,false,false,false,false),true);
 });

test('drawer keeps ACP operation text out of the heading without inferring a file effect', ()=>{
 const title="python3 -c 'print(123)' "+'long '.repeat(120);
 const request={action:'permission',title,details:'{"toolCall":{"rawInput":{"BypassSandbox":true}}}'};
 const original=structuredClone(request);
 const fallback=approvalOperation(request,'zh-CN');
 assert.equal(fallback.title,'允许此操作？');
 assert.equal(approvalOperation({title,action:title,choices:[{scope:'allow_once'}]},'en').text,title);
 assert.equal(fallback.text,title);
 assert.equal(fallback.checkSandbox,undefined);
 assert.deepEqual(request,original);
 const path='../../../../../demo/deep path/文件.go';
 const file=approvalOperation({action:'permission',title:'File '+path},'zh-CN');
 assert.equal(file.title,'允许此文件操作？');
 assert.equal(file.text,path);
 const deep='../../../../../demo/'+'nested/'.repeat(12)+'checks/文件.go';
 assert.equal(approvalOperation({action:'permission',title:'File '+deep},'zh-CN').text,deep);
 const read=approvalOperation({titleKey:'chat.approveAgentRead',action:'read',title:path,target:path},'zh-CN');
 assert.equal(read.title,'允许读取文件？');
 assert.equal(read.text,path);
 assert.equal(approvalOperation({action:'permission',title:'Maybe read File '+path},'en').title,'Allow this operation?');
 assert.equal(approvalOperation({titleKey:'chat.approveNetwork',title:'File '+path},'en').title,'Allow network access?');
 const command={line:title,directory:'/tmp/demo',bypassSandbox:true};
 const typed=approvalOperation({...request,command},'zh-CN');
 assert.equal(typed.title,'允许运行此命令？');
 assert.equal(typed.location,command.directory);
 const typedPath=approvalOperation({...request,title:'Run checks?',command:{line:'cat /work/src/input.txt',directory:'/work/src/'}},'en');
 assert.deepEqual([typedPath.title,typedPath.text,typedPath.location],['Run checks?','cat /work/src/input.txt','']);
 for(const line of ['cat /work/src-old/input.txt','cat /archive/work/src/input.txt']){
  const sibling=approvalOperation({...request,command:{line,directory:'/work/src/'}},'en');
  assert.equal(sibling.location,'/work/src/');
 }
 const diff='【修改】'+deep+'\n+some content';
 assert.equal(approvalOperation({titleKey:'chat.approveFiles',details:diff},'en').text,diff);
 const single={titleKey:'chat.confirmationRequired',questions:[{title:'Question?'}]};
 assert.equal(approvalOperation(single,'en').title,'Question?');
 assert.equal(approvalOperation({title:'Review',action:path,target:path,description:path},'en').location,'');
 assert.equal(approvalOperation({title:'Review',action:path,target:path,description:path},'en').description,'');
});

test('provider identifiers cannot turn persistent permissions into primary actions',()=>{
 for(const scope of ['allow_always','session','conversation','rule','always'])
  assert.equal(choiceStyle({scope,id:'accept',label:'Allow once'}),'persistent');
 assert.equal(choiceStyle({id:'allow',scope:'other'}),'');
});

test('both surfaces render all original choices in place, without guessing sandbox facts',async t=>{
 const {createServer}=await import('vite');
 const {createElement}=await import('react');
 const {renderToStaticMarkup}=await import('react-dom/server');
 const server=await createServer({server:{middlewareMode:true,ws:false,watch:null},appType:'custom'});
 t.after(()=>server.close());
 const {ApprovalPrompt}=await server.ssrLoadModule('/src/ApprovalPrompt.tsx');
 const allow={id:'native-a',scope:'allow_once',labelKey:'chat.allowOnce',label:'Yes, run this'};
 const reject={id:'native-b',scope:'reject_once',labelKey:'chat.decline',label:'Decline the request'};
 const title='File ../../../../../demo/review_test.go';
 const card={id:'file',action:'permission',taskTitle:'Review path',status:'pending',title,choices:[allow,reject],sections:[{titleKey:'chat.approvalDetails',text:'original payload'}]};
 const render=value=>renderToStaticMarkup(createElement(ApprovalPrompt,{value,refresh(){}}));
 const html=render(card);
 assert.match(html,/<h3>Allow this file operation\?<\/h3>/);
 assert.ok(html.includes(title.slice(5)));
 assert.match(html,/original payload.*Yes, run this.*Decline the request/);
 assert.doesNotMatch(html,/sandbox|Allow once| · once/i);
 assert.equal(html.match(/<summary>/g).length,1);
 const command={line:'python3 -c demo',directory:'/tmp/demo',bypassSandbox:null};
 const always={id:'persistent',scope:'allow_always',label:'Save this rule',details:'scope details'};
 const mixed=render({...card,command,choices:[reject,always,allow]});
 assert.match(mixed,/python3 -c demo.*\/tmp\/demo.*original payload/);
 assert.match(mixed,/Decline the request.*Save this rule.*scope details.*Yes, run this/);
 assert.doesNotMatch(mixed,/sandbox|remember| · once/i);
 assert.equal(mixed.match(/python3 -c demo/g).length,1);
});
