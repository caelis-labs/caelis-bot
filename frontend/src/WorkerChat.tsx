import {memo,useCallback,useLayoutEffect,useMemo,useRef,useState,type MouseEvent,type ReactNode} from 'react';
import {ArrowDownIcon} from '@phosphor-icons/react/dist/csr/ArrowDown';
import type {Task,TaskConversation,TaskFailure} from './backend/contract';
import {CopyText,MessageContent} from './MessageContent';
import {ArtifactLink,WorkerArtifactScope} from './ArtifactLink';
import {MessageImage} from './MediaMessage';
import {SentAttachments} from './SentAttachments';
import {UserMessageText} from './UserMessageText';
import {WorkerUserBubble} from './WorkerUserBubble';
import {isPreviewImageName} from './message-url';
import {ChatScroll} from './chat-scroll';
import {useAutoHideScrollbar} from './use-auto-hide-scrollbar';
import {useI18n} from './i18n';
import {WorkerDisclosure,WorkerTools,WorkerToolRuntime} from './WorkerTools';
import {WorkerControls,WorkerDelivery,WorkerInputDelivery} from './WorkerControls';
import {InteractionDrawer,InteractionHistory} from './InteractionDrawer';
import {WorkerWebsites} from './ApprovalPage';
import {groupWorkerTimeline,workerMessages,workerLiveReplies,workerTurns,type WorkerMessage} from './worker-messages';
import {workerDisplayPages,workerHistoryPageKey} from './worker-history-pages';
import {interactionQueue} from './interaction-queue';
import {observationForHistory,workerTerminal} from './worker-output-read';
import {workerTitleDetails,workerTitleIdentity,type WorkerTitleTask} from './worker-title';
import {classifyWorkerTerminalStatus,collapsedWorkerProcess,formatWorkerTurnDuration,partitionWorkerTurn,workerFailureReason,workerTurnProcessLabel,workerToolGroupDefaultOpen,workerToolGroupRunning} from './worker-turn-presentation';
import {workerObservationStatusKey,type useWorkerOutput} from './WorkerOutput';

const emptyExpanded:Record<string,boolean>={};
const readingAnchorSelector='.worker-turn > [data-worker-message],.worker-turn-process > .worker-disclosure,.worker-turn-process-body > [data-worker-message],.worker-turn-process-body > .worker-tool-group,.worker-turn-terminal';
type WorkerHistoryWithTurnStatuses=NonNullable<TaskConversation['history']>&{turnStatuses?:Record<string,string>};

// Track every group, including those hidden by a folded turn. Running state
// drives the spinner; visible message boundaries govern default disclosure.
function workerTimeline(messages:WorkerMessage[],history:WorkerHistoryWithTurnStatuses|null|undefined,
 {activeTurn,taskStatus,historic=false}:{activeTurn?:string;taskStatus?:string;historic?:boolean}){
 const runningGroups=new Set<string>();
 const defaultOpenGroups=new Set<string>();
 const turns=workerTurns(messages).map((turn,index,all)=>{
  const isLatestTurn=!historic&&index===all.length-1;
  const part=partitionWorkerTurn(turn,{activeTurn,taskStatus,isLatestTurn,historic,turnStatus:history?.turnStatuses?.[turn.turnKey]});
  const groups=groupWorkerTimeline(part.process);
  for(const [groupIndex,group] of groups.entries()){
   if(!group[0].tool)continue;
   if(workerToolGroupRunning(group,{turnRunning:part.running,historic}))runningGroups.add(group[0].id);
   if(workerToolGroupDefaultOpen(groups,groupIndex,{turnRunning:part.running,historic}))defaultOpenGroups.add(group[0].id);
  }
  const ms=turn.first?history?.elapsedMs?.[turn.turnKey]:undefined;
  return {turn,part,groups,isLatestTurn,ms};
 });
 return {turns,runningGroups,defaultOpenGroups};
}

// Both split panes and the standalone native window present the original
// Worker's timeline and controls.
export function WorkerChat({id,task,output,active=true,canEdit=true,showRequests=false,showHeading=true}:{
 id:string;task?:Pick<Task,'title'|'status'|'failure'>&WorkerTitleTask;
 output:Omit<ReturnType<typeof useWorkerOutput>,'observations'>;active?:boolean;canEdit?:boolean;showRequests?:boolean;showHeading?:boolean;
}){
 const {t}=useI18n();
 const pages=useMemo(()=>workerDisplayPages(output.earlier,output.conversation),[output.earlier,output.conversation]);
 const messages=useMemo(()=>{
  const observed=output.observation?.items??[];
  const activeTurn=output.observation?.activeTurnKey;
  const turn=activeTurn??observed.filter(row=>row.kind!=='approvalNotice').at(-1)?.turnKey;
  const items=pages.latest?observationForHistory(observed,pages.latest,activeTurn):
   observed.filter(row=>row.kind==='approvalNotice'||row.turnKey===turn||row.kind==='user'&&['pending','unknown','rejected'].includes(row.status??''));
  return workerMessages(pages.latest,items,output.observation?.windowStartsAt);
 },[pages.latest,output.observation?.items,output.observation?.windowStartsAt,output.observation?.activeTurnKey]);
 const hasMessages=!!(messages.length||output.earlier?.length);
 const historyLoadFailed=!output.conversation&&!hasMessages&&(output.historyFailed||output.environmentUnavailable);
 // A user can complete the original website. The resident Bot alone
 // handles the native decision, independently of the website's receipt.
 const websites=output.currentObservation?.approvals?.filter(item=>item.urlChallenge).map(item=>item.id)??[];
 const requests=showRequests?interactionQueue([],output.observation?.questions):[];
 const status=output.observation?.task.status??output.conversation?.status;
 const history:WorkerHistoryWithTurnStatuses|null|undefined=pages.latest?.history;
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
 const activeTurn=output.observation?.activeTurnKey;
 const timeline=useMemo(()=>workerTimeline(messages,history,{activeTurn,taskStatus:status}),[messages,history,activeTurn,status]);
 const [groupOverrides,setGroupOverrides]=useState<Record<string,Record<string,boolean>>>({});
 const expandedGroups=groupOverrides[id]??emptyExpanded;
 const toggleGroup=useCallback((key:string,next:boolean)=>{
  setGroupOverrides(old=>({...old,[id]:{...old[id],[key]:next}}));
 },[id]);
 const [scrollable,setScrollable]=useState(false);
 const viewport=useRef<HTMLDivElement>(null),content=useRef<HTMLDivElement>(null),scroll=useRef<ChatScroll|null>(null);
 const thumb=useRef<HTMLDivElement>(null);
 const scrollbar=useAutoHideScrollbar(viewport,{thumb,enabled:active,isProgrammatic:()=>scroll.current?.autoAdjusting??false,
  onUserScroll:()=>scroll.current?.scrollbarDragged()});
 const reading=useRef(new Map<string,{top:number;following:boolean}>());
 const prepend=useRef<{id:string;node:HTMLElement;top:number;height:number}>(undefined);
 const viewAnchor=useRef<{id:string;node:HTMLElement;top:number}>(undefined);
 const restore=useRef<number|undefined>(undefined);
 const wasAt=useRef(0);
 const captureAnchor=useCallback((element:HTMLElement,intent:ChatScroll|null)=>{
  if(!intent||intent.following){viewAnchor.current=undefined;return;}
  const view=element.getBoundingClientRect();
  const nodes=content.current?.querySelectorAll<HTMLElement>(readingAnchorSelector);
  viewAnchor.current=undefined;
  if(!nodes)return;
  for(const node of nodes){
   const rect=node.getBoundingClientRect();
   if(!rect.height||rect.bottom<=view.top+1)continue;
   if(rect.top>=view.bottom)break;
   // A clipped group's top stays fixed when its rows disappear. Prefer the
   // visible text below it, keeping the group as a fallback if no text is in view.
   if(viewAnchor.current&&!node.matches('article.worker-message'))continue;
   viewAnchor.current={id,node,top:rect.top-view.top};
   if(rect.top>=view.top||!node.classList.contains('worker-tool-group'))break;
  }
 },[id]);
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
  captureAnchor(element,intent);
  const observer=new ResizeObserver(()=>{
   intent.layout();scrollbar.current?.sync();setFollowing(intent.following);setScrollable(element.scrollHeight-element.clientHeight>2);
   if(!intent.following)captureAnchor(element,intent);
  });
  observer.observe(element);if(content.current)observer.observe(content.current);
  return()=>{
   stopInput();observer.disconnect();scroll.current=null;prepend.current=undefined;viewAnchor.current=undefined;
  };
 },[id,active,captureAnchor]);
 useLayoutEffect(()=>{
  const element=viewport.current;if(!active||!element)return;
  let anchored=false;
  if(restore.current!==undefined){element.scrollTop=restore.current;scrollbar.current?.suppress();restore.current=undefined;anchored=true;}
  const anchor=prepend.current;
  if(anchor?.id===id){
   // A split turn can absorb the prepended page and replace its first row.
   element.scrollTop+=anchor.node.isConnected
    ?anchor.node.getBoundingClientRect().top-element.getBoundingClientRect().top-anchor.top
    :element.scrollHeight-anchor.height;
   scrollbar.current?.suppress();
   prepend.current=undefined;
   anchored=true;
  }
  const readingAnchor=viewAnchor.current;
  if(!anchored&&readingAnchor?.id===id&&scroll.current&&!scroll.current.following&&readingAnchor.node.isConnected){
   const rect=readingAnchor.node.getBoundingClientRect();
   if(rect.height>0){
    const delta=rect.top-element.getBoundingClientRect().top-readingAnchor.top;
    if(Math.abs(delta)>0.5){
     element.scrollTop+=delta;
     scrollbar.current?.suppress();
     reading.current.set(id,{top:element.scrollTop,following:false});
    }
   }
  }
  scroll.current?.layout();
  scrollbar.current?.sync();
  wasAt.current=element.scrollTop;
  captureAnchor(element,scroll.current);
 },[id,active,messages,output.earlier,status,output.observation?.activeTurnKey,history?.turnStatuses,expandedTurns,expandedGroups,historyLoadFailed,captureAnchor]);
 const remember=useCallback((intent:ChatScroll,element:HTMLElement)=>{
  setFollowing(intent.following);
  if(intent.following)viewAnchor.current=undefined;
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
   const node=content.current?.querySelector<HTMLElement>('[data-worker-message],.worker-tool-group,.worker-turn-terminal');
   if(!node||!scroll.current||scroll.current.following)return;
   scroll.current.following=false;remember(scroll.current,element);
   prepend.current={id,node,height:element.scrollHeight,top:node.getBoundingClientRect().top-element.getBoundingClientRect().top};
  });
 };
 const holdTimeline=useCallback(()=>{
  if(!scroll.current||!viewport.current)return;
  scroll.current.following=false;remember(scroll.current,viewport.current);captureAnchor(viewport.current,scroll.current);
 },[remember,captureAnchor]);

 const delivery=useMemo(()=>({id,canEdit:canEdit&&active,refresh:output.refresh,
  outstanding:output.observation?.pendingFollowup,receipt:output.observation?.followupReceipt}),
  [id,canEdit,active,output.refresh,output.observation?.pendingFollowup,output.observation?.followupReceipt]);
 const earlierPages=useMemo(()=>pages.earlier.map(page=>
  <EarlierWorkerPage key={workerHistoryPageKey(page)} page={page} report={setError} onInteract={holdTimeline}
   expandedTurns={expandedTurns} onToggleTurn={toggleTurn} expandedGroups={expandedGroups} onToggleGroup={toggleGroup}/>),[pages.earlier,holdTimeline,expandedTurns,toggleTurn,expandedGroups,toggleGroup]);
 const last=timeline.turns.at(-1)?.part;
 const latestTurnShowsTerminal=last&&!last.running&&!last.finalReply&&(last.terminalState==='failed'||last.terminalState==='cancelled');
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
    intent.scrolled();remember(intent,element);wasAt.current=top;captureAnchor(element,intent);
    if(up)earlier();
   }}>
   <div ref={content} className="worker-chat-content">
    <WorkerArtifactScope.Provider value>
    <WorkerToolRuntime.Provider value={workerTitleIdentity(task).relay?undefined:task?.runtime}>
    <WorkerDelivery.Provider key={id} value={delivery}>
     {earlierPages}
     <div data-worker-page="latest">
      <WorkerTimeline timeline={timeline} failure={failure} expandedTurns={expandedTurns} onToggleTurn={toggleTurn}
       expandedGroups={expandedGroups} onToggleGroup={toggleGroup}
       live={live} observing={!output.observationUnavailable} report={setError} onInteract={holdTimeline}/>
     </div>
    </WorkerDelivery.Provider>
    </WorkerToolRuntime.Provider>
    </WorkerArtifactScope.Provider>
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
  <WorkerWebsites key={id} ids={websites} enabled={active&&canEdit&&!output.observationUnavailable} refresh={output.refresh}/>
  <WorkerControls id={id} title={task?.title||t('chat.taskTitle')} value={output.observation}
   unavailable={output.observationUnavailable} canEdit={canEdit} refresh={output.refresh}
   requests={requests.length>0&&<InteractionDrawer queue={requests}
    enabled={active} refresh={output.refresh} unavailable={output.observationUnavailable} readOnly={!canEdit}/>}/>
  {error&&<div className="worker-chat-notice" role="status"><span>{error}</span><button className="text-action" onClick={()=>setError('')}>{t('chat.taskDismiss')}</button></div>}
 </section>;
}


const EarlierWorkerPage=memo(function EarlierWorkerPage({page,report,onInteract,expandedTurns,onToggleTurn,expandedGroups,onToggleGroup}:{
 page:TaskConversation;report:(message:string)=>void;onInteract:()=>void;
 expandedTurns:Record<string,boolean>;onToggleTurn:(key:string,next:boolean)=>void;
 expandedGroups:Record<string,boolean>;onToggleGroup:(key:string,next:boolean)=>void;
}){
 const timeline=useMemo(()=>workerTimeline(workerMessages(page),page.history,{historic:true}),[page]);
 return <div data-worker-page="earlier"><WorkerTimeline timeline={timeline}
  expandedTurns={expandedTurns} onToggleTurn={onToggleTurn} expandedGroups={expandedGroups} onToggleGroup={onToggleGroup}
  report={report} onInteract={onInteract}/></div>;
});

const WorkerTimeline=memo(function WorkerTimeline({timeline,failure,expandedTurns,onToggleTurn,expandedGroups,onToggleGroup,live,observing,report,onInteract}:{
 timeline:ReturnType<typeof workerTimeline>;failure?:TaskFailure|null;
 expandedTurns:Record<string,boolean>;onToggleTurn:(key:string,next:boolean)=>void;
 expandedGroups:Record<string,boolean>;onToggleGroup:(key:string,next:boolean)=>void;
 live?:ReadonlySet<string>;observing?:boolean;report:(message:string)=>void;onInteract:()=>void;
}){
 const {t}=useI18n();
 const {turns,runningGroups,defaultOpenGroups}=timeline;
 const inputStatus=(message:WorkerMessage)=>{
  if(message.status!=='unknown'&&message.status!=='rejected'&&message.status!=='failed')return null;
  if(message.requestId&&message.turnKey){
   return <WorkerInputDelivery key={message.requestId} request={message.requestId} rejected={message.status!=='unknown'}/>;
  }
  const key=message.status==='unknown'?'chat.workbenchCheckUnavailable':'chat.workbenchInputRejected';
  return <p className="worker-input-status" data-state={message.status}>{t(key)}</p>;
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
 const renderGroup=(group:WorkerMessage[])=>{
  const first=group[0];
  if(!first.tool)return renderMessage(first);
  const running=runningGroups.has(first.id);
  const defaultOpen=defaultOpenGroups.has(first.id);
  return <WorkerTools key={first.id} rows={group} observing={observing} running={running}
   open={expandedGroups[first.id]??defaultOpen} onToggleGroup={next=>onToggleGroup(first.id,next)}
   report={report} onInteract={onInteract}/>;
 };

 return turns.map(({turn,part,groups,isLatestTurn,ms})=>{
  const nodes:ReactNode[]=[];
  if(part.input)nodes.push(renderMessage(part.input));
  const terminal=part.terminalState;
  const state=part.running?'running':terminal;
  const processLabel=part.running?t('chat.statusInProgress'):terminal?workerTurnProcessLabel(terminal,ms,t):t('chat.workbenchTurnActivity');
  const detachedTools=!part.running&&!turn.first&&!part.finalReply&&part.process.length>0&&part.process.every(row=>!!row.tool);
  const showTerminal=!part.finalReply&&(part.terminalState==='failed'||part.terminalState==='cancelled');
  const reason=showTerminal&&isLatestTurn?workerFailureReason(failure,t):undefined;
  const preview=collapsedWorkerProcess(part);
  if(detachedTools)nodes.push(...groups.map(renderGroup));
  else if(part.process.length&&(!part.finalReply||preview.length<part.process.length)){
   nodes.push(<WorkerDisclosure key="process" className="worker-turn-process" state={state}
    keepOpenOnChild defaultOpen={!part.finalReply} open={expandedTurns[turn.key]} onToggle={next=>onToggleTurn(turn.key,next)} onInteract={onInteract}
    label={<span className="worker-turn-process-label">{processLabel}</span>}>
    {open=><div className="worker-turn-process-body">{open?groups.map(renderGroup):preview.map(row=>renderMessage(row))}</div>}
   </WorkerDisclosure>);
  }else{
   if(terminal&&formatWorkerTurnDuration(ms,t))nodes.push(<p key="duration" className="worker-turn-duration">{processLabel}</p>);
   nodes.push(...groups.map(renderGroup));
  }
  if(part.finalReply)nodes.push(renderMessage(part.finalReply,true));
  if(showTerminal)nodes.push(<div key="terminal" className="worker-turn-terminal" data-state={part.terminalState} role="status">
   <p className="worker-turn-terminal-status">{t(part.terminalState==='failed'?'chat.workbenchFailed':'chat.workbenchCancelled')}</p>
   {reason&&<p className="worker-turn-terminal-reason">{reason}</p>}
  </div>);
  return <div className="worker-turn" data-turn-state={state} key={turn.key}>{nodes}</div>;
 });
});
