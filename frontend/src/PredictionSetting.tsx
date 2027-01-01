import {useEffect,useState} from 'react';
import {backend} from './desktop';
import {useI18n} from './i18n';
import {SettingGroup,SettingRow} from './SettingsUI';

export function PredictionSetting(){
 const {t}=useI18n();
 const [enabled,setEnabled]=useState<boolean|null>(null);
 const [busy,setBusy]=useState(false);
 useEffect(()=>{
  let live=true;
  void backend<boolean>('PredictionsEnabled').then(value=>{if(live)setEnabled(value);}).catch(()=>{});
  return ()=>{live=false;};
 },[]);
 const save=async(next:boolean)=>{
  setBusy(true);
  try{
   await backend('SetPredictionsEnabled',next);
   setEnabled(next);
   // Wake the chat immediately. Its regular snapshot poll also observes the change.
   const channel=new BroadcastChannel('caelis-predictions');
   channel.postMessage(next);
   channel.close();
  }catch{/* Keep the last confirmed value. */}
  finally{setBusy(false);}
 };
 return <SettingGroup>
  <SettingRow label={t('settings.predictions')} description={t('settings.predictionsHint')} htmlFor="predictions-enabled">
   <input id="predictions-enabled" className="settings-switch" type="checkbox" role="switch" checked={enabled??false} disabled={enabled===null||busy} onChange={e=>void save(e.target.checked)}/>
  </SettingRow>
 </SettingGroup>;
}
