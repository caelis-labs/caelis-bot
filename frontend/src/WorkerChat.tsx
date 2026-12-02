import {useLayoutEffect,useMemo,useRef,useState,type MouseEvent,type ReactNode} from 'react';
import {ArrowDownIcon} from '@phosphor-icons/react/dist/csr/ArrowDown';
import type {Task} from './backend/contract';
import {CopyText,MessageContent} from './MessageContent';
import {ArtifactLink} from './ArtifactLink';
import {ChatScroll} from './chat-scroll';
import {useI18n} from './i18n';
import {WorkerDisclosure,WorkerSpinner,WorkerTools} from './WorkerTools';
import {WorkerControls} from './WorkerControls';
import {groupWorkerTimeline,workerMessages,workerMessageStart,workerLiveReplies,workerTurns,workerTurnStart,workerTurnSections,type WorkerMessage} from './worker-messages';
import {workerModelLabel,workerTerminal} from './worker-output-read';
import {knownWorkerTaskStatusKey,WorkerTaskStatus,type useWorkerOutput} from './WorkerOutput';

type Output=Omit<ReturnType<typeof useWorkerOutput>,'environmentUnavailable'|'refresh'>&{environmentUnavailable?:boolean;refresh?:()=>void};

// Presentation only: the same message protocol, Markdown, files and reading
// intent serve the independent native window and the Web split pane.
export function WorkerChat({id,task,output,onClose,heading,closeLabel,active=true,hideHeading=false,workbench=false,leading,trailing}:{id:string;task?:Pick<Task,'title'|'status'|'machine'|'machineName'|'execution'|'modelProvider'>;output:Output;onClose?:()=>void;heading?:ReactNode;closeLabel?:string;active?:boolean;hideHeading?:boolean;workbench?:boolean;leading?:ReactNode;trailing?:ReactNode}){
 const {t}=useI18n();
 const messages=useMemo(()=>workerMessages(output.conversation,output.observation?.items,workbench),[output.conversation,output.observation,workbench]);
 const status=output.observation?.task.status??output.conversation?.status??task?.status;
 const pendingApproval=workbench&&output.observation?.approvals?.some(approval=>approval.status==='pending');
 const pendingQuestion=workbench&&output.observation?.questions?.some(card=>!card.state);
 const pendingReceipt=workbench&&!!output.observation?.pendingFollowup;
 const awaitingApproval=workbench&&(pendingApproval||knownWorkerTaskStatusKey(status)==='native.taskApproval');
 const statusTone=awaitingApproval?'approval':workbench&&status==='failed'&&!pendingReceipt?'failed':undefined;
 const machine=task?.machine?(task.machineName||t('chat.splitRemote')):!workbench&&task?t('chat.taskLocalMachine'):undefined;
 const model=workbench?workerModelLabel(task):undefined;
 // A loading render is not a history baseline; wait for the first observation.
 const observed=!!output.observation;
 const previous=useRef<{id:string;active:boolean;observed:boolean;messages:typeof messages;live:Set<string>}>(undefined);
 const live=useMemo(()=>active&&!workerTerminal.has(status??'')?workerLiveReplies(previous.current?.id===id&&previous.current.active&&previous.current.observed?previous.current.messages:undefined,messages,previous.current?.live??new Set()):new Set<string>(),[id,active,messages,status]);
 useLayoutEffect(()=>{previous.current={id,active,observed,messages,live}},[id,active,observed,messages,live]);
 const [error,setError]=useState(''),[limit,setLimit]=useState(40),[following,setFollowing]=useState(true);
 const [startID,setStartID]=useState<string>();
 const drafts=useRef(new Map<string,string>());
 const windowStart=workerMessageStart(messages,limit,following?undefined:startID);
 const start=workbench?workerTurnStart(messages,windowStart):windowStart;
 const [scrollable,setScrollable]=useState(false);
 const viewport=useRef<HTMLDivElement>(null),content=useRef<HTMLDivElement>(null),scroll=useRef<ChatScroll|null>(null);
 const reading=useRef(new Map<string,{top:number;following:boolean;limit:number;startID?:string}>()),prepend=useRef<number|undefined>(undefined),restore=useRef<{top:number;limit:number}|undefined>(undefined);
 useLayoutEffect(()=>{
  const element=viewport.current;if(!active||!element)return;
  const intent=new ChatScroll(element);scroll.current=intent;
  const old=reading.current.get(id);setLimit(old?.limit??40);setStartID(old?.startID);setError('');
  if(old){intent.following=old.following;restore.current={top:old.top,limit:old.limit};}
  intent.layout();setFollowing(intent.following);
  let watching=true;
  const observer=new ResizeObserver(()=>{if(watching){intent.layout();setFollowing(intent.following);setScrollable(element.scrollHeight-element.clientHeight>2)}});
  observer.observe(element);if(content.current)observer.observe(content.current);
  return()=>{watching=false;const saved=reading.current.get(id);reading.current.set(id,{...saved,top:saved?.top??0,following:intent.following,limit:saved?.limit??40});observer.disconnect();scroll.current=null;};
 },[id,active]);
 useLayoutEffect(()=>{
  const element=viewport.current;if(!active||!element)return;
  if(restore.current&&restore.current.limit===limit){element.scrollTop=restore.current.top;restore.current=undefined;}
  if(prepend.current!==undefined){element.scrollTop+=element.scrollHeight-prepend.current;prepend.current=undefined;}
  scroll.current?.layout();
 },[id,active,messages,limit,start]);
 const latest=(event:MouseEvent<HTMLButtonElement>)=>{
  if(workbench&&document.activeElement===event.currentTarget)viewport.current?.focus({preventScroll:true});
  scroll.current?.latest();setFollowing(true);setStartID(undefined);
 };
 const earlier=()=>{
  if(viewport.current)prepend.current=viewport.current.scrollHeight;
  const target=workbench?workerTurnStart(messages,Math.max(0,start-40)):Math.max(0,start-40);
  const anchor=messages[target]?.id,value=messages.length-target;
  if(scroll.current)scroll.current.following=false;
  setFollowing(false);setStartID(anchor);setLimit(value);
  reading.current.set(id,{top:viewport.current?.scrollTop??0,following:false,limit:value,startID:anchor});
 };

 const holdTimeline=()=>{
  if(!scroll.current||!viewport.current)return;
  scroll.current.following=false;setFollowing(false);setStartID(messages[start]?.id);
  reading.current.set(id,{top:viewport.current.scrollTop,following:false,limit,startID:messages[start]?.id});
 };
 const renderMessage=(message:WorkerMessage)=><article key={message.id} data-worker-message={message.id}
  className={`worker-message ${message.role}`} aria-label={message.role==='summary'?t('chat.workbenchReasoningSummary'):undefined}>
  {message.text&&<>{message.role!=='summary'&&<div className="worker-message-actions"><CopyText text={message.text} report={setError}/></div>}
   <MessageContent text={message.text} report={setError} animate={live.has(message.id)}/></>}
  {!!message.artifacts.length&&<div className="artifacts">{message.artifacts.map(file=><ArtifactLink key={file.id} file={file} report={setError}/>)}</div>}
 </article>;
 const renderRows=(rows:WorkerMessage[])=>groupWorkerTimeline(rows).map(group=>group[0].tool
  ?<WorkerTools key={group[0].id} rows={group} report={setError} onInteract={holdTimeline}/>
  :renderMessage(group[0]));

 const failed=output.historyFailed||output.observationFailed;
 return <section className={`worker-chat${workbench?' worker-workbench':''}`} data-updates={output.observationFailed?'unavailable':'available'} aria-label={t('chat.taskPanel')}>
  {!hideHeading&&<header className="worker-chat-heading">
   {leading}
   <div className="worker-chat-title">
    <div className="worker-chat-title-line">
     {heading??<h2>{task?.title||t('chat.taskTitle')}</h2>}
     <span className="worker-chat-status" data-state={statusTone} role="status">
      {output.observationFailed&&<>{t('chat.taskLastStatus')} </>}
      {awaitingApproval?t('native.taskApproval'):(pendingQuestion||pendingReceipt)?t('chat.statusAttention'):<WorkerTaskStatus status={status}/>}
     </span>
    </div>
    {(machine||model)&&<div className="worker-chat-machine">
     {machine&&<span title={machine}>{machine}</span>}
     {machine&&model&&<span aria-hidden="true">·</span>}
     {model&&<span className="worker-chat-model" title={model}>{model}</span>}
    </div>}
   </div>
   {trailing}
   {onClose&&<button className="worker-chat-close" onClick={onClose} aria-label={t('chat.closeTaskPanel')}>{closeLabel??t('chat.taskReturn')}</button>}
  </header>}
  {failed&&<div className="worker-chat-notice" role="status"><span>{t(output.environmentUnavailable?'chat.taskEnvironmentDeleted':'chat.taskUpdateUnavailable')}</span>{!output.environmentUnavailable&&<button className="text-action" onClick={output.retry}>{t('chat.taskRetryRead')}</button>}</div>}
  <div className="worker-chat-body"><div className="worker-chat-scroll" ref={viewport} tabIndex={workbench?-1:undefined} onScroll={()=>{if(active&&scroll.current&&viewport.current){const follows=scroll.current.scrolled(),anchor=follows?undefined:messages[start]?.id;setFollowing(follows);setStartID(anchor);reading.current.set(id,{top:viewport.current.scrollTop,following:follows,limit,startID:anchor})}}}>
   <div ref={content} className="worker-chat-content">
    {start>0&&<button className="worker-chat-earlier text-action" onClick={earlier}>{t('chat.taskEarlier')}</button>}
    {workbench?workerTurns(messages.slice(start)).map(turn=>{
     const running=!!turn.turnKey&&turn.turnKey===output.observation?.activeTurnKey;
     const {process,visible}=workerTurnSections(turn,running);
     const failedAction=process.some(row=>row.tool&&row.status==='failed');
     return <div className="worker-turn" key={turn.key}>
      {turn.user&&renderMessage(turn.user)}
      {(process.length>0||running)&&<WorkerDisclosure className="worker-turn-process" defaultOpen={running} onInteract={holdTimeline}
       label={<><span className="worker-disclosure-label">{t(running?'chat.workbenchWorking':'chat.workbenchProcess')}</span>{failedAction&&<span className="worker-tool-state" data-state="failed">{t('chat.workbenchActionFailed')}</span>}{running&&<WorkerSpinner/>}</>}>
       <div className="worker-turn-steps">{renderRows(process)}</div>
      </WorkerDisclosure>}
      {renderRows(visible)}
     </div>;
    }):messages.slice(start).map(renderMessage)}
    {!messages.length&&<p className="worker-chat-empty" role="status">{t(output.conversation?'chat.taskHistoryEmpty':failed?'chat.taskHistoryUnavailable':'chat.taskLoading')}</p>}
   </div>
  </div>{!following&&!workbench&&<button className="worker-chat-latest" onClick={latest}>{t('chat.taskLatest')}<ArrowDownIcon size={13} weight="bold" aria-hidden="true"/></button>}</div>
  {workbench&&scrollable&&!following&&<div className="worker-latest-row"><button className="worker-chat-latest" onClick={latest}>{t('chat.taskLatest')}<ArrowDownIcon size={13} weight="bold" aria-hidden="true"/></button></div>}
  {workbench&&status==='failed'&&<p className="worker-run-failed" role="status">{t('chat.workbenchFailed')}</p>}
  {workbench&&<WorkerControls key={id} id={id} title={task?.title||t('chat.taskTitle')} value={output.observation}
   initialDraft={drafts.current.get(id)} saveDraft={(value,expected)=>{
    if(expected!==undefined&&drafts.current.get(id)!==expected)return;
    if(value)drafts.current.set(id,value);else drafts.current.delete(id);
   }}
   unavailable={output.observationFailed} refresh={output.refresh??output.retry}/>}
  {error&&<div className="worker-chat-notice" role="status"><span>{error}</span><button className="text-action" onClick={()=>setError('')}>{t('chat.taskDismiss')}</button></div>}
 </section>;
}
