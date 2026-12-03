import {useEffect,useId,useLayoutEffect,useRef,useState} from 'react';
import {BellIcon} from '@phosphor-icons/react/dist/csr/Bell';
import {CaretLeftIcon} from '@phosphor-icons/react/dist/csr/CaretLeft';
import {CaretRightIcon} from '@phosphor-icons/react/dist/csr/CaretRight';
import {ApprovalPrompt} from './ApprovalPrompt';
import {ApprovalPage} from './ApprovalPage';
import {QuestionPrompt,QuestionResult} from './QuestionPrompt';
import type {Item} from './backend/contract';
import {useI18n} from './i18n';
import {interactionKind,questionExpiredInQueue,questionQueueDeadline,type Interaction} from './interaction-queue';
import {questionIdentity,questionStatusKey} from './question-presentation';

// A dismissal is a local display preference for one original request. Individual
// keys allow concurrent tabs to close different notifications independently.
const preferencePrefix='caelis.interaction-notice.closed:';
const locallyClosed=new Set<string>();
const noticeChanged='interaction-notice-closed';
const panelOpened='interaction-panel-opened';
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

export function InteractionDrawer({queue,refresh,enabled=true,unavailable=false,readOnly=false}:{
 queue:readonly Interaction[];refresh:()=>void;enabled?:boolean;unavailable?:boolean;readOnly?:boolean;
}){
 const {t}=useI18n();
 const panel=useId();
 const trigger=useRef<HTMLButtonElement>(null),surface=useRef<HTMLElement>(null);
 const activeRow=useRef<HTMLFieldSetElement>(null),panelHeading=useRef<HTMLDivElement>(null);
 const focusAfterDismiss=useRef(false),openingEditor=useRef<Element|null>(null);
 const [expanded,setExpanded]=useState(false);
 const [selected,setSelected]=useState('');
 const [page,setPage]=useState('');
 const [finished,setFinished]=useState<ReadonlySet<string>>(()=>new Set());
 const positions=useRef<readonly string[]>([]);
 const [,tick]=useState(0);
 const now=Date.now();
 const pending=new Map(queue.filter(entry=>!finished.has(entry.key)&&
  !(entry.question&&questionExpiredInQueue(entry.question,now))&&
  !(interactionKind(entry)==='notice'&&notificationClosed(notificationKey(entry)))).map(entry=>[entry.key,entry]));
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

 const index=Math.max(0,live.findIndex(entry=>entry.key===selected));
 const current=live[index]?.key;
 const ownerOffline=(entry:Interaction)=>unavailable||!!entry.unavailable||entry.approval?.available===false;
 const pageAvailable=!!page&&!readOnly&&live.some(entry=>entry.approval?.id===page&&!ownerOffline(entry));
 const open=enabled&&expanded;
 useEffect(()=>{if(current&&current!==selected)setSelected(current);},[current,selected]);
 // Close when the last row disappears. An explicit click can still open the
 // empty state. Collapsing or switching between rows preserves in-progress input.
 useEffect(()=>{if(!live.length||!enabled)setExpanded(false);},[live.length,enabled]);
 useEffect(()=>{
  if(!finished.size)return;
  const present=new Set(queue.map(entry=>entry.key));
  if([...finished].some(key=>!present.has(key)))setFinished(new Set([...finished].filter(key=>present.has(key))));
 },[queue,finished]);
 useEffect(()=>{if(page&&!pageAvailable)setPage('');},[page,pageAvailable]);
 useLayoutEffect(()=>{
  const node=surface.current;
  if(!open||!node)return;
  const viewport=node.closest('.desktop-chat-pane, .history-surface, .worker-chat')
   ?.querySelector('.chat-scroll, .worker-chat-body');
  if(!viewport)return;
  const fit=()=>node.style.setProperty('--interaction-room',
   Math.max(0,Math.floor(viewport.getBoundingClientRect().bottom-node.getBoundingClientRect().top-8))+'px');
  fit();
  const observer=new ResizeObserver(fit);
  observer.observe(viewport);
  if(node.offsetParent)observer.observe(node.offsetParent);
  return()=>{observer.disconnect();node.style.removeProperty('--interaction-room');};
 },[open]);
 useLayoutEffect(()=>{
  if(!open)return;
  if(surface.current)surface.current.scrollTop=0;
  if(focusAfterDismiss.current){
   focusAfterDismiss.current=false;
   const row=activeRow.current;
   (current?(row&&!row.disabled?row:panelHeading.current):trigger.current)?.focus({preventScroll:true});
  }
 },[open,current]);
 useEffect(()=>{
  if(!open)return;
  const keydown=(event:KeyboardEvent)=>{
   if(event.isComposing||event.defaultPrevented||document.querySelector('dialog[open], .attachment-menu, .message-menu'))return;
   if(event.key==='Tab'&&!event.shiftKey&&
    (document.activeElement===trigger.current||document.activeElement===openingEditor.current)){
    const first=[...(surface.current?.querySelectorAll<HTMLElement>('button:not(:disabled), input:not(:disabled), summary')??[])]
     .find(control=>control.getClientRects().length);
    event.preventDefault();
    (first??panelHeading.current)?.focus();
   }
   if(event.key!=='Escape')return;
   event.preventDefault();
   event.stopPropagation();
   setExpanded(false);
   if(surface.current?.contains(document.activeElement))trigger.current?.focus({preventScroll:true});
  };
  const outside=(event:PointerEvent)=>{
   if(document.querySelector('dialog[open]'))return;
   const path=event.composedPath();
   if(!(trigger.current&&path.includes(trigger.current))&&!(surface.current&&path.includes(surface.current)))setExpanded(false);
  };
  // Only one open panel in the window, even when activated from the keyboard.
  const opened=(event:Event)=>{if((event as CustomEvent<string>).detail!==panel)setExpanded(false);};
  window.addEventListener('keydown',keydown,true);
  window.addEventListener('pointerdown',outside,true);
  window.addEventListener(panelOpened,opened);
  return ()=>{
   window.removeEventListener('keydown',keydown,true);
   window.removeEventListener('pointerdown',outside,true);
   window.removeEventListener(panelOpened,opened);
  };
 },[open,panel]);
 const actions=live.filter(entry=>interactionKind(entry)==='action').length;
 const notices=live.filter(entry=>interactionKind(entry)==='notice').length;
 const progress=live.length-actions-notices;
 const counts=[
  actions?t('chat.interactionCount',{count:actions}):'',
  notices?t('chat.interactionNoticeCount',{count:notices}):'',
  progress?t('chat.interactionProgressCount',{count:progress}):'',
 ].filter(Boolean).join(' · ');
 const label=t('chat.interactionNotifications');
 if(!enabled)return null;
 return <div className="interaction-bell" data-interaction-drawer={live.length>0||undefined}>
  <span className="interaction-announcement" role="status">{counts}</span>
  <button ref={trigger} type="button" className="chat-settings interaction-trigger" aria-label={counts?label+' · '+counts:label}
   title={label} aria-expanded={open} aria-controls={panel}
   onMouseDown={event=>{if(document.activeElement?.matches('.composer-editor'))event.preventDefault();}}
   onClick={()=>{
    if(!open){
     openingEditor.current=document.activeElement?.matches('.composer-editor')?document.activeElement:null;
     window.dispatchEvent(new CustomEvent(panelOpened,{detail:panel}));
    }
    setExpanded(!open);
   }}>
   <BellIcon size={20} aria-hidden="true"/>
   {live.length>0&&<span className="interaction-badge" aria-hidden="true">{live.length>99?'99+':live.length}</span>}
  </button>
  <section ref={surface} id={panel} className="approval-dock-panel" aria-label={label} hidden={!open}>
   <div className="approval-dock-nav">
    <div className="interaction-heading" ref={panelHeading} tabIndex={-1}><strong>{label}</strong>{counts&&<small>{counts}</small>}</div>
    {live.length>1&&<div className="interaction-navigation">
     <span>{index+1}/{live.length}</span>
     <button type="button" aria-label={t('chat.interactionPrevious')} disabled={index===0} onClick={()=>setSelected(live[index-1].key)}><CaretLeftIcon size={15} aria-hidden="true"/></button>
     <button type="button" aria-label={t('chat.interactionNext')} disabled={index===live.length-1} onClick={()=>setSelected(live[index+1].key)}><CaretRightIcon size={15} aria-hidden="true"/></button>
    </div>}
   </div>
   {!live.length&&<p className="interaction-empty">{t('chat.interactionEmpty')}</p>}
   {live.map(entry=>{
    const kind=interactionKind(entry);
    const offline=kind!=='notice'&&ownerOffline(entry);
    const disabled=kind!=='notice'&&(offline||readOnly);
    const close=kind==='notice'?()=>{
     focusAfterDismiss.current=true;
     setSelected(live[index+1]?.key??live[index-1]?.key??'');
     closeNotification(notificationKey(entry));
    }:undefined;
    return <div key={entry.key} hidden={entry.key!==current}>
     {kind!=='action'&&<p className="interaction-category">{t(kind==='notice'?'chat.interactionReceiptNotice':'chat.interactionInProgress')}</p>}
     {disabled&&<div className="interaction-offline">
      <span role="status">{t(offline?'chat.interactionReconnect':'chat.interactionReadOnly')}</span>
      {offline&&<button type="button" className="text-action" onClick={refresh}>{t('settings.machineRecheck')}</button>}
     </div>}
     <fieldset className="interaction-form" hidden={entry.key!==current} ref={entry.key===current?activeRow:undefined} tabIndex={-1} disabled={disabled}>
     {entry.approval
      ? <ApprovalPrompt value={entry.approval} refresh={refresh} disabled={disabled} onOpenPage={setPage} onDismissNotice={close}/>
      : <QuestionPrompt card={entry.question} refresh={refresh} disabledByOwner={disabled} onDismissNotice={close} onSettled={()=>setFinished(previous=>new Set(previous).add(entry.key))}/>}
     </fieldset>
    </div>;
   })}
  </section>
  {pageAvailable&&<ApprovalPage key={page} id={page} onClose={()=>{setPage('');refresh();}}/>}
 </div>;
}

export function InteractionHistory({item}:{item:Pick<Item,'kind'|'status'|'text'|'questionCards'>}){
 const {t}=useI18n();
 if(item.questionCards?.length)return <div className="interaction-history">
  {item.questionCards.map(card=>card.state==='unknown'
   ? <QuestionResult key={questionIdentity(card)} card={card} state={card.state}/>
   : <p key={questionIdentity(card)}><span title={card.title}>{card.title||t('chat.questionHistory')}</span><small>{t(card.state?questionStatusKey(card.state):'chat.questionEyebrow')}</small></p>)}
 </div>;
 const state=item.text==='question'&&item.status!=='pending'?questionStatusKey(item.status):
  item.status==='expired'?'chat.questionExpired':
  item.status==='superseded'||item.status==='replaced'?'chat.questionSuperseded':
  item.status==='revoked'||item.status==='cancelled'?'chat.approvalCancelled':
  item.status==='resolved'?'chat.approvalResolved':
  item.status==='unknown'?'chat.approvalHistoryUnknown':undefined;
 return <div className="interaction-history"><p><span>{t(item.text==='approval'?'chat.approvalHistory':'chat.questionHistory')}</span>
  {state&&<small>{t(state)}</small>}</p></div>;
}
