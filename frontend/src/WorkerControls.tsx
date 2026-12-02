import {lazy,Suspense,useEffect,useRef,useState} from 'react';
import {ArrowClockwiseIcon} from '@phosphor-icons/react/dist/csr/ArrowClockwise';
import {ComposerSubmitButton} from './ComposerSubmitButton';
import {handleComposerKey} from './composer-keyboard';
import type {Receipt,WorkerTaskObservation} from './backend/contract';
import {backend} from './desktop';
import {useI18n} from './i18n';
import {QuestionPrompt} from './QuestionPrompt';

const Prompt=lazy(()=>import('./Panel').then(module=>({default:module.Prompt})));
const ApprovalPage=lazy(()=>import('./ApprovalPage').then(module=>({default:module.ApprovalPage})));
type Feedback='sending'|'checking'|'accepted'|'rejected'|'unknown';

export function WorkerControls({id,title,value,unavailable,canEdit,refresh,initialDraft='',saveDraft}:{id:string;title:string;value?:WorkerTaskObservation;unavailable:boolean;canEdit:boolean;refresh:()=>void;initialDraft?:string;saveDraft?:(value:string,expected?:string)=>void}){
 const {t}=useI18n();
 const [draft,setDraft]=useState(initialDraft);
 const [feedback,setFeedback]=useState<Feedback>();
 const [requestID,setRequestID]=useState('');
 const [stop,setStop]=useState<{token:string;outcome:string}>();
 const [page,setPage]=useState('');
 const busy=useRef(false);
 const submitted=useRef<{request:string;text:string}>(undefined);
 const composing=useRef(false),sendButton=useRef<HTMLButtonElement>(null);
 const token=value?.stopToken??'';
 const stopState=stop?.token===token?stop.outcome:undefined;
 const pending=feedback==='sending'||feedback==='checking';
 const canContinue=canEdit&&!unavailable&&value?.canContinue&&feedback!=='unknown'&&!pending;
 const outstanding=value?.pendingFollowup;
 useEffect(()=>{
  if(!outstanding||busy.current||requestID===outstanding)return;
  setRequestID(outstanding);
  setFeedback('unknown');
 },[outstanding,requestID]);
 const approvals=value?.approvals??[];
 const questions=value?.questions??[];
 const needsDecision=approvals.some(approval=>approval.status==='pending')||questions.some(question=>!question.state||question.state==='dispatching'||question.state==='unknown');
 const updateDraft=(text:string)=>{setDraft(text);if(!composing.current)saveDraft?.(text);};
 const send=async(check:boolean)=>{
  if(!canEdit||composing.current||busy.current||(!check&&(!canContinue||needsDecision||!draft.trim())))return;
  const request=check?requestID:crypto.randomUUID();
  if(!request)return;
  busy.current=true;
  if(!check)submitted.current={request,text:draft};
  setRequestID(request);
  setFeedback(check?'checking':'sending');
  try {
   const receipt=await (check?backend<Receipt>('WorkerTaskReceipt',id,request):backend<Receipt>('ContinueWorkerTask',id,request,draft.trim()));
   const outcome=receipt?.id===request?receipt.outcome:'unknown';
   if(outcome==='accepted'){
    const original=submitted.current;
    if(original?.request===request){
     setDraft(value=>value===original.text?'':value);
     saveDraft?.('',original.text);
     submitted.current=undefined;
    }
    setFeedback('accepted');
   }
   else setFeedback(outcome==='rejected'||outcome==='conflicted'?'rejected':'unknown');
  }catch{setFeedback('unknown');}
  finally{busy.current=false;refresh();}
 };
 const interrupt=async()=>{
  if(!canEdit||busy.current||!token||unavailable||stopState&&stopState!=='rejected')return;
  busy.current=true;
  setStop({token,outcome:'sending'});
  try{setStop({token,outcome:await backend<string>('StopWorkerTask',id,token)});}
  catch{setStop({token,outcome:'unknown'});}
  finally{busy.current=false;refresh();}
 };
 const status=feedback==='sending'||feedback==='checking'?'chat.statusSending':
   feedback==='accepted'?'chat.workbenchSent':feedback==='rejected'?'chat.replyRejected':
   feedback==='unknown'?'chat.decisionUnconfirmed':undefined;
 const action=canContinue&&draft.trim()?'send':token?'stop':'send';
 const recipient=t('chat.splitWorkerRecipient',{title});
 const canSend=!!canContinue&&!needsDecision&&!!draft.trim();
 const canStop=canEdit&&!!token&&!pending&&!unavailable&&(!stopState||stopState==='rejected');
 return <>
  {(!!approvals.length||!!questions.length)&&<fieldset className="worker-interactions" disabled={unavailable} aria-label={t('chat.statusAttention')}>
   {approvals.map(approval=><Suspense key={approval.id} fallback={<p role="status">{t('common.loading')}</p>}><Prompt value={approval} refresh={refresh} onOpenPage={setPage} neutralChoices/></Suspense>)}
   {questions.map(card=><QuestionPrompt key={card.shortId+card.binding} card={card} refresh={refresh} onAnswered={refresh}/>)}
  </fieldset>}
  {page&&<Suspense fallback={null}><ApprovalPage id={page} onClose={()=>{setPage('');refresh();}}/></Suspense>}
  {(value?.canContinue||token||feedback||stopState)&&<footer className="worker-controls">
   {(status||stopState)&&<div className="worker-action-feedback" role="status">
    {stopState?t(stopState==='sending'?'chat.statusInterrupting':stopState==='rejected'?'chat.replyRejected':stopState==='unknown'?'chat.decisionUnconfirmed':'chat.workbenchStopRequested'):status&&t(status)}
    {feedback==='unknown'&&<button type="button" className="worker-receipt-check" disabled={!canEdit} onClick={()=>void send(true)}><ArrowClockwiseIcon size={14} aria-hidden="true"/>{t('chat.workbenchCheckReceipt')}</button>}
   </div>}
   {(value?.canContinue||token)&&<div className="compose-area worker-compose" inert={!canEdit}>
    <div className="composer-scroll">
     <textarea className="composer-editor" rows={1} value={draft} aria-label={recipient} placeholder={recipient} spellCheck={false} autoCorrect="off"
      onChange={event=>updateDraft(event.target.value)} readOnly={pending} maxLength={16000}
      onCompositionStart={()=>{composing.current=true;}}
      onCompositionEnd={event=>{composing.current=false;updateDraft(event.currentTarget.value);}}
      onKeyDown={event=>{if(!composing.current)handleComposerKey(event.nativeEvent,sendButton.current,action);}}/>
    </div>
    <div className="capsule composer-actions">
     <ComposerSubmitButton buttonRef={sendButton} enabled={action==='stop'?canStop:canSend} action={action} busy={pending}
      label={t(action==='stop'?'chat.workbenchStop':'chat.workbenchContinue')} onPress={()=>void (action==='stop'?interrupt():send(false))}/>
    </div>
   </div>}
  </footer>}
 </>;
}
