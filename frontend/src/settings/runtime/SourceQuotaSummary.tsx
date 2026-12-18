import type {CSSProperties} from 'react';
import type {ModelSourceQuota} from '../../backend/contract';
import {useI18n} from '../../i18n';
import {activeQuotaGroups,formatQuotaResetTime,formatQuotaWindowLabel,quotaLevel} from './source-quota';

export function SourceQuotaSummary({quota,now}:{quota:ModelSourceQuota|null|undefined;now?:Date}){
 const {t,locale}=useI18n();
 const current=now??new Date();
 const groups=activeQuotaGroups(quota,current);
 if(!groups.length)return null;
 return <span className="model-source-quota">
  {groups.map(group=><span key={group.id||group.name} className="model-source-quota-group">
   <span className="model-source-quota-group-name">{group.name}</span>
   <span className="model-source-quota-windows">
    {group.windows.map(win=>{
     const label=formatQuotaWindowLabel(win,t);
     const reset=formatQuotaResetTime(win.resetAt,locale,current);
     return <span key={win.id||`${win.window}:${win.windowMinutes??''}`} className="model-source-quota-window" data-level={quotaLevel(win.remainingPercent)}>
      <span className="model-source-quota-bar" aria-hidden="true">
       <span className="model-source-quota-fill" style={{'--quota-remaining':`${win.remainingPercent}%`} as CSSProperties}/>
      </span>
      <span className="model-source-quota-text">{t('settings.quotaRemaining',{window:label,percent:win.remainingPercent})}</span>
      {reset&&<time className="model-source-quota-reset" dateTime={win.resetAt}>{t('settings.quotaResetsAt',{time:reset})}</time>}
     </span>;
    })}
   </span>
  </span>)}
 </span>;
}
