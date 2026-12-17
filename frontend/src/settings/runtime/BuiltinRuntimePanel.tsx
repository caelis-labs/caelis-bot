import type {ReactNode} from 'react';
import {isWebSurface} from '../../transport';
import type {SetupState} from '../../backend/contract';
import {useI18n} from '../../i18n';
import {SettingGroup,SettingRow} from '../../SettingsUI';
export function BuiltinRuntimePanel({state,busy,checking,children,onAction,onDetect}:{state:SetupState;busy:boolean;checking:boolean;children:ReactNode;onAction:(action:string)=>void;onDetect:()=>void}){
 const {t}=useI18n(),installed=state.installation.installed,available=['ready','models'].includes(state.state);
 return <div className="codex-runtime-panel">
  {available?children:<section className="codex-runtime-status"><div className="codex-runtime-symbol" aria-hidden="true">↓</div><div className="codex-runtime-copy"><h3>{t(!installed?'settings.builtinInstallTitle':'settings.builtinPrepareTitle')}</h3><p>{t(!installed?'settings.builtinInstallHint':'settings.builtinPrepareHint')}</p></div><div className="codex-runtime-actions">
   {isWebSurface()&&!installed?<button className="primary" disabled={busy||checking} onClick={onDetect}>{t('runtime.recheck')}</button>:!installed?<button className="primary" disabled={busy||checking} onClick={()=>onAction('install')}>{t('runtime.installRuntime',{name:'built-in'})}</button>:<button className="primary" disabled={busy||checking} onClick={()=>onAction(state.state==='service'?'start':'apply-update')}>{t('runtime.prepareConnection')}</button>}
  </div></section>}

  {!available&&<button className="text-action" disabled={busy||checking} onClick={onDetect}>{t('runtime.recheck')}</button>}
  {installed&&!isWebSurface()&&<SettingGroup><SettingRow label={t('settings.codexVersion')} description={<>{state.installation.version}{state.installation.updateState==='current'&&<span> · {t('settings.codexUpToDate')}</span>}</>}>{state.installation.bundled?<span className="settings-note">{t('runtime.bundledUpdateHint')}</span>:<button disabled={busy||checking} onClick={()=>onAction('check-update')}>{t('runtime.checkUpdate')}</button>}</SettingRow>
   {!state.installation.bundled&&state.installation.updateState==='available'&&<SettingRow label={t('runtime.newVersionAvailable',{version:state.installation.latestVersion})}><button disabled={busy} onClick={()=>onAction('update')}>{t('runtime.update')}</button></SettingRow>}
   {state.serviceUpdateAvailable&&<SettingRow label={t('runtime.newVersionNotActivated')}><button disabled={busy} onClick={()=>onAction('apply-update')}>{t('runtime.applyInstalledVersion')}</button></SettingRow>}
  </SettingGroup>}
 </div>;
}
