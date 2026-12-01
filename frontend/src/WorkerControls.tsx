import {lazy,Suspense,useEffect,useRef,useState} from 'react';
import {PaperPlaneTiltIcon} from '@phosphor-icons/react/dist/csr/PaperPlaneTilt';
import {ArrowClockwiseIcon} from '@phosphor-icons/react/dist/csr/ArrowClockwise';
import {StopIcon} from '@phosphor-icons/react/dist/csr/Stop';
import type {Receipt,WorkerTaskObservation} from './backend/contract';
import {backend} from './desktop';
import {useI18n} from './i18n';
import {QuestionPrompt} from './QuestionPrompt';

const Prompt=lazy(()=>import('./Panel').then(module=>({default:module.Prompt})));
const ApprovalPage=lazy(()=>import('./ApprovalPage').then(module=>({default:module.ApprovalPage})));
type Feedback='sending'|'checking'|'accepted'|'rejected'|'unknown';

export function WorkerControls({id,value,unavailable,refresh}:{id:string;value?:WorkerTaskObservation;unavailable:boolean;refresh:()=>void}){
 const {t}=useI18n();
 const [draft,setDraft]=useState('');
 const [feedback,setFeedback]=useState<Feedback>();
 const [requestID,setRequestID]=useState('');
 const [stop,setStop]=useState<{token:string;outcome:string}>();
 const [page,setPage]=useState('');
 const busy=useRef(false);
 const token=value?.stopToken??'';
 const stopState=stop?.token===token?stop.outcome:undefined;
 const pending=feedback==='sending'||feedback==='checking';
 const canContinue=!unavailable&&value?.canContinue&&feedback!=='unknown'&&!pending;
 const outstanding=value?.pendingFollowup;
 useEffect(()=>{
  if(!outstanding||busy.current||requestID===outstanding)return;
  setRequestID(outstanding);
  setFeedback('unknown');
 },[outstanding,requestID]);
 const approvals=value?.approvals??[];
 const questions=value?.questions??[];
 const needsDecision=approvals.some(approval=>approval.status==='pending')||questions.some(question=>!question.state||question.state==='dispatching'||question.state==='unknown');
 useEffect(()=>{
  const open=(event:Event)=>{
   const target=(event as CustomEvent<string>).detail;
   if(approvals.some(approval=>approval.id===target&&approval.status==='pending'))setPage(target);
  };
  window.addEventListener('approval-page-open',open);
  return()=>window.removeEventListener('approval-page-open',open);
 },[approvals]);
 const send=async(check:boolean)=>{
  if(busy.current||(!check&&(!canContinue||needsDecision||!draft.trim())))return;
  const request=check?requestID:crypto.randomUUID();
  if(!request)return;
  busy.current=true;
  setRequestID(request);
  setFeedback(check?'checking':'sending');
  try {
   const receipt=await (check?backend<Receipt>('WorkerTaskReceipt',id,request):backend<Receipt>('ContinueWorkerTask',id,request,draft.trim()));
   const outcome=receipt?.id===request?receipt.outcome:'unknown';
   if(outcome==='accepted'){setDraft('');setFeedback('accepted');}
   else setFeedback(outcome==='rejected'||outcome==='conflicted'?'rejected':'unknown');
  }catch{setFeedback('unknown');}
  finally{busy.current=false;refresh();}
 };
 const interrupt=async()=>{
  if(busy.current||!token||unavailable||stopState&&stopState!=='rejected')return;
  busy.current=true;
  setStop({token,outcome:'sending'});
  try{setStop({token,outcome:await backend<string>('StopWorkerTask',id,token)});}
  catch{setStop({token,outcome:'unknown'});}
  finally{busy.current=false;refresh();}
 };
 const status=feedback==='sending'||feedback==='checking'?'chat.statusSending':
   feedback==='accepted'?'chat.workbenchSent':feedback==='rejected'?'chat.replyRejected':
   feedback==='unknown'?'chat.decisionUnconfirmed':undefined;
 return <>
  {(!!approvals.length||!!questions.length)&&<fieldset className="worker-interactions" disabled={unavailable} aria-label={t('chat.statusAttention')}>
   {approvals.map(approval=><Suspense key={approval.id} fallback={<p role="status">{t('common.loading')}</p>}><Prompt value={approval} refresh={refresh}/></Suspense>)}
   {questions.map(card=><QuestionPrompt key={card.shortId+card.binding} card={card} refresh={refresh} onAnswered={refresh}/>)}
  </fieldset>}
  {page&&<Suspense fallback={null}><ApprovalPage id={page} onClose={()=>{setPage('');refresh();}}/></Suspense>}
  {(value?.canContinue||token||feedback||stopState)&&<footer className="worker-controls">
   {(status||stopState)&&<div className="worker-action-feedback" role="status">
    {stopState?t(stopState==='sending'?'chat.statusInterrupting':stopState==='rejected'?'chat.replyRejected':stopState==='unknown'?'chat.decisionUnconfirmed':'chat.workbenchStopRequested'):status&&t(status)}
    {feedback==='unknown'&&<button type="button" className="worker-receipt-check" onClick={()=>void send(true)}><ArrowClockwiseIcon size={14} aria-hidden="true"/>{t('chat.workbenchCheckReceipt')}</button>}
   </div>}
   <form onSubmit={event=>{event.preventDefault();void send(false);}}>
    <textarea rows={1} value={draft} onChange={event=>setDraft(event.target.value)} aria-label={t('chat.workbenchFollowup')} placeholder={t(needsDecision?'chat.workbenchResolveFirst':token?'chat.workbenchWaitForRun':'chat.workbenchFollowup')} readOnly={needsDecision||!canContinue} maxLength={16000}
     onKeyDown={event=>{if(event.key==='Enter'&&(event.metaKey||event.ctrlKey)&&!event.nativeEvent.isComposing&&event.nativeEvent.keyCode!==229){event.preventDefault();void send(false);}}}/>
    {token?<button className="worker-control-button" data-action="stop" type="button" disabled={pending||unavailable||!!stopState&&stopState!=='rejected'} onClick={()=>void interrupt()}><StopIcon size={15} weight="fill" aria-hidden="true"/>{t('chat.workbenchStop')}</button>:
      <button className="worker-control-button primary" type="submit" disabled={!canContinue||needsDecision||!draft.trim()}><PaperPlaneTiltIcon size={15} aria-hidden="true"/>{t('chat.workbenchContinue')}</button>}
   </form>
  </footer>}
 </>;
}
