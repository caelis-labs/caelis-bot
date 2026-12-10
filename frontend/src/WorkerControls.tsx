import {type ReactNode,useCallback,useEffect,useRef,useState} from 'react';
import {ArrowClockwiseIcon} from '@phosphor-icons/react/dist/csr/ArrowClockwise';
import {ComposerSubmitButton} from './ComposerSubmitButton';
import {handleComposerKey} from './composer-keyboard';
import type {Receipt,WorkerTaskObservation} from './backend/contract';
import {backend} from './desktop';
import {useI18n} from './i18n';
import {interactionKind,interactionQueue} from './interaction-queue';
type Feedback='sending'|'checking'|'pending'|'accepted'|'rejected'|'unknown';
export type WorkerDraft={text:string;request?:string};

export function WorkerControls({id,title,value,unavailable,canEdit,refresh,initialDraft,saveDraft,requests}:{id:string;title:string;value?:WorkerTaskObservation;unavailable:boolean;canEdit:boolean;refresh:()=>void;requests?:ReactNode;initialDraft?:WorkerDraft;saveDraft?:(value:WorkerDraft,expected?:WorkerDraft)=>void}){
 const {t}=useI18n();
 const [draft,setDraft]=useState(()=>initialDraft??{text:''});
 const currentDraft=useRef(draft);
 const [feedback,setFeedback]=useState<Feedback>();
 const [rejection,setRejection]=useState<string>();
 const [requestID,setRequestID]=useState('');
 const [stop,setStop]=useState<{token:string;outcome:string}>();
 const busy=useRef(false);
 const composing=useRef(false),sendButton=useRef<HTMLButtonElement>(null);
 const token=value?.stopToken??'';
 const stopState=stop?.token===token?stop.outcome:undefined;
 const pending=feedback==='sending'||feedback==='checking';
 const canSendNewInput=value?.task.canPromptWhileActive&&!draft.request;
 const canContinue=canEdit&&!unavailable&&value?.canContinue&&!pending&&(canSendNewInput||feedback!=='unknown'&&feedback!=='pending');
 const outstanding=value?.pendingFollowup;
 const hasInteractions=interactionQueue(value?.approvals,value?.questions).some(entry=>interactionKind(entry)==='action');
 const updateDraft=(text:string)=>{
  const edit={text};
  currentDraft.current=edit;
  setDraft(edit);
  if(!composing.current)saveDraft?.(edit);
 };
 const applyOutcome=useCallback((request:string,outcome:string,pending=false,rejection?:string)=>{
  setRejection(rejection);
  if(outcome==='accepted'){
   const original=currentDraft.current;
   if(!composing.current&&original.request===request){
    const empty={text:''};
    currentDraft.current=empty;
    setDraft(empty);
    saveDraft?.(empty,original);
   }
   setFeedback('accepted');
  }else setFeedback(outcome==='rejected'||outcome==='conflicted'?'rejected':pending?'pending':'unknown');
 },[saveDraft]);
 const readback=value?.followupReceipt;
 useEffect(()=>{
  if(busy.current)return;
  const original=currentDraft.current.request||outstanding||requestID;
  if(!original)return;
  if(readback?.id===original){
   if(readback.outcome==='unknown'&&requestID===original&&(feedback==='accepted'||feedback==='rejected'))return;
   setRequestID(original);
   applyOutcome(original,readback.outcome,readback.pending,readback.rejection);
  }
 },[applyOutcome,feedback,outstanding,readback,requestID]);
 const send=async(check:boolean)=>{
  const edit=currentDraft.current;
  if(!canEdit||composing.current||busy.current||(!check&&(!canContinue||!edit.text.trim())))return;
  const request=check?requestID:crypto.randomUUID();
  if(!request)return;
  busy.current=true;
  if(!check){
   const original={text:edit.text,request};
   currentDraft.current=original;
   setDraft(original);
   saveDraft?.(original,edit);
  }
  setRequestID(request);
  setFeedback(check?'checking':'sending');
  try {
   const receipt=await (check?backend<Receipt>('WorkerTaskReceipt',id,request):backend<Receipt>('ContinueWorkerTask',id,request,edit.text.trim()));
   applyOutcome(request,receipt?.id===request?receipt.outcome:'unknown',receipt?.id===request&&receipt.pending,receipt?.id===request?receipt.rejection:undefined);
  }catch{
   if(check){applyOutcome(request,'unknown');return;}
   try{
    const receipt=await backend<Receipt>('WorkerTaskReceipt',id,request);
    applyOutcome(request,receipt?.id===request?receipt.outcome:'unknown',receipt?.id===request&&receipt.pending,receipt?.id===request?receipt.rejection:undefined);
   }catch{setFeedback('unknown');}
  }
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
 const refusal=rejection==='worker_auth_required'?'chat.workbenchInputSignIn':
   rejection==='owner_unavailable'?'chat.workbenchInputOwnerUnavailable':
   rejection==='worker_send_cancelled'?'chat.workbenchInputCancelled':'chat.workbenchInputRejected';
 const status=feedback==='sending'||feedback==='checking'||feedback==='pending'?'chat.statusSending':
   feedback==='rejected'?refusal:feedback==='unknown'?'chat.workbenchInputUnconfirmed':undefined;
 const action=canContinue&&draft.text.trim()?'send':token?'stop':'send';
 const recipient=t('chat.splitWorkerRecipient',{title});
 const canSend=!!canContinue&&!!draft.text.trim();
 const canStop=canEdit&&!!token&&!pending&&!unavailable&&(!stopState||stopState==='rejected');
 return <>
  {(value?.canContinue||token||status||stopState||hasInteractions||requests)&&<footer className="worker-controls">
   {(status||stopState)&&<div className="worker-action-feedback" role="status">
    {stopState?t(stopState==='sending'?'chat.statusInterrupting':stopState==='rejected'?'chat.replyRejected':stopState==='unknown'?'chat.decisionUnconfirmed':'chat.workbenchStopRequested'):status&&t(status)}
    {feedback==='unknown'&&<button type="button" className="worker-receipt-check" disabled={!canEdit} onClick={()=>void send(true)}><ArrowClockwiseIcon size={14} aria-hidden="true"/>{t('chat.workbenchCheckReceipt')}</button>}
   </div>}
   {(value?.canContinue||token||hasInteractions||requests)&&<div className="worker-input-row">
    {requests}
    {(value?.canContinue||token||hasInteractions)&&<div className="compose-area worker-compose" inert={!canEdit}>
     <div className="composer-scroll">
      <textarea className="composer-editor" rows={1} value={draft.text} aria-label={recipient} spellCheck={false} autoCorrect="off"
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
   </div>}
  </footer>}
 </>;
}
