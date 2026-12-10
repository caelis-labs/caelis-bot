import {useEffect,useId,useLayoutEffect,useRef,useState} from 'react';
import {CaretDownIcon} from '@phosphor-icons/react/dist/csr/CaretDown';
import {CaretUpIcon} from '@phosphor-icons/react/dist/csr/CaretUp';
import {CaretLeftIcon} from '@phosphor-icons/react/dist/csr/CaretLeft';
import {CaretRightIcon} from '@phosphor-icons/react/dist/csr/CaretRight';
import {ApprovalPrompt} from './ApprovalPrompt';
import {ApprovalPage} from './ApprovalPage';
import {QuestionPrompt,QuestionResult} from './QuestionPrompt';
import type {Item} from './backend/contract';
import {useI18n} from './i18n';
import {dismissibleInteractionReceipt,interactionKind,questionExpiredInQueue,questionQueueDeadline,type Interaction} from './interaction-queue';
import {questionAnswered,questionIdentity,questionStatusKey} from './question-presentation';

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
 const activeRow=useRef<HTMLFieldSetElement>(null),focusOnOpen=useRef(false);
 const focusAfterDismiss=useRef(false),focusedInPanel=useRef(false),openingEditor=useRef<HTMLElement|null>(null);
 const [expanded,setExpanded]=useState(false);
 const [selected,setSelected]=useState('');
 const [page,setPage]=useState('');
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

 const previousIndex=positions.current.indexOf(selected);
 const selectedIndex=live.findIndex(entry=>entry.key===selected);
 const index=selectedIndex>=0?selectedIndex:Math.max(0,Math.min(previousIndex,live.length-1));
 const current=live[index]?.key;
 const ownerOffline=(entry:Interaction)=>unavailable||!!entry.unavailable||entry.approval?.available===false;
 const pageAvailable=!!page&&!readOnly&&live.some(entry=>entry.approval?.id===page&&!entry.readOnly&&!ownerOffline(entry));
 const open=enabled&&expanded;
 useEffect(()=>{if(current&&current!==selected)setSelected(current);},[current,selected]);
 // Collapsing or switching between rows preserves in-progress input.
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
 },[open]);
 useLayoutEffect(()=>{
  if(!open)return;
  if(surface.current)surface.current.scrollTop=0;
  if(focusOnOpen.current){focusOnOpen.current=false;surface.current?.focus({preventScroll:true});}
  if(focusAfterDismiss.current||focusedInPanel.current&&
    (!document.activeElement||document.activeElement===document.body)){
   focusAfterDismiss.current=false;
   const row=activeRow.current;
   (current?(row&&!row.disabled?row:surface.current):openingEditor.current)?.focus({preventScroll:true});
   if(!current)focusedInPanel.current=false;
  }
 },[open,current]);
 useEffect(()=>{
  if(!open)return;
  const keydown=(event:KeyboardEvent)=>{
   if(event.isComposing||event.defaultPrevented||document.querySelector('dialog[open], .attachment-menu, .message-menu'))return;
   if(event.key==='Tab'&&!event.shiftKey&&
    (document.activeElement===trigger.current||document.activeElement===openingEditor.current||document.activeElement===surface.current)){
    const first=[...(surface.current?.querySelectorAll<HTMLElement>('button:not(:disabled), input:not(:disabled), summary')??[])]
     .find(control=>control.getClientRects().length);
    event.preventDefault();
    (first??surface.current)?.focus();
   }
   if(event.key!=='Escape')return;
   event.preventDefault();
   event.stopPropagation();
   collapse();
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
 const collapse=()=>{
  setExpanded(false);
  if(surface.current?.contains(document.activeElement)) requestAnimationFrame(()=>{
   const target=trigger.current?.getClientRects().length?trigger.current:openingEditor.current;
   target?.focus({preventScroll:true});
  });
  focusedInPanel.current=false;
 };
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
 return <>
  <span className="interaction-announcement" role="status">{counts}</span>
  {live.length>0&&<div className="interaction-entry" data-interaction-drawer data-count={live.length}>
  <button ref={trigger} type="button" className="interaction-trigger" hidden={open} aria-label={counts?label+' · '+counts:label}
   title={label} aria-expanded={open} aria-controls={panel}
   onMouseDown={event=>{if(document.activeElement?.matches('.composer-editor'))event.preventDefault();}}
   onClick={event=>{
    focusOnOpen.current=event.detail===0&&document.activeElement===trigger.current;
    openingEditor.current=trigger.current?.closest('footer')?.querySelector<HTMLElement>('.composer-editor')??null;
    window.dispatchEvent(new CustomEvent(panelOpened,{detail:panel}));
    setExpanded(true);
   }}>
   <span>{label}</span>
   <small>{counts}</small>
   <CaretUpIcon size={15} aria-hidden="true"/>
  </button>
  <section ref={surface} id={panel} className="approval-dock-panel" aria-label={label} tabIndex={-1} hidden={!open}
   onFocusCapture={()=>{focusedInPanel.current=true;}}
   onBlurCapture={event=>{if(event.relatedTarget&&!event.currentTarget.contains(event.relatedTarget))focusedInPanel.current=false;}}>
   <div className="interaction-navigation" onKeyDown={event=>{
     if(event.key!=='ArrowLeft'&&event.key!=='ArrowRight')return;
     const entry=live[index+(event.key==='ArrowLeft'?-1:1)];
     if(entry){event.preventDefault();setSelected(entry.key);}
    }}>
     {live.length>1&&<>
     <button type="button" aria-label={t('chat.interactionPrevious')} disabled={index===0} onClick={()=>setSelected(live[index-1].key)}><CaretLeftIcon size={15} aria-hidden="true"/></button>
     <span aria-label={t('chat.interactionPosition',{current:index+1,total:live.length})}>{index+1}/{live.length}</span>
     <button type="button" aria-label={t('chat.interactionNext')} disabled={index===live.length-1} onClick={()=>setSelected(live[index+1].key)}><CaretRightIcon size={15} aria-hidden="true"/></button>
     </>}
     <button type="button" className="interaction-collapse" aria-label={t('chat.interactionCollapse')} title={t('chat.interactionCollapse')} onClick={collapse}><CaretDownIcon size={15} aria-hidden="true"/></button>
   </div>
   {live.map(entry=>{
    const kind=interactionKind(entry);
    const dismissible=dismissibleInteractionReceipt(entry);
    const offline=!dismissible&&ownerOffline(entry);
    const disabled=!dismissible&&(offline||readOnly||entry.readOnly);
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
     <fieldset className="interaction-form" hidden={entry.key!==current} ref={entry.key===current?activeRow:undefined} tabIndex={-1} disabled={disabled&&!!entry.approval}>
     {entry.approval
      ? <ApprovalPrompt inDrawer value={entry.approval} refresh={refresh} disabled={disabled} onOpenPage={setPage} onDismissNotice={close}/>
      : <QuestionPrompt card={entry.question} refresh={refresh} disabledByOwner={disabled} readOnly={readOnly||entry.readOnly} onDismissNotice={close} onSettled={()=>setFinished(previous=>new Set(previous).add(entry.key))}/>}
     </fieldset>
    </div>;
   })}
  </section>
  {pageAvailable&&<ApprovalPage key={page} id={page} onClose={()=>{setPage('');refresh();}}/>}
  </div>}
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
