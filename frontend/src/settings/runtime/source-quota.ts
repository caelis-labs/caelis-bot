import type {BackendMethod,ModelSourceQuota,QuotaGroup,QuotaWindow} from '../../backend/contract';

export const quotaSourceIDs=['codex','antigravity'] as const;
export type QuotaSourceID=typeof quotaSourceIDs[number];
export type QuotaWindowKey='settings.quotaWindow5h'|'settings.quotaWindowWeekly';
export type QuotaTranslator=(key:QuotaWindowKey,values?:Record<string,string|number>)=>string;
export type QuotaReadCall=<T>(method:BackendMethod,...args:unknown[])=>Promise<T>;

export function isQuotaSource(runtime:string):runtime is QuotaSourceID{
 return runtime==='codex'||runtime==='antigravity';
}

export function activeQuotaGroups(quota:ModelSourceQuota|null|undefined,now=new Date()):QuotaGroup[]{
 if(!quota||!Array.isArray(quota.groups))return [];
 const group=quota.groups.find(g=>quota.source==='antigravity'?g?.name==='Gemini Models':quota.source==='codex'&&g?.id==='codex');
 if(!Array.isArray(group?.windows))return [];
 const windows:QuotaWindow[]=[];
 for(const win of group.windows){
  if(win?.window!=='5h'&&win?.window!=='weekly')continue;
  if(win.windowMinutes!==undefined&&win.windowMinutes!==(win.window==='5h'?300:10080))continue;
  if(!Number.isInteger(win.remainingPercent)||win.remainingPercent<0||win.remainingPercent>100)continue;
  if(win.resetAt!==undefined&&(typeof win.resetAt!=='string'||!(Date.parse(win.resetAt)>now.getTime())))continue;
  if(!windows.some(w=>w.window===win.window))windows.push(win);
 }
 return windows.length?[{...group,windows}]:[];
}

export function quotaCredits(quota:ModelSourceQuota|null|undefined):string|undefined{
 const credits=quota?.source==='codex'?quota.credits:null;
 if(!credits)return;
 if(credits.unlimited===true)return 'unlimited';
 const {balance}=credits;
 if(typeof balance==='string'&&balance.length<=32&&/^[0-9]+([.][0-9]+)?$/.test(balance))return balance;
}

export function formatQuotaCredits(balance:string):string{
 const match=/^([0-9]+)(?:\.([0-9]+))?$/.exec(balance);
 if(!match)return balance;
 const [,whole,fraction='']=match;
 if(fraction.length<=2){
  const trimmed=fraction.replace(/0+$/,'');
  return trimmed?`${BigInt(whole)}.${trimmed}`:BigInt(whole).toString();
 }
 const scaled=BigInt(whole+fraction.slice(0,2));
 const rounded=fraction[2]>='5'?scaled+1n:scaled;
 const intPart=rounded/100n;
 const fracPart=(rounded%100n).toString().padStart(2,'0').replace(/0+$/,'');
 return fracPart?`${intPart}.${fracPart}`:intPart.toString();
}

export function quotaLevel(percent:number):'high'|'medium'|'low'{
 if(percent<=10)return 'low';
 if(percent<=30)return 'medium';
 return 'high';
}

export function formatQuotaWindowLabel(win:QuotaWindow,t:QuotaTranslator):string{
 return t(win.window==='5h'?'settings.quotaWindow5h':'settings.quotaWindowWeekly');
}

export function formatQuotaResetTime(resetAt:string|undefined,locale:string,now=new Date()):string{
 if(!resetAt)return '';
 const ms=Date.parse(resetAt);
 if(Number.isNaN(ms)||ms<=now.getTime())return '';
 const target=new Date(ms);
 const sameYear=target.getFullYear()===now.getFullYear();
 const sameDay=sameYear&&target.getMonth()===now.getMonth()&&target.getDate()===now.getDate();
 const options:Intl.DateTimeFormatOptions=sameDay
  ?{hour:'2-digit',minute:'2-digit',hourCycle:'h23'}
  :{year:sameYear?undefined:'numeric',month:'numeric',day:'numeric',hour:'2-digit',minute:'2-digit',hourCycle:'h23'};
 return new Intl.DateTimeFormat(locale,options).format(target);
}

export function nextQuotaExpiryDelayMs(quotas:Partial<Record<QuotaSourceID,ModelSourceQuota|null>>,nowMs=Date.now()):number|null{
 const maxDelay=24*60*60*1000;
 let earliest:number|null=null;
 for(const source of quotaSourceIDs){
  const groups=activeQuotaGroups(quotas[source],new Date(nowMs));
  for(const group of groups){
   for(const win of group.windows??[]){
    if(!win.resetAt)continue;
    const ms=Date.parse(win.resetAt);
    if(Number.isNaN(ms)||ms<=nowMs)continue;
    if(earliest===null||ms<earliest)earliest=ms;
   }
  }
 }
 if(earliest===null)return null;
 const delay=earliest-nowMs+500;
 return Math.min(delay,maxDelay);
}

// Each source resolves independently and errors stay silent so Settings remains responsive.
export async function readSourceQuotas(
 call:QuotaReadCall,
 signal:AbortSignal,
 notify:(source:QuotaSourceID,quota:ModelSourceQuota|null)=>void,
 sources:readonly QuotaSourceID[]=quotaSourceIDs,
):Promise<void>{
 await Promise.all(sources.map(async source=>{
  if(signal.aborted)return;
  try{
   const result=await call<ModelSourceQuota|null>('ModelSourceQuota',source);
   if(signal.aborted)return;
   notify(source,result?.source===source&&(Array.isArray(result.groups)&&result.groups.length>0||quotaCredits(result)!==undefined)?result:null);
  }catch{
   if(!signal.aborted)notify(source,null);
  }
 }));
}
