import {PredictionSetting} from './PredictionSetting';
import {AppearanceSettings,ContentPacks} from './AppearanceSettings';
import {isWebSurface} from './transport';
import { surfaceReady, surfaceMounted } from './surface-ready';
import {SettingsToolbarContext,SettingsActionsContext,SettingsBreadcrumbs,type SettingsCrumb} from './settings/SettingsToolbar';
import { SettingsNavIcon } from './SettingsNavIcon';
import { XIcon } from './SettingsIcons';
import {requestChatReturn,settingsHasModal} from './context-navigation';
import { lazy, Suspense, useEffect, useRef, useState } from 'react';
import { desktop } from './desktop';
import { settingsGroups, settingsDestination, type SettingsSection as Section } from './settings-navigation';
import { useI18n } from './i18n';
import { LanguageSetting } from './i18n/LanguageSetting';
import { LoginAtLoginSetting } from './LoginAtLoginSetting';
import { UpdateSettingsShell } from './UpdateSettingsShell';

// Keep secondary pages out of the initial General view.
const DisplaySettings=lazy(()=>import('./DisplaySettings').then(module=>({default:module.DisplaySettings})));
const BotSetup=lazy(()=>import('./BotSetup').then(module=>({default:module.BotSetup})));

const RuntimeSettings=lazy(()=>import('./RuntimeSettings').then(module=>({default:module.RuntimeSettings})));
const TelegramSettings=lazy(()=>import('./TelegramSettings').then(module=>({default:module.TelegramSettings})));
const WeixinSettings=lazy(()=>import('./WeixinSettings').then(module=>({default:module.WeixinSettings})));
const MessagingSettings=lazy(()=>import('./MessagingSettings').then(module=>({default:module.MessagingSettings})));
const MachineSettings=lazy(()=>import('./settings/runtime/MachineSettings').then(module=>({default:module.MachineSettings})));
const ScreenInputSettings=lazy(()=>import('./ScreenInputSettings').then(module=>({default:module.ScreenInputSettings})));
const PermissionSettings=lazy(()=>import('./PermissionSettings').then(module=>({default:module.PermissionSettings})));
const PluginSettings=lazy(()=>import('./PluginSettings').then(module=>({default:module.PluginSettings})));
const ManagedUpdates=lazy(()=>import('./ManagedUpdates').then(module=>({default:module.ManagedUpdates})));

type Update = { state:string; current:string; latest:string; message:string };
type UpdatePreferences = { available:boolean; automatic:boolean; waiting:boolean; state?:string; message?:string; format?:string; latest?:string };

export function Settings({onNavigate,onCloseSettings}:{onNavigate?:(section:Section)=>void;onCloseSettings?:()=>void}={}) {
 const {t}=useI18n();
 const groups=settingsGroups.map(group=>({...group,sections:group.sections.filter(id=>!isWebSurface()||!['extras','permissions'].includes(id))})).filter(group=>group.sections.length);
 const content=useRef<HTMLDivElement>(null);
 const [trail,setTrail]=useState<SettingsCrumb[]>([]);
 const [runtimeVisited,setRuntimeVisited]=useState(false),[telegramVisited,setTelegramVisited]=useState(false),[weixinVisited,setWeixinVisited]=useState(false);
 const [section,setSection]=useState<Section>('general'),[opened,setOpened]=useState(0),[version,setVersion]=useState('');
 const [visible,setVisible]=useState(false),[focusVersion,setFocusVersion]=useState(0);
 const visibleRef=useRef(false),visibilitySeq=useRef(0);
 const sectionRef=useRef(section);sectionRef.current=section;
 const navigate=(next:Section)=>{if(onNavigate)onNavigate(next);else setSection(next);};
 useEffect(()=>{
  const load=(opening=false)=>{
   const seq=visibilitySeq.current;
   void Promise.all([desktop<string>('SettingsSection').catch(()=>''),desktop<boolean>('SettingsVisible').catch(()=>opening)]).then(([value,shown])=>{
    if(seq!==visibilitySeq.current)return;
    const destination=settingsDestination(value);
    if(destination&&!settingsHasModal()&&window.dispatchEvent(new Event('settings-navigate',{cancelable:true})))setSection(destination);
    setOpened(n=>n+1);
    if(opening||shown){visibleRef.current=true;setVisible(true);}
   });
  };
  const onOpen=(event:Event)=>{
   visibilitySeq.current++;
   const destination=settingsDestination((event as CustomEvent<{section?:string}>).detail?.section??'');
   if(destination){
    if(!settingsHasModal()&&window.dispatchEvent(new Event('settings-navigate',{cancelable:true})))setSection(destination);
    visibleRef.current=true;setVisible(true);setOpened(n=>n+1);
   }else load(true);
  };
  const onClose=()=>{visibilitySeq.current++;visibleRef.current=false;setVisible(false);};
  const onFocus=()=>{if(visibleRef.current)setFocusVersion(n=>n+1);};
  const close=()=>{if(isWebSurface())requestChatReturn(sectionRef.current==='setup',visibleRef.current,()=>onCloseSettings?.());else void desktop('CloseSettings');};
  const key=(event:KeyboardEvent)=>{
   if(!visibleRef.current||event.defaultPrevented||event.isComposing||settingsHasModal())return;
   if(event.key==='Escape'){event.preventDefault();close();}
   else if(!isWebSurface()&&event.metaKey&&event.key==='w'){event.preventDefault();void desktop('CloseSettings');}
  };
  load();void desktop<string>('AppVersion').then(setVersion);
  window.addEventListener('settings-open',onOpen);window.addEventListener('settings-close',onClose);window.addEventListener('settings-focus',onFocus);window.addEventListener('keydown',key);
  const unmount=surfaceMounted('settings');
  return()=>{unmount();window.removeEventListener('settings-open',onOpen);window.removeEventListener('settings-close',onClose);window.removeEventListener('settings-focus',onFocus);window.removeEventListener('keydown',key);};
 },[]);
 useEffect(()=>{if(content.current)content.current.scrollTop=0;if(section==='connections')setRuntimeVisited(true);if(section==='telegram')setTelegramVisited(true);if(section==='weixin')setWeixinVisited(true);
  if(isWebSurface())content.current?.closest('.settings-window')?.querySelector<HTMLElement>('aside nav [aria-current=page]')?.scrollIntoView({block:'nearest',inline:'nearest'});
 },[section]);
 useEffect(()=>{if(visible&&opened)surfaceReady('settings');},[visible,opened,section]);
 const [actionsHost,setActionsHost]=useState<HTMLDivElement|null>(null);
 const loading=<p role="status">{t('common.loading')}</p>;
 if(section==='setup')return <main className="settings-window setup-window"><div className="setup-page"><Suspense fallback={loading}><BotSetup active={visible} onDone={()=>setSection('connections')}/></Suspense></div></main>;
 const channel=section==='telegram'||section==='weixin';
 const crumbs=[{label:t('settings.windowTitle'),open:()=>navigate('general')},...(trail.length?trail:channel?[{label:t('settings.chatConnections'),open:()=>navigate('chatConnections')},{label:section==='telegram'?'Telegram':t('settings.weixinTitle')}]:[{label:t(`settings.${section}`)}])];
 return <SettingsToolbarContext.Provider value={setTrail}><SettingsActionsContext.Provider value={actionsHost}><main className="settings-window">
  <aside><div className="settings-identity"><img src="/icons/caelis-avatar.png" alt=""/><div><strong>Caelis Bot</strong><small>{version}</small></div></div><nav aria-label={t('settings.navLabel')}>{groups.map(group=><div className="settings-nav-group" key={group.title}><p>{t(group.title)}</p>{group.sections.map(id=><button key={id} aria-label={t(`settings.${id}`)} title={t(`settings.${id}`)} aria-current={section===id||(section==='telegram'||section==='weixin')&&id==='chatConnections'?'page':undefined} onClick={()=>{if(!settingsHasModal()&&window.dispatchEvent(new Event('settings-navigate',{cancelable:true})))navigate(id);}}><SettingsNavIcon section={id}/><span>{t(`settings.${id}`)}</span></button>)}</div>)}</nav></aside>
  <div className="settings-main"><header className="settings-toolbar"><SettingsBreadcrumbs items={crumbs} label={t('settings.navLabel')}/><div className="settings-page-actions" ref={setActionsHost}/>{isWebSurface()&&<button className="context-navigation settings-navigation" aria-label={t('native.closeSettings')} onClick={()=>requestChatReturn(false,visible,()=>onCloseSettings?.())}><XIcon size={18}/></button>}</header><div className="settings-content" ref={content}>
   <div className="settings-page" data-section="general" hidden={section!=='general'}><General active={visible&&section==='general'} focusVersion={focusVersion}/></div>
   <div className="settings-page" data-section="permissions" hidden={section!=='permissions'}><Suspense fallback={section==='permissions'?loading:null}>{section==='permissions'&&<><h1>{t('settings.permissions')}</h1><PermissionSettings embedded active={visible} focusVersion={focusVersion}/></>}</Suspense></div>
   <div className="settings-page" data-section="connections" hidden={section!=='connections'}><Suspense fallback={section==='connections'?loading:null}>{(runtimeVisited||section==='connections')&&<RuntimeSettings active={visible&&section==='connections'} refreshKey={opened}/>}</Suspense></div>
   <div className="settings-page" data-section="chatConnections" hidden={section!=='chatConnections'}><Suspense fallback={section==='chatConnections'?loading:null}>{section==='chatConnections'&&<MessagingSettings active={visible} focusVersion={focusVersion} openTelegram={()=>navigate('telegram')} openWeixin={()=>navigate('weixin')}/>}</Suspense></div>
   <div className="settings-page" data-section="telegram" hidden={section!=='telegram'}><Suspense fallback={section==='telegram'?loading:null}>{(telegramVisited||section==='telegram')&&<TelegramSettings active={visible&&section==='telegram'}/>}</Suspense></div>
   <div className="settings-page" data-section="weixin" hidden={section!=='weixin'}><Suspense fallback={section==='weixin'?loading:null}>{(weixinVisited||section==='weixin')&&<WeixinSettings active={visible&&section==='weixin'}/>}</Suspense></div>
   <div className="settings-page" data-section="extras" hidden={section!=='extras'}><Suspense fallback={section==='extras'?loading:null}>{section==='extras'&&<><h1>{t('settings.extras')}</h1><ScreenInputSettings/><PredictionSetting/></>}</Suspense></div>
   <div className="settings-page" data-section="plugins" hidden={section!=='plugins'}><Suspense fallback={section==='plugins'?loading:null}>{section==='plugins'&&<PluginSettings visible={visible}/>}</Suspense></div>
   <div className="settings-page" data-section="machines" hidden={section!=='machines'}><Suspense fallback={section==='machines'?loading:null}>{section==='machines'&&<MachineSettings standalone active={visible}/>}</Suspense></div>
   {section==='contentPacks'&&visible&&<div className="settings-page" data-section="contentPacks"><h1>{t('settings.contentPacks')}</h1><ContentPacks/></div>}
   {section==='appearance'&&visible&&<div className="settings-page" data-section="appearance"><Suspense fallback={loading}><AppearanceSettings/></Suspense></div>}
   {section==='updates'&&<div className="settings-page" data-section="updates"><Suspense fallback={loading}><Updates version={version} active={visible} focusVersion={focusVersion}/></Suspense></div>}
  </div></div>
 </main></SettingsActionsContext.Provider></SettingsToolbarContext.Provider>;
}

function General({active,focusVersion}:{active:boolean;focusVersion:number}) {
 const {t}=useI18n();

 return <section className="general-settings">
  <h1>{t('settings.general')}</h1><div className="general-preferences"><h2>{t('settings.preferences')}</h2><LanguageSetting/>{!isWebSurface()&&<LoginAtLoginSetting active={active} focusVersion={focusVersion}/>}</div>
  {active&&<Suspense fallback={null}><DisplaySettings/></Suspense>}

 </section>;
}

function Updates(props:{version:string;active:boolean;focusVersion:number}){return isWebSurface()?<ManagedUpdates {...props}/>:<NativeUpdates active={props.active} focusVersion={props.focusVersion}/>;}
export function NativeUpdates({active,focusVersion}:{active:boolean;focusVersion:number}) {
 const {t}=useI18n();
 const [result,setResult]=useState<Update|null>(null),[busy,setBusy]=useState(false),[error,setError]=useState('');
 const [preferences,setPreferences]=useState<UpdatePreferences|null>(null);
 const checking=useRef(false),lastRead=useRef(0),wasActive=useRef(false);
 const refresh=async()=>{try{setPreferences(await desktop<UpdatePreferences>('UpdatePreferences'));}catch{setError(t('settings.updatePreferencesLoadFailed'));}};
 const check=async()=>{
  if(checking.current)return;
  checking.current=true;setBusy(true);setError('');
  try{setResult(await desktop<Update>('CheckUpdates'));await refresh();}catch{setError(t('settings.updateCheckFailed'));}finally{checking.current=false;setBusy(false);}
 };
 useEffect(()=>{
  if(!active){wasActive.current=false;return;}
  const opening=!wasActive.current;wasActive.current=true;
  if(!opening&&Date.now()-lastRead.current<1000)return;
  lastRead.current=Date.now();void refresh();
 },[active,focusVersion,t]);
 useEffect(()=>{
  if(!active||!preferences?.format)return;
  const timer=window.setInterval(()=>void refresh(),1000);
  return()=>window.clearInterval(timer);
 },[active,preferences?.format,t]);
 const install=async()=>{
  setBusy(true);setError('');
  try{await desktop('InstallUpdate');await refresh();}catch{setError(t('settings.updateCheckFailed'));}finally{setBusy(false);}
 };
 const automatic=async(value:boolean)=>{
  setBusy(true);setError('');
  try{await desktop('SetAutomaticUpdates',value);setPreferences(await desktop<UpdatePreferences>('UpdatePreferences'));}
  catch{setError(t('settings.updatePreferencesSaveFailed'));}finally{setBusy(false);}
 };
 const autoAvailable=!!preferences?.available;
 const openReleasePage=()=>void desktop('OpenReleasePage').catch(()=>setError(t('settings.openReleasePageFailed')));
 const nativeMessage=preferences?.format&&preferences.message;
 const updateStatus=preferences?.state==='failed'?(nativeMessage||t('settings.updateCheckFailed')):
  preferences?.state==='preparing'?t('settings.updatePreparing'):
  preferences?.state==='closing'?t('settings.updateClosing'):
  preferences?.state==='restarting'?t('settings.updateRestarting'):
  nativeMessage||(preferences?.waiting?t('settings.updateWaiting'):busy?t('common.loading'):result?.message||t('settings.checkNewVersion'));
 const installReady=preferences?.format&&preferences.state==='ready';
 const downloadReady=!installReady&&result?.state==='available';
 const action=installReady?
  <button className="primary" disabled={busy||preferences.waiting} onClick={()=>void install()}>{t('settings.windowsUpdateInstall')}</button>:
  downloadReady?
  <button className="primary" onClick={openReleasePage}>{t('settings.downloadNewVersion')}</button>:
  <button disabled={busy||preferences?.waiting} onClick={()=>void check()}>{t('settings.checkUpdatesButton')}</button>;
 return <UpdateSettingsShell
  status={error||updateStatus}
  actions={<>{action}{!downloadReady&&<button className="text-action" onClick={openReleasePage}>{t('settings.viewReleasePage')}</button>}</>}
  automatic={{
   id:'automatic-updates',
   label:t('settings.autoUpdateLabel'),
   description:!preferences?t('common.loading'):autoAvailable?t('settings.autoUpdateDescription'):t('settings.updateNoteManual'),
   checked:autoAvailable?preferences.automatic:false,
   disabled:busy||!autoAvailable,
   onChange:value=>void automatic(value),
  }}
 />;
}
