import type {SetupState} from '../../backend/contract';
import type {MessageKey} from '../../i18n/catalogs';

export type BotSession = {connection:string;issue?:string}|null|undefined;

function signInStatus(state:SetupState):MessageKey {
 switch(state.settings?.runtime){
  case 'caelis':return 'runtime.relogin';
  case 'antigravity':return 'runtime.antigravitySignedOut';
  default:return 'runtime.loginCodex';
 }
}

export function setupStatusKey(state:SetupState):MessageKey {
 if(state.state==='catalog_pending')return 'runtime.detecting';
 if(!state.installation.installed)return 'runtime.notInstalled';
 if(state.loginPending)return 'runtime.waitingBrowserLogin';
 switch(state.state){
  case 'ready':return 'runtime.setupReady';
  case 'login':return signInStatus(state);
  case 'models':return state.settings?.runtime==='antigravity'?'runtime.antigravityEmptyCatalog':'runtime.noModelsConnected';
  case 'service':return 'runtime.notStarted';
  case 'incompatible':return state.settings?.runtime==='antigravity'?'runtime.antigravityCheckFailed':'runtime.incompatibleConnection';
  default:return state.settings?.runtime==='antigravity'?'runtime.antigravityCheckFailed':'runtime.unavailableConnection';
 }
}

export function botSessionStatusKey(state:SetupState,session:BotSession,selected:boolean):MessageKey {
 if(!selected)return 'runtime.chooseConnection';
 if(state.state!=='ready')return setupStatusKey(state);
 if(!session)return 'runtime.statusUnknown';
 switch(session.connection){
  case 'ready':return 'runtime.connected';
  case 'connecting':return 'runtime.connecting';
  case 'login':return signInStatus(state);
  case 'offline':return 'runtime.sessionUnavailable';
  default:return 'runtime.statusUnknown';
 }
}

export function modelSourceStatus(state:SetupState|undefined, pendingOrFailed:boolean) {
 if (!state || pendingOrFailed || state.loginPending || state.catalogStale || state.catalogRefreshing) return 'settings.connectionUnknown';
 switch (state.state) {
  case 'ready': return 'runtime.connected';
  case 'missing':
  case 'login': return 'runtime.notConnected';
  default: return 'settings.connectionUnknown';
 }
}
