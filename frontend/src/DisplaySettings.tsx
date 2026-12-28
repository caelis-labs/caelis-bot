import {isWebSurface} from './transport';
import {Recovery} from './SurfaceBoundary';
import { acceptDisplay, useDisplay, type DisplayState } from './theme/display';
import { SettingsSelect } from './SettingsSelect';
import { desktop } from './desktop';
import { SettingGroup, SettingRow } from './SettingsUI';
import { useI18n } from './i18n';
import { PetSizeSettings } from './PetSizeSettings';
import {useState} from 'react';

export function DisplaySettings(){
 const {t}=useI18n(),display=useDisplay();
 const [busy,setBusy]=useState(false),[error,setError]=useState('');
 const setMode=async(mode:DisplayState['mode'])=>{setBusy(true);setError('');try{acceptDisplay(await desktop<DisplayState>('SaveDisplay',mode,'default'));}catch{setError(t('settings.displaySaveFailed'));}finally{setBusy(false);}};
 return <>
  <SettingGroup title={t('settings.interfaceAppearance')}>
   <SettingRow label={t('settings.colorMode')}><div className="runtime-segments" role="group" aria-label={t('settings.colorMode')}>{(['system','light','dark'] as const).map(mode=><button key={mode} disabled={busy||!display.revision} aria-pressed={display.mode===mode} onClick={()=>void setMode(mode)}>{t(mode==='system'?'settings.system':mode==='light'?'settings.lightMode':'settings.darkMode')}</button>)}</div></SettingRow>
   <SettingRow label={t('settings.theme')} htmlFor="appearance-theme"><SettingsSelect id="appearance-theme" value="default" onChange={()=>{}}><option value="default">{t('settings.defaultTheme')}</option></SettingsSelect></SettingRow>
   {!isWebSurface()&&<PetSizeSettings/>}
  </SettingGroup>
  {error&&<Recovery message={error}/>}
 </>;
}
