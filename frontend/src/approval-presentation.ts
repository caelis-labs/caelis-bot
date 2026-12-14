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

// Preserve the relative prefix and the containing directory. Never resolve
// a Worker's path against the desktop's filesystem.
function filePreview(path: string) {
 if(path.length<=64)return path;
 const separator=path.includes('/')?'/':'\\';
 const parts=path.split(separator);
 const first=parts.findIndex(part=>part!==''&&part!=='.'&&part!=='..');
 if(first<0||first>=parts.length-3)return path;
 return [...parts.slice(0,first+1),'…',...parts.slice(-2)].join(separator);
}

// Drawer-only presentation. Native titles are display text, never evidence of
// read/write access, sandbox confinement or the identity of a decision.
export function approvalOperation(value: Approval, locale: Locale) {
 const command=value.command;
 if(command)return {
  title:formatMessage(locale,command.bypassSandbox?'chat.approvalOutsideSandboxTitle':'chat.approvalCommandTitle'),
  text:command.line,
  preview:command.line,
 };
 const read=value.titleKey==='chat.approveAgentRead';
 const nativeTitle=!value.titleKey&&(value.action==='permission'||
  (value.action===value.title&&value.choices?.some(choice=>choice.scope==='allow_once'||choice.scope==='reject_once')));
 if(!read&&!nativeTitle)return null;
 const text=value.title;
 const file=read?text:/^File ([^\r\n]+)$/.exec(text)?.[1];
 // An unprojected request can include conflicting fields. Flag a positive
 // marker for review without parsing the payload into a trusted command.
 const bypass=/"BypassSandbox"\s*:\s*true\b/;
 return {
  title:formatMessage(locale,read?'chat.approvalReadTitle':file?'chat.approvalFileTitle':'chat.approvalOperationTitle'),
  text,
  preview:file?filePreview(file):text,
  checkSandbox:bypass.test(value.details)||value.sections?.some(section=>bypass.test(section.text)),
 };
}

export function onceChoices(choices: readonly Choice[]) {
 if(choices?.length!==2||choices.some(choice=>choice.details))return null;
 const allow=choices.find(choice=>choice.scope==='allow_once');
 const reject=choices.find(choice=>choice.scope==='reject_once');
 return allow&&reject?[reject,allow]:null;
}

export function approvalChoice(value: Choice, locale: Locale) {
 return approvalText(locale, value.labelKey, value.label);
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
