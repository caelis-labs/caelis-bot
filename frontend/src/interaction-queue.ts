import type {Approval,QuestionCard} from './backend/contract';
import {questionIdentity} from './question-presentation.ts';

export type Interaction = {key:string;unavailable?:boolean;readOnly?:boolean} & (
 {approval:Approval;question?:never} | {question:QuestionCard;approval?:never}
);

const approvalOrder = ['pending','sending','sent','unknown','unconfirmed'];
export function questionQueueDeadline(question:QuestionCard) {
 return question.state===''||question.state==='unknown'?(question.expiresAt||0)*1000:0;
}

export function questionExpiredInQueue(question:QuestionCard,now=Date.now()){
 const deadline=questionQueueDeadline(question);
 return (question.state===''||question.state==='unknown')&&(question.reason==='deadline'||deadline>0&&deadline<=now);
}

export function interactionKind(entry:Interaction) {
 if(entry.approval){
  return entry.approval.status==='pending'?'action':
   ['unknown','unconfirmed'].includes(entry.approval.status)?'notice':'progress';
 }
 return entry.question.state===''?'action':entry.question.state==='unknown'?'notice':'progress';
}

export function dismissibleInteractionReceipt(entry:Interaction) {
 return interactionKind(entry)==='notice'||entry.approval?.status==='sent';
}

const questionOrder = ['', 'dispatching','unknown'];

// Authority lives in the ledger/adapter. A repeated snapshot, recycled short
// ID or terminal status cannot manufacture a second actionable row.
export function interactionQueue(approvals:readonly Approval[]=[], questions:readonly QuestionCard[]=[], now=Date.now()):Interaction[] {
 const requests=new Map<string, Interaction>();
 const terminal=new Set<string>();
 for(const approval of approvals){
  if(!approval.id)continue;
  const key='approval:'+approval.id;
  const state=approvalOrder.indexOf(approval.status);
  const previous=requests.get(key)?.approval;
  if(state<0||approval.historyOnly){terminal.add(key);requests.delete(key);}
  else if(!terminal.has(key)&&(!previous||state>approvalOrder.indexOf(previous.status)))requests.set(key,{key,approval});
 }
 for(const question of questions){
  if(!question.shortId||!question.binding)continue;
  const key='question:'+questionIdentity(question);
  const state=questionOrder.indexOf(question.state);
  const previous=requests.get(key)?.question;
  if(state<0||questionExpiredInQueue(question,now)){terminal.add(key);requests.delete(key);}
  else if(!terminal.has(key)&&(!previous||state>questionOrder.indexOf(previous.state)))requests.set(key,{key,question});
 }
 return [...requests.values()];
}
