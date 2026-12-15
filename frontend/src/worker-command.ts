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

export function commandSummary(command:string){
 const original=command.trim();
 const wrapper=original.match(shellWrapper);
 let body=wrapper?shellBody(original.slice(wrapper[0].length))?.trim():original;
 if(body){
  const unstripped=body;
  for(let setup=body.match(assignment);setup;setup=body.match(assignment)){
   const rest=body.slice(setup[0].length);
   if(!rest||/^[#;&|<>]/.test(rest)){body=unstripped;break;}
   body=rest;
  }
 }
 return (body||original).replace(/\r\n?|\n/g,' ↵ ');
}

export function commandState(status?:string,exitCode?:number|null):{label:MessageKey;result:MessageKey;failed?:boolean}{
 switch(status){
  case 'cancelled':case 'canceled':case 'interrupted':
   return {label:'chat.statusInterrupted',result:'chat.statusInterrupted'};
  case 'declined':case 'rejected':
   return {label:'chat.workbenchCommandDeclined',result:'chat.workbenchCommandDeclined'};
 }
 if(status==='failed'||exitCode!=null&&exitCode!==0)
  return {label:'chat.workbenchCommandFailed',result:'chat.workbenchCommandFailed',failed:true};
 switch(status){
  case 'completed':case 'success':case 'succeeded':
   return {label:'chat.workbenchCommandRan',result:'chat.workbenchCommandSuccess'};
  case 'inProgress':case 'in_progress':case 'running':case 'working':
   return {label:'chat.workbenchCommandRunning',result:'chat.workbenchCommandRunning'};
  case 'pending':return {label:'chat.workbenchCommandPending',result:'chat.workbenchCommandPending'};
  default:return {label:'chat.statusUnknown',result:'chat.statusUnknown'};
 }
}
