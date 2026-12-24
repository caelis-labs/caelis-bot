import {isWebSurface} from './transport';
import {webOperationNotSent} from './web-operations';
import {SetupLoading} from './SetupLoading';
import {InteractionDrawer,InteractionHistory} from './InteractionDrawer';
import {interactionQueue} from './interaction-queue';
import {questionAnswered,questionIdentity} from './question-presentation';
import {Recovery} from './SurfaceBoundary';
import {ChatFeedback} from './ChatFeedback';
import { surfaceReady, surfaceMounted } from './surface-ready';
import { useConnectionNotice } from './use-connection-notice';
import { hasUnconfirmedWork, sharedRecoveryNotice } from './connection-notice';
import { memo, useCallback, useEffectEvent, useEffect, useLayoutEffect, useMemo, useRef, useState, type ClipboardEvent, type KeyboardEvent as ReactKeyboardEvent, type MouseEvent } from 'react';
import { createPortal } from 'react-dom';
import { backend, desktop, type DraftFile, type PasteResult } from './desktop';
import type { ChatUpdate, Draft, Item, MediaImage, QuestionCard, QuotedMessage, Receipt, Snapshot, Submission, TaskPresentation } from './backend/contract';
import { readComposer, writeComposer, composerSelection, restoreComposerSelection, insertComposerReference, insertComposerText, copyComposer, pasteComposer, deleteComposerReference, type ReferencePosition } from './composer-document';
import { handleComposerKey } from './composer-keyboard';
import { ComposerPlaceholder } from './ComposerPlaceholder';
import { noAmbientTask, observeAmbientTask, type AmbientTask } from './ambient-placeholder';
import {ComposerSubmitButton} from './ComposerSubmitButton';
import { MessageContent } from './MessageContent';
import { ChatA2uiMount } from './ChatA2uiBlock';
import { CardViewport, ChatCardViewport } from './ChatA2uiViewport';
import { HistoryAnchor } from './history-anchor';
import { ChatA2uiReply, ChatA2uiSubmission, useChatA2uiSubmission } from './chat-a2ui-submit';
import { ChatA2uiMediaScope } from './ChatA2uiMediaScope';
import { chatTurnImages } from './chat-a2ui-media';
import { ChatA2uiAttachment } from './ChatA2uiAttachment';
import { ArtifactLink } from './ArtifactLink';
import { DraftTextAttachment } from './DraftTextAttachment';
import { SentAttachments } from './SentAttachments';
import { UserMessageText } from './UserMessageText';
import { loadPastedText, retainPastedText, longPlainPaste, type PastedText } from './text-attachment';
import { chatTimeline, chatTimeLabel, type ChatTimeAnchor } from './chat-time';
import { canSubmit, chatActivity, composerAction, incompleteAssistant, liveReplyIDs, settledChatWaitingTurn, shouldCloseHistoryOnKey, visibleAssistant, withOutgoing } from './chat-presentation';
import { WorkingMessage } from './WorkingMessage';
import { BotAvatar } from './BotAvatar';
import { useAvatarPresentation } from './use-avatar-presentation';
import { animatedReplyID, type PortraitClip } from './avatar-presentation';
import { SettingsDialog } from './settings/runtime/SettingsDialog';
import { AttachmentMenu } from './AttachmentMenu';
import { botMenuPlugins, nativeMenuPlugins } from './attachment-menu-model';
import { ScreenMessage } from './ScreenMessage';
import { ChatImageQuote, MediaMessage, MessageImage } from './MediaMessage';
import { ChatActionMenu,type MenuAnchor } from './ChatActionMenu';
import {isLocalChatFile} from './message-url';
import { ChatScroll } from './chat-scroll';
import { useAutoHideScrollbar } from './use-auto-hide-scrollbar';
import { ConversationOrder, FileObservationOrder, SubmissionProgress, DraftQueue, acceptedDraftSettled, canRestoreDraft, composerFiles, visibleDraftFiles, finishFileBatch, readDraftAndFiles, retryRead, sameComposerSnapshot, canComposeNextSteer, observeRejection, userDelivery, type ComposerAttempt } from './chat-observation';
import { useI18n } from './i18n';
import { PlusIcon } from '@phosphor-icons/react/dist/csr/Plus';
import { PaperclipIcon } from '@phosphor-icons/react/dist/csr/Paperclip';
import { ArrowBendUpLeftIcon } from '@phosphor-icons/react/dist/csr/ArrowBendUpLeft';
import { CopyIcon } from '@phosphor-icons/react/dist/csr/Copy';
import { CheckIcon, XIcon, SettingsChevron } from './SettingsIcons';
import { knownWorkerTaskStatusKey } from './WorkerOutput';
import { WorkerSpinner } from './WorkerTools';
import type { MessageKey } from './i18n/catalogs';

function QuotedImage({id,label}:{id:string;label:string}) {
 const screen=id.startsWith('screen:');
 return <MessageImage value={{id:screen?id.slice(7):id,name:label,width:0,height:0}} source={screen?'screen':'media'}/>;
}

function QuotePreviewDialog({ quote, onClose }: { quote: QuotedMessage; onClose: () => void }) {
 const { t } = useI18n();
 const dialog = useRef<HTMLDialogElement>(null);
 useEffect(() => {
  const el = dialog.current;
  if (!el) return;
  if (!el.open) el.showModal();
  return () => { if (el.open) el.close(); };
 }, []);
 return createPortal(
  <dialog ref={dialog} className="quote-preview-dialog" aria-label={t('chat.quoteMessage')}
   onCancel={e => { e.preventDefault(); onClose(); }}
   onKeyDown={e => { if (e.key === 'Escape' || (e.metaKey && e.key === 'w')) { e.preventDefault(); e.stopPropagation(); onClose(); } }}
   onClick={e => { if (e.target === e.currentTarget) onClose(); }}>
   <div className="quote-preview-surface">
    <button type="button" className="quote-preview-close" aria-label={t('common.close')} onClick={onClose}>
     <XIcon size={14} weight="bold" aria-hidden="true" />
    </button>
    {quote.imageId?<QuotedImage id={quote.imageId} label={t('chat.quotedImage')}/>:<pre>{quote.text}</pre>}
   </div>
  </dialog>,
  document.body
 );
}

function DraftThumbnail({file,returnFocus}:{file:DraftFile;returnFocus:HTMLElement|null}) {
 const {t}=useI18n();
 const [url,setURL]=useState(''),[open,setOpen]=useState(false),[full,setFull]=useState(''),[failed,setFailed]=useState(false),[actualSize,setActualSize]=useState(false);
 useEffect(()=>{const close=()=>setOpen(false);window.addEventListener('history-close',close);return()=>window.removeEventListener('history-close',close);},[]);
 useEffect(()=>{
  let active=true;setURL('');
  if(!file.image||file.unavailable)return;
  void desktop<string>('DraftImage',file.id).then(value=>{if(active&&/^data:image\/(png|jpeg|webp);base64,/.test(value))setURL(value)}).catch(()=>{});
  return()=>{active=false};
 },[file.id,file.image,file.unavailable]);
 useEffect(()=>{
  let current=true;setFull('');setFailed(false);setActualSize(false);
  if(open)void desktop<string>('DraftImagePreview',file.id).then(value=>{
   if(!current)return;
   if(/^data:image\/(png|jpeg|gif|webp);base64,/.test(value))setFull(value);else setFailed(true);
  }).catch(()=>{if(current)setFailed(true)});
  return()=>{current=false};
 },[open,file.id]);
 const copy=<>{url?<img className="draft-thumbnail" src={url} alt=""/>:<PaperclipIcon className="attachment-fallback-icon" size={16} aria-hidden="true"/>}<span className="attachment-details"><strong>{file.name}</strong><small>{file.unavailable?t('chat.mediaUnavailable'):file.type}</small></span></>;
 return <>{url?<button className="attachment-open" type="button" aria-label={t('chat.mediaOpen',{name:file.name})} onClick={()=>setOpen(true)}>{copy}</button>:<span className="attachment-open">{copy}</span>}
  {open&&<SettingsDialog portalTarget={document.body} returnFocus={returnFocus} title={file.name} className="draft-image-viewer" onClose={()=>setOpen(false)}><div className="draft-image-toolbar">{full&&!failed&&<button type="button" aria-pressed={actualSize} onClick={()=>setActualSize(value=>!value)}>{t(actualSize?'chat.imageFit':'chat.imageActualSize')}</button>}</div>{full&&!failed?<div className={`draft-image-canvas${actualSize?' actual-size':''}`}><img src={full} alt={file.name} onError={()=>setFailed(true)}/></div>:<p role="status">{t(failed?'chat.mediaUnavailable':'common.loading')}</p>}</SettingsDialog>}
 </>;
}

// Arrow keys move focus only. No option is selected or dispatched by navigation.
export function getItemStatusLabel(status: string, t: (key: MessageKey) => string): string {
 switch (status) {
  case 'working': return t('chat.statusWorking');
  case 'sending': return t('chat.statusSending');
  case 'attention': return t('chat.statusAttention');
  case 'interrupting': return t('chat.statusInterrupting');
  case 'completed': return t('chat.statusCompleted');
  case 'interrupted': return t('chat.statusInterrupted');
  case 'failed': return t('chat.statusFailed');
  case 'unknown': return t('chat.statusUnknown');
  case 'unconfirmed': return t('chat.statusUnconfirmed');
  case 'inProgress': return t('chat.statusInProgress');
  case 'incomplete': return t('chat.statusIncomplete');
  case 'declined': return t('chat.statusDeclined');
  case 'rejected': return t('chat.statusDeclined');
  default: return '';
 }
}

type WorkerStatusKey=ReturnType<typeof knownWorkerTaskStatusKey>;

export function TaskMessageAction({task,text,state,report}:{task:TaskPresentation;text:string;state:WorkerStatusKey;report:(message:string)=>void}) {
 const {t}=useI18n();
 const id=task.id;if(!id)return null;
 const status=state&&t(state),title=task.title||text||t('chat.taskTitle');
 const label=status?`${title} · ${status}`:title;
 return <button type="button" className="task-message-action" data-state={state} title={label} aria-label={label} aria-description={state?undefined:t('chat.statusUnconfirmed')}
  onClick={()=>void desktop('OpenWorkerTask',id).catch(()=>report(t('chat.taskUnavailable')))}>
  <span className="task-message-icon" aria-hidden="true">{!state?'?':
   state==='native.taskRunning'?<WorkerSpinner/>:
   state==='native.taskFinished'?<CheckIcon size={12} weight="bold"/>:
   state==='native.taskFailed'||state==='native.taskInterrupted'?<XIcon size={12} weight="bold"/>:<span className="task-message-dot"/>}</span>
  <span className="task-message-title">{title}</span>{status&&<small className="task-message-status">{status}</small>}<SettingsChevron/>
 </button>;
}
type MessageProps={ item: Item; steerTimedOut?:boolean; turnImages?: MediaImage[]; workerStatus?:WorkerStatusKey; report: (message: string) => void; onContextMenu:(item:Item,anchor:MenuAnchor)=>void; onQuoteImage:(item:Item,id:string)=>void; onQuotePreview:(quote:QuotedMessage)=>void; onToggleUserText:()=>void; animate?:boolean; reveal?:boolean; incomplete?:boolean; clip?:PortraitClip };
const Message=memo(function Message({ item, steerTimedOut, turnImages, workerStatus, report, onContextMenu, onQuoteImage, onQuotePreview, onToggleUserText, animate=false, reveal=false, incomplete=false, clip }: MessageProps) {
  const {t} = useI18n();
  const statusLabel=getItemStatusLabel(item.status,t);
  const delivery=userDelivery(item,steerTimedOut);
  const receiving=item.status==='inProgress'&&!incomplete;
  const asyncCard=item.kind==='assistant'&&/^\[Q[0-9A-Z]+\] /.test(item.text);
  const text=messageText(item);
  const images=quoteImages(item);
  const quoteImage=images.length?(id:string)=>onQuoteImage(item,id):null;
  const menuAvailable=!!(text||images.length);
  const showMenu=(event:MouseEvent<HTMLDivElement>|ReactKeyboardEvent<HTMLDivElement>)=>{
   if(!menuAvailable||event.defaultPrevented)return;
   event.preventDefault();
   const target=event.currentTarget;
   const box=target.getBoundingClientRect();
   onContextMenu(item,'clientX' in event?{x:event.clientX,y:event.clientY,target}:{x:box.left,y:box.bottom+4,target});
  };
  return <article data-message-id={item.id} className={`message-row ${item.kind}${item.questionCards?.length?' question-message':''}`}>
   {(item.kind==='assistant'||item.kind==='controlNotice'||item.kind==='tool')&&<BotAvatar animate={animate} clip={clip}/>}
   <ChatA2uiReply.Provider value={item.kind === 'assistant' && item.status === 'completed' ? item.id : undefined}>
   <ChatA2uiMediaScope.Provider value={{links:item.links,images:turnImages}}>
   <ChatImageQuote.Provider value={quoteImage}>
   <div tabIndex={menuAvailable&&!text?-1:undefined} className={`message${item.task?.id?' task-message':''} ${item.kind==='controlNotice'||item.kind==='tool'||item.kind==='approvalNotice'?'assistant controlNotice':item.kind}`}
    onMouseDown={e=>{if(e.button===2&&menuAvailable&&window.getSelection()?.isCollapsed)e.preventDefault();}}
    onContextMenu={showMenu}
    onKeyDown={e=>{if(e.target===e.currentTarget&&(e.key==='ContextMenu'||e.shiftKey&&e.key==='F10'))showMenu(e);}}>
    {item.quoted?.text&&<button type="button" className="sent-quote" onClick={()=>onQuotePreview(item.quoted!)}><span>{item.quoted.text}</span></button>}
    {item.questionReply ? <><p className="interaction-reply-context">{item.questionReply.title}</p>
     <UserMessageText text={item.questionReply.answer} onToggle={onToggleUserText}/>
     {!questionAnswered(item.questionReply.outcome)&&<small className="interaction-reply-status" role="status">{t(item.questionReply.outcome==='rejected'?'chat.replyRejected':item.questionReply.outcome==='sending'?'chat.decisionSubmitting':'chat.questionUnknown')}</small>}</> : item.task?.id ? <TaskMessageAction task={item.task} text={item.text} state={workerStatus} report={report}/> : item.kind==='user'&&item.screen ? <ScreenMessage value={item.screen} note={item.text} report={report} onToggleUserText={onToggleUserText}/> : item.kind==='user'&&item.media ? <div className="media-message">{item.media.caption&&<UserMessageText text={item.media.caption} onToggle={onToggleUserText}/>}<SentAttachments files={item.artifacts} media={item.media} report={report}/></div> : item.kind==='tool'&&item.media ? <MediaMessage value={item.media} note={item.text} report={report}/> : item.kind === 'activity' ? <details><summary>{item.text}<span>{statusLabel}</span></summary>{item.details && <pre>{item.details}</pre>}</details> : item.questionCards?.length || item.kind==='approvalNotice' ? <InteractionHistory item={item}/> : asyncCard ? <p className="question-card-text">{item.text}</p> : item.kind === 'assistant' ? <MessageContent key={item.id} text={item.text} links={item.links} report={report} animate={reveal&&receiving} a2ui={receiving?'receiving':'final'}/> : item.text && (item.kind==='user'?<UserMessageText text={item.text} onToggle={onToggleUserText}/>:<p>{item.text}</p>)}
    {item.artifacts?.length?(item.kind==='user'?(!item.media&&<SentAttachments files={item.artifacts} report={report}/>):<div className="artifacts">{item.artifacts.map((file,index)=>file.a2ui && (item.kind === 'tool' || item.kind === 'assistant')
     ? item.status === 'completed' && <ChatA2uiAttachment file={file} replyKey={item.id} key={file.id||index}/>
     : <ArtifactLink file={file} report={report} key={file.id||index}/>)}</div>):null}
    {incomplete&&<small className="assistant-status" role="status">{t('chat.statusIncomplete')}</small>}
    {delivery&&<small className="message-delivery pending" data-status={delivery.status} role="status">{t(delivery.label)}</small>}
   </div>
   </ChatImageQuote.Provider>
   </ChatA2uiMediaScope.Provider>
   </ChatA2uiReply.Provider>
  </article>;
},(before,after)=>before.steerTimedOut===after.steerTimedOut&&before.workerStatus===after.workerStatus&&before.report===after.report&&before.onContextMenu===after.onContextMenu&&before.onQuoteImage===after.onQuoteImage&&before.onQuotePreview===after.onQuotePreview&&before.onToggleUserText===after.onToggleUserText&&before.animate===after.animate&&before.reveal===after.reveal&&before.incomplete===after.incomplete&&
 (before.animate?before.clip===after.clip:true)&&before.item.id===after.item.id&&before.item.kind===after.item.kind&&
 before.item.text===after.item.text&&before.item.status===after.item.status&&before.item.seenAt===after.item.seenAt&&
 JSON.stringify(before.item.artifacts)===JSON.stringify(after.item.artifacts)&&
 JSON.stringify(before.turnImages)===JSON.stringify(after.turnImages)&&
 JSON.stringify(before.item.links)===JSON.stringify(after.item.links)&&
 JSON.stringify(before.item.screen)===JSON.stringify(after.item.screen)&&
 JSON.stringify(before.item.media)===JSON.stringify(after.item.media)&&
 JSON.stringify(before.item.quoted)===JSON.stringify(after.item.quoted)&&
 JSON.stringify(before.item.questionCards)===JSON.stringify(after.item.questionCards)&&
 JSON.stringify(before.item.questionReply)===JSON.stringify(after.item.questionReply)&&
 JSON.stringify(before.item.task)===JSON.stringify(after.item.task));

export function useConversation(active: boolean, pet=false, chat=false) {
 const [observationFailed,setObservationFailed]=useState(false);
 const [conversation,setConversation]=useState<{snapshot:Snapshot|null;liveReplies:Set<string>;settledTurn:string;ambientTask:AmbientTask}>({snapshot:null,liveReplies:new Set(),settledTurn:'',ambientTask:noAmbientTask});
 const ambientBefore=useRef<Snapshot|null>(null);
 const observation=useRef(conversation);
 const order=useRef(new ConversationOrder()),botStatus=useRef(''),observing=useRef(active);observing.current=active;
 const refresh=useCallback(async()=>{
  if(!observing.current)return;
  const ticket=order.current.request(),expectedRevision=order.current.revision;
  let next:Snapshot|null;
  if(chat||pet){
   const args=[expectedRevision,botStatus.current,order.current.processEpoch] as const;
   const update=chat&&!isWebSurface()?await desktop<ChatUpdate>('LocalChatSnapshot',...args):await backend<ChatUpdate>(pet?'PetSnapshotUpdate':'ChatSnapshot',...args);
   next=update.changed?update.snapshot:null;
  }
  else next=await backend<Snapshot>('Snapshot');
  if(!next){order.current.accept(ticket,expectedRevision);return;}
  if(observing.current&&order.current.accept(ticket,next.revision,next.processEpoch)){
   botStatus.current=next.botStatus;
   const previous=observation.current;
   observation.current={
    snapshot:next,
    liveReplies:liveReplyIDs(previous.snapshot,next,previous.liveReplies,pet),
    settledTurn:chat?settledChatWaitingTurn(previous.snapshot,next,previous.settledTurn):'',
    ambientTask:chat?observeAmbientTask(ambientBefore.current,next,ambientBefore.current?previous.ambientTask:noAmbientTask,performance.now()):noAmbientTask,
   };
   if(chat)ambientBefore.current=next;
   setConversation(observation.current);
  }
 },[pet,chat]);
 useEffect(()=>{
  order.current.reset();
  const clearAmbient=()=>{
   if(!chat)return;
   ambientBefore.current=null;
   setConversation(previous=>previous.ambientTask===noAmbientTask?previous:{...previous,ambientTask:noAmbientTask});
  };
  clearAmbient();
  if(!active)return;
  observation.current={snapshot:null,liveReplies:new Set(),settledTurn:'',ambientTask:noAmbientTask};
  botStatus.current='';
  let stopped=false,timer=0;
  const poll=async()=>{try{await refresh();if(!stopped)setObservationFailed(false);}catch{if(!stopped){clearAmbient();setObservationFailed(true);}}finally{if(!stopped)timer=window.setTimeout(()=>void poll(),450);}};
  const reset=()=>{order.current.reset();botStatus.current='';clearAmbient();void refresh().catch(()=>{});};
  window.addEventListener('conversation-reset',reset);
  void poll();return()=>{stopped=true;clearTimeout(timer);window.removeEventListener('conversation-reset',reset);order.current.reset();};
 },[active,pet,chat,refresh]);
 return {...conversation,refresh,observationFailed};
}

function messageText(item:Item){
 return item.questionReply?.answer??(item.media&&item.kind==='user'?item.media.caption??'':item.text);
}

function quoteImages(item:Item){
 return [...new Set([
  ...(item.media?.images??[]).filter(image=>image.id&&!image.unavailable).map(image=>image.id),
  ...(item.screen?.images??[]).filter(image=>image.role==='selection').map(image=>'screen:'+image.id),
  ...(item.links??[]).flatMap(link=>link.image?.id&&!link.image.unavailable?[link.image.id]:[]),
 ])];
}

function MessageMenu({item,anchor,onQuote,onClose,report}:{item:Item;anchor:MenuAnchor;onQuote:(item:Item,imageId?:string)=>void;onClose:()=>void;report:(message:string)=>void}) {
 const {t}=useI18n();
 const text=messageText(item);
 const images=quoteImages(item);
 const actions=[{label:t('chat.quoteMessage'),icon:<ArrowBendUpLeftIcon size={16} aria-hidden="true"/>,
  run:()=>onQuote(item,!text&&images.length===1?images[0]:undefined)}];
 if(text)actions.push({label:t('chat.copyAction'),icon:<CopyIcon size={16} aria-hidden="true"/>,
  run:()=>void desktop('CopyText',text).catch(()=>report(t('chat.copyFailed')))});
 return <ChatActionMenu anchor={anchor} label={t('chat.messageActions')} actions={actions} close={onClose}/>;
}

// The chat window owns the one draft editor. Writes serialize with the backend
// revision fence, and UI-initiated close waits for pending writes.
type ComposerProps={snapshot:Snapshot|null;ambientTask:AmbientTask;active?:boolean;focusRevision?:number;refresh:()=>Promise<void>;onOutgoing?:(item:Item, remove?:boolean, steerTimedOut?:boolean)=>void;quoteRequest?:{item:Item;imageId?:string}|null;onQuoteConsumed?:()=>void;feedbackTarget:HTMLElement|null;namedRecipient?:boolean;canAutoFocus?:()=>boolean};
let flushVisibleComposer=async()=>{};
const Composer=memo(function Composer({snapshot,ambientTask,active=true,focusRevision=0,refresh,onOutgoing,quoteRequest,onQuoteConsumed,feedbackTarget,namedRecipient,canAutoFocus}:ComposerProps) {
 const {t,locale} = useI18n();
 const draftLoadFailed=useEffectEvent(()=>t('chat.draftLoadFailed'));
 const input=useRef<HTMLDivElement>(null),send=useRef<HTMLButtonElement>(null),add=useRef<HTMLButtonElement>(null);
 // WebKit treats inline Writing Suggestions separately from spell checking.
 // The chat editor does not offer these suggestions; suppress them at the DOM
 // input itself while leaving native IME composition and selection intact.
 useLayoutEffect(()=>{input.current?.setAttribute('writingsuggestions','false');},[]);
 // Let WebKit own the live editor value and selection. React only needs to
 // know when the send affordance crosses the empty/nonempty boundary.
 const draft=useRef(''),hasTextRef=useRef(false),selection=useRef<Range|null>(null);
 const quotedRef=useRef<QuotedMessage|null>(null);
 const [quoted,setQuoted]=useState<QuotedMessage|null>(null);
 const [unstagedPaste,setUnstagedPaste]=useState(loadPastedText);
 const [hasText,setHasText]=useState(false),[refs,setRefs]=useState<string[]>([]),[selectionFiles,setFiles]=useState<DraftFile[]>([]);
 const [restored,setRestored]=useState<string[]>([]);
 const {files,unsent}=composerFiles(selectionFiles,restored);
 const [pluginLabels,setPluginLabels]=useState<Record<string,string>>({});
 const [multiline,setMultiline]=useState(false);
 const [editorEmpty,setEditorEmpty]=useState(false),[editorFocused,setEditorFocused]=useState(false),[editorComposing,setEditorComposing]=useState(false);
 const [busy,setBusy]=useState(false),[expanded,setExpanded]=useState(false),[error,setError]=useState(''),[loaded,setLoaded]=useState(false);
 const [sendBlocked,setSendBlocked]=useState(false),[cleanupPending,setCleanupPending]=useState(false),[syncReadFailed,setSyncReadFailedState]=useState(false),[filesLoaded,setFilesLoaded]=useState(false);
 const [dragging,setDragging]=useState(false),[feedback,setFeedback]=useState<'duplicate'|''>('');
 const visible=useRef(active);visible.current=active;
 useEffect(()=>{setExpanded(false);},[active,focusRevision]);
 useEffect(()=>{
  if(!refs.some(id=>id.startsWith('bot-plugin:')||id.startsWith('codex-plugin:')))return;
  let alive=true;
  void desktop<{items:Parameters<typeof botMenuPlugins>[0]}>('Plugins').then(value=>{
   if(alive)setPluginLabels(previous=>Object.fromEntries([...Object.entries(previous),...botMenuPlugins(value.items,locale).map(item=>[item.id,item.name])]));
  }).catch(()=>{});
  void backend<Array<{id:string;name:string;description:string;source:string}>>('NativePlugins').then(value=>{
   if(alive)setPluginLabels(previous=>Object.fromEntries([...Object.entries(previous),...nativeMenuPlugins(value).map(item=>[item.id,item.name])]));
  }).catch(()=>{});
  return()=>{alive=false;};
 },[refs,locale]);
 useEffect(()=>{for(const token of input.current?.querySelectorAll<HTMLElement>('[data-reference]')??[]){const label=pluginLabels[token.dataset.reference!];if(label){token.title=label;token.setAttribute('aria-label',label);const name=token.querySelector('.composer-reference-name');if(name&&name.textContent!==label)name.textContent=label;}}sizeEditor();},[pluginLabels]);
 const pending=useRef<ComposerAttempt & {files:DraftFile[];outgoing:Item;generation:number;draftRevision:number;referencePositions:ReferencePosition[]}|null>(null);
 const lifetime=useRef(0),working=useRef(false);
 const sendingFiles=useRef(new Map<string,string[]>());
 const fileOrder=useRef(new FileObservationOrder()),editGeneration=useRef(0),unsavedAfterAccepted=useRef(false),stopFileRead=useRef<()=>void>(()=>{});
 const syncReadFailedRef=useRef(false);
 const setSyncReadFailed=(failed:boolean)=>{syncReadFailedRef.current=failed;setSyncReadFailedState(failed);};
 const saved=useRef<Draft>({revision:0,text:'',referenceIds:[],notice:''});
 const presentFiles=(value:DraftFile[])=>{
  const visible=visibleDraftFiles(value,saved.current,sendingFiles.current.values()),attempt=pending.current;
  const outcome=attempt?.progress.outcome;
  return attempt&&(outcome==='sending'||outcome==='pending'||outcome==='accepted')?visible.filter(file=>!attempt.request.fileIds.includes(file.id)):visible;
 };
 const latestReceipt=useRef<Receipt|undefined>(undefined);
 const quotedReceipt=snapshot?.quotedReceipt;
 const requestID=pending.current?.request.id;
 const observedReceipt=quotedReceipt&&(!requestID||quotedReceipt.id===requestID)?quotedReceipt:snapshot?.lastReceipt;
 latestReceipt.current=observedReceipt;
 const draftFeedback=(value:Draft)=>value.cleanupPending?t('chat.acceptedCleanupPending'):
  value.rejectedCleanupPending?t('chat.rejectedCleanupPending'):
  value.pendingSend?(value.receiptPending?'':t('chat.sendPending')):value.notice;
 const writes=useRef(new DraftQueue()), conflicted=useRef(false),composing=useRef(false);
 useEffect(()=>{
  const flush=async()=>{
   if(composing.current||unsavedAfterAccepted.current)throw new Error('draft is not ready to close');
   await writes.current.flush();
   if(unsavedAfterAccepted.current)throw new Error('draft is not ready to close');
   if(conflicted.current)throw new Error('draft save conflict');
  };
  flushVisibleComposer=flush;
  return()=>{if(flushVisibleComposer===flush)flushVisibleComposer=async()=>{};};
 },[]);
 const flushDraft=useEffectEvent(async()=>{
  try{await writes.current.flush();}
  catch{setError(t('chat.draftSaveFailed'));}
 });
 useEffect(()=>{
  // Native close hides reusable WebViews. Flush on the host event and focus
  // loss, independently of React's activation cleanup.
  const flush=()=>{void flushDraft();};
  window.addEventListener('history-close',flush);
  window.addEventListener('blur',flush);
  window.addEventListener('pagehide',flush);
  return()=>{window.removeEventListener('history-close',flush);window.removeEventListener('blur',flush);window.removeEventListener('pagehide',flush);};
 },[]);
 const readFiles=()=>{
  stopFileRead.current();
  const ticket=fileOrder.current.request();
  setFilesLoaded(false);
  stopFileRead.current=retryRead(()=>desktop<DraftFile[]>('DraftFiles'),value=>{
   if(!fileOrder.current.accept(ticket))return;
   const visible=presentFiles(value);
   setFiles(visible);setFilesLoaded(true);
   setError(previous=>previous===t('chat.fileSelectionReadFailed')?draftFeedback(saved.current):previous);
   if(!visible.length)setFeedback('');
  },()=>setError(previous=>previous||t('chat.fileSelectionReadFailed')));
 };
 useEffect(()=>{
  lifetime.current++;working.current=false;pending.current=null;sendingFiles.current.clear();setBusy(false);
  setLoaded(false);setFilesLoaded(false);setSendBlocked(false);setCleanupPending(false);setSyncReadFailed(false);fileOrder.current.reset();
  const stopDraft=retryRead(async()=>{
   await writes.current.flush();
   return backend<Draft>('Draft');
  },d=>{saved.current=d;conflicted.current=false;unsavedAfterAccepted.current=false;setDraftValue(d.text,false,d.referenceIds??[],d.referencePositions??[]);setRefs(d.referenceIds??[]);quotedRef.current=d.quoted??null;setQuoted(quotedRef.current);setFiles(old=>visibleDraftFiles(old,d));setError(draftFeedback(d));setSendBlocked(!!(d.pendingSend||d.rejectedCleanupPending));setCleanupPending(!!(d.cleanupPending||d.rejectedCleanupPending));setLoaded(true);readFiles();if(visible.current&&canAutoFocus?.()!==false)input.current?.focus({preventScroll:true});},()=>setError(draftLoadFailed()));
  const changed=(event:Event)=>{
   const detail=(event as CustomEvent<string|{error:string;added:number}>).detail;
   editGeneration.current++;readFiles();setDragging(false);
   const failure=typeof detail==='string'?detail:detail?.error??'';
   setError(previous=>previous===t('chat.sentDraftSyncFailed')?previous:failure||(draftFeedback(saved.current)));setFeedback('');
  };
  window.addEventListener('files-changed',changed);
  return()=>{void flushDraft();lifetime.current++;stopDraft();stopFileRead.current();fileOrder.current.reset();window.removeEventListener('files-changed',changed);};
 },[]);
 useEffect(()=>{if(active&&loaded&&!busy&&canAutoFocus?.()!==false)input.current?.focus({preventScroll:true});},[active,loaded,busy,focusRevision,canAutoFocus]);
 const sizeEditor=()=>{
  const editor=input.current,card=editor?.closest('.compose-area');if(!editor||!card)return;
  // Measure at the compact center-column width even while expanded. Otherwise
  // widening a wrapped line would repeatedly collapse and expand the editor.
  // Hold the scroller's outer height while measuring so collapsing the editor
  // never momentarily grows .chat-scroll and clamps its scrollTop.
  const scroller=editor.parentElement;
  const holdHeight=!!scroller&&scroller.offsetHeight>0;
  const previousScrollerHeight=scroller?.style.height??'';
  const previousScrollTop=scroller?.scrollTop??0;
  const compactWidth=getComputedStyle(card).gridTemplateColumns.split(' ')[1];
  const previousWidth=editor.style.width;
  if(holdHeight)scroller.style.height=`${scroller.offsetHeight}px`;
  editor.style.width=compactWidth;
  editor.style.height='0px';
  const compactHeight=editor.scrollHeight;
  setMultiline(compactHeight>32);
  editor.style.width=previousWidth;
  editor.style.height='';
  if(holdHeight)scroller.style.height=previousScrollerHeight;
  if(scroller&&previousScrollTop)scroller.scrollTop=previousScrollTop;
 };
 useLayoutEffect(()=>{
  const card=input.current?.closest('.compose-area');if(!card)return;
  let width=-1;
  const observer=new ResizeObserver(()=>{if(card.clientWidth!==width){width=card.clientWidth;sizeEditor();}});
  observer.observe(card);return()=>observer.disconnect();
 },[]);
 useLayoutEffect(()=>{sizeEditor();},[multiline,files.length,refs.length,!!quoted]);
 const referenceLabel=(id:string)=>pluginLabels[id]??snapshot?.references.find(r=>r.id===id)?.name??(id.includes('-plugin:')?id.split(':').slice(1).join(':'):t('chat.referenceDefault'));
 const setDraftValue=(text:string,composingNow=false,referenceIds=refs,positions:ReferencePosition[]=input.current?readComposer(input.current).referencePositions:[])=>{
  draft.current=text;
  // Follow preedit without replacing WebKit's marked text or selection.
  // Durable draft writes still wait for compositionend.
  const empty=!text&&referenceIds.length===0;
  if(input.current)input.current.dataset.empty=String(empty);
  setEditorEmpty(empty);
  if(input.current&&!composingNow)writeComposer(input.current,text,referenceIds,positions,referenceLabel);
  sizeEditor();
  if(composingNow)return;
  const nonempty=!!text.trim();
  if(hasTextRef.current!==nonempty){hasTextRef.current=nonempty;setHasText(nonempty);}
 };
 const save=(text:string,referenceIds:string[],nextQuote=quotedRef.current)=>{
  editGeneration.current++;
  setDraftValue(text,composing.current,referenceIds);setRefs(current=>current.length===referenceIds.length&&current.every((id,index)=>id===referenceIds[index])?current:referenceIds);
  if(quotedRef.current!==nextQuote){quotedRef.current=nextQuote;setQuoted(nextQuote);}
  if(syncReadFailedRef.current){unsavedAfterAccepted.current=true;setError(t('chat.sentDraftSyncFailed'));return;}
  if(composing.current)return;
  const referencePositions=input.current?readComposer(input.current).referencePositions:[];
  const afterSubmissionId=pending.current?.request.id;
  void writes.current.enqueue(async()=>{
   if(syncReadFailedRef.current){unsavedAfterAccepted.current=true;return;}
   if(conflicted.current)throw new Error('draft_write_unresolved');
   try{saved.current=await backend<Draft>('SaveDraft',{revision:saved.current.revision,text,referenceIds,referencePositions,quoted:nextQuote,afterSubmissionId});}
   catch(e){conflicted.current=true;setError(e instanceof Error?e.message:t('chat.draftSaveFailed'));throw e;}
  });
 };
 useEffect(()=>{
  if(!loaded||!quoteRequest)return;
  const {item,imageId}=quoteRequest;
  save(draft.current,refs,{localId:item.id,role:item.kind==='user'?'user':'assistant',text:imageId?t('chat.quotedImage'):messageText(item)||t('chat.quotedImage'),imageId});
  onQuoteConsumed?.();input.current?.focus();
 },[loaded,quoteRequest]);
 const pick=async()=>{
  setExpanded(false);setBusy(true);setError('');setFeedback('');
  const ticket=fileOrder.current.request(),generation=lifetime.current;
  try{
   const selected=presentFiles(await desktop<DraftFile[]>('PickFiles'));
   if(generation!==lifetime.current)return;
   if(fileOrder.current.accept(ticket)){
    if(selected.some(f=>!f.submitted&&!files.some(previous=>previous.id===f.id)))editGeneration.current++;
    setFiles(selected);setFilesLoaded(true);
   }
   setExpanded(false);
  }catch(e){if(generation===lifetime.current)setError(e instanceof Error?e.message:t('chat.pickFilesFailed'));}
  finally{if(generation===lifetime.current){setBusy(false);input.current?.focus();}}
 };
 const stageText=async(paste:PastedText)=>{
  setUnstagedPaste(paste);retainPastedText(paste);
  const ticket=fileOrder.current.request(),generation=lifetime.current;
  const range=input.current&&composerSelection(input.current);
  setBusy(true);setFeedback('');setError('');
  try{
   const value=await desktop<DraftFile[]>('StagePastedText',paste.id,paste.text)
    .catch(()=>desktop<DraftFile[]>('DraftFiles'));
   if(generation!==lifetime.current)return;
   if(!value.some(file=>file.id===`paste-${paste.id}`))return;
   editGeneration.current++;
   if(fileOrder.current.accept(ticket)){setFiles(presentFiles(value));setFilesLoaded(true);}
   retainPastedText(null);setUnstagedPaste(null);
  }catch{/* The original remains available in the composer for readback or retry. */}
  finally{
   if(generation===lifetime.current){
    setBusy(false);
    if(input.current)requestAnimationFrame(()=>{if(generation===lifetime.current&&input.current)restoreComposerSelection(input.current,range);});
   }
  }
 };
 const removeTextPaste=async(paste:PastedText)=>{
  const ticket=fileOrder.current.request(),generation=lifetime.current;
  setBusy(true);
  try{
   const value=await desktop<DraftFile[]>('RemoveFile',`paste-${paste.id}`);
   if(generation!==lifetime.current)return;
   if(fileOrder.current.accept(ticket)){setFiles(presentFiles(value));setFilesLoaded(true);}
   retainPastedText(null);setUnstagedPaste(null);
  }catch{if(generation===lifetime.current)setError(t('chat.attachmentUpdateFailed'));}
  finally{if(generation===lifetime.current){setBusy(false);input.current?.focus({preventScroll:true});}}
 };
 const paste=async(e:ClipboardEvent<HTMLDivElement>)=>{
  const longText=!unstagedPaste&&longPlainPaste(e.clipboardData);
  if(longText){e.preventDefault();await stageText({id:crypto.randomUUID(),text:longText});return;}

  const types=Array.from(e.clipboardData.types);
  if(!e.clipboardData.files.length&&!types.some(type=>type==='Files'||type==='text/uri-list'||type==='public.file-url'||type.startsWith('image/'))){e.preventDefault();pasteComposer(e.currentTarget,e.clipboardData,pluginLabels);return;}
  e.preventDefault();
  const text=e.clipboardData.getData('text/plain');
  const range=composerSelection(e.currentTarget),generation=lifetime.current;
  const fileTicket=fileOrder.current.request();
  setBusy(true);setError('');setFeedback('');
  try{
   const result=await desktop<PasteResult>('PasteAttachments');
   if(generation!==lifetime.current)return;
   if(result.handled){
    if(!fileOrder.current.accept(fileTicket))return;
    const visible=presentFiles(result.files),added=composerFiles(visible,restored).files.length>files.length;
    if(added)editGeneration.current++;
    setFiles(visible);setFilesLoaded(true);setFeedback(added?'':'duplicate');
   }
   else if(text){setBusy(false);requestAnimationFrame(()=>{if(generation===lifetime.current&&input.current)insertComposerText(input.current,text,range);});}
   else setError(t('chat.clipboardNoFiles'));
  }catch(err){if(generation===lifetime.current)setError(err instanceof Error?err.message:t('chat.pasteFailed'));}
  finally{if(generation===lifetime.current){setBusy(false);input.current?.focus();}}
 };
 const accepted=async(attempt:NonNullable<typeof pending.current>)=>{
  if(attempt.progress.observe('accepted')!=='accepted')return;
  setFeedback('');
  onOutgoing?.({...attempt.outgoing,status:'accepted'});
  const isCurrent=()=>lifetime.current===attempt.generation&&pending.current===attempt;
  const canRestore=()=>canRestoreDraft(attempt.editRevision,editGeneration.current,composing.current);
  await attempt.progress.synchronize(async()=>{
   if(!isCurrent())return;
   stopFileRead.current();
   const fileTicket=fileOrder.current.request();
   await writes.current.read(async()=>{
    if(!isCurrent())return;
    try{
     const [next,nextFiles]=await readDraftAndFiles(()=>backend<Draft>('Draft'),()=>desktop<DraftFile[]>('DraftFiles'));
     if(!isCurrent())return;
     if(!acceptedDraftSettled(attempt.request,attempt.draftRevision,next))throw new Error('accepted draft still settling');
     saved.current=next;
     if(canRestore()){setDraftValue(next.text,false,next.referenceIds??[],next.referencePositions??[]);setRefs(next.referenceIds??[]);quotedRef.current=next.quoted??null;setQuoted(quotedRef.current);}
     if(fileOrder.current.accept(fileTicket)){setFiles(presentFiles(nextFiles));setFilesLoaded(true);setFeedback('');}
     else if(attempt.request.fileIds.length)setFiles(current=>current.filter(file=>!attempt.request.fileIds.includes(file.id)));
     setError(previous=>conflicted.current?previous||t('chat.draftSaveFailed'):draftFeedback(next));setSendBlocked(!!(next.pendingSend||next.rejectedCleanupPending));setCleanupPending(!!(next.cleanupPending||next.rejectedCleanupPending));setSyncReadFailed(false);setLoaded(true);
    }catch(error){
     if(isCurrent()){
      if(canRestore()){setDraftValue('',false,[],[]);setRefs([]);quotedRef.current=null;setQuoted(null);}
      setFiles(current=>current.filter(file=>!attempt.request.fileIds.includes(file.id)));
      setFeedback('');setLoaded(true);setSendBlocked(true);setSyncReadFailed(true);setError(t('chat.sentDraftSyncFailed'));
     }
     throw error;
    }
   });
  }).catch(()=>{/* The original receipt stays accepted while local reads recover. */});
 };
 const restoreSubmittedDraft=(attempt:NonNullable<typeof pending.current>)=>{
  // The original durable draft is untouched until native acceptance. Restore
  // its local presentation on refusal/uncertainty, never over a newer edit.
  if(pending.current!==attempt||lifetime.current!==attempt.generation||!canRestoreDraft(attempt.editRevision,editGeneration.current,composing.current))return;
  setDraftValue(attempt.request.text,false,attempt.request.referenceIds,attempt.referencePositions);setRefs(attempt.request.referenceIds);
  quotedRef.current=attempt.request.quoted??null;setQuoted(quotedRef.current);
  setRestored(attempt.request.fileIds);
  setFiles(current=>[...attempt.files,...current.filter(file=>!attempt.request.fileIds.includes(file.id))]);
 };
 const rejected=(attempt:NonNullable<typeof pending.current>,receipt:Receipt)=>{
  const result=observeRejection(attempt,receipt,pending.current);
  if(!result)return;
  const originalUnavailable=!!attempt.request.quoted?.localId&&!!receipt.deferred;
  onOutgoing?.({...attempt.outgoing,status:'rejected'},originalUnavailable,result.timedOut);
  if(!result.updateEditor)return;
  // An unknown native response can settle via its later snapshot alone.
  if(attempt.files.length&&!sendingFiles.current.has(receipt.id))readFiles();
  restoreSubmittedDraft(attempt);setSendBlocked(false);
  setError(receipt.rejection==='steer_target_changed'?t('chat.steerTargetChanged'):originalUnavailable?t('chat.originalChatUnavailable'):'');
 };
 const retryLocalCleanup=async()=>{
  stopFileRead.current();
  const generation=lifetime.current,fileTicket=fileOrder.current.request(),editTicket=editGeneration.current;
  try{
   await writes.current.flush();
   if(pending.current?.progress.outcome==='unknown'){
    // A successful local draft read alone is not a terminal send receipt.
    // Let the exact native request settle before enabling another submission.
    const attempt=pending.current;
    if(isWebSurface()){
     const receipt=await backend<Receipt|undefined>('SubmitReceipt',attempt.request.id).catch(()=>undefined);
     if(generation!==lifetime.current||pending.current!==attempt)return;
     if(receipt?.outcome==='accepted'){await accepted(attempt);return;}
     if(receipt?.outcome==='rejected'){
      attempt.progress.observe('rejected');onOutgoing?.({...attempt.outgoing,status:'rejected'});
     }
    }
    if(attempt.progress.outcome==='unknown'){await backend<Draft>('Draft');await refresh();return;}
   }
   let next=await backend<Draft>('Draft');
   if(generation!==lifetime.current)return;
   if(editTicket!==editGeneration.current){setError(t('chat.sentDraftSyncFailed'));return;}
   if(syncReadFailed&&unsavedAfterAccepted.current&&next.pendingSend){setError(t('chat.sentDraftSyncFailed'));return;}
   if(syncReadFailed&&unsavedAfterAccepted.current&&!next.pendingSend){
    const local=await backend<Draft>('SaveDraft',{revision:next.revision,text:draft.current,referenceIds:refs,referencePositions:input.current?readComposer(input.current).referencePositions:[],quoted:quotedRef.current});
    if(generation!==lifetime.current)return;
    saved.current=local;
    if(editTicket!==editGeneration.current)return;
    unsavedAfterAccepted.current=false;
    next=await backend<Draft>('Draft');
    if(generation!==lifetime.current||editTicket!==editGeneration.current)return;
   }else if(!unsavedAfterAccepted.current&&!conflicted.current){setDraftValue(next.text,false,next.referenceIds??[],next.referencePositions??[]);setRefs(next.referenceIds??[]);quotedRef.current=next.quoted??null;setQuoted(quotedRef.current);}
   if(conflicted.current){setError(t('chat.draftSaveFailed'));return;}
   saved.current=next;
   const nextFiles=await desktop<DraftFile[]>('DraftFiles');
   if(generation!==lifetime.current||(syncReadFailed&&editTicket!==editGeneration.current))return;
   if(fileOrder.current.accept(fileTicket)){const visible=presentFiles(nextFiles);setFiles(visible);setFilesLoaded(true);if(!visible.length)setFeedback('');}
   setError(draftFeedback(next));setSendBlocked(!!(next.pendingSend||next.rejectedCleanupPending));setCleanupPending(!!(next.cleanupPending||next.rejectedCleanupPending));setSyncReadFailed(false);conflicted.current=false;setLoaded(true);
  }catch{if(generation===lifetime.current){setSendBlocked(true);setError(t(syncReadFailed||cleanupPending||pending.current?.progress.outcome==='accepted'?'chat.sentDraftSyncFailed':'chat.fileSelectionReadFailed'));}}
 };
 const submit=async()=>{
  if(working.current||busy||unstagedPaste||!loaded||!filesLoaded||sendBlocked||(cleanupPending&&files.length>0)||!canSubmit(snapshot,!!quotedRef.current?.localId)||(!draft.current.trim()&&!files.length))return;
  working.current=true;setBusy(true);setError('');setExpanded(false);
  const request:Submission={id:crypto.randomUUID(),text:draft.current,fileIds:files.map(f=>f.id),referenceIds:refs,quoted:quotedRef.current??undefined};
  const outgoing:Item={id:`outgoing:${request.id}`,requestId:request.id,seenAt:Date.now()*1000,turnKey:'',kind:'user',text:draft.current,status:'sending',details:'',activity:null,artifacts:files.map(f=>({id:'',name:f.name})),quoted:request.quoted};
  const attempt={request,files:[...files],outgoing,progress:new SubmissionProgress(),processEpoch:snapshot?.processEpoch,currentTurn:snapshot?.currentTurn,generation:lifetime.current,draftRevision:saved.current.revision,editRevision:editGeneration.current,referencePositions:input.current?readComposer(input.current).referencePositions:[]};
  pending.current=attempt;onOutgoing?.(outgoing);
  // Move the message into chat in the same interaction frame. This is only a
  // view change: queued draft writes and the original submission stay intact.
  stopFileRead.current();fileOrder.current.reset();
  setDraftValue('',false,[],[]);setRefs([]);quotedRef.current=null;setQuoted(null);setFiles(unsent);setRestored([]);setFeedback('');
  try{
   try{await writes.current.flush();}
   catch{attempt.progress.observe('rejected');onOutgoing?.({...outgoing,status:'rejected'});restoreSubmittedDraft(attempt);return;}
   if(lifetime.current!==attempt.generation)return;
   attempt.draftRevision=saved.current.revision;
   if(conflicted.current){attempt.progress.observe('rejected');onOutgoing?.({...outgoing,status:'rejected'});restoreSubmittedDraft(attempt);return;}
   sendingFiles.current.set(request.id,request.fileIds);
   let receipt:Receipt;
   try{receipt=await (!isWebSurface()&&request.quoted?.imageId&&isLocalChatFile(request.quoted.imageId)?
    desktop<Receipt>('SubmitLocalImageQuote',request):backend<Receipt>('Submit',request));}
   catch(err){
    if(webOperationNotSent(err)){
     if(lifetime.current!==attempt.generation)return;
     attempt.progress.observe('rejected');
     onOutgoing?.({...outgoing,status:'rejected'},true);
     restoreSubmittedDraft(attempt);
     pending.current=null;
     const code=(err as {code?:string})?.code;
     if(code==='previous_operation_resolved'){setSendBlocked(false);setError(err instanceof Error?err.message:'');}
     else if(code==='operation_unconfirmed'){setSendBlocked(true);setError(t('chat.sendPending'));}
     else setError(err instanceof Error?err.message:'');
     return;
    }
    receipt={id:request.id,outcome:'unknown',message:t('chat.sendPendingChat')};
   }
   if(lifetime.current!==attempt.generation)return;
   const latest=latestReceipt.current;
   if(receipt.outcome==='unknown'&&latest?.id===request.id)receipt=latest;
   if(receipt.outcome==='rejected'){rejected(attempt,receipt);return;}
   if(attempt.progress.outcome==='rejected')return;
   const waiting=receipt.outcome==='unknown'&&!!receipt.pending;
   const outcome=attempt.progress.observe(waiting?'pending':receipt.outcome);
   if(outcome!=='pending')onOutgoing?.({...outgoing,status:outcome});
   // Earlier calls still own their bubbles. Only the current attempt can
   // restore the editor, change its blocked state or synchronize a draft.
   if(pending.current!==attempt)return;
   if(outcome==='accepted')await accepted(attempt);
   else if(outcome==='pending'){setSendBlocked(true);setError('');}
   else {
    restoreSubmittedDraft(attempt);setSendBlocked(true);setError(t('chat.sendPending'));
   }
  }finally{
   finishFileBatch(sendingFiles.current,request.id,attempt.progress.outcome,!isWebSurface()&&pending.current!==attempt);
   if(lifetime.current===attempt.generation&&request.fileIds.length&&attempt.progress.outcome==='rejected')readFiles();
   try{await refresh();}catch{/* A read failure does not change the send receipt. */}
   if(lifetime.current===attempt.generation&&working.current&&(pending.current===attempt||!pending.current)){working.current=false;setBusy(false);}
  }
 };
 useEffect(()=>{
  const web=isWebSurface(),attempt=pending.current;
  if(!web)for(const receipt of [snapshot?.lastReceipt,snapshot?.quotedReceipt]){
   if(!receipt?.id||receipt.id===attempt?.request.id)continue;
   const batch=sendingFiles.current.get(receipt.id);
   finishFileBatch(sendingFiles.current,receipt.id,receipt.outcome,true);
   if(batch?.length&&receipt.outcome==='rejected')readFiles();
  }
  // LastReceipt may still describe the head while the host already owns this input.
  if(working.current&&canComposeNextSteer(snapshot,attempt,web)){
   working.current=false;setBusy(false);
  }
 },[snapshot]);
 useEffect(()=>{
  const receipt=observedReceipt;
  if(!receipt?.id)return;
  const attempt=pending.current;
  if(attempt&&receipt.id===attempt.request.id){
   if(receipt.outcome==='accepted')void accepted(attempt);
   else if(receipt.outcome==='rejected')rejected(attempt,receipt);
   else if(receipt.outcome==='unknown'&&!receipt.pending&&attempt.progress.outcome==='pending'){
    attempt.progress.observe('unknown');
    restoreSubmittedDraft(attempt);setSendBlocked(true);setError(t('chat.sendPending'));onOutgoing?.({...attempt.outgoing,status:'unknown'});
   }
   return;
  }
  if(!attempt&&loaded&&sendBlocked&&!receipt.pending)void retryLocalCleanup();
 },[loaded,observedReceipt?.id,observedReceipt?.outcome,observedReceipt?.pending,observedReceipt?.rejection]);
 const showRecovery=!!error;
 useEffect(()=>{
  const awaitingNative=pending.current?.progress.outcome==='pending'||saved.current.receiptPending;
  if(!active||awaitingNative||!(sendBlocked||cleanupPending||syncReadFailed||loaded&&!filesLoaded))return;
  let cancelled=false,timer:ReturnType<typeof setTimeout>,attempts=0;
  const read=async()=>{
   if(cancelled)return;
   await retryLocalCleanup();
   if(!cancelled&&++attempts<3)timer=setTimeout(()=>void read(),2000*attempts);
  };
  timer=setTimeout(()=>void read(),1000);
  return()=>{cancelled=true;clearTimeout(timer);};
 },[active,sendBlocked,cleanupPending,syncReadFailed,loaded,filesLoaded,error]);
 const attachment=(f:DraftFile,held=false)=><li key={f.id} className={f.unavailable?'attachment-unavailable':''} title={f.name}>
  {f.id.startsWith('paste-')?<DraftTextAttachment id={f.id} text={f.textPreview} report={setError}/>:<DraftThumbnail file={f} returnFocus={input.current}/>}
  {held&&<button type="button" className="text-action" disabled={busy||sendBlocked||f.unavailable} onClick={()=>{
   editGeneration.current++;setRestored(current=>[...current,f.id]);input.current?.focus();
  }}>{t('chat.restoreOriginal')}</button>}
  <button type="button" disabled={busy} aria-label={t('chat.removeAttachment',{name:f.name})} onClick={()=>{
   const ticket=fileOrder.current.request();
   void desktop<DraftFile[]>('RemoveFile',f.id).then(value=>{
    if(!fileOrder.current.accept(ticket))return;
    editGeneration.current++;setFiles(presentFiles(value));setFilesLoaded(true);setFeedback('');input.current?.focus();
   }).catch(()=>setError(t('chat.attachmentUpdateFailed')));
  }}><XIcon size={12} weight="bold" aria-hidden="true"/></button>
 </li>;
 const primaryAction=composerAction(snapshot,!!(hasText||files.length||refs.length));
 const stopping=snapshot?.phase==='interrupting';
 // Background draft cleanup does not add a second progress row or obscure Stop.
 // When preparation really blocks a send, show progress in that fixed-size action.
 const preparingSend=primaryAction==='send'&&!showRecovery&&(busy||!loaded||!filesLoaded||sendBlocked||(cleanupPending&&files.length>0));
 useEffect(()=>{
  if(unstagedPaste&&files.some(file=>file.id===`paste-${unstagedPaste.id}`)){
   retainPastedText(null);setUnstagedPaste(null);
  }
 },[files,unstagedPaste]);
 const enabled=loaded&&!busy&&(primaryAction==='stop'?!stopping:filesLoaded&&!unstagedPaste&&!sendBlocked&&!(cleanupPending&&files.length>0)&&canSubmit(snapshot,!!quoted?.localId)&&!!(hasText||files.length));
 const interrupt=async()=>{
  if(busy||!loaded||!snapshot?.canInterrupt||stopping)return;
  setBusy(true);setError('');
  try{await backend('Interrupt');}
  catch(e){setError(e instanceof Error?e.message:t('chat.interruptFailed'));}
  finally{
   try{await refresh();}catch{setError(previous=>previous||t('chat.interruptPending'));}
   finally{setBusy(false);}
  }
 };
 const actionLabel=primaryAction==='stop'?(stopping?t('chat.stopping'):t('chat.stopWork')):snapshot?.canSteer&&snapshot.maintenance!=='dreaming'?t('chat.steerWork'):t('chat.send');
 const needsConnection=loaded&&!!(hasText||files.length)&&snapshot?.connection!=='ready'&&!snapshot?.canSteer;
 const connectionHint=sharedRecoveryNotice(snapshot)?t('chat.reconnectingDraft'):t('chat.connectionUnavailableToSend');
 const steering=!!snapshot?.canSteer&&snapshot.maintenance!=='dreaming';
 const hasContext=!!quoted||files.length>0||!!unstagedPaste;
 const placeholder=t(steering?'chat.steerPlaceholder':namedRecipient?'chat.splitBotRecipient':'chat.composerPlaceholder');
 return <div className={`compose-area${multiline||selectionFiles.length||quoted||unstagedPaste?' compose-expanded':''}${dragging?' file-dragging':''}`} data-file-drop-target
  onMouseDown={e=>{
   const editor=input.current;
   if(e.button!==0||!editor?.isContentEditable||(e.target!==e.currentTarget&&e.target!==editor.parentElement))return;
   e.preventDefault();
   editor.focus({preventScroll:true});
  }}
  onDragEnter={e=>{if(e.dataTransfer.types.includes('Files'))setDragging(true)}}
  onDragOver={e=>{if(e.dataTransfer.types.includes('Files')){e.preventDefault();setDragging(true)}}}
  onDragLeave={e=>{if(!e.currentTarget.contains(e.relatedTarget as Node))setDragging(false)}}
  onDrop={()=>setDragging(false)}>
  <div className="composer-scroll">
  {!!unsent.length&&<div className="unsent-attachments">
   <span>{t('chat.unsentAttachments')}</span>
   <ul className="attachments">{unsent.map(f=>attachment(f,true))}</ul>
  </div>}
  {hasContext&&<div className="composer-context">
  {quoted&&<div className="composer-quote">{quoted.imageId&&<QuotedImage id={quoted.imageId} label={t('chat.quotedImage')}/>}<p>{quoted.text}</p><button type="button" aria-label={t('chat.removeQuote')} disabled={busy} onClick={()=>{save(draft.current,refs,null);input.current?.focus();}}><XIcon size={12} weight="bold" aria-hidden="true"/></button></div>}
  {(files.length>0||unstagedPaste)&&<ul className="attachments" aria-label={t('chat.attachmentsLabel')}>
   {files.map(f=>attachment(f))}

   {unstagedPaste&&<li className="pending-pasted-text">
    <DraftTextAttachment text={unstagedPaste.text} original={unstagedPaste.text} report={setError}/>
    <button type="button" disabled={busy} aria-label={t('chat.removeAttachment',{name:t('chat.pastedText')})}
     onClick={()=>void removeTextPaste(unstagedPaste)}><XIcon size={12} weight="bold" aria-hidden="true"/></button>
   </li>}
  </ul>}
  {unstagedPaste&&!busy&&<div className="pasted-text-feedback" role="status">
   <span>{t('chat.pasteTextSaveFailed')}</span>
   <button type="button" className="text-action" onClick={()=>void stageText(unstagedPaste)}>{t('chat.retryPastedText')}</button>
  </div>}
  </div>}
   <ComposerPlaceholder active={active} focused={editorFocused}
    visible={editorEmpty&&!editorComposing&&(steering||!hasContext)}
    rotate={loaded&&filesLoaded&&!busy&&!sendBlocked&&!syncReadFailed&&!steering}
    fallback={placeholder} task={ambientTask}/>
   <div className="composer-editor" role="textbox" aria-multiline="true" aria-label={t(namedRecipient?'chat.splitBotRecipient':'chat.composerLabel')} ref={input} contentEditable={loaded&&!busy} suppressContentEditableWarning spellCheck={false} autoCorrect="off" aria-disabled={!loaded||busy}
    onInput={e=>{const doc=readComposer(e.currentTarget);save(doc.text,doc.referenceIds);}}
    onFocus={()=>setEditorFocused(true)}
    onBlur={e=>{setEditorFocused(false);selection.current=composerSelection(e.currentTarget)??selection.current;}}
    onCompositionStart={e=>{setEditorComposing(true);composing.current=true;e.currentTarget.dataset.composing='true';}}
    onCompositionUpdate={e=>{e.currentTarget.dataset.composing='true';}}
    onCompositionEnd={e=>{setEditorComposing(false);composing.current=false;delete e.currentTarget.dataset.composing;const doc=readComposer(e.currentTarget);save(doc.text,doc.referenceIds);}}
    onCopy={e=>{if(copyComposer(e.currentTarget,e.clipboardData,false))e.preventDefault();}}
    onCut={e=>{if(copyComposer(e.currentTarget,e.clipboardData,true))e.preventDefault();}}
    onBeforeInput={e=>{if((e.nativeEvent as InputEvent).inputType?.startsWith('format'))e.preventDefault();}}
    onDrop={e=>{if(!e.dataTransfer.types.includes('Files')){e.preventDefault();pasteComposer(e.currentTarget,e.dataTransfer,pluginLabels);}}}
    onPaste={e=>void paste(e)} onKeyDown={e=>{if(composing.current)return;if(!e.nativeEvent.isComposing&&e.nativeEvent.keyCode!==229&&(e.key==='Backspace'||e.key==='Delete')&&!e.metaKey&&!e.ctrlKey&&!e.altKey&&deleteComposerReference(e.currentTarget,e.key==='Backspace')){e.preventDefault();return;}handleComposerKey(e.nativeEvent,send.current,primaryAction);}}
    title={t('chat.composerKeyHint')}/>

  {!!error&&feedbackTarget&&createPortal(<ChatFeedback key={error} message={error} feedback={{issue:pending.current?.progress.outcome==='unknown'?'submission_unconfirmed':'background_read_failed'}} onRetry={()=>void retryLocalCleanup()}/>,feedbackTarget)}
  {!error&&needsConnection&&<div className="composer-connection-hint" role="status"><span>{connectionHint}</span></div>}
  {!error&&(dragging||feedback)&&<p role="status" className="input-feedback">{dragging?t('chat.dropAttachments'):t('chat.attachmentAlreadyAdded')}</p>}

  </div>
  <div className="capsule composer-actions">
   <button ref={add} className="icon-button add" disabled={busy||!loaded} onClick={()=>setExpanded(!expanded)} aria-label={t('chat.addAttachmentOrReference')} aria-expanded={expanded} aria-haspopup="menu" aria-controls={expanded?'attachment-menu':undefined}><PlusIcon size={17} weight="bold" aria-hidden="true"/></button>
   <ComposerSubmitButton buttonRef={send} enabled={enabled} action={primaryAction} busy={preparingSend} label={preparingSend?t('common.loading'):actionLabel} title={needsConnection?connectionHint:actionLabel} onPress={()=>void (primaryAction==='stop'?interrupt():submit())}/>
  </div>
  {expanded&&<AttachmentMenu trigger={add} selected={refs}
   onClose={()=>setExpanded(false)} onPick={()=>void pick()}
   onSelect={plugin=>{setPluginLabels(previous=>({...previous,[plugin.id]:plugin.name}));if(input.current){insertComposerReference(input.current,plugin.id,plugin.name,selection.current);}setExpanded(false);input.current?.focus();}}/>}
 </div>;
},(a,b)=>a.active===b.active&&a.focusRevision===b.focusRevision&&a.quoteRequest===b.quoteRequest&&a.feedbackTarget===b.feedbackTarget&&
 a.ambientTask.active===b.ambientTask.active&&a.ambientTask.completedUntil===b.ambientTask.completedUntil&&
 a.refresh===b.refresh&&a.onOutgoing===b.onOutgoing&&a.namedRecipient===b.namedRecipient&&a.canAutoFocus===b.canAutoFocus&&sameComposerSnapshot(a.snapshot,b.snapshot));

export function useConversationInteractions(snapshot:Snapshot|null,observationFailed:boolean,
 workerQuestions?:QuestionCard[],workerQuestionsUnavailable?:boolean,workerQuestionsReadOnly?:boolean) {
 const runtimeUnavailable=snapshot?.connection!=='ready'&&snapshot?.connection!=='connected'&&snapshot?.connectionIssue!=='workspace_trust';
 const approvalsBeforeDisconnect=useRef(snapshot?.approvals??[]);
 const currentApprovals=snapshot?.approvals??[];
 const observedApprovalIDs=new Set(currentApprovals.map(approval=>approval.id));
 const cached=runtimeUnavailable?approvalsBeforeDisconnect.current.filter(approval=>approval.available==null&&!observedApprovalIDs.has(approval.id)):[];
 const approvalQueue=[...currentApprovals,...cached];
 useEffect(()=>{if(!observationFailed)approvalsBeforeDisconnect.current=approvalQueue;},[observationFailed,approvalQueue]);
 const chatQuestions=snapshot?.interactionQuestions??snapshot?.items.flatMap(item=>item.questionCards??[])??[];
 const chatQuestionIDs=new Set(chatQuestions.map(questionIdentity));
 const localWorkerQuestions=workerQuestions?.filter(card=>!chatQuestionIDs.has(questionIdentity(card)))??[];
 return interactionQueue(approvalQueue,[...chatQuestions,...localWorkerQuestions]).map(entry=>{
  if(entry.question&&!chatQuestionIDs.has(questionIdentity(entry.question))){
   return {...entry,unavailable:workerQuestionsUnavailable,readOnly:workerQuestionsReadOnly};
  }
  return {...entry,unavailable:observationFailed||!(entry.approval?.available??!runtimeUnavailable)};
 });
}

export function History({composerGeneration=0,composerVisible=true,namedRecipient=false,interactionVisible=composerVisible,onWorkerStatuses,workerQuestions,workerQuestionsUnavailable,workerQuestionsReadOnly,refreshWorker,canAutoFocusComposer,onPresentation}:{
 composerGeneration?:number;composerVisible?:boolean;namedRecipient?:boolean;interactionVisible?:boolean;
 onWorkerStatuses?:(statuses:Readonly<Record<string,string>>|undefined)=>void;workerQuestions?:QuestionCard[];workerQuestionsUnavailable?:boolean;workerQuestionsReadOnly?:boolean;refreshWorker?:()=>void;
 canAutoFocusComposer?:()=>boolean;onPresentation?:(active:boolean)=>void;
}={}) {
 const {t,locale} = useI18n();
 const presentationChanged=useEffectEvent((visible:boolean)=>onPresentation?.(visible));
 const [active,setActive]=useState(false),[error,setError]=useState(''),[busy,setBusy]=useState(false),[unread,setUnread]=useState(false);
 const [connectionError,setConnectionError]=useState('');
 const [feedbackTarget,setFeedbackTarget]=useState<HTMLDivElement|null>(null);
 const composerMounted=useRef(false);if(active)composerMounted.current=true;
 const [activation,setActivation]=useState(0),[presentation,setPresentation]=useState(0);
 const {snapshot,liveReplies,settledTurn,refresh,observationFailed,ambientTask}=useConversation(active,false,true);
 useEffect(()=>{onWorkerStatuses?.(snapshot?.workerStatuses);},[onWorkerStatuses,snapshot?.workerStatuses]);
 useEffect(()=>{if(active)surfaceReady('chat');},[active,presentation]);
 const [outgoing,setOutgoing]=useState<Item[]>([]);
 const [timedOutSteers,setTimedOutSteers]=useState<ReadonlySet<string>>(()=>new Set());
 const [menu,setMenu]=useState<{item:Item;anchor:MenuAnchor}|null>(null);
 const [quoteRequest,setQuoteRequest]=useState<{item:Item;imageId?:string}|null>(null);
 const [quotePreview,setQuotePreview]=useState<QuotedMessage|null>(null);
 const closeMenu=useCallback(()=>setMenu(null),[]);
 const showMenu=useCallback((item:Item,anchor:MenuAnchor)=>setMenu({item,anchor}),[]);
 const quoteMessage=useCallback((item:Item,imageId?:string)=>setQuoteRequest({item,imageId}),[]);
 const quoteConsumed=useCallback(()=>setQuoteRequest(null),[]);
 const showQuotePreview=useCallback((quote:QuotedMessage)=>setQuotePreview(quote),[]);
 useEffect(()=>{if(!active){setMenu(null);setQuotePreview(null);}},[active]);
 const holdUserText=useCallback(()=>{if(position.current)position.current.following=false;},[]);
 const stage=useCallback((item:Item,remove=false,steerTimedOut=false)=>{
  if(item.status==='sending'){position.current?.latest();setUnread(false);}
  // The host row replaces the optimistic one without carrying the rejection reason.
  if(steerTimedOut)setTimedOutSteers(previous=>previous.has(item.requestId)?previous:new Set(previous).add(item.requestId));
  setOutgoing(previous=>{const prior=previous.find(p=>p.requestId===item.requestId);const remaining=previous.filter(p=>p.requestId!==item.requestId);return remove?remaining:[...remaining,prior?.status==='accepted'?prior:item];});
 },[]);
 const a2uiSubmission=useChatA2uiSubmission(snapshot,refresh,stage);
 useEffect(()=>{const known=new Set(snapshot?.items.map(i=>i.requestId).filter(Boolean));setOutgoing(previous=>previous.filter(i=>!known.has(i.requestId)));},[snapshot]);
 const [earlierBusy,setEarlierBusy]=useState(false);
 const wasLoadingPage=useRef(false);
 const [reading]=useState(()=>new HistoryAnchor());
 const [cards]=useState(()=>new CardViewport());
 const scroll=useRef<HTMLDivElement>(null),content=useRef<HTMLDivElement>(null),position=useRef<ChatScroll|null>(null);
 const thumb=useRef<HTMLDivElement>(null);
 const scrollbar=useAutoHideScrollbar(scroll,{thumb,enabled:active,isProgrammatic:()=>position.current?.autoAdjusting??false,
  onUserScroll:()=>position.current?.scrollbarDragged()});
 useLayoutEffect(()=>{const intent=new ChatScroll(scroll.current!);position.current=intent;
  const stopInput=intent.watchInput();
  return()=>{stopInput();position.current=null;};
 },[]);
 useEffect(()=>{
  let activeNow=false;
  // Every explicit open must acknowledge its native presentation token, even
  // when the conversation and active state are unchanged behind another app.
  const opened=(event?:Event)=>{activeNow=true;setActive(true);presentationChanged(true);setPresentation(value=>value+1);if(!(event instanceof CustomEvent && event.detail?.preservePosition))setActivation(value=>value+1);},visible=()=>{if(!activeNow)setActivation(value=>value+1);activeNow=true;setActive(true);presentationChanged(true);},closed=()=>{activeNow=false;setActive(false);presentationChanged(false);};
  let mounted=true;
  const stopVisibility=retryRead(()=>desktop<boolean>('HistoryVisible'),v=>{if(mounted&&v)visible();});
  const key=(e:KeyboardEvent)=>{const hasOverlay=!!document.querySelector('dialog[open], .attachment-menu, .message-menu');if(shouldCloseHistoryOnKey(e.key,e.metaKey,activeNow,e.defaultPrevented,e.isComposing,hasOverlay,isWebSurface())){e.preventDefault();void flushVisibleComposer().then(()=>desktop('CloseHistory')).catch(()=>{});}};
  window.addEventListener('history-open',opened);window.addEventListener('history-visible',visible);window.addEventListener('history-close',closed);window.addEventListener('keydown',key);
  const unmount=surfaceMounted('chat');
  return()=>{unmount();mounted=false;stopVisibility();window.removeEventListener('history-open',opened);window.removeEventListener('history-visible',visible);window.removeEventListener('history-close',closed);window.removeEventListener('keydown',key);};
 },[]);
 useLayoutEffect(()=>{
  if(!active)return;
  position.current!.latest(true);scrollbar.current?.suppress();setUnread(false);
 },[activation]);
 useLayoutEffect(()=>{
  if(!active)return;
  const viewport=scroll.current!,surface=viewport.parentElement!;
  const layout=()=>{
   // The composer sits outside the scroller. Match its available width even
   // when the platform reserves space for a vertical scrollbar.
   const reserved=`${viewport.offsetWidth-viewport.clientWidth}px`;
   if(surface.style.getPropertyValue('--chat-scrollbar-width')!==reserved)surface.style.setProperty('--chat-scrollbar-width',reserved);
   if(!position.current)return;
   position.current.layout();
   reading.layout(viewport,position.current.following);
   scrollbar.current?.sync();
  };
  layout();
  const resize=new ResizeObserver(layout);
  resize.observe(viewport);resize.observe(content.current!);
  const disconnect=cards.connect(viewport,layout);
  return()=>{resize.disconnect();disconnect();};
 },[active,cards,reading]);
 const messages=useMemo(()=>withOutgoing(snapshot?.items??[],outgoing).filter(i=>i.kind==='user'||i.kind==='controlNotice'||i.kind==='approvalNotice'&&i.text==='question'||i.kind==='tool'&&(!!i.artifacts?.length||!!i.media?.images.length)||visibleAssistant(i)),[snapshot?.items,outgoing]);
 const a2uiImages=useMemo(()=>chatTurnImages(messages),[messages]);
 const timeAnchors=useRef<ReadonlyMap<string,ChatTimeAnchor>>(new Map());
 const timeline=useMemo(()=>chatTimeline(messages,timeAnchors.current),[messages]);
 useLayoutEffect(()=>{timeAnchors.current=timeline.anchors;},[timeline]);
 const contentKey=useMemo(()=>messages.map(i=>i.id+i.status+i.text+(i.quoted?.text??'')+(i.task?.status??'')+JSON.stringify([i.questionCards,i.questionReply])+(i.artifacts??[]).map(a=>a.id+a.name).join('')).join(''),[messages]);
 const prompts=snapshot?.approvals.filter(p=>p.status==='pending')??[];
 const queue=useConversationInteractions(snapshot,observationFailed,workerQuestions,workerQuestionsUnavailable,workerQuestionsReadOnly);
 const refreshQuestions=useCallback(()=>{void refresh().catch(()=>{});refreshWorker?.();},[refresh,refreshWorker]);
 const activity=chatActivity(snapshot,outgoing,settledTurn);
 const avatar=useAvatarPresentation(snapshot,active);
 const activeReply=active?animatedReplyID(snapshot,avatar.completion):null;
 const connection=useConnectionNotice(snapshot);
 const recovery=sharedRecoveryNotice(snapshot);
 const awaitingRecovery=!!recovery&&hasUnconfirmedWork(snapshot);
 useEffect(()=>{if(snapshot?.connection==='ready')setConnectionError('');},[snapshot?.connection]);
 const setup=snapshot?.connectionIssue==='runtime_missing'||snapshot?.connectionIssue==='runtime_protocol';
 const chooseRuntime=snapshot?.connectionIssue==='setup_required';
 const connectionText=chooseRuntime?t('chat.setupRequiredConnection'):
  recovery==='waiting'?t('chat.automaticReconnect'):
  snapshot?.connection==='connecting'?t('chat.checkingConnection'):
  snapshot?.connection==='login'?t('chat.loginRequiredConnection'):
  snapshot?.connectionIssue==='runtime_missing'?t('chat.runtimeMissingConnection'):
  snapshot?.connectionIssue==='runtime_protocol'?t('chat.runtimeProtocolConnection'):
  snapshot?.connectionIssue==='resource_exhausted'?t('chat.resourceConnection'):
  snapshot?.connectionIssue==='existing_server'?t('chat.existingServerConnection'):
  snapshot?.connectionIssue==='connection'?t('chat.offlineConnection'):
  t('chat.offlineConnection');
 useLayoutEffect(()=>{
  const paging=earlierBusy||wasLoadingPage.current;
  wasLoadingPage.current=earlierBusy;
  const el=scroll.current;if(!el||!active)return;
  position.current!.layout();
  reading.layout(el,position.current!.following);
  // Loading earlier rows alone does not mean a new reply arrived.
  if(!paging)setUnread(!position.current!.following);
 },[contentKey,activity,snapshot?.connection,snapshot?.phase,snapshot?.message,snapshot?.hasEarlier,earlierBusy]);
 const earlier=async()=>{
  if(earlierBusy)return;
  setEarlierBusy(true);setError('');position.current!.following=false;
  reading.layout(scroll.current!,false);
  try{await backend('LoadEarlier');await refresh();}
  catch{setError(t('chat.loadEarlierFailed'));}
  finally{setEarlierBusy(false);}
 };
 const action=async(method:string)=>{setBusy(true);setError('');setConnectionError('');try{await backend(method);}catch(e){setConnectionError(e instanceof Error?e.message:t('chat.actionFailed'));}finally{setBusy(false);try{await refresh();}catch{setConnectionError(previous=>previous||t('chat.actionFailed'));}}};
 const interactions=<InteractionDrawer queue={queue} refresh={refreshQuestions} enabled={active&&interactionVisible}/>;
 return <main className="history-surface" aria-label={t('chat.historyAriaLabel')}>

  <div className="chat-scroll" ref={scroll} tabIndex={0} style={{overflowAnchor:'none'}} onScroll={()=>{
   if(!active||!position.current)return;
   const following=position.current.scrolled();
   reading.layout(scroll.current!,following);
   if(following)setUnread(false);
  }}>
   <div className="chat-content" ref={content}>
   {!snapshot?<SetupLoading/>:!messages.length&&!connection&&!awaitingRecovery&&!activity&&!queue.length&&<p className="empty-conversation">{t('chat.emptyConversation')}</p>}
   {snapshot?.hasEarlier&&<div className="history-pagination"><button className="text-action" disabled={earlierBusy} onClick={()=>void earlier()}>{earlierBusy?t('common.loading'):t('chat.loadEarlier')}</button></div>}
   <ChatA2uiSubmission.Provider value={isWebSurface() ? null : a2uiSubmission}><ChatA2uiMount.Provider value={active}><ChatCardViewport.Provider value={cards}><div className="history-messages">{timeline.rows.map(({key,item:i,dividerAt})=><div key={key} className="history-message-group">
    {dividerAt!==undefined&&<div className="history-time-divider"><time dateTime={new Date(dividerAt/1000).toISOString()}>{chatTimeLabel(dividerAt,locale)}</time></div>}
    <Message item={i} steerTimedOut={timedOutSteers.has(i.requestId)} turnImages={a2uiImages.get(i.turnKey)} workerStatus={i.task?.id?knownWorkerTaskStatusKey(snapshot?.workerStatuses?.[i.task.id]):undefined} report={setError} onContextMenu={showMenu} onQuoteImage={quoteMessage} onQuotePreview={showQuotePreview} onToggleUserText={holdUserText} animate={i.id===activeReply} clip={i.id===activeReply?(i.id===avatar.completion?'delight':avatar.clip):'companion'} reveal={active&&liveReplies.has(i.id)} incomplete={incompleteAssistant(i,snapshot)}/>
   </div>)}</div></ChatCardViewport.Provider></ChatA2uiMount.Provider></ChatA2uiSubmission.Provider>
   {activity&&<WorkingMessage activity={activity} active={active} tool={snapshot?.activity} clip={activity==='thinking'?'think':avatar.clip}/>}
   {awaitingRecovery&&!connection&&<p className="quiet" role="status">{t('chat.reconnectingUnconfirmed')}</p>}
   {connection&&<article className="message-row assistant state-message">
    <BotAvatar animate={active&&prompts.length>0&&!connection} clip={avatar.clip}/>
    <div className="message assistant state-bubble">
   {connection&&snapshot&&<section className="connection-card" aria-label={t('chat.connectionCardAriaLabel')}>
    <strong>{snapshot.connection==='connecting'?t('chat.connectingTitle'):snapshot.connection==='login'?t('chat.loginTitle'):chooseRuntime?t('chat.chooseRuntimeTitle'):setup?t('chat.setupTitle'):t('chat.reconnectTitle')}</strong>
    <p>{connectionText}</p>
    {awaitingRecovery&&<p role="status">{t('chat.reconnectingUnconfirmed')}</p>}
    {connectionError&&<Recovery message={connectionError}/>}
    <div className="connection-actions">
     {snapshot.connection==='login'&&!snapshot.loginPending&&<button disabled={busy} onClick={()=>void desktop('OpenRuntimeSettings').catch(()=>setConnectionError(t('chat.actionFailed')))}>{t('chat.loginInBrowser')}</button>}
     {snapshot.loginPending&&<button disabled={busy} onClick={()=>void action('CancelLogin')}>{t('chat.cancelLogin')}</button>}
     {!snapshot.loginPending&&!chooseRuntime&&snapshot.connection!=='connecting'&&<button disabled={busy} onClick={()=>void action('Reconnect')}>{busy?t('chat.connectingTitle'):setup?t('chat.recheckSetup'):t('chat.reconnect')}</button>}
     {setup&&<button className="text-action" onClick={()=>void action('OpenConnectionHelp')}>{t('chat.setupHelp')}</button>}
     {<button className={chooseRuntime?'primary':'text-action'} onClick={()=>void desktop('OpenRuntimeSettings')}>{t('chat.connectionSettings')}</button>}
    </div>
   </section>}
    </div>
   </article>}
   {/* Connection failures already have a scoped retry/settings card above. */}
   {!!(error||connectionError&&!connection)&&<ChatFeedback key={error||connectionError} message={error||connectionError} onDismiss={()=>{setError('');setConnectionError('');}}/>}
   <div ref={setFeedbackTarget}/>
   </div>
  </div>
  <div className="conversation-scroll-thumb" ref={thumb} hidden aria-hidden="true"/>
  {unread&&<div className="new-messages-anchor"><button className="new-messages" onClick={()=>{position.current!.latest();setUnread(false);}}>{t('chat.viewNewMessages')}</button></div>}
  <footer>
   {interactions}
   {composerMounted.current&&<Composer key={composerGeneration} snapshot={snapshot} ambientTask={active&&!observationFailed?ambientTask:noAmbientTask} active={active&&composerVisible} focusRevision={activation} refresh={refresh} onOutgoing={stage} quoteRequest={quoteRequest} onQuoteConsumed={quoteConsumed} feedbackTarget={feedbackTarget} namedRecipient={namedRecipient} canAutoFocus={canAutoFocusComposer}/>}
  </footer>
  {menu&&<MessageMenu item={menu.item} anchor={menu.anchor} onQuote={quoteMessage} onClose={closeMenu} report={setError}/>}
  {quotePreview&&<QuotePreviewDialog quote={quotePreview} onClose={()=>setQuotePreview(null)}/>}
 </main>;
}
