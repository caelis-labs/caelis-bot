import {createContext,useContext,type ReactNode,useCallback,useEffect,useLayoutEffect,useRef,useState} from 'react';
import {ArrowClockwiseIcon} from '@phosphor-icons/react/dist/csr/ArrowClockwise';
import {ComposerSubmitButton} from './ComposerSubmitButton';
import {handleComposerKey} from './composer-keyboard';
import type {Receipt,WorkerTaskObservation} from './backend/contract';
import {backend} from './desktop';
import {useI18n} from './i18n';
import {interactionKind,interactionQueue} from './interaction-queue';

// A check describes the lookup separately from the original delivery.
async function readDelivery(id:string,request:string):Promise<Receipt>{
 const unknown={id:request,outcome:'unknown',message:''};
 try{
  const result=await backend<Receipt>('WorkerTaskReceipt',id,request);
  if(result?.id===request&&['accepted','rejected','conflicted','unknown'].includes(result.outcome))return result;
  return {...unknown,checkIssue:'unavailable'};
 }catch{return {...unknown,checkIssue:'failed'};}
}
// Local reads can resolve before the browser paints. Keep progress visible
// even when successive checks produce the same result.
async function checkDelivery(id:string,request:string){
 const [result]=await Promise.all([readDelivery(id,request),new Promise(resolve=>setTimeout(resolve,350))]);
 return result;
}

function deliveryResult(receipt:Receipt){
 if(receipt.outcome==='accepted')return 'chat.workbenchDeliveryConfirmed';
 if(receipt.outcome==='rejected'||receipt.outcome==='conflicted')return 'chat.workbenchInputRejected';
 if(receipt.checkIssue==='failed')return 'chat.workbenchCheckFailed';
 if(receipt.checkIssue==='unavailable')return 'chat.workbenchCheckUnavailable';
 return receipt.pending?'chat.workbenchDeliveryPending':'chat.workbenchStillUnconfirmed';
}

type Feedback='sending'|'checking'|'pending'|'accepted'|'rejected'|'unknown';
type ControlState={
 draft:{text:string;request?:string};
 feedback?:Feedback;
 checked?:Receipt;
 rejection?:string;
 requestID:string;
 stop?:{token:string;outcome:string};
};
const emptyControls:ControlState={draft:{text:''},requestID:''};

export const WorkerDelivery=createContext<{
 id:string;canEdit:boolean;refresh:()=>void;outstanding?:string;receipt?:Receipt|null;
}|null>(null);

// The composer owns the receipt for its own draft. A message sent by the
// resident has no local draft, including when the user reopens the task.
export function WorkerInputDelivery({request,delivered}:{request:string;delivered:boolean}){
 const {t}=useI18n();
 const {id,receipt,outstanding,refresh,canEdit}=useContext(WorkerDelivery)!;
 const [checking,setChecking]=useState(false);
 const [checked,setChecked]=useState<Receipt>();
 const proof=receipt?.id===request&&receipt.outcome!=='unknown'?receipt:checked;
 const accepted=proof?.outcome==='accepted';
 const rejected=proof?.outcome==='rejected'||proof?.outcome==='conflicted';
 if(delivered&&!accepted||accepted&&!checked&&!checking)return null;
 const check=async()=>{
  setChecking(true);
  setChecked(await checkDelivery(id,request));
  setChecking(false);
  refresh();
 };
 const key=accepted?'chat.workbenchDeliveryConfirmed':rejected?'chat.workbenchInputRejected':
  checking?'chat.workbenchCheckingReceipt':checked?deliveryResult(checked):'chat.workbenchInputUnconfirmed';
 return <p className="worker-input-status" data-state={accepted?'accepted':rejected?'rejected':'unknown'} role="status">
  {t(key)}{' '}
  {!accepted&&!rejected&&outstanding!==request&&<button type="button" className="worker-receipt-check" disabled={!canEdit||checking} onClick={check}>
   <ArrowClockwiseIcon size={14} aria-hidden="true"/>{t('chat.workbenchCheckReceipt')}
  </button>}
 </p>;
}

export function WorkerControls({id,title,value,unavailable,canEdit,refresh,requests}:{id:string;title:string;value?:WorkerTaskObservation;unavailable:boolean;canEdit:boolean;refresh:()=>void;requests?:ReactNode}){
 const {t}=useI18n();
 // A response keeps the controls of the task that issued it, even if that
 // task's view has closed or the user has since returned to it.
 const [controls,setControls]=useState(()=>new Map<string,ControlState>());
 const {draft,feedback,checked,rejection,requestID,stop}=controls.get(id)??emptyControls;
 const update=useCallback((change:(old:ControlState)=>ControlState)=>{
  setControls(states=>{
   const old=states.get(id)??emptyControls,next=change(old);
   return old===next?states:new Map(states).set(id,next);
  });
 },[id]);
 const busy=useRef(new Set<string>());
 const composing=useRef<string>(undefined),sendButton=useRef<HTMLButtonElement>(null);
 useLayoutEffect(()=>()=>{if(composing.current===id)composing.current=undefined;},[id]);
 const token=value?.stopToken??'';
 const stopState=stop?.token===token?stop.outcome:undefined;
 const pending=feedback==='sending'||feedback==='checking';
 const canSendNewInput=value?.task.canPromptWhileActive&&!draft.request;
 const canContinue=canEdit&&!unavailable&&value?.canContinue&&!pending&&(!stopState||stopState==='rejected')&&(canSendNewInput||feedback!=='unknown'&&feedback!=='pending');
 const outstanding=value?.pendingFollowup;
 const hasInteractions=interactionQueue(value?.approvals,value?.questions).some(entry=>interactionKind(entry)==='action');
 const updateDraft=(text:string)=>update(old=>({...old,draft:{text},checked:old.feedback==='accepted'?undefined:old.checked}));
 const applyOutcome=useCallback((request:string,outcome:string,pending=false,rejection?:string,checked?:Receipt)=>{
  const feedback=outcome==='accepted'?'accepted':outcome==='rejected'||outcome==='conflicted'?'rejected':pending?'pending':'unknown';
  const composingHere=composing.current===id;
  update(old=>{
   const draft=outcome==='accepted'&&!composingHere&&old.draft.request===request?{text:''}:old.draft;
   if(!checked&&draft===old.draft&&feedback===old.feedback&&rejection===old.rejection&&request===old.requestID)return old;
   return {...old,draft,feedback,checked,rejection,requestID:request};
  });
 },[id,update]);
 const readback=value?.followupReceipt;
 useEffect(()=>{
  if(busy.current.has(id))return;
  const original=draft.request||outstanding||requestID;
  if(!original||readback?.id!==original)return;
  if(readback.outcome==='unknown'&&requestID===original&&(feedback==='accepted'||feedback==='rejected'))return;
  applyOutcome(original,readback.outcome,readback.pending,readback.rejection);
 },[applyOutcome,draft.request,feedback,id,outstanding,readback,requestID]);
 const send=async(check:boolean)=>{
  if(!canEdit||composing.current===id||busy.current.has(id)||(!check&&(!canContinue||!draft.text.trim())))return;
  const request=check?requestID:crypto.randomUUID();
  if(!request)return;
  busy.current.add(id);
  update(old=>({...old,draft:check?old.draft:{text:draft.text,request},requestID:request,checked:undefined,feedback:check?'checking':'sending'}));
  const settle=(receipt:Receipt)=>applyOutcome(request,receipt?.id===request?receipt.outcome:'unknown',
   receipt?.id===request&&receipt.pending,receipt?.id===request?receipt.rejection:undefined);
  try{
   const text=draft.text.trim();
   if(check){
    const receipt=await checkDelivery(id,request);
    applyOutcome(request,receipt.outcome,receipt.pending,receipt.rejection,receipt);
   }else if(value?.steerToken)settle(await backend<Receipt>('SteerWorkerTask',id,request,text,value.steerToken));
   else settle(await backend<Receipt>('ContinueWorkerTask',id,request,text));
  }catch{
   settle(await readDelivery(id,request));
  }finally{busy.current.delete(id);refresh();}
 };
 const interrupt=async()=>{
  if(!canEdit||busy.current.has(id)||draft.text||!token||unavailable||stopState&&stopState!=='rejected')return;
  busy.current.add(id);
  const settle=(outcome:string)=>update(old=>({...old,stop:{token,outcome}}));
  settle('sending');
  try{settle(await backend<string>('StopWorkerTask',id,token));}
  catch{settle('unknown');}
  finally{busy.current.delete(id);refresh();}
 };
 const refusal=rejection==='worker_auth_required'?'chat.workbenchInputSignIn':
   rejection==='owner_unavailable'?'chat.workbenchInputOwnerUnavailable':
   rejection==='worker_turn_changed'?'chat.workbenchInputTurnChanged':
   rejection==='worker_send_cancelled'?'chat.workbenchInputCancelled':'chat.workbenchInputRejected';
 // A draft always keeps the send action, even if its target disappears.
 const action=draft.text||!token?'send':'stop';
 const showEditor=!!(draft.text||value?.canContinue||token||hasInteractions);
 const blocked=draft.text.trim()&&!canContinue&&canEdit?
   unavailable?'chat.workbenchInputOwnerUnavailable':hasInteractions?'chat.workbenchResolveFirst':'chat.workbenchWaitForRun':undefined;
 const status=feedback==='checking'?'chat.workbenchCheckingReceipt':feedback==='rejected'?refusal:
   checked?deliveryResult(checked):feedback==='sending'||feedback==='pending'?'chat.statusSending':
   feedback==='unknown'?'chat.workbenchInputUnconfirmed':blocked;
 const recipient=t('chat.splitWorkerRecipient',{title});
 const canSend=!!canContinue&&!!draft.text.trim();
 const canStop=canEdit&&!draft.text&&!!token&&!pending&&!unavailable&&(!stopState||stopState==='rejected');
 const enabled=action==='stop'?canStop:canSend;
 // A press belongs to one enabled action, execution and edit. Invalidate it
 // on every transition, even if the text or target later changes back.
 const press=useRef<'pointer'|'space'|null>(null);
 useLayoutEffect(()=>{press.current=null;},[id,action,enabled,draft,token,value?.steerToken,value?.activeTurnKey]);
 return <>
  {(showEditor||status||stopState||requests)&&<footer key={id} className="worker-controls">
   {(status||stopState)&&<div className="worker-action-feedback" role="status">
    {stopState&&<span>{t(stopState==='sending'?'chat.statusInterrupting':stopState==='rejected'?'chat.replyRejected':stopState==='unknown'?'chat.decisionUnconfirmed':'chat.workbenchStopRequested')}</span>}
    {status&&<span>{t(status)}</span>}
    {(feedback==='unknown'||feedback==='checking')&&<button type="button" className="worker-receipt-check" disabled={!canEdit||pending} onClick={()=>void send(true)}><ArrowClockwiseIcon size={14} aria-hidden="true"/>{t('chat.workbenchCheckReceipt')}</button>}
   </div>}
   {(showEditor||requests)&&<div className="worker-input-row">
    {requests}
    {showEditor&&<div className="compose-area worker-compose" inert={!canEdit}>
     <div className="composer-scroll">
      <textarea className="composer-editor" rows={1} value={draft.text} aria-label={recipient} spellCheck={false} autoCorrect="off"
       onChange={event=>updateDraft(event.target.value)} readOnly={pending} maxLength={16000}
       onCompositionStart={()=>{composing.current=id;}}
       onCompositionEnd={event=>{composing.current=undefined;updateDraft(event.currentTarget.value);}}
       onKeyDown={event=>{if(composing.current!==id)handleComposerKey(event.nativeEvent,sendButton.current,action);}}/>
     </div>
     <div className="capsule composer-actions"
      onPointerDown={event=>{press.current=enabled&&event.isPrimary&&event.button===0?'pointer':null;}}
      onPointerCancel={()=>{press.current=null;}}
      onKeyDown={event=>{
       if(event.key!==' '&&event.key!=='Enter')return;
       if(event.repeat)event.preventDefault();
       else if(event.key===' ')press.current='space';
      }}
      onKeyUp={event=>{if(event.key===' '&&press.current!=='space')event.preventDefault();}}>
      <ComposerSubmitButton buttonRef={sendButton} enabled={enabled} action={action} busy={pending}
       label={t(action==='stop'?'chat.workbenchStop':'chat.workbenchContinue')} onPress={event=>{
        // Keyboard and assistive activation have no pointer click count.
        const valid=event.detail===0||event.detail===1&&press.current==='pointer';
        press.current=null;
        if(valid)void (action==='stop'?interrupt():send(false));
       }}/>
     </div>
    </div>}
   </div>}
  </footer>}
 </>;
}
