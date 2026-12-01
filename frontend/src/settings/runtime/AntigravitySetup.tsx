import {useState} from 'react';
import type {SetupState} from '../../backend/contract';
import {backend} from '../../desktop';
import {useI18n} from '../../i18n';
import {SettingGroup, SettingRow} from '../../SettingsUI';
import {isWebSurface} from '../../transport';
import {setupStatusKey} from './setup-status';

const installGuide = 'https://antigravity.google/docs/getting-started?tab=cli';
const loginGuide = 'https://antigravity.google/docs/install';

export function AntigravitySetup({state, failed, checking, disabled, onCheck, open = backend}: {
 state?: SetupState | null;
 failed?: boolean;
 checking: boolean;
 disabled?: boolean;
 onCheck: () => void;
 open?: typeof backend;
}) {
 const {t} = useI18n();
 const [linkError, setLinkError] = useState(false);
 if (checking || (!state && !failed)) return <SettingGroup>
  <SettingRow label={<span className="setup-status-inline" role="status">
   <span className="setup-spinner" aria-hidden="true"/>{t('runtime.detecting')}
  </span>}>{null}</SettingRow>
 </SettingGroup>;

 const status = state && !failed ? setupStatusKey(state) : 'runtime.antigravityCheckFailed';
 const missing = !failed && state?.state === 'missing';
 const login = !failed && state?.state === 'login';
 const web = isWebSurface();
 const hint = missing ? t(web ? 'runtime.antigravityInstallServer' : 'runtime.antigravityInstallLocal')
  : login ? t(web ? 'runtime.antigravityLoginServer' : 'runtime.antigravityLoginLocal')
  : !failed && state?.state === 'ready' ? t('runtime.modelCount', {count: state.models.filter(m => !m.noAuth).length})
  : !failed && state?.state === 'models' ? t('runtime.antigravityEmptyHint')
  : failed || state ? t('runtime.antigravityRetryHint') : undefined;

 const openGuide = async () => {
  setLinkError(false);
  try { await open('OpenMessageLink', missing ? installGuide : loginGuide); }
  catch { setLinkError(true); }
 };

 return <SettingGroup>
  <SettingRow label={t(status)} description={hint}>
   {(missing || login) && <button type="button" disabled={disabled} onClick={() => void openGuide()}>
    {t(missing ? 'runtime.antigravityInstallGuide' : 'runtime.antigravityLoginGuide')}
   </button>}
   <button type="button" disabled={disabled} onClick={() => {setLinkError(false); onCheck();}}>
    {t('runtime.recheck')}
   </button>
  </SettingRow>
  {linkError && <div className="setting-row" role="alert">{t('chat.openLinkFailed')}</div>}
  {state?.installation.path && <SettingRow label={t(web ? 'runtime.antigravityServerProgramLocation' : 'runtime.programLocation')} description={state.installation.path}>{null}</SettingRow>}
 </SettingGroup>;
}
