import {isWebSurface} from './transport';
import {useEffect,useState} from 'react';
import {desktop} from './desktop';
import {SettingGroup,SettingRow} from './SettingsUI';
import {useI18n} from './i18n';
import {ShortcutSettings} from './ShortcutSettings';
import type {FeatureCapabilities} from './capabilities';
type Preferences={enabled:boolean;includeBot:boolean;notice:string};
export function ScreenInputSettings(){return isWebSurface()?null:<NativeScreenInputSettings/>;}
function NativeScreenInputSettings() {
 const {t}=useI18n(),[value,setValue]=useState<Preferences|null>(null),[capabilities,setCapabilities]=useState<FeatureCapabilities|null>(null),[busy,setBusy]=useState(false),[error,setError]=useState(false);
 useEffect(()=>{let live=true;const refresh=()=>{void Promise.all([desktop<Preferences>('CapturePreferences'),desktop<FeatureCapabilities>('FeatureCapabilities')]).then(([v,c])=>{if(live){setValue(v);setCapabilities(c);setError(!!v.notice)}}).catch(()=>{if(live)setError(true)})};refresh();window.addEventListener('focus',refresh);return()=>{live=false;window.removeEventListener('focus',refresh)}},[]);
 const save=async(next:boolean)=>{
  setBusy(true);try{setValue(await desktop<Preferences>('SetCaptureEnabled',next));setCapabilities(await desktop<FeatureCapabilities>('FeatureCapabilities'));setError(false)}catch{setError(true)}finally{setBusy(false)}
 };
 const saveIncludeBot=async(next:boolean)=>{
  setBusy(true);try{setValue(await desktop<Preferences>('SetCaptureIncludeBot',next));setError(false)}catch{setError(true)}finally{setBusy(false)}
 };
 const enabled=capabilities?.capture.enabled??value?.enabled??false;
 return <SettingGroup>
  <SettingRow label={t('settings.extrasCaptureToggle')} description={t('settings.extrasCaptureDescription')} htmlFor="capture-enabled">
   <input id="capture-enabled" className="settings-switch" type="checkbox" role="switch" checked={enabled} disabled={!value||!capabilities?.capture.available||busy} onChange={e=>void save(e.target.checked)}/>
  </SettingRow>
  {enabled&&value&&<div className="capture-options" role="group" aria-label={t('settings.extrasCaptureToggle')}>
  <SettingRow label={t('settings.extrasCaptureIncludeBot')} description={t('settings.extrasCaptureIncludeBotDescription')} htmlFor="capture-include-bot">
   <input id="capture-include-bot" className="settings-switch" type="checkbox" role="switch" checked={value.includeBot} disabled={!capabilities?.capture.available||busy} onChange={e=>void saveIncludeBot(e.target.checked)}/>
  </SettingRow>
  <ShortcutSettings/><ShortcutSettings paste/>
  </div>}
  {error&&<p role="alert" className="settings-note">{t('settings.screenPreferencesFailed')}</p>}
 </SettingGroup>;
}
