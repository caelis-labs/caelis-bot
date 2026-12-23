import type {CSSProperties} from 'react';
import type {ModelSourceQuota} from '../../backend/contract';
import {useI18n} from '../../i18n';
import {activeQuotaGroups,formatQuotaCredits,formatQuotaResetTime,formatQuotaWindowLabel,quotaCredits,quotaLevel} from './source-quota';

export function SourceQuotaSummary({quota,now,hint}:{quota:ModelSourceQuota|null|undefined;now?:Date;hint?:string}){
 const {t,locale}=useI18n();
 const current=now??new Date();
 const [group]=activeQuotaGroups(quota,current);
 const credits=quotaCredits(quota);
 if(!group&&credits===undefined)return hint?<small>{hint}</small>:null;
 return <span className="model-source-quota">
  {group&&quota?.source==='antigravity'&&<span className="model-source-quota-detail">{group.name}</span>}
  {credits!==undefined&&<span className="model-source-quota-detail">{t('settings.quotaCredits',{balance:credits==='unlimited'?t('settings.quotaUnlimited'):formatQuotaCredits(credits)})}</span>}
  {group&&<span className="model-source-quota-windows">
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
  </span>}
 </span>;
}
