// Opaque IDs only persist. Arguments (including credentials) stay in memory.
// Every subsequent invocation first reads its original receipt; a changed body
// must never inherit that receipt's value or silently dispatch a second effect.
import type {Receipt} from './backend/contract';

const rejectionDetails=new Set(['channel_pairing_changed','channel_removal_changed','peer_authorization_revoked','peer_authentication_required','original_peer_proof_required','worker_not_ready','bot_worker_contract_incompatible','bot_peer_identity_changed','invalid_bot_address','worker_listener_invalid','worker_reachable_address_required','worker_listener_managed_headless','invalid_bot_name','duplicate_bot_name','invalid_name','machine_has_tasks','pairing_request_conflict','pairing_request_pending','pairing_requests_full','invalid_pairing_request','invalid_peer_name','bot_connection_changed','bot_connection_target_unconfirmed','pairing_request_not_dispatched','bot_peer_unreachable']);
export function safeWebRejectionDetail(value:unknown){return typeof value==='string'&&rejectionDetails.has(value)?value:undefined;}
type BotRecovery={operationId:string;profileId:string};
type WebOperation={state:string;error?:string;detail?:string;value?:unknown;recovery?:BotRecovery};
export type WebAnswerReceipt={requestID:string;outcome:'accepted'|'rejected'};
const connectPath='/api/v1/machines/connect-bot';
const submitPath='/api/v1/conversation/submit';
const answerPath='/api/v1/conversation/answer-question';
const channelRemovalPaths=new Set([
 '/api/v1/channels/forget-telegram','/api/v1/channels/forget-weixin',
 '/api/v1/channels/finish-telegram-removal','/api/v1/channels/finish-weixin-removal',
]);
const answerSlot=(shortID:unknown,binding:unknown,scope:string)=>answerPath+'@'+JSON.stringify([shortID,binding,scope]);
const rejectionDetail=(op:WebOperation)=>op.error==='operation_rejected'?safeWebRejectionDetail(op.detail):undefined;
export function webOperationNotSent(error:unknown){return (error as {webOperationNotSent?:boolean}|null)?.webOperationNotSent===true;}
export function createWebOperations(io:{storage:Storage;identity:()=>string;post:(path:string,body:unknown,timeout:number)=>Promise<{value:unknown}>;receipt:(id:string,allowMissing?:boolean)=>Promise<WebOperation>;failure:(code:string,detail?:string)=>Error}){
 const key='caelisbot.pending-operations';
 let pending:Record<string,string>={};
 try{const saved=JSON.parse(io.storage.getItem(key)||'{}');if(saved&&typeof saved==='object'&&!Array.isArray(saved))pending=Object.fromEntries(Object.entries(saved).filter((e):e is [string,string]=>typeof e[1]==='string'))}catch{/* No saved identities. */}
 const bodies=new Map<string,string>(),active=new Map<string,string|undefined>();
 const remember=()=>io.storage.setItem(key,JSON.stringify(pending));
 const finish=(path:string)=>{const id=pending[path];for(const [key,value] of Object.entries(pending)){if(value===id){delete pending[key];bodies.delete(key)}}remember()};
 const terminal=(op:WebOperation)=>{
  const value=op.value as {outcome?:string;state?:string}|null;
  return op.state==='complete'&&!op.error?.startsWith('operation_unconfirmed')&&value?.outcome!=='unknown'&&value?.state!=='unknown';
 };
 const answerOutcome=(op:WebOperation):WebAnswerReceipt['outcome']|undefined=>{
  if(!terminal(op))return;
  if(op.error==='operation_rejected')return 'rejected';
  if(op.error||typeof op.value!=='string')return;
  if(op.value==='回答已提交，等待后续回复。'||op.value==='回答已提交，不会重复发送。')return 'accepted';
  if(op.value==='本地记录不可用，回答未提交；请重试。'||op.value==='选项序号无效，请使用卡片列出的序号。'||op.value.startsWith('回答未提交。'))return 'rejected';
 };
 const checkAnswer=async(shortID:string,binding:string,answerScope:string,expectedID?:string):Promise<WebAnswerReceipt|undefined>=>{
  const slot=answerSlot(shortID,binding,answerScope),id=pending[slot]??expectedID;
  if(!id||(expectedID&&id!==expectedID)||active.has(slot))return;
  const outcome=answerOutcome(await io.receipt(id));
  // A read racing an explicit click may only release the ID it observed.
  if(!outcome||(pending[slot]&&pending[slot]!==id)||active.has(slot))return;
  if(pending[slot]===id)finish(slot);
  return {requestID:id,outcome};
 };
 const uncertain=(op?:WebOperation)=>Object.assign(io.failure('operation_unconfirmed'),op?.recovery?{botRecovery:op.recovery}:{});
 const notSent=(error:unknown)=>Object.assign(error instanceof Error?error:uncertain(),{webOperationNotSent:true});
 const connectionScope=(id='')=>connectPath+(id?'@'+id:'');
 const resultOf=(op:WebOperation)=>{
  if(op.error)throw io.failure(op.error,rejectionDetail(op));
  return op.value;
 };
 const settle=(path:string,op:WebOperation,same:boolean)=>{
  if(!terminal(op))throw uncertain(op);
  finish(path);
  if(!same)throw io.failure('previous_operation_resolved');
  return resultOf(op);
 };
 const submissionReceipt=(op:WebOperation):Receipt|undefined=>{
  const value=op.value as Receipt|null;
  return value?.id&&['accepted','rejected','unknown'].includes(value.outcome)?value:undefined;
 };
 let submitRead:{id:string;result:Promise<WebOperation>}|undefined;
 let settledSubmit:Receipt|undefined;
 const reconcileSubmit=async(expectedNativeID?:string):Promise<Receipt|undefined>=>{
  if(expectedNativeID&&settledSubmit?.id===expectedNativeID)return settledSubmit;
  const prior=pending[submitPath];
  if(!prior||active.has(submitPath))return;
  if(submitRead?.id!==prior){
   const result=io.receipt(prior).finally(()=>{if(submitRead?.result===result)submitRead=undefined;});
   submitRead={id:prior,result};
  }
  const op=await submitRead.result;
  const value=submissionReceipt(op);
  if(expectedNativeID&&value?.id!==expectedNativeID)return;
  if(pending[submitPath]!==prior||active.has(submitPath))return;
  if(terminal(op)){settledSubmit=value;finish(submitPath);}
  return value;
 };
 const invoke=async(path:string,args:unknown[],read:boolean,onAnswerID?:(id:string)=>void)=>{
  if(read)return (await io.post(path,{id:io.identity(),args},8000)).value;
  const argument=args[0] as {id?:string}|undefined;
  const profile=argument?.id||'';
  const connection=connectionScope(profile);
  const answerID=path===answerPath&&typeof args[3]==='string'&&/^[\w-]+\.[\w-]+$/.test(args[3])?args[3]:undefined;
  let scope=path;
  if(path===connectPath&&profile)scope=connection;
  if(path==='/api/v1/conversation/decide'&&profile)scope=path+'@'+profile;
  // A fresh projection may authorize a new click while a previous ledger
  // instance still has a Web receipt. Keep that receipt in its own slot.
  if(answerID)scope=answerSlot(args[0],args[1],answerID.split('.')[0]);
  else if([answerPath,'/api/v1/conversation/dismiss-question'].includes(path)&&typeof args[0]==='string')scope=path+'@'+args[0];
  if(['/api/v1/machines/recover-bot-work','/api/v1/machines/remove-machine','/api/v1/machines/revoke-worker-peer'].includes(path)&&typeof args[0]==='string')scope=path+'@'+args[0];
  // Opaque removal targets and cleanup IDs keep an unknown receipt on its
  // original operation without occupying a later explicitly confirmed target.
  if(channelRemovalPaths.has(path)&&typeof args[0]==='string'&&args[0])scope=path+'@'+args[0];
  if(active.has(scope))throw path===submitPath||answerID&&active.get(scope)!==answerID?notSent(uncertain()):uncertain();
  active.set(scope,answerID);
  try{
   const prior=pending[scope],body=JSON.stringify(args);
   let id=answerID;
   let resuming=false;
   if(prior){
    const savedBody=bodies.get(scope);
    const same=answerID?prior===answerID&&(savedBody===undefined||savedBody===body):savedBody===body;
    try{
     const op=await io.receipt(prior,!!answerID);
     if(path===submitPath&&same&&!terminal(op)){
      const receipt=submissionReceipt(op);
      if(receipt?.id===profile)return receipt;
     }
     if(!answerID||op.state!=='missing')return settle(scope,op,same);
    }
    catch(error){throw (answerID||path===submitPath)&&!same?notSent(error):error;}
    // An unavailable receipt does not prove the original POST missed the
    // server. An explicit retry may use its ID under the server's existing
    // owner and body checks, including when a prior request is still in flight.
    id=prior;resuming=true;
    args=[...args];args[3]=prior;
    active.set(scope,prior);
    onAnswerID?.(prior);
   }else if(answerID){
    const op=await io.receipt(answerID,true).catch(error=>{throw notSent(error)});
    if(op.state!=='missing'){
     if(terminal(op)){
      try{return resultOf(op);}
      catch(error){throw notSent(error);}
     }
     pending[scope]=answerID;remember();
     throw uncertain(op);
    }
   }
   id??=io.identity();
   if(!resuming){pending[scope]=id;bodies.set(scope,body);remember();}
   try{
    const result=await io.post(path,{id,args},120000);
    if(terminal({state:'complete',value:result.value})){finish(scope);}
    return result.value;
   }catch(error){
    const code=(error as {code?:string})?.code;
    const refused=code&&['composer_owned_elsewhere','request_id_required','invalid_request','csrf_denied','origin_denied','pair_required','not_dispatched','operation_capacity'].includes(code);
    if(answerID&&code==='request_conflict')throw notSent(error);
    if(refused){if(!resuming)finish(scope);throw answerID||path===submitPath?notSent(error):error}
    let last:WebOperation|undefined;
    for(let attempt=0;attempt<3;attempt++){
     try{last=await io.receipt(id)}catch{/* Read again, never replay. */}
     if(last&&terminal(last)){
      if(!resuming){finish(scope);return resultOf(last)}
      // A durable rejection closes the original ID even when the intended
      // retry body differed. A receipt cannot credit edited input as accepted.
      if(answerOutcome(last)==='rejected'){finish(scope);throw notSent(io.failure('operation_rejected'));}
      break;
     }
     if(path===submitPath&&last){
      const receipt=submissionReceipt(last);
      if(receipt?.id===profile)return receipt;
     }
     if(attempt<2)await new Promise(resolve=>setTimeout(resolve,300*(attempt+1)));
    }
    if(last?.recovery&&path===connectPath){const alias=connectionScope(last.recovery.profileId);if(!pending[alias]){pending[alias]=id;remember()}}
    if(last?.recovery)throw Object.assign(error instanceof Error?error:io.failure('operation_unconfirmed'),{botRecovery:last.recovery});
    throw error;
   }
  }finally{active.delete(scope)}
 };
 return Object.assign(invoke,{checkAnswer,reconcileSubmit});
}
