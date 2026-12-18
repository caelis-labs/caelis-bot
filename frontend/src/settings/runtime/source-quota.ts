import type {ModelSourceQuota,QuotaGroup,QuotaWindow} from '../../backend/contract';

export const quotaSourceIDs=['codex','antigravity'] as const;
export type QuotaSourceID=typeof quotaSourceIDs[number];
export type QuotaWindowKey='settings.quotaWindow5h'|'settings.quotaWindowWeekly'|'settings.quotaWindowDays'|'settings.quotaWindowHours'|'settings.quotaWindowMinutes';
export type QuotaTranslator=(key:QuotaWindowKey,values?:Record<string,string|number>)=>string;
export type QuotaReadCall=<T>(method:string,...args:unknown[])=>Promise<T>;

export function isQuotaSource(runtime:string):runtime is QuotaSourceID{
 return runtime==='codex'||runtime==='antigravity';
}

export function activeQuotaGroups(quota:ModelSourceQuota|null|undefined,now=new Date()):QuotaGroup[]{
 if(!quota||!Array.isArray(quota.groups))return [];
 const nowMs=now.getTime();
 const groups:QuotaGroup[]=[];
 for(const group of quota.groups){
  const name=typeof group?.name==='string'?group.name.trim():'';
  if(!name||!Array.isArray(group.windows))continue;
  const windows:QuotaWindow[]=[];
  for(const win of group.windows){
   const label=typeof win?.window==='string'?win.window.trim():'';
   if(!label)continue;
   if(typeof win.remainingPercent!=='number'||!Number.isFinite(win.remainingPercent)||win.remainingPercent<0||win.remainingPercent>100)continue;
   const resetAt=typeof win.resetAt==='string'?win.resetAt.trim():'';
   if(resetAt){
    const resetMs=Date.parse(resetAt);
    if(Number.isNaN(resetMs)||resetMs<=nowMs)continue;
   }
   windows.push({...win,window:label,remainingPercent:Math.round(win.remainingPercent),resetAt:resetAt||undefined});
  }
  if(windows.length>0)groups.push({...group,name,windows});
 }
 return groups;
}

export function quotaLevel(percent:number):'high'|'medium'|'low'{
 if(percent<=10)return 'low';
 if(percent<=30)return 'medium';
 return 'high';
}

export function formatQuotaWindowLabel(win:QuotaWindow,t:QuotaTranslator):string{
 const raw=win.window.trim(),lower=raw.toLowerCase();
 if(lower==='5h'||win.windowMinutes===300)return t('settings.quotaWindow5h');
 if(lower==='weekly'||win.windowMinutes===10080)return t('settings.quotaWindowWeekly');
 const minutes=win.windowMinutes;
 if(typeof minutes==='number'&&Number.isFinite(minutes)&&minutes>0){
  if(minutes%1440===0)return t('settings.quotaWindowDays',{count:minutes/1440});
  if(minutes%60===0)return t('settings.quotaWindowHours',{count:minutes/60});
  return t('settings.quotaWindowMinutes',{count:minutes});
 }
 return raw;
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
  const groups=quotas[source]?.groups;
  if(!Array.isArray(groups))continue;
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
 return delay<=maxDelay?delay:null;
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
   notify(source,result&&Array.isArray(result.groups)&&result.groups.length>0?result:null);
  }catch{
   if(!signal.aborted)notify(source,null);
  }
 }));
}
