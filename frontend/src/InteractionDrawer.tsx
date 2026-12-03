import {useEffect,useId,useRef,useState} from 'react';
import {CaretDownIcon} from '@phosphor-icons/react/dist/csr/CaretDown';
import {CaretLeftIcon} from '@phosphor-icons/react/dist/csr/CaretLeft';
import {CaretRightIcon} from '@phosphor-icons/react/dist/csr/CaretRight';
import {ApprovalPrompt} from './ApprovalPrompt';
import {ApprovalPage} from './ApprovalPage';
import {QuestionPrompt} from './QuestionPrompt';
import type {Item} from './backend/contract';
import {useI18n} from './i18n';
import {pendingQuestionExpired,type Interaction} from './interaction-queue';
import {questionIdentity,questionStatusKey} from './question-presentation';

// The composer remains mounted. Keeping each live request mounted by its
// original ID preserves in-progress form entries while switching or collapsing.
export function InteractionDrawer({queue,refresh,unavailable=false,neutralChoices=false}:{
 queue:readonly Interaction[];refresh:()=>void;unavailable?:boolean;neutralChoices?:boolean;
}){
 const {t}=useI18n();
 const panel=useId();
 const trigger=useRef<HTMLButtonElement>(null);
 const [collapsed,setCollapsed]=useState(false);
 const [selected,setSelected]=useState('');
 const [page,setPage]=useState('');
 const [finished,setFinished]=useState<ReadonlySet<string>>(()=>new Set());
 const positions=useRef<readonly string[]>([]);
 const [,tick]=useState(0);
 const now=Date.now();
 const pending=new Map(queue.filter(entry=>!finished.has(entry.key)&&!(entry.question&&pendingQuestionExpired(entry.question,now))).map(entry=>[entry.key,entry]));
 const live:Interaction[]=[];
 for(const key of positions.current){
  const entry=pending.get(key);
  if(entry){live.push(entry);pending.delete(key);}
 }
 live.push(...pending.values());
 useEffect(()=>{positions.current=live.map(entry=>entry.key);},[live]);
 const deadline=Math.min(Infinity,...live.flatMap(entry=>entry.question&&!entry.question.state&&entry.question.expiresAt?[entry.question.expiresAt*1000]:[]));
 useEffect(()=>{
  if(!Number.isFinite(deadline))return;
  const timer=window.setTimeout(()=>tick(n=>n+1),Math.max(0,deadline-Date.now())+1);
  return ()=>window.clearTimeout(timer);
 },[deadline]);
 const lastCount=useRef(0);
 const index=Math.max(0,live.findIndex(entry=>entry.key===selected));
 const currentEntry=live[index];
 const current=currentEntry?.key??'';
 const disabledByOwner=(entry?:Interaction)=>unavailable||!!entry?.unavailable||entry?.approval?.available===false;
 const pageAvailable=!!page&&live.some(entry=>entry.approval?.id===page&&!disabledByOwner(entry));
 const open=!!current&&!collapsed;
 useEffect(()=>{if(current&&current!==selected)setSelected(current);},[current,selected]);
 useEffect(()=>{
  if(!live.length){
   setCollapsed(false);
   setSelected('');
  }else if(!lastCount.current){
   setCollapsed(false);
  }
  lastCount.current=live.length;
 },[live.length]);
 useEffect(()=>{
  if(!finished.size)return;
  const present=new Set(queue.map(entry=>entry.key));
  if([...finished].some(key=>!present.has(key)))setFinished(new Set([...finished].filter(key=>present.has(key))));
 },[queue,finished]);
 useEffect(()=>{
  if(page&&!pageAvailable)setPage('');
 },[page,pageAvailable]);
 if(!live.length)return null;
 const count=t('chat.interactionCount',{count:live.length});
 return <div className="approval-dock" data-interaction-drawer onKeyDown={event=>{
   if(event.key==='Escape'&&open&&!event.nativeEvent.isComposing){
    event.preventDefault();
    event.stopPropagation();
    setCollapsed(true);
    trigger.current?.focus({preventScroll:true});
   }
  }}>
  <span className="interaction-announcement" role="status">{count}</span>
  <section id={panel} className="approval-dock-panel" aria-label={t('chat.interactionEyebrow')} hidden={!open}>
   {live.length>1&&<div className="approval-dock-nav">
    <span>{t('chat.approvalQueue',{current:index+1,total:live.length})}</span>
    <div>
     <button type="button" aria-label={t('chat.interactionPrevious')} disabled={index===0} onClick={()=>setSelected(live[index-1].key)}><CaretLeftIcon size={15} aria-hidden="true"/></button>
     <button type="button" aria-label={t('chat.interactionNext')} disabled={index===live.length-1} onClick={()=>setSelected(live[index+1].key)}><CaretRightIcon size={15} aria-hidden="true"/></button>
    </div>
   </div>}
   {disabledByOwner(currentEntry)&&<p className="interaction-offline" role="status">{t('chat.interactionReconnect')} <button type="button" className="text-action" onClick={refresh}>{t('settings.machineRecheck')}</button></p>}
   {live.map(entry=>{
    const disabled=disabledByOwner(entry);
    return <fieldset className="interaction-form" key={entry.key} hidden={entry.key!==current} disabled={disabled}>
     {entry.approval
      ? <ApprovalPrompt value={entry.approval} refresh={refresh} disabled={disabled} neutralChoices={neutralChoices} onOpenPage={setPage}/>
      : <QuestionPrompt card={entry.question} refresh={refresh} disabledByOwner={disabled} onSettled={()=>setFinished(previous=>new Set(previous).add(entry.key))}/>}
    </fieldset>;
   })}
  </section>
  <button ref={trigger} type="button" className="approval-dock-trigger" aria-expanded={open} aria-controls={panel} onClick={()=>setCollapsed(open)}>
   <span>{count}</span><CaretDownIcon size={14} aria-hidden="true"/>
  </button>
  {pageAvailable&&<ApprovalPage key={page} id={page} onClose={()=>{setPage('');refresh();}}/>}
 </div>;
}

export function InteractionHistory({item}:{item:Pick<Item,'kind'|'status'|'text'|'questionCards'>}){
 const {t}=useI18n();
 if(item.questionCards?.length)return <div className="interaction-history">
  {item.questionCards.map(card=><p key={questionIdentity(card)}><span title={card.title}>{card.title}</span><small>{t(card.state?questionStatusKey(card.state):'chat.questionEyebrow')}</small></p>)}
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
