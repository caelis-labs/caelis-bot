import type {WorkerMessage} from './worker-messages';
import type {MessageKey} from './i18n/catalogs';

export const shellWrapper=/^(?:\/(?:usr\/)?bin\/)?(?:ba|z)?sh[ \t]+-(?:lc|cl|c)[ \t]+/;

// Decode exactly one quoted word, including the '\'' and '"'"' spellings of a
// literal apostrophe. Never evaluate a substitution or discard trailing argv.
function shellBody(word:string){
 let result='',quote='';
 for(let i=0;i<word.length;i++){
  const ch=word[i];
  if(!quote){
   if(ch==="'"||ch==='"')quote=ch;
   else if(ch==='\\'&&word[i+1]==="'"){result+="'";i++;}
   else return;
  }else if(ch===quote)quote='';
  else if(quote==='"'&&ch==='\\'&&/["\\$`]/.test(word[i+1]))result+=word[++i];
  else if(quote==='"'&&(ch==='$'||ch==='`'))return;
  else result+=ch;
 }
 if(!quote)return result;
}

// Match one setup statement, with only plain values or simple variable
// references. Keep inline overrides, redirects and conditional operations.
const assignment=/^(?:export[ \t]+)?[A-Za-z_]\w*=(?:(?:[\w./:@%+,~-]|\$(?=[a-zA-Z_]))+|'[^'\r\n]*'|"(?:[^"$`\\\r\n]|\$(?=[a-zA-Z_]))*")[ \t]*(?:;(?![;&])|\r?\n|$)\s*/;

function withoutSetup(script:string){
 let rest=script;
 for(;;){
  const setup=rest.match(assignment);
  if(!setup)return rest;
  rest=rest.slice(setup[0].length);
  if(!rest||/^[#;&|<>]/.test(rest))return script;
 }
}

export function commandSummary(command:string){
 const original=command.trim();
 const wrapper=original.match(shellWrapper);
 const body=wrapper?shellBody(original.slice(wrapper[0].length))?.trim():original;
 return (body?withoutSetup(body):original).replace(/\r\n?|\n/g,' ↵ ');
}

// Generic ACP and Caelis titles describe an operation. They are not argv.
// Older Codex peers and ACP terminals expose a bounded display command.
export function workerCommandText(row:WorkerMessage,runtime?:string) {
 const data=row.tool?.workerTool;
 if(data?.command)return data.command;
 if(data?.title&&(data.kind==='terminal'||runtime==='codex'&&data.kind==='execute'&&shellWrapper.test(data.title))&&
    !data.title.endsWith('…'))return data.title;
}

export function commandState(status?:string,exitCode?:number|null):{label?:MessageKey;result:MessageKey;failed?:boolean}{
 switch(status){
  case 'cancelled':case 'canceled':case 'interrupted':case 'stopped':
   return {label:'chat.workbenchCommandRan',result:'chat.statusInterrupted'};
  case 'declined':case 'rejected':
   return {result:'chat.workbenchCommandDeclined'};
 }
 if(status==='failed'||exitCode!=null&&exitCode!==0)
  return {label:'chat.workbenchCommandRan',result:'chat.workbenchCommandFailed',failed:true};
 switch(status){
  case 'completed':case 'success':case 'succeeded':
   return {label:'chat.workbenchCommandRan',result:'chat.workbenchCommandSuccess'};
  case 'inProgress':case 'in_progress':case 'running':case 'working':
   return {label:'chat.workbenchCommandRunning',result:'chat.workbenchCommandRunning'};
  case 'pending':return {result:'chat.workbenchCommandPending'};
  default:return {result:'chat.statusUnknown'};
 }
}
