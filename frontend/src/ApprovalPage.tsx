import {useEffect,useLayoutEffect,useRef,useState} from 'react';
import {backend} from './desktop';
import type {WorkURLPage,WorkURLReceipt} from './backend/contract';
import {SettingsDialog} from './settings/runtime/SettingsDialog';
import {useI18n} from './i18n';
import {websiteReceipt} from './website-receipt';

// A navigation goes through the owner even when the UI already has a URL.
// Only an owner-certified unreachable destination can use the bounded form.
export async function openApprovalWebsite(id:string,onPage:(id:string)=>void){
 try{await backend('OpenApprovalURL',id);}
 catch(cause){
  const reason=cause instanceof Error?cause.message:cause;
  if(reason!=='remote_native_url_not_reachable')throw cause;
  onPage(id);
 }
}

export function WorkerWebsites({ids,enabled,refresh}:{ids:string[];enabled:boolean;refresh:()=>void}){
 const {t}=useI18n();
 const [opening,setOpening]=useState(false),[page,setPage]=useState(''),[failed,setFailed]=useState('');
 // A second click can arrive before React commits the disabled button.
 // Losing the original surface invalidates the fallback, even after refocus.
 const pending=useRef<{id:string;stale:boolean}|null>(null);
 useLayoutEffect(()=>{
  const invalidate=()=>{if(pending.current)pending.current.stale=true};
  window.addEventListener('blur',invalidate);
  return()=>{invalidate();window.removeEventListener('blur',invalidate)};
 },[]);
 useLayoutEffect(()=>{
  const attempt=pending.current;
  if(attempt&&(!enabled||!ids.includes(attempt.id)))attempt.stale=true;
 },[enabled,ids]);
 const open=async(id:string)=>{
  if(pending.current||page||!enabled||!ids.includes(id))return;
  const attempt={id,stale:false};
  pending.current=attempt;
  setOpening(true);setFailed('');
  try{await openApprovalWebsite(id,()=>{if(!attempt.stale)setPage(id)});}
  catch{if(!attempt.stale)setFailed(id);}
  finally{pending.current=null;setOpening(false);}
 };
 return <>
  {ids.map((id,index)=><div className="worker-chat-notice" key={id}>
   <button type="button" className="text-action" data-worker-url-challenge={id} disabled={!enabled||opening}
    onClick={()=>void open(id)}>{t('chat.openWorkerWebsite')}{ids.length>1?' '+(index+1):''}</button>
   {failed===id&&<span role="status">{t('chat.urlPageUnavailable')}</span>}
  </div>)}
  {page&&<ApprovalPage key={page} id={page} enabled={enabled&&ids.includes(page)} onClose={()=>{setPage('');refresh();}}/>}
 </>;
}

// This shared desktop/Web surface is user-only. No page HTML, scripts, hidden
// fields or browser credentials execute in the Bot origin. Only operation IDs
// are retained across reload; entered values never enter storage or chat.
export function ApprovalPage({id,onClose,enabled=true}:{id:string;onClose:()=>void;enabled?:boolean}){
 const {t}=useI18n();
 const key='caelisbot.url-submit:'+id;
 const [page,setPage]=useState<WorkURLPage|null>(null),[values,setValues]=useState<Record<string,string>>({}),[receipt,setReceipt]=useState<WorkURLReceipt|null>(null),[busy,setBusy]=useState(false),[error,setError]=useState('');
 const inFlight=useRef(false),operation=useRef('');
 const currentReceipt=useRef<WorkURLReceipt|null>(null);
 const retain=(value:string)=>{
  operation.current=value;
  try{sessionStorage.setItem(key,value)}catch{/* The owner also retains the operation. */}
 };
 const record=(request:string,next?:WorkURLReceipt)=>{
  if(request!==operation.current)return;
  const result=websiteReceipt(currentReceipt.current,request,next);
  currentReceipt.current=result;
  setReceipt(result);
  // Reload, explicit checks and submission share the same identity and
  // fingerprint checks. A late rejection cannot clear a newer submission.
  if(result.outcome==='rejected'){
   try{if(sessionStorage.getItem(key)===request)sessionStorage.removeItem(key)}catch{/* Keep the confirmed result in memory. */}
  }
 };
 useEffect(()=>{
  let active=true;
  try{operation.current=sessionStorage.getItem(key)||''}catch{/* Safe receipt read only. */}
  // A page read may finish before the receipt lookup after a reload. Do not
  // expose a second submit while the original request is still unresolved.
  const original=operation.current;
  if(original){
   record(original);
   void backend<WorkURLReceipt>('ApprovalPageOperation',id,original)
    .then(next=>{if(active)record(original,next)}).catch(()=>{/* Keep the original unresolved receipt. */});
  }
  void backend<WorkURLPage>('ApprovalPage',id).then(next=>{
   if(!active)return;setPage(next);setValues(Object.fromEntries((next.fields??[]).map(f=>[f.name,f.value])));
   if(next.operation){
    if(!next.operation.requestId){setPage(null);setError(t('chat.urlPageUnavailable'));return;}
    // An unrelated refusal is not evidence about the saved submission.
    if(operation.current&&next.operation.requestId!==operation.current&&next.operation.outcome==='rejected')return;
    if(next.operation.requestId!==operation.current)retain(next.operation.requestId);
    record(next.operation.requestId,next.operation);
   }
  }).catch(cause=>{if(active)setError(t(String(cause).includes('worker_url_page_unsupported')?'chat.urlPageUnsupported':'chat.urlPageUnavailable'))});
  return()=>{active=false};
 },[id]);
 const inspect=async()=>{
  if(inFlight.current||!operation.current)return;inFlight.current=true;setBusy(true);
  const request=operation.current;
  try{record(request,await backend<WorkURLReceipt>('ApprovalPageOperation',id,request))}
  catch{/* A failed lookup does not change the last known outcome. */}
  finally{inFlight.current=false;setBusy(false)}
 };
 const submit=async()=>{
  if(!enabled||!page||inFlight.current||receipt&&receipt.outcome!=='rejected')return;
  inFlight.current=true;setBusy(true);setError('');
  const request=crypto.randomUUID();retain(request);
  try{
   const next=await backend<WorkURLReceipt>('SubmitApprovalPage',id,request,page.revision,values);
   record(request,next);
  }catch{
   record(request);
  }finally{setValues({});inFlight.current=false;setBusy(false)}
 };
 const pending=!!receipt&&receipt.outcome!=='rejected';
 return <SettingsDialog title={t('chat.urlPageTitle')} onClose={onClose} busy={busy} portalTarget={document.body} className="worker-url-dialog">
  {page&&<><p>{page.origin}</p>{page.title&&<h3>{page.title}</h3>}{page.text&&<p>{page.text}</p>}<p>{t('chat.urlPageConsentSeparate')}</p></>}
  {error&&<p role="status">{error}</p>}
  {receipt&&<p role="status">{t(receipt.outcome==='accepted'?'chat.urlPageSubmitted':receipt.outcome==='rejected'?'chat.urlPageRejected':'chat.urlPageUnknown')}</p>}
  {page&&!pending&&<form className="worker-url-form" onSubmit={e=>{e.preventDefault();void submit()}}>
   {(page.fields??[]).map(f=><label key={f.name}>{f.label}{f.required?' *':''}{f.type==='select'?<select name={f.name} disabled={busy} value={values[f.name]??''} onChange={e=>setValues({...values,[f.name]:e.target.value})}>{(f.options??[]).map(o=><option key={o.value} value={o.value}>{o.label}</option>)}</select>:<input name={f.name} type={f.type} required={f.required} maxLength={4096} autoComplete="off" disabled={busy} value={values[f.name]??''} onChange={e=>setValues({...values,[f.name]:e.target.value})}/>}</label>)}
   <button type="submit" disabled={!enabled||busy||!page.revision}>{page.submitLabel||t('chat.urlPageSubmit')}</button>
  </form>}
  {pending&&receipt.outcome!=='accepted'&&<button type="button" disabled={busy} onClick={()=>void inspect()}>{t('chat.urlPageCheck')}</button>}
 </SettingsDialog>;
}
