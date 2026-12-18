import {useEffect,useId,useLayoutEffect,useRef,useState} from 'react';
import {CaretDownIcon} from '@phosphor-icons/react/dist/csr/CaretDown';
import {CaretUpIcon} from '@phosphor-icons/react/dist/csr/CaretUp';
import {CaretLeftIcon} from '@phosphor-icons/react/dist/csr/CaretLeft';
import {CaretRightIcon} from '@phosphor-icons/react/dist/csr/CaretRight';
import {ClockIcon} from '@phosphor-icons/react/dist/csr/Clock';
import {desktop} from './desktop';
import {approvalOperation} from './approval-presentation';
import {ApprovalPrompt} from './ApprovalPrompt';
import {ApprovalPage} from './ApprovalPage';
import {QuestionPrompt,QuestionResult} from './QuestionPrompt';
import type {Item} from './backend/contract';
import {useI18n} from './i18n';
import {dismissibleInteractionReceipt,interactionKind,questionExpiredInQueue,questionQueueDeadline,type Interaction} from './interaction-queue';
import {questionAnswered,questionCopy,questionIdentity,questionStatusKey} from './question-presentation';

// A dismissal is a local display preference for one original request. Individual
// keys allow concurrent tabs to close different notifications independently.
const preferencePrefix='caelis.interaction-notice.closed:';
const locallyClosed=new Set<string>();
const noticeChanged='interaction-notice-closed';

function notificationKey(entry:Interaction){
 return entry.question?.receiptKey ? entry.key+':'+entry.question.receiptKey : entry.key;
}
function notificationClosed(key:string){
 try{return locallyClosed.has(key)||localStorage.getItem(preferencePrefix+key)==='1';}
 catch{return locallyClosed.has(key);}
}
function closeNotification(key:string){
 locallyClosed.add(key);
 try{localStorage.setItem(preferencePrefix+key,'1');}catch{/* Keep the current window updated. */}
 window.dispatchEvent(new Event(noticeChanged));
}

export function useInteractionInbox(queue:readonly Interaction[]){
 const [finished,setFinished]=useState<ReadonlySet<string>>(()=>new Set());
 const positions=useRef<readonly string[]>([]);
 const [,tick]=useState(0);
 const now=Date.now();
 const pending=new Map(queue.filter(entry=>!finished.has(entry.key)&&
  !(entry.question&&questionExpiredInQueue(entry.question,now))&&
  !(dismissibleInteractionReceipt(entry)&&notificationClosed(notificationKey(entry)))).map(entry=>[entry.key,entry]));
 const live:Interaction[]=[];
 for(const key of positions.current){
  const entry=pending.get(key);
  if(entry){live.push(entry);pending.delete(key);}
 }
 live.push(...pending.values());
 useEffect(()=>{positions.current=live.map(entry=>entry.key);},[live]);
 const deadline=Math.min(Infinity,...live.flatMap(entry=>{
  const end=entry.question&&questionQueueDeadline(entry.question);
  return end?[end]:[];
 }));
 useEffect(()=>{
  if(!Number.isFinite(deadline))return;
  const timer=window.setTimeout(()=>tick(n=>n+1),Math.min(2147483647,Math.max(0,deadline-Date.now())+1));
  return ()=>window.clearTimeout(timer);
 },[deadline]);
 useEffect(()=>{
  const changed=()=>tick(n=>n+1);
  const storage=(event:StorageEvent)=>{if(!event.key||event.key.startsWith(preferencePrefix))changed();};
  window.addEventListener(noticeChanged,changed);
  window.addEventListener('storage',storage);
  return ()=>{window.removeEventListener(noticeChanged,changed);window.removeEventListener('storage',storage);};
 },[]);

 useEffect(()=>{
  if(!finished.size)return;
  const present=new Set(queue.map(entry=>entry.key));
  if([...finished].some(key=>!present.has(key)))setFinished(new Set([...finished].filter(key=>present.has(key))));
 },[queue,finished]);
 const finish=(key:string)=>setFinished(previous=>previous.has(key)?previous:new Set(previous).add(key));
 return {live,finish};
}

type DrawerProps={queue:readonly Interaction[];refresh:()=>void;enabled?:boolean;unavailable?:boolean;readOnly?:boolean};

export function InteractionDrawer(props:DrawerProps){
 const inbox=useInteractionInbox(props.queue);
 return <InteractionDeck {...props} {...inbox}/>;
}

// Measure the natural panel after each layout change. Animate only the outer
// clip, so the scrollers and the editor keep their final geometry throughout.
function useDeckMotion(open:boolean,current?:string){
 const shell=useRef<HTMLDivElement>(null);
 const height=useRef(0);
 useLayoutEffect(()=>{
  const node=shell.current;
  if(!node){height.current=0;return;}
  const start=height.current||(node.closest('.bubble-shell')?56:38);
  const end=node.getBoundingClientRect().height;
  height.current=end;
  const observer=new ResizeObserver(()=>{height.current=node.getBoundingClientRect().height;});
  observer.observe(node);
  const motion=matchMedia('(prefers-reduced-motion: reduce)');
  const animation=motion.matches||start===end?null:node.animate(
   [{height:start+'px'},{height:end+'px'}],{duration:260,easing:'cubic-bezier(.22,1,.36,1)'});
  const stop=()=>animation?.cancel();
  motion.addEventListener('change',stop);
  // A held pointer or the second click of a double-click must not decide
  // the next request, even when reduced motion skips the transition.
  if(open)node.dataset.guarded='true';
  const timer=window.setTimeout(()=>delete node.dataset.guarded,260);
  return ()=>{observer.disconnect();stop();motion.removeEventListener('change',stop);window.clearTimeout(timer);delete node.dataset.guarded;};
 },[open,current]);
 return shell;
}

export function InteractionDeck({live,finish,refresh,enabled=true,unavailable=false,readOnly=false,bubble=false}:
 Omit<DrawerProps,'queue'>&ReturnType<typeof useInteractionInbox>&{bubble?:boolean}){
 const {t,locale}=useI18n();
 const panel=useId();
 const trigger=useRef<HTMLButtonElement>(null),surface=useRef<HTMLElement>(null);
 const focusOnOpen=useRef(false),focusAfterDismiss=useRef(false),focusedInPanel=useRef(false);
 const [expanded,setExpanded]=useState(false);
 const [selected,setSelected]=useState('');
 const [page,setPage]=useState('');
 const previous=useRef<string[]>([]);
 const [unseen,setUnseen]=useState<string[]>([]);
 const selectedIndex=live.findIndex(entry=>entry.key===selected);
 const index=selectedIndex>=0?selectedIndex:Math.max(0,Math.min(previous.current.indexOf(selected),live.length-1));
 const item=live[index],current=item?.key;
 const ownerOffline=(entry:Interaction)=>unavailable||!!entry.unavailable||entry.approval?.available===false;
 const pageAvailable=!!page&&!readOnly&&live.some(entry=>entry.approval?.id===page&&!entry.readOnly&&!ownerOffline(entry));
 const open=enabled&&expanded&&!!current;
 useLayoutEffect(()=>{
  if(!enabled)return;
  const keys=live.map(entry=>entry.key);
  const arrivals=keys.filter(key=>!previous.current.includes(key));
  previous.current=keys;
  const next=!open&&arrivals.length?arrivals[0]:current;
  if((next??'')!==selected)setSelected(next??'');
  if(!next)setExpanded(false);
  else if(arrivals.length)setExpanded(true);
  const unread=[...unseen,...arrivals].filter(key=>keys.includes(key)&&key!==next);
  if(arrivals.length||unread.length!==unseen.length)setUnseen(unread);
 },[live,enabled,open,current,selected,unseen]);
 useEffect(()=>{if(page&&!pageAvailable)setPage('');},[page,pageAvailable]);
 useLayoutEffect(()=>{
  const node=surface.current;
  if(!open||!node||bubble)return;
  const viewport=node.closest('.history-surface, .worker-chat');
  const anchor=node.closest('.worker-input-row, footer');
  if(!viewport||!anchor)return;
  const fit=()=>node.style.setProperty('--interaction-room',
   Math.max(0,Math.floor(anchor.getBoundingClientRect().top-viewport.getBoundingClientRect().top-12))+'px');
  fit();
  const observer=new ResizeObserver(fit);
  observer.observe(viewport);
  observer.observe(anchor);
  return()=>{observer.disconnect();node.style.removeProperty('--interaction-room');};
 },[open,bubble]);
 const shell=useDeckMotion(open,current);
 useLayoutEffect(()=>{
  if(!open){
   focusOnOpen.current=focusAfterDismiss.current=focusedInPanel.current=false;
   return;
  }
  if(focusOnOpen.current||focusAfterDismiss.current||focusedInPanel.current&&document.activeElement===document.body){
   focusOnOpen.current=focusAfterDismiss.current=false;
   surface.current?.focus({preventScroll:true});
  }
 },[open,current]);
 const collapse=()=>{
  setExpanded(false);
  if(bubble)void desktop('CollapseBubble');
  if(surface.current?.contains(document.activeElement))requestAnimationFrame(()=>trigger.current?.focus({preventScroll:true}));
  focusedInPanel.current=false;
 };
 useEffect(()=>{
  if(!bubble)return;
  const expand=()=>setExpanded(true),close=()=>setExpanded(false);
  window.addEventListener('bubble-expand',expand);
  window.addEventListener('bubble-collapse',close);
  return ()=>{window.removeEventListener('bubble-expand',expand);window.removeEventListener('bubble-collapse',close);};
 },[bubble]);
 useEffect(()=>{
  if(!open)return;
  const keydown=(event:KeyboardEvent)=>{
   if(event.isComposing||event.defaultPrevented||document.querySelector('dialog[open], .attachment-menu, .message-menu'))return;
   const editor=document.activeElement?.matches('.composer-editor,.worker-compose textarea')&&
    shell.current?.closest('footer, .worker-input-row')?.contains(document.activeElement);
   if(event.key==='Tab'&&surface.current&&(surface.current.contains(document.activeElement)||editor&&!event.shiftKey)){
    // WebKit can skip buttons in native Tab navigation. Leave both ends open.
    const controls=[...surface.current.querySelectorAll<HTMLElement>('button:not(:disabled), input:not(:disabled), summary')]
     .filter(control=>control.getClientRects().length);
    const next=controls.indexOf(document.activeElement as HTMLElement)+(event.shiftKey?-1:1);
    if(controls[next]){event.preventDefault();controls[next].focus();}
   }
   if(event.key!=='Escape')return;
   event.preventDefault();
   event.stopPropagation();
   collapse();
  };
  const outside=(event:PointerEvent)=>{
   if(document.querySelector('dialog[open]'))return;
   if(shell.current&&!event.composedPath().includes(shell.current))setExpanded(false);
  };
  window.addEventListener('keydown',keydown,true);
  window.addEventListener('pointerdown',outside,true);
  return ()=>{
   window.removeEventListener('keydown',keydown,true);
   window.removeEventListener('pointerdown',outside,true);
  };
 },[open,bubble]);
 const actions=live.filter(entry=>interactionKind(entry)==='action').length;
 const notices=live.filter(entry=>interactionKind(entry)==='notice').length;
 const progress=live.length-actions-notices;
 const counts=[
  actions?t('chat.interactionCount',{count:actions}):'',
  notices?t('chat.interactionNoticeCount',{count:notices}):'',
  progress?t('chat.interactionProgressCount',{count:progress}):'',
 ].filter(Boolean).join(' · ');
 const label=t('chat.interactionNotifications');
 if(!item)return null;
 const {approval,question}=item;
 const task=approval?.taskTitle||question?.taskTitle;
 const source=task?t('chat.approvalTask',{name:task}):
  approval?.owner==='task'||question?.workerSource?t('chat.interactionWorkerSource'):
  question||approval?.owner==='conversation'?t('chat.questionConversation'):'';
 const deadline=question?.expiresAt;
 const title=approval?approvalOperation(approval,locale).title:questionCopy(question.title,question.context).title;
 const bypass=approval?.command?.bypassSandbox===true;
 return <>
  <span className="interaction-announcement" role="status">{enabled&&counts}</span>
  <div ref={shell} hidden={!enabled} className={'interaction-entry'+(bubble?' message-bubble':'')} data-interaction-drawer={enabled||undefined}
   data-state={open?'expanded':'collapsed'} data-bypass={bypass||undefined} data-count={live.length}
   onPointerDownCapture={event=>{
    if(bubble&&(event.target as HTMLElement).closest('input, label, summary'))void desktop('OpenApproval');
   }}
   onKeyDownCapture={event=>{
    if(event.repeat&&(event.key==='Enter'||event.key===' ')&&!(event.target instanceof HTMLInputElement))event.preventDefault();
   }}>
  {enabled&&<button ref={trigger} type="button" className="interaction-trigger" hidden={open} aria-label={[label,title,counts].filter(Boolean).join(' · ')}
   title={title} aria-expanded={open} aria-controls={panel}
   onMouseDown={event=>{if(document.activeElement?.matches('.composer-editor'))event.preventDefault();}}
   onClick={event=>{
    focusOnOpen.current=event.detail===0&&document.activeElement===trigger.current;
    setExpanded(true);
    if(bubble)void desktop('OpenApproval');
   }}>
   <span className="interaction-dot"/>
   <span className="interaction-summary">{title||label}{bubble&&source&&<small>{source}</small>}</span>
   {(!bubble||live.length>1)&&<small className="interaction-count">{bubble?(index+1)+'/'+live.length:counts}</small>}
   <CaretUpIcon size={15} aria-hidden="true"/>
  </button>}
  <section ref={surface} id={panel} className={enabled?"approval-dock-panel":undefined} aria-label={label} tabIndex={-1} hidden={!open}
   onFocusCapture={()=>{focusedInPanel.current=true;}}
   onBlurCapture={event=>{if(event.relatedTarget&&!event.currentTarget.contains(event.relatedTarget))focusedInPanel.current=false;}}>
   <div className="interaction-header">
    <span className="interaction-source" title={source}>{source}</span>
    {bypass&&<span className="interaction-warning">{t('chat.interactionBypass')}</span>}
    {!!deadline&&<time dateTime={new Date(deadline*1000).toISOString()}><ClockIcon size={11} aria-hidden="true"/>
     {t('chat.questionUntil',{time:new Intl.DateTimeFormat(locale,{month:'numeric',day:'numeric',hour:'2-digit',minute:'2-digit'}).format(deadline*1000)})}
    </time>}
    <div className="interaction-navigation" onKeyDown={event=>{
     if(event.key!=='ArrowLeft'&&event.key!=='ArrowRight')return;
     const entry=live[index+(event.key==='ArrowLeft'?-1:1)];
     if(entry){event.preventDefault();setSelected(entry.key);}
    }}>
     {unseen.length>0&&<button type="button" className="interaction-new" onClick={()=>setSelected(unseen[unseen.length-1])}>{t('chat.interactionNew',{count:unseen.length})}</button>}
     {live.length>1&&<>
     <button type="button" aria-label={t('chat.interactionPrevious')} disabled={index===0} onClick={()=>setSelected(live[index-1].key)}><CaretLeftIcon size={15} aria-hidden="true"/></button>
     <span aria-label={t('chat.interactionPosition',{current:index+1,total:live.length})}>{index+1}/{live.length}</span>
     <button type="button" aria-label={t('chat.interactionNext')} disabled={index===live.length-1} onClick={()=>setSelected(live[index+1].key)}><CaretRightIcon size={15} aria-hidden="true"/></button>
     </>}
     <button type="button" className="interaction-collapse" aria-label={t('chat.interactionCollapse')} title={t('chat.interactionCollapse')} onClick={collapse}><CaretDownIcon size={15} aria-hidden="true"/></button>
   </div>
   </div>
   {live.map(entry=>{
    const kind=interactionKind(entry);
    const dismissible=dismissibleInteractionReceipt(entry);
    const offline=!dismissible&&ownerOffline(entry);
    const disabled=!enabled||!dismissible&&(offline||readOnly||entry.readOnly);
    const close=dismissible?()=>{
     focusAfterDismiss.current=true;
     setSelected(live[index+1]?.key??live[index-1]?.key??'');
     closeNotification(notificationKey(entry));
    }:undefined;
    return <div key={entry.key} className="interaction-card" hidden={entry.key!==current}>
     {kind!=='action'&&<p className="interaction-category">{t(kind==='notice'?'chat.interactionReceiptNotice':'chat.interactionInProgress')}</p>}
     {disabled&&<div className="interaction-offline">
      <span role="status">{t(offline?'chat.interactionReconnect':'chat.interactionReadOnly')}</span>
      {offline&&<button type="button" className="text-action" onClick={refresh}>{t('settings.machineRecheck')}</button>}
     </div>}
     {/* Explicit control disabling keeps the body and footer in the same
         flex column. Chromium inserts a non-shrinking wrapper in fieldsets. */}
     <div className="interaction-form" hidden={entry.key!==current} tabIndex={-1} aria-disabled={disabled&&!!entry.approval}>
     {entry.approval
      ? <ApprovalPrompt value={entry.approval} refresh={refresh} disabled={disabled} onOpenPage={setPage} onDismissNotice={close}/>
      : <QuestionPrompt card={entry.question} refresh={refresh} disabledByOwner={disabled} readOnly={readOnly||entry.readOnly} onDismissNotice={close} onSettled={()=>finish(entry.key)}/>}
     </div>
    </div>;
   })}
  </section>
  {enabled&&pageAvailable&&<ApprovalPage key={page} id={page} onClose={()=>{setPage('');refresh();}}/>}
  </div>
 </>;
}

export function InteractionHistory({item}:{item:Pick<Item,'status'|'questionCards'>}){
 const {t}=useI18n();
 if(item.questionCards?.length)return <div className="interaction-history">
  {item.questionCards.map(card=>card.state==='unknown'
   ? <QuestionResult key={questionIdentity(card)} card={card} state={card.state}/>
   : <p key={questionIdentity(card)}>
    <span>{card.title||t('chat.questionHistory')}{card.context&&' '+card.context}</span>
    {!questionAnswered(card.state)&&<small>{t(card.state?questionStatusKey(card.state):'chat.questionEyebrow')}</small>}
   </p>)}
 </div>;
 return <div className="interaction-history"><p><span>{t('chat.questionHistory')}</span>
  {item.status!=='pending'&&!questionAnswered(item.status)&&<small>{t(questionStatusKey(item.status))}</small>}</p></div>;
}
