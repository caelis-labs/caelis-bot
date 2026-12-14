import {memo,useCallback,useLayoutEffect,useMemo,useRef,useState,type MouseEvent,type ReactNode} from 'react';
import {ArrowDownIcon} from '@phosphor-icons/react/dist/csr/ArrowDown';
import type {Task,TaskConversation,TaskFailure} from './backend/contract';
import {CopyText,MessageContent} from './MessageContent';
import {ArtifactLink} from './ArtifactLink';
import {MessageImage} from './MediaMessage';
import {SentAttachments} from './SentAttachments';
import {UserMessageText} from './UserMessageText';
import {WorkerUserBubble} from './WorkerUserBubble';
import {isPreviewImageName} from './message-url';
import {ChatScroll} from './chat-scroll';
import {useAutoHideScrollbar} from './use-auto-hide-scrollbar';
import {useI18n} from './i18n';
import {WorkerDisclosure,WorkerTools} from './WorkerTools';
import {WorkerControls,WorkerDelivery,UnconfirmedWorkerInput} from './WorkerControls';
import {InteractionDrawer,InteractionHistory} from './InteractionDrawer';
import {groupWorkerTimeline,workerMessages,workerLiveReplies,workerTurns,type WorkerMessage} from './worker-messages';
import {workerHistoryPageKey} from './worker-history-pages';
import {interactionQueue} from './interaction-queue';
import {observationForHistory,workerTerminal} from './worker-output-read';
import {workerTitleDetails,type WorkerTitleTask} from './worker-title';
import {classifyWorkerTerminalStatus,formatWorkerTurnDuration,partitionWorkerTurn,workerFailureReason,workerTurnProcessLabel} from './worker-turn-presentation';
import {workerObservationStatusKey,type useWorkerOutput} from './WorkerOutput';

const emptyExpanded:Record<string,boolean>={};
type WorkerHistoryWithTurnStatuses=NonNullable<TaskConversation['history']>&{turnStatuses?:Record<string,string>};

// Both split panes and the standalone native window present the original
// Worker's timeline and controls.
export function WorkerChat({id,task,output,active=true,canEdit=true,showRequests=false,showHeading=true}:{
 id:string;task?:Pick<Task,'title'|'status'|'failure'>&WorkerTitleTask;
 output:Omit<ReturnType<typeof useWorkerOutput>,'observations'>;active?:boolean;canEdit?:boolean;showRequests?:boolean;showHeading?:boolean;
}){
 const {t}=useI18n();
 const messages=useMemo(()=>{
  const observed=output.observation?.items??[];
  const activeTurn=output.observation?.activeTurnKey;
  const turn=activeTurn??observed.filter(row=>row.kind!=='approvalNotice').at(-1)?.turnKey;
  const items=output.conversation?observationForHistory(observed,output.conversation,activeTurn):
   observed.filter(row=>row.kind==='approvalNotice'||row.turnKey===turn||row.kind==='user'&&['pending','unknown','rejected'].includes(row.status??''));
  return workerMessages(output.conversation,items,output.observation?.windowStartsAt);
 },[output.conversation,output.observation?.items,output.observation?.windowStartsAt,output.observation?.activeTurnKey]);
 const hasMessages=!!(messages.length||output.earlier?.length);
 const historyLoadFailed=!output.conversation&&!hasMessages&&(output.historyFailed||output.environmentUnavailable);
 const requests=showRequests?interactionQueue(output.observation?.approvals,output.observation?.questions):[];
 const status=output.observation?.task.status??output.conversation?.status;
 const history:WorkerHistoryWithTurnStatuses|null|undefined=output.conversation?.history;
 const failure=output.observation?.task.failure??output.conversation?.failure;
 const currentTask=output.currentObservation?.task;
 const currentStatus=currentTask?.statusCurrent?currentTask.status:undefined;
 const statusKey=workerObservationStatusKey(output.currentObservation);
 const statusTone=statusKey==='native.taskApproval'?'approval':statusKey==='native.taskFailed'?'failed':undefined;
 const details=showHeading?workerTitleDetails(task,t):'';
 // A loading render is not a history baseline; wait for the first observation.
 const observed=!!output.observation;
 const previous=useRef<{id:string;active:boolean;observed:boolean;messages:typeof messages;live:Set<string>}>(undefined);
 const live=useMemo(()=>active&&!output.observationUnavailable&&!workerTerminal.has(status??'')?workerLiveReplies(previous.current?.id===id&&previous.current.active&&previous.current.observed?previous.current.messages:undefined,messages,previous.current?.live??new Set()):new Set<string>(),[id,active,messages,status,output.observationUnavailable]);
 useLayoutEffect(()=>{previous.current={id,active,observed,messages,live}},[id,active,observed,messages,live]);
 const [error,setError]=useState(''),[following,setFollowing]=useState(true);
 const [expanded,setExpanded]=useState<Record<string,Record<string,boolean>>>({});
 const expandedTurns=expanded[id]??emptyExpanded;
 const toggleTurn=useCallback((key:string,next:boolean)=>{
  setExpanded(old=>({...old,[id]:{...old[id],[key]:next}}));
 },[id]);
 const [scrollable,setScrollable]=useState(false);
 const viewport=useRef<HTMLDivElement>(null),content=useRef<HTMLDivElement>(null),scroll=useRef<ChatScroll|null>(null);
 const thumb=useRef<HTMLDivElement>(null);
 const scrollbar=useAutoHideScrollbar(viewport,{thumb,enabled:active,isProgrammatic:()=>scroll.current?.autoAdjusting??false,
  onUserScroll:()=>scroll.current?.scrollbarDragged()});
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
   if(anchor.node.isConnected){
    element.scrollTop+=anchor.node.getBoundingClientRect().top-element.getBoundingClientRect().top-anchor.top;
    scrollbar.current?.suppress();
   }
   prepend.current=undefined;
  }
  scroll.current?.layout();
  scrollbar.current?.sync();
  wasAt.current=element.scrollTop;
 },[id,active,messages,output.earlier,status,output.observation?.activeTurnKey,expandedTurns,historyLoadFailed]);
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
   if(!node||!scroll.current||scroll.current.following)return;
   scroll.current.following=false;remember(scroll.current,element);
   prepend.current={id,node,top:node.getBoundingClientRect().top-element.getBoundingClientRect().top};
  });
 };
 const holdTimeline=useCallback(()=>{
  if(!scroll.current||!viewport.current)return;
  scroll.current.following=false;remember(scroll.current,viewport.current);
 },[remember]);

 const delivery=useMemo(()=>({id,canEdit:canEdit&&active,refresh:output.refresh,
  outstanding:output.observation?.pendingFollowup,receipt:output.observation?.followupReceipt}),
  [id,canEdit,active,output.refresh,output.observation?.pendingFollowup,output.observation?.followupReceipt]);
 const earlierPages=useMemo(()=>output.earlier?.map(page=>
  <EarlierWorkerPage key={workerHistoryPageKey(page)} page={page} report={setError} onInteract={holdTimeline}
   expandedTurns={expandedTurns} onToggleTurn={toggleTurn}/>),[output.earlier,holdTimeline,expandedTurns,toggleTurn]);
 const latestTurnShowsTerminal=useMemo(()=>{
  if(!messages.length)return false;
  const last=workerTurns(messages).at(-1);
  if(!last)return false;
  const part=partitionWorkerTurn(last,{activeTurn:output.observation?.activeTurnKey,taskStatus:status,isLatestTurn:true,
   turnStatus:history?.turnStatuses?.[last.turnKey]});
  return !part.running&&!part.finalReply&&(part.terminalState==='failed'||part.terminalState==='cancelled');
 },[messages,output.observation?.activeTurnKey,status,history]);
 const taskTerminalState=classifyWorkerTerminalStatus(currentStatus);
 const footerFailureReason=workerFailureReason(failure,t);
 const showFooterTerminal=!historyLoadFailed&&!latestTurnShowsTerminal&&(taskTerminalState==='failed'||(taskTerminalState==='cancelled'&&!hasMessages));
 return <section className="worker-chat worker-workbench" data-updates={output.observationFailed?'unavailable':'available'} aria-label={t('chat.taskPanel')}>
  {showHeading&&<header className="worker-chat-heading">
   <div className="worker-chat-title">
    <div className="worker-chat-title-line">
     <h2>{task?.title||t('chat.taskTitle')}</h2>
     {statusKey&&<span className="worker-chat-status" data-state={statusTone} role="status">{t(statusKey)}</span>}
    </div>
    {details&&<div className="worker-chat-machine" title={details}>{details}</div>}
   </div>
  </header>}
  <div className="worker-chat-body"><div className="worker-chat-scroll" ref={viewport} tabIndex={-1}
   onWheel={event=>{if(event.deltaY<0&&!event.ctrlKey)earlier()}}
   onKeyDown={event=>{if(['ArrowUp','PageUp','Home'].includes(event.key))earlier()}}
   onScroll={()=>{
    const element=viewport.current,intent=scroll.current;
    if(!active||!element||!intent)return;
    const top=element.scrollTop;
    // Ignore layout-driven scroll clamps while the user is reading an earlier turn.
    if(!intent.following&&Math.abs(top-wasAt.current)<=1)return;
    const up=top<wasAt.current;
    intent.scrolled();remember(intent,element);wasAt.current=top;
    if(up)earlier();
   }}>
   <div ref={content} className="worker-chat-content">
    <WorkerDelivery.Provider value={delivery}>
     {earlierPages}
     <div data-worker-page="latest">
      <WorkerTimeline messages={messages} history={history} activeTurn={output.observation?.activeTurnKey}
       taskStatus={status} failure={failure} expandedTurns={expandedTurns} onToggleTurn={toggleTurn}
       live={live} observing={!output.observationUnavailable} report={setError} onInteract={holdTimeline}/>
     </div>
    </WorkerDelivery.Provider>
    {!hasMessages&&<p className="worker-chat-empty" role="status">{t(output.conversation?'chat.taskHistoryEmpty':historyLoadFailed?'chat.taskHistoryLoadFailed':'chat.taskLoading')}</p>}
   </div>
  </div>
   <div className="conversation-scroll-thumb" ref={thumb} hidden aria-hidden="true"/>
   {!following&&scrollable&&<button type="button" className="worker-chat-latest" aria-label={t('chat.taskLatest')} onClick={latest}>
    <ArrowDownIcon size={16} weight="bold" aria-hidden="true"/>
   </button>}
  </div>
  {showFooterTerminal&&<div className="worker-run-failed" data-state={taskTerminalState} role="status">
   <p>{t(taskTerminalState==='failed'?'chat.workbenchFailed':'chat.workbenchCancelled')}</p>
   {footerFailureReason&&<p className="worker-run-failed-reason">{footerFailureReason}</p>}
  </div>}
  <WorkerControls id={id} title={task?.title||t('chat.taskTitle')} value={output.observation}
   unavailable={output.observationUnavailable} canEdit={canEdit} refresh={output.refresh}
   requests={requests.length>0&&<InteractionDrawer queue={requests}
    enabled={active} refresh={output.refresh} unavailable={output.observationUnavailable} readOnly={!canEdit}/>}/>
  {error&&<div className="worker-chat-notice" role="status"><span>{error}</span><button className="text-action" onClick={()=>setError('')}>{t('chat.taskDismiss')}</button></div>}
 </section>;
}


const EarlierWorkerPage=memo(function EarlierWorkerPage({page,report,onInteract,expandedTurns,onToggleTurn}:{
 page:TaskConversation;report:(message:string)=>void;onInteract:()=>void;
 expandedTurns:Record<string,boolean>;onToggleTurn:(key:string,next:boolean)=>void;
}){
 const messages=useMemo(()=>workerMessages(page),[page]);
 return <div data-worker-page="earlier"><WorkerTimeline messages={messages} history={page.history}
  expandedTurns={expandedTurns} onToggleTurn={onToggleTurn}
  historic report={report} onInteract={onInteract}/></div>;
});

const WorkerTimeline=memo(function WorkerTimeline({messages,history,activeTurn,taskStatus,failure,expandedTurns,onToggleTurn,live,observing,report,onInteract,historic}:{
 messages:WorkerMessage[];history?:WorkerHistoryWithTurnStatuses|null;activeTurn?:string;taskStatus?:string;failure?:TaskFailure|null;
 expandedTurns?:Record<string,boolean>;onToggleTurn?:(key:string,next:boolean)=>void;
 live?:ReadonlySet<string>;observing?:boolean;report:(message:string)=>void;onInteract:()=>void;historic?:boolean;
}){
 const {t}=useI18n();
 const turns=useMemo(()=>workerTurns(messages),[messages]);
 const inputStatus=(message:WorkerMessage)=>{
  if(message.status==='unknown'&&message.requestId&&message.turnKey){
   return <UnconfirmedWorkerInput key={message.turnKey} request={message.requestId}/>;
  }
  const key=message.status==='pending'?'chat.statusSending':message.status==='unknown'?'chat.workbenchInputUnconfirmed':
   message.status==='rejected'?'chat.workbenchInputRejected':undefined;
  return key?<p className="worker-input-status" data-state={message.status}>{t(key)}</p>:null;
 };
 const renderMessage=(message:WorkerMessage,finalReply=false)=>{
  const inlineIDs=new Set(message.links?.map(link=>link.file.id).filter(Boolean));
  const extraArtifacts=message.artifacts.filter(file=>!inlineIDs.has(file.id));
  const user=message.role==='user';
  const imageArtifacts=extraArtifacts.filter(file=>file.id&&isPreviewImageName(file.name));
  const fileArtifacts=extraArtifacts.filter(file=>!file.id||!isPreviewImageName(file.name));
  return <article key={message.id} data-worker-message={message.id}
   className={`worker-message ${message.role}`} aria-label={message.role==='summary'?t('chat.workbenchReasoningSummary'):undefined}>
   {user?<WorkerUserBubble text={message.text} report={report}>
    {message.text&&<UserMessageText className="worker-user-text" text={message.text} onToggle={onInteract}>
     <MessageContent text={message.text} links={message.links} report={report}/>
    </UserMessageText>}
    {inputStatus(message)}
    {extraArtifacts.length>0&&<SentAttachments files={extraArtifacts} report={report}/>}
   </WorkerUserBubble>:<>
    {message.interactionNotice&&<InteractionHistory item={message.interactionNotice}/>}
    {message.text&&<MessageContent text={message.text} links={message.links} report={report} animate={live?.has(message.id)}/>}
    {!!imageArtifacts.length&&<div className="worker-artifact-images">{imageArtifacts.map(file=><MessageImage key={file.id} value={{id:file.id,name:file.name,width:0,height:0}} label={file.name} inline report={report}/>)}</div>}
    {!!fileArtifacts.length&&<div className="artifacts">{fileArtifacts.map(file=><ArtifactLink key={file.id} file={file} report={report}/>)}</div>}
   </>}
   {message.text&&finalReply&&<div className="worker-message-actions"><CopyText text={message.text} report={report}/></div>}
  </article>;
 };
 const renderGroups=(rows:WorkerMessage[])=>groupWorkerTimeline(rows).map(group=>group[0].tool
  ?<WorkerTools key={group[0].id} rows={group} observing={observing} report={report} onInteract={onInteract}/>
  :renderMessage(group[0]));

 return turns.map((turn,turnIndex)=>{
  const isLatestTurn=!historic&&turnIndex===turns.length-1;
  const part=partitionWorkerTurn(turn,{activeTurn,taskStatus,isLatestTurn,historic,turnStatus:history?.turnStatuses?.[turn.turnKey]});
  const nodes:ReactNode[]=[];
  if(part.input)nodes.push(renderMessage(part.input));
  const ms=turn.first?history?.elapsedMs?.[turn.turnKey]:undefined;
  const terminal=part.terminalState;
  const state=part.running?'running':terminal;
  let processLabel=part.running?t('chat.statusInProgress'):terminal?workerTurnProcessLabel(terminal,ms,t):t('chat.workbenchTurnActivity');
  const detachedTools=!part.running&&!turn.first&&!part.finalReply&&part.process.length>0&&part.process.every(row=>!!row.tool);
  const showTerminal=!part.finalReply&&(part.terminalState==='failed'||part.terminalState==='cancelled');
  const reason=showTerminal&&isLatestTurn?workerFailureReason(failure,t):undefined;
  const staticDuration=!part.process.length&&terminal&&formatWorkerTurnDuration(ms,t)?processLabel:undefined;
  // Only fold by default when the turn has a settled reply outside its process.
  // Each segment keeps its own explicit override across updates.
  const defaultOpen=!part.finalReply;
  const appendProcess=(rows:WorkerMessage[],key:string)=>{
   if(!rows.length)return;
   if(detachedTools)nodes.push(...renderGroups(rows));
   else nodes.push(<WorkerDisclosure key={`process:${key}`} className="worker-turn-process" state={state}
    defaultOpen={defaultOpen} open={expandedTurns?.[key]} onToggle={next=>onToggleTurn?.(key,next)} lazy onInteract={onInteract}
    label={<span className="worker-turn-process-label">{processLabel}</span>}>
    <div className="worker-turn-process-body">{renderGroups(rows)}</div>
   </WorkerDisclosure>);
   // Steering splits the process, but the elapsed time belongs to the whole turn.
   if(terminal&&ms!==undefined)processLabel=workerTurnProcessLabel(terminal,undefined,t);
  };
  let process:WorkerMessage[]=[];
  let processKey=turn.key;
  for(const row of part.process){
   if(row.role!=='user'){
    process.push(row);
    continue;
   }
   appendProcess(process,processKey);
   nodes.push(renderMessage(row));
   process=[];
   processKey=`input:${row.id}`;
  }
  appendProcess(process,processKey);
  if(staticDuration)nodes.push(<p key="duration" className="worker-turn-duration">{staticDuration}</p>);
  if(part.finalReply)nodes.push(renderMessage(part.finalReply,true));
  if(showTerminal)nodes.push(<div key="terminal" className="worker-turn-terminal" data-state={part.terminalState} role="status">
   <p className="worker-turn-terminal-status">{t(part.terminalState==='failed'?'chat.workbenchFailed':'chat.workbenchCancelled')}</p>
   {reason&&<p className="worker-turn-terminal-reason">{reason}</p>}
  </div>);
  return <div className="worker-turn" data-turn-state={state} key={turn.key}>{nodes}</div>;
 });
});
