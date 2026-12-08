import {memo,useCallback,useLayoutEffect,useMemo,useRef,useState,type MouseEvent,type ReactNode} from 'react';
import {ArrowDownIcon} from '@phosphor-icons/react/dist/csr/ArrowDown';
import type {Task,TaskConversation} from './backend/contract';
import {CopyText,MessageContent} from './MessageContent';
import {ArtifactLink} from './ArtifactLink';
import {MessageImage} from './MediaMessage';
import {isPreviewImageName} from './message-url';
import {ChatScroll} from './chat-scroll';
import {useAutoHideScrollbar} from './use-auto-hide-scrollbar';
import {useI18n} from './i18n';
import {WorkerTools} from './WorkerTools';
import {WorkerControls,type WorkerDraft} from './WorkerControls';
import {InteractionHistory} from './InteractionDrawer';
import {groupWorkerTimeline,workerMessages,workerLiveReplies,workerTurns,type WorkerMessage} from './worker-messages';
import {workerHistoryPageKey} from './worker-history-pages';
import {questionExpiredInQueue} from './interaction-queue';
import {observationForHistory,workerTerminal} from './worker-output-read';
import {workerTitleDetails,type WorkerTitleTask} from './worker-title';
import {knownWorkerTaskStatusKey,WorkerTaskStatus,type useWorkerOutput} from './WorkerOutput';

// Both split panes and the standalone native window present the original
// Worker's timeline and controls.
export function WorkerChat({id,task,output,active=true,canEdit=true,leading,trailing}:{
 id:string;task?:Pick<Task,'title'|'status'>&WorkerTitleTask;
 output:ReturnType<typeof useWorkerOutput>;active?:boolean;canEdit?:boolean;leading?:ReactNode;trailing?:ReactNode;
}){
 const {t}=useI18n();
 const messages=useMemo(()=>{
  const observed=output.observation?.items??[];
  const activeTurn=output.observation?.activeTurnKey;
  const turn=activeTurn??observed.filter(row=>row.kind!=='approvalNotice').at(-1)?.turnKey;
  const items=output.conversation?observationForHistory(observed,output.conversation,activeTurn):
   observed.filter(row=>row.kind==='approvalNotice'||row.turnKey===turn);
  return workerMessages(output.conversation,items,output.observation?.windowStartsAt);
 },[output.conversation,output.observation?.items,output.observation?.windowStartsAt,output.observation?.activeTurnKey]);
 const status=output.observation?.task.status??output.conversation?.status??task?.status;
 const pendingApproval=output.observation?.approvals?.some(approval=>approval.status==='pending');
 const pendingQuestion=output.observation?.questions?.some(card=>!card.state&&!questionExpiredInQueue(card));
 const pendingReceipt=!!output.observation?.pendingFollowup;
 const awaitingApproval=pendingApproval||knownWorkerTaskStatusKey(status)==='native.taskApproval';
 const statusTone=awaitingApproval?'approval':status==='failed'&&!pendingReceipt?'failed':undefined;
 const details=workerTitleDetails(task,t);
 // A loading render is not a history baseline; wait for the first observation.
 const observed=!!output.observation;
 const previous=useRef<{id:string;active:boolean;observed:boolean;messages:typeof messages;live:Set<string>}>(undefined);
 const live=useMemo(()=>active&&!workerTerminal.has(status??'')?workerLiveReplies(previous.current?.id===id&&previous.current.active&&previous.current.observed?previous.current.messages:undefined,messages,previous.current?.live??new Set()):new Set<string>(),[id,active,messages,status]);
 useLayoutEffect(()=>{previous.current={id,active,observed,messages,live}},[id,active,observed,messages,live]);
 const [error,setError]=useState(''),[following,setFollowing]=useState(true);
 const drafts=useRef(new Map<string,WorkerDraft>());
 const [scrollable,setScrollable]=useState(false);
 const viewport=useRef<HTMLDivElement>(null),content=useRef<HTMLDivElement>(null),scroll=useRef<ChatScroll|null>(null);
 const scrollbar=useAutoHideScrollbar(viewport,{enabled:active,isProgrammatic:()=>scroll.current?.autoAdjusting??false});
 const reading=useRef(new Map<string,{top:number;following:boolean}>());
 const prepend=useRef<{id:string;node:HTMLElement;top:number}>(undefined);
 const restore=useRef<number|undefined>(undefined);
 const wasAt=useRef(0);
 useLayoutEffect(()=>{
  const element=viewport.current;if(!active||!element)return;
  const intent=new ChatScroll(element);scroll.current=intent;
  const old=reading.current.get(id);
  setError('');
  restore.current=old&&!old.following?old.top:undefined;
  if(restore.current!==undefined)intent.following=false;
  const stopInput=intent.watchInput();
  intent.layout();scrollbar.current?.suppress();setFollowing(intent.following);
  wasAt.current=element.scrollTop;
  const observer=new ResizeObserver(()=>{
   intent.layout();scrollbar.current?.sync();setFollowing(intent.following);setScrollable(element.scrollHeight-element.clientHeight>2);
  });
  observer.observe(element);if(content.current)observer.observe(content.current);
  return()=>{
   stopInput();observer.disconnect();scroll.current=null;prepend.current=undefined;
  };
 },[id,active]);
 useLayoutEffect(()=>{
  const element=viewport.current;if(!active||!element)return;
  if(restore.current!==undefined){element.scrollTop=restore.current;scrollbar.current?.suppress();restore.current=undefined;}
  const anchor=prepend.current;
  if(anchor?.id===id){
   if(anchor.node.isConnected){element.scrollTop+=anchor.node.getBoundingClientRect().top-anchor.top;scrollbar.current?.suppress();}
   prepend.current=undefined;
  }
  scroll.current?.layout();
  scrollbar.current?.sync();
  wasAt.current=element.scrollTop;
 },[id,active,messages,output.earlier]);
 const remember=useCallback((intent:ChatScroll,element:HTMLElement)=>{
  setFollowing(intent.following);
  reading.current.set(id,{top:element.scrollTop,following:intent.following});
 },[id]);
 const latest=(event:MouseEvent<HTMLButtonElement>)=>{
  const element=viewport.current,intent=scroll.current;
  if(!element||!intent)return;
  if(document.activeElement===event.currentTarget)element.focus({preventScroll:true});
  intent.latest();remember(intent,element);
 };
 const earlier=()=>{
  const element=viewport.current;
  if(!active||!element||!output.hasEarlier||element.scrollTop>Math.min(160,element.clientHeight/3))return;
  void output.loadEarlier(()=>{
   const node=content.current?.querySelector<HTMLElement>('[data-worker-page]');
   if(!node||!scroll.current)return;
   scroll.current.following=false;remember(scroll.current,element);
   prepend.current={id,node,top:node.getBoundingClientRect().top};
  });
 };
 const holdTimeline=useCallback(()=>{
  if(!scroll.current||!viewport.current)return;
  scroll.current.following=false;remember(scroll.current,viewport.current);
 },[remember]);

 const earlierPages=useMemo(()=>output.earlier?.map(page=>
  <EarlierWorkerPage key={workerHistoryPageKey(page)} page={page} report={setError} onInteract={holdTimeline}/>),[output.earlier,holdTimeline]);
 const failed=output.historyFailed||output.observationFailed;
 return <section className="worker-chat worker-workbench" data-updates={output.observationFailed?'unavailable':'available'} aria-label={t('chat.taskPanel')}>
  <header className="worker-chat-heading">
   {leading}
   <div className="worker-chat-title">
    <div className="worker-chat-title-line">
     <h2>{task?.title||t('chat.taskTitle')}</h2>
     <span className="worker-chat-status" data-state={statusTone} role="status">
      {output.observationFailed&&<>{t('chat.taskLastStatus')} </>}
      {awaitingApproval?t('native.taskApproval'):(pendingQuestion||pendingReceipt)?t('chat.statusAttention'):<WorkerTaskStatus status={status}/>}
     </span>
    </div>
    {details&&<div className="worker-chat-machine" title={details}>{details}</div>}
   </div>
   {trailing}
  </header>
  {failed&&<div className="worker-chat-notice" role="status"><span>{t(output.environmentUnavailable?'chat.taskEnvironmentDeleted':'chat.taskUpdateUnavailable')}</span>{!output.environmentUnavailable&&<button className="text-action" onClick={output.retry}>{t('chat.taskRetryRead')}</button>}</div>}
  <div className="worker-chat-body"><div className="worker-chat-scroll" ref={viewport} tabIndex={-1}
   onWheel={event=>{if(event.deltaY<0&&!event.ctrlKey)earlier()}}
   onKeyDown={event=>{if(['ArrowUp','PageUp','Home'].includes(event.key))earlier()}}
   onScroll={()=>{
    const element=viewport.current,intent=scroll.current;
    if(!active||!element||!intent)return;
    const up=element.scrollTop<wasAt.current;
    intent.scrolled();remember(intent,element);wasAt.current=element.scrollTop;
    if(up)earlier();
   }}>
   <div ref={content} className="worker-chat-content">
    {earlierPages}
    <div data-worker-page="latest">
     <WorkerTimeline messages={messages} elapsed={output.conversation?.history?.elapsedMs} activeTurn={output.observation?.activeTurnKey}
      live={live} report={setError} onInteract={holdTimeline}/>
    </div>
    {!messages.length&&<p className="worker-chat-empty" role="status">{t(output.conversation?'chat.taskHistoryEmpty':failed?'chat.taskHistoryUnavailable':'chat.taskLoading')}</p>}
   </div>
  </div>
   {!following&&scrollable&&<button type="button" className="worker-chat-latest" aria-label={t('chat.taskLatest')} onClick={latest}>
    <ArrowDownIcon size={16} weight="bold" aria-hidden="true"/>
   </button>}
  </div>
  {status==='failed'&&<p className="worker-run-failed" role="status">{t('chat.workbenchFailed')}</p>}
  <WorkerControls key={id} id={id} title={task?.title||t('chat.taskTitle')} value={output.observation}
   initialDraft={drafts.current.get(id)} saveDraft={(value,expected)=>{
    if(expected!==undefined&&drafts.current.get(id)!==expected)return;
    if(value.text)drafts.current.set(id,value);else drafts.current.delete(id);
   }}
   unavailable={output.observationFailed} canEdit={canEdit} refresh={output.refresh}/>
  {error&&<div className="worker-chat-notice" role="status"><span>{error}</span><button className="text-action" onClick={()=>setError('')}>{t('chat.taskDismiss')}</button></div>}
 </section>;
}


const EarlierWorkerPage=memo(function EarlierWorkerPage({page,report,onInteract}:{
 page:TaskConversation;report:(message:string)=>void;onInteract:()=>void;
}){
 const messages=useMemo(()=>workerMessages(page),[page]);
 return <div data-worker-page="earlier"><WorkerTimeline messages={messages} elapsed={page.history?.elapsedMs}
  historic report={report} onInteract={onInteract}/></div>;
});

const WorkerTimeline=memo(function WorkerTimeline({messages,elapsed,activeTurn,live,report,onInteract,historic}:{
 messages:WorkerMessage[];elapsed?:Record<string,number>;activeTurn?:string;live?:ReadonlySet<string>;
 report:(message:string)=>void;onInteract:()=>void;historic?:boolean;
}){
 const {t}=useI18n();
 const turns=useMemo(()=>workerTurns(messages),[messages]);
 const inputStatus=(message:WorkerMessage)=>{
  if(message.role!=='user')return;
  if(message.status==='pending')return t('chat.workbenchInputPending');
  if(message.status==='unknown')return t('chat.workbenchInputUnconfirmed');
  if(message.status==='rejected')return t('chat.workbenchInputRejected');
 };
 const renderMessage=(message:WorkerMessage)=>{
  const status=inputStatus(message);
  const inlineIDs=new Set(message.links?.map(link=>link.file.id).filter(Boolean));
  const extraArtifacts=message.artifacts.filter(file=>!inlineIDs.has(file.id));
  const imageArtifacts=extraArtifacts.filter(file=>file.id&&isPreviewImageName(file.name));
  const fileArtifacts=extraArtifacts.filter(file=>!file.id||!isPreviewImageName(file.name));
  return <article key={message.id} data-worker-message={message.id}
   className={`worker-message ${message.role}`} aria-label={message.role==='summary'?t('chat.workbenchReasoningSummary'):undefined}>
   {message.interactionNotice&&<InteractionHistory item={message.interactionNotice}/>}
   {message.text&&<>{message.role!=='summary'&&<div className="worker-message-actions"><CopyText text={message.text} report={report}/></div>}
    <MessageContent text={message.text} links={message.links} report={report} animate={live?.has(message.id)}/></>}
   {status&&<p className="worker-input-status" data-state={message.status}>{status}</p>}
   {!!imageArtifacts.length&&<div className="worker-artifact-images">{imageArtifacts.map(file=><MessageImage key={file.id} value={{id:file.id,name:file.name,width:0,height:0}} label={file.name} inline report={report}/>)}</div>}
   {!!fileArtifacts.length&&<div className="artifacts">{fileArtifacts.map(file=><ArtifactLink key={file.id} file={file} report={report}/>)}</div>}
  </article>;
 };
 return turns.map(turn=>{
  const ms=elapsed?.[turn.turnKey];
  const duration=turn.first&&turn.turnKey!==activeTurn&&typeof ms==='number'&&Number.isSafeInteger(ms)&&ms>=0?
   t('chat.workbenchElapsed',{minutes:Math.floor(ms/60000),seconds:Math.floor(ms/1000)%60}):undefined;
  const first=turn.rows[0].role==='user'?turn.rows[0]:undefined;
  return <div className="worker-turn" key={turn.key}>
   {first&&renderMessage(first)}
   {duration&&<p className="worker-turn-duration">{duration}</p>}
   {groupWorkerTimeline(first?turn.rows.slice(1):turn.rows).map(group=>group[0].tool
    ?<WorkerTools key={group[0].id} rows={group} historic={historic} report={report} onInteract={onInteract}/>
    :renderMessage(group[0]))}
  </div>;
 });
});
