import {useEffect,useId,useRef,useState} from 'react';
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

export function InteractionDrawer({queue,refresh,enabled=true,unavailable=false,neutralChoices=false}:{
 queue:readonly Interaction[];refresh:()=>void;enabled?:boolean;unavailable?:boolean;neutralChoices?:boolean;
}){
 const {t}=useI18n();
 const panel=useId();
 const trigger=useRef<HTMLButtonElement>(null),surface=useRef<HTMLElement>(null);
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
 const disabledByOwner=(entry:Interaction)=>unavailable||!!entry.unavailable||entry.approval?.available===false;
 const pageAvailable=!!page&&live.some(entry=>entry.approval?.id===page&&!disabledByOwner(entry));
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
 useEffect(()=>{
  if(!open)return;
  const dismiss=(event:KeyboardEvent)=>{
   if(event.key!=='Escape'||event.isComposing||event.defaultPrevented||document.querySelector('dialog[open], .attachment-menu, .message-menu'))return;
   event.preventDefault();
   event.stopPropagation();
   setExpanded(false);
   if(surface.current?.contains(document.activeElement))trigger.current?.focus({preventScroll:true});
  };
  // The Chat and Worker trays can share one window. Opening either closes
  // the other so an anchored panel cannot intercept its controls.
  const opened=(event:Event)=>{if((event as CustomEvent<string>).detail!==panel)setExpanded(false);};
  window.addEventListener('keydown',dismiss,true);
  window.addEventListener(panelOpened,opened);
  return ()=>{
   window.removeEventListener('keydown',dismiss,true);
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
    if(!open)window.dispatchEvent(new CustomEvent(panelOpened,{detail:panel}));
    setExpanded(!open);
   }}>
   <BellIcon size={20} aria-hidden="true"/>
   {live.length>0&&<span className="interaction-badge" aria-hidden="true">{live.length>99?'99+':live.length}</span>}
  </button>
  <section ref={surface} id={panel} className="approval-dock-panel" aria-label={label} hidden={!open}>
   <div className="approval-dock-nav">
    <div className="interaction-heading"><strong>{label}</strong>{counts&&<small>{counts}</small>}</div>
    {live.length>1&&<div className="interaction-navigation">
     <span>{index+1}/{live.length}</span>
     <button type="button" aria-label={t('chat.interactionPrevious')} disabled={index===0} onClick={()=>setSelected(live[index-1].key)}><CaretLeftIcon size={15} aria-hidden="true"/></button>
     <button type="button" aria-label={t('chat.interactionNext')} disabled={index===live.length-1} onClick={()=>setSelected(live[index+1].key)}><CaretRightIcon size={15} aria-hidden="true"/></button>
    </div>}
   </div>
   {!live.length&&<p className="interaction-empty">{t('chat.interactionEmpty')}</p>}
   {live.map(entry=>{
    const kind=interactionKind(entry);
    const disabled=kind!=='notice'&&disabledByOwner(entry);
    const close=kind==='notice'?()=>{
     closeNotification(notificationKey(entry));
     trigger.current?.focus({preventScroll:true});
    }:undefined;
    return <fieldset className="interaction-form" key={entry.key} hidden={entry.key!==current} disabled={disabled}>
     {kind!=='action'&&<p className="interaction-category">{t(kind==='notice'?'chat.interactionReceiptNotice':'chat.interactionInProgress')}</p>}
     {disabled&&<div className="interaction-offline" role="status">{t('chat.interactionReconnect')}</div>}
     {entry.approval
      ? <ApprovalPrompt value={entry.approval} refresh={refresh} disabled={disabled} neutralChoices={neutralChoices} onOpenPage={setPage} onDismissNotice={close}/>
      : <QuestionPrompt card={entry.question} refresh={refresh} disabledByOwner={disabled} onDismissNotice={close} onSettled={()=>setFinished(previous=>new Set(previous).add(entry.key))}/>}
    </fieldset>;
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
