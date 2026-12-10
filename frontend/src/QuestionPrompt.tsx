import {useId,useRef,useState,useEffect} from 'react';
import type {QuestionCard} from './backend/contract';
import {SetupButton} from './SetupLoading';
import {backend} from './desktop';
import {isWebSurface} from './transport';
import {useI18n} from './i18n';
import {webOperationNotSent,type WebAnswerReceipt} from './web-operations';
import {questionExpiredInQueue} from './interaction-queue';
import {questionAnswered,questionStatusKey,questionCopy,optionWords,displayUnits} from './question-presentation';

export function QuestionPrompt({card,refresh,onSettled,onDismissNotice,disabledByOwner=false,readOnly=false}:{card:QuestionCard;refresh:()=>void;onSettled:()=>void;onDismissNotice?:()=>void;disabledByOwner?:boolean;readOnly?:boolean}) {
 const {t,locale}=useI18n();
 const id=useId();
 const [value,setValue]=useState(''),[busy,setBusy]=useState(false),[error,setError]=useState('');
 const [settled,setSettled]=useState<{requestID:string;scope?:string;state:string}>();
 const web=isWebSurface();
 const [checking,setChecking]=useState(web&&!!card.answerScope),[receiptCheck,setReceiptCheck]=useState(0);
 const inFlight=useRef(false);
 const scope=card.answerScope,dismissDisabled=busy||checking||readOnly,disabled=dismissDisabled||disabledByOwner;
 const settledHere=settled&&settled.scope===scope&&card.rejectedReplyId!==settled.requestID;
 const state=card.state||(settledHere?settled.state:''),done=!!state;
 const unresolvedID=settledHere&&settled.state==='unknown'&&settled.requestID.startsWith(scope+'.')?settled.requestID:undefined;
 useEffect(()=>{if(settled&&!settledHere)setSettled(undefined);},[settled,settledHere]);
 useEffect(()=>{
  if(!web||!scope){setChecking(false);return;}
  if(busy)return;
  let current=true;
  void backend<WebAnswerReceipt|undefined>('QuestionAnswerReceipt',card.shortId,card.binding,scope,unresolvedID).then(receipt=>{
   if(!current||!receipt||inFlight.current)return;
   if(receipt.outcome==='accepted'){
    setSettled({requestID:receipt.requestID,scope,state:'answered'});
   }else{
    setSettled(previous=>previous?.requestID===receipt.requestID?undefined:previous);
    setError(t('chat.replyRejected'));
   }
  }).catch(()=>{/* The original answer remains unresolved. */}).finally(()=>{if(current)setChecking(false);});
  return ()=>{current=false;};
 },[web,scope,busy,card,unresolvedID,receiptCheck,t]);
 const copy=questionCopy(card.title,card.context);
 const act=async(kind:'answer'|'dismiss',answer='')=>{
  if(inFlight.current||done||questionExpiredInQueue(card)||(kind==='answer'?(disabled||!scope||!answer.trim()):dismissDisabled))return;
  inFlight.current=true;setBusy(true);setError('');setSettled(undefined);
  const nonce=crypto.randomUUID();
  let requestID=kind==='answer'?`${scope}.${nonce}`:nonce;
  const answerArgs:unknown[]=[card.shortId,card.binding,answer,requestID];
  if(web)answerArgs.push((id:string)=>{requestID=id;});
  try {
   const feedback=kind==='answer'
    ?await backend<string>('AnswerQuestion',...answerArgs)
    :await backend<string>('DismissQuestion',card.shortId,card.binding,requestID);
   if(kind==='answer'&&(feedback==='回答已提交，等待后续回复。'||feedback==='回答已提交，不会重复发送。')){setSettled({requestID,scope,state:'answered'});onSettled();}
   else if(kind==='dismiss'&&feedback==='问题已关闭，未提供答案。'){setSettled({requestID,scope,state:'dismissed'});onSettled();}
   // A different answer is fenced by the ledger. Refresh its card without
   // storing this click as the owner of the unknown answer.
   else if(kind==='answer'&&feedback==='回答投递结果待核对，不会重复发送。')setError(t('chat.replyRejected'));
   else if(feedback.includes('待核对')||feedback.includes('不会自动重发')||feedback.includes('投递后'))setSettled({requestID,scope,state:'unknown'});
   else setError(t('chat.replyRejected'));
  } catch(error){
   if(webOperationNotSent(error))setError(t('chat.replyRejected'));
   else setSettled({requestID,scope,state:'unknown'});
  }
  finally {inFlight.current=false;setBusy(false);refresh();}
 };
 useEffect(()=>{if(!card.state&&questionAnswered(state))onSettled();},[card.state,state,onSettled]);
 if(questionAnswered(state))return null;
 if(done)return <QuestionResult card={card} state={state} checking={checking} onDismissNotice={onDismissNotice} onCheck={()=>{
  if(web){setChecking(true);setReceiptCheck(n=>n+1);}
  refresh();
 }}/>;
 return <section data-question-pending className="question-prompt" aria-labelledby={id+'-title'} aria-busy={disabled} onKeyDown={event=>{
  // macOS WebKit may skip buttons in native Tab navigation. Keep the card's
  // visible controls in order, without trapping focus at either boundary.
  if(event.key!=='Tab')return;
  const controls=Array.from(event.currentTarget.querySelectorAll<HTMLElement>('button:not(:disabled),input:not(:disabled)'));
  const index=controls.indexOf(document.activeElement as HTMLElement),next=index+(event.shiftKey?-1:1);
  if(index>=0&&next>=0&&next<controls.length){event.preventDefault();controls[next].focus();}
 }}>
  <div className="question-topline"><div className="question-context"><span className="question-source" title={card.taskTitle}>{card.taskTitle||t(card.workerSource?'chat.interactionWorkerSource':'chat.questionConversation')}</span>{!!card.expiresAt&&<><span aria-hidden="true"> · </span><time dateTime={new Date(card.expiresAt*1000).toISOString()}>{t('chat.questionUntil',{time:new Intl.DateTimeFormat(locale,{month:'numeric',day:'numeric',hour:'2-digit',minute:'2-digit'}).format(card.expiresAt*1000)})}</time></>}</div><button type="button" className="question-dismiss" disabled={dismissDisabled} aria-label={t('chat.questionDismissLabel')} onClick={()=>void act('dismiss')}>{t('chat.questionDismiss')}</button></div>
  <h3 id={id+'-title'} className={"question-prompt-title"+(displayUnits(copy.title)>80?" question-long-title":"")}>{copy.title}</h3>
  {copy.context&&<p className="question-background">{copy.context}</p>}
  {!!card.options?.length&&<div className="question-prompt-options" aria-label={card.title} onKeyDown={event=>{
   if(!['ArrowDown','ArrowUp','ArrowRight','ArrowLeft','Home','End'].includes(event.key))return;
   const buttons=Array.from(event.currentTarget.querySelectorAll<HTMLButtonElement>('button:not(:disabled)'));
   const current=buttons.indexOf(document.activeElement as HTMLButtonElement);if(current<0||!buttons.length)return;
   event.preventDefault();buttons[event.key==='Home'?0:event.key==='End'?buttons.length-1:(current+(['ArrowDown','ArrowRight'].includes(event.key)?1:-1)+buttons.length)%buttons.length]?.focus();
  }}>{card.options.map((option,index)=><button type="button" key={index} aria-label={option} disabled={disabled||!scope} className={displayUnits(option)>28?"question-long-option":undefined} onClick={()=>void act('answer',String(index+1))}>{optionWords(option,locale).map((word,n)=><span key={n}>{word}</span>)}</button>)}</div>}
  <form className="question-prompt-entry" onSubmit={e=>{e.preventDefault();void act('answer',value);}}>
   <input id={id+'-answer'} value={value} disabled={disabled||!scope} aria-label={t('chat.questionYourAnswer')} placeholder={t('chat.questionPlaceholder')} onChange={e=>setValue(e.target.value)} onKeyDown={e=>{if(e.key==='Enter'&&(e.nativeEvent.isComposing||e.nativeEvent.keyCode===229))e.preventDefault();}}/>
   <SetupButton type="submit" busy={busy} disabled={disabled||!scope||!value.trim()}>{t('chat.questionSend')}</SetupButton>
  </form>
  {busy&&<p className="question-feedback" role="status">{t('chat.decisionSubmitting')}</p>}
  {error&&<p className="question-feedback error" role="alert">{error}</p>}
 </section>;
}


export function QuestionResult({card,state,checking=false,onCheck,onDismissNotice}:{
 card:QuestionCard;state:string;checking?:boolean;onCheck?:()=>void;onDismissNotice?:()=>void;
}){
 const {t}=useI18n();
 const [reading,setReading]=useState(false),[outcome,setOutcome]=useState<string>();
 const check=async()=>{
  setReading(true);
  try{setOutcome(await backend<string>('ReadQuestionReceipt',card.shortId,card.binding,card.receiptKey??''));}
  catch{setOutcome('');}
  finally{setReading(false);onCheck?.();}
 };
 const status=reading?t('common.loading'):
  outcome===''?t('chat.questionReceiptUnavailable'):
  outcome==='unknown'?t('chat.questionReceiptStillUnknown'):
  outcome==='rejected'?t('chat.replyRejected'):
  t(questionStatusKey(outcome||state));
 return <div className="question-result">
  <div className="question-result-copy">
   <span className="question-source">{card.taskTitle||t(card.workerSource?'chat.interactionWorkerSource':'chat.questionConversation')}</span>
   <strong>{card.title||t('chat.questionHistory')} {state==='unknown'&&<span className="question-receipt-id">{card.shortId}</span>}</strong>
   {!questionAnswered(outcome)&&<small role="status">{state==='unknown'&&questionExpiredInQueue(card)&&<>{t('chat.questionExpired')} · </>}{status}</small>}
  </div>
  {state==='unknown'&&<div className="interaction-result-actions">
   <button type="button" className="worker-receipt-check" disabled={reading||checking} onClick={()=>void check()}>{t('chat.questionCheckReceipt')}</button>
   {onDismissNotice&&<button type="button" className="text-action" onClick={onDismissNotice}>{t('chat.interactionCloseNotice')}</button>}
  </div>}
 </div>;
}
