import type { Approval, Choice } from './backend/contract';
import { english } from './i18n/catalogs.ts';
import { formatMessage, type Locale } from './i18n/core.ts';

// Only adapter-owned presentation keys are translated. Native labels, reasons,
// commands, questions and decision IDs remain verbatim, including known key names.
export function approvalText(locale: Locale, key: string | undefined, fallback: string, parameters = {}) {
 const [namespace, name] = key?.split('.') ?? [];
 if (!namespace || !Object.hasOwn(english, namespace) || !Object.hasOwn(english[namespace as keyof typeof english], name)) return fallback;
 return formatMessage(locale, key!, parameters);
}
export function approvalTitle(value: Approval, locale: Locale) {
 return approvalText(locale, value.titleKey, value.title, {name: value.title});
}

// Use only public adapter fields. Raw disclosures are for inspection, never
// evidence of a sandbox flag, file effect, or decision identity.
export function approvalOperation(value: Approval, locale: Locale) {
 const {command,action,target,titleKey}=value;
 const heading=approvalTitle(value,locale);
 const read=titleKey==='chat.approveAgentRead';
 const permission=action==='permission'||(!titleKey&&!!action&&action===value.title);
 const file=permission&&/^File ([^\r\n]+)$/.exec(value.title)?.[1];
 let title=heading;
 let text=action&&action!=='question'&&action!==heading?action:'';
 if(command){
  text=command.line;
  if(!title||title===text||title===command.summary)title=formatMessage(locale,'chat.approvalCommandTitle');
 }else if(read){
  title=formatMessage(locale,'chat.approvalReadTitle');
  text=target||value.title;
 }else if(permission){
  title=formatMessage(locale,file?'chat.approvalFileTitle':'chat.approvalOperationTitle');
  text=file||value.title;
 }else if(titleKey==='chat.approveCommand'){
  title=formatMessage(locale,'chat.approvalCommandTitle');
 }else if(titleKey==='chat.approveFiles'){
  text=value.details;
 }else if(value.questions?.length===1&&(!heading||titleKey==='chat.confirmationRequired')){
  title=value.questions[0].title;
 }
 const location=command?.directory||target;
 if(!text)text=target||'';
 // Deduplicate a directory only at a path boundary. A substring such as
 // /work/src in /work/src-old or /archive/work/src is a different location.
 const directory=!!command?.directory||titleKey==='chat.approveCommand'||titleKey==='chat.approveNetwork';
 const path=directory&&location?.replace(/\/+$/,'');
 const duplicate=location&&(location===title||location===text||
  path&&text.split(/[\s"']/).some(word=>word===path||word.startsWith(path+'/')));
 const description=value.description||command?.summary;
 return {
  title,
  text:text===title?'':text,
  location:duplicate?'':location||'',
  directory,
  description:description!==title&&description!==text&&description!==location?description:'',
 };
}

export function approvalChoice(value: Choice, locale: Locale) {
 // ACP may also supply a translation key for its kind. The provider's name
 // takes precedence, even if the name happens to look like a catalog key.
 return value.label || approvalText(locale, value.labelKey, '');
}

export function choiceStyle(choice:Choice) {
 if(['allow_always','reject_always','session','conversation','always','rule'].includes(choice.scope))return 'persistent';
 if(choice.scope)return ['once','allow_once','turn'].includes(choice.scope)?'primary':'';
 return ['chat.allowOnce','chat.allowTurn','chat.submitApproval','chat.submitAnswer','chat.authorizationDone'].includes(choice.labelKey)?'primary':'';
}
export function approvalResult(value: Approval, locale: Locale) {
 if(value.status!=='resolved')return approvalText(locale,value.status==='sent'||value.status==='sending'?'chat.approvalSent':'chat.approvalUnknown','');
 const result=value.resolution;
 if(result?.outcome==='declined')return approvalText(locale,'chat.approvalDeclined','');
 if(result?.outcome==='cancelled')return approvalText(locale,'chat.approvalCancelled','');
 if(result?.outcome==='allowed'){
  const scopeKey:Record<string,string>={once:'chat.approvalScopeOnce',session:'chat.approvalScopeSession',always:'chat.approvalScopeAlways',conversation:'chat.approvalScopeConversation',turn:'chat.approvalScopeTurn',rule:'chat.approvalScopeRule'};
  const scope=approvalText(locale,scopeKey[result.scope??''],'');
  return scope?approvalText(locale,'chat.approvalAllowedScope','',{scope}):approvalText(locale,'chat.approvalAllowed','');
 }
 return approvalText(locale,'chat.approvalResolved','');
}

// Only owning-boundary refusals certify that correcting the same form is safe.
export function decisionNotDispatched(error:unknown):boolean {
 if(!error || typeof error!=='object')return false;
 const value=error as {code?:string;cause?:{code?:string}};
 return value.code==='operation_rejected'||value.cause?.code==='decision_not_dispatched';
}
