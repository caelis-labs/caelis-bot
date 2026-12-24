import {recoverRead} from '../../read-recovery';
import {Recovery} from '../../SurfaceBoundary';
import {presentationWarning} from '../../presentation-warning';
import appIcon from '../../../../internal/desktop/assets/app-icon.png';
import type { ModelOption } from '../../backend/contract';
import { ModelParameters, ModelRows } from './ModelPicker';
import type { ModelSelection } from './types';
import { chooseModel, onboardingEffort, modelDescription, customConnectionReady } from './state';
import { ProviderLogo, providerNames } from './OnboardingProviders';
import {connectModels} from './connect-models';
import { SettingsSelect } from '../../SettingsSelect';
import { useEffectEvent, useEffect, useId, useRef, useState } from 'react';
import type { APIKeyOptions, ConnectAction, ConnectChoice, ConnectionCatalog, ConnectionFlow, ConnectionKind, FlowInput, RuntimeSettingsClient } from './types';
import { acceptConnectionProgress, messageOf, safeWebURL } from './state';
import { localMagpie } from './gateway';
import { SettingsPage } from './SettingsPage';
import { SettingsDialog } from './SettingsDialog';
import { useI18n } from '../../i18n';
import { SettingsChevron } from '../../SettingsIcons';
import { SetupButton, SetupLoading } from '../../SetupLoading';
import {isWebSurface} from '../../transport';
import {DeviceCode} from './DeviceCode';

function FieldHelpTip({label,text}:{label:string;text:string}) {
 const tipID=useId(),[open,setOpen]=useState(false);
 const nativePopover=typeof HTMLElement!=='undefined'&&typeof HTMLElement.prototype.showPopover==='function';
 const buttonProps=nativePopover?({popoverTarget:tipID,popoverTargetAction:'toggle',interestfor:tipID} as Record<string,string>):{};
 const tooltipProps=nativePopover?({popover:'auto'} as Record<string,string>):{hidden:!open};
 return <span className="provider-field-help-wrap"><button type="button" className="provider-field-help" aria-label={label} aria-expanded={open} {...buttonProps} onClick={!nativePopover?()=>setOpen(value=>!value):undefined}>?</button><span id={tipID} role="tooltip" className="provider-field-tooltip" {...tooltipProps} onToggle={event=>setOpen((event.currentTarget as HTMLElement).matches(':popover-open'))}>{text}</span></span>;
}

import {friendlyModel,connectedModels} from './model-label';
import type {RuntimeConnectionGroup} from '../../backend/contract';
const failureKeys={
 expired:'connections.authExpired',cancelled:'connections.authCancelled',
 configurationChanged:'connections.configurationChanged',updateRequired:'connections.updateRequired',
 accountStorage:'connections.accountStorage',callbackUnavailable:'connections.callbackUnavailable',
 catalogUnavailable:'connections.catalogUnavailable',noNewModels:'connections.noNewModels',signInFailed:'connections.signInFailed',
} as const;
const emptyCatalog: ConnectionCatalog = { choices: [], unavailable: '' };
export function ConnectionWizard({ groups=[],client, onClose, onConnected,active=true,inline=false,initialKind='api-key',initialChoice,hideHeader=false,onboarding=false,onBusyChange }: { groups?:RuntimeConnectionGroup[];onboarding?:boolean; onBusyChange?:(busy:boolean)=>void; hideHeader?:boolean; client: RuntimeSettingsClient; onClose: () => void; onConnected: (model?:string, parameters?:ModelSelection) => Promise<void>;active?:boolean;inline?:boolean;initialKind?:ConnectionKind;initialChoice?:string }) {
 const { t, date } = useI18n();
 const actionFailed=useEffectEvent(()=>t('runtime.actionFailed'));
 const [edited,setEdited]=useState(false);
 const [kind, setKind] = useState<ConnectionKind>(initialKind), [catalog, setCatalog] = useState(emptyCatalog), [choice, setChoice] = useState<ConnectChoice | null>(null);
 const [parameters,setParameters]=useState<ModelSelection>({model:'',effort:'',serviceTier:''});
 const [selectedModels,setSelectedModels]=useState<string[]>([]),[completedModels,setCompletedModels]=useState<string[]>([]);
 const [options, setOptions] = useState<APIKeyOptions>({ endpoints: [], models: [] });
 const [contextWindow, setContextWindow] = useState(''), [maxOutput, setMaxOutput] = useState(''), [imageInput, setImageInput] = useState(false), [reasoningLevels, setReasoningLevels] = useState('');
 const [baseUrl, setBaseUrl] = useState(''), [model, setModel] = useState(''), [apiKey, setAPIKey] = useState(''), [command, setCommand] = useState('');
 const [flow, setFlow] = useState<ConnectionFlow | null>(null), [code, setCode] = useState(''), [method, setMethod] = useState(''), [destination, setDestination] = useState(''), [manual, setManual] = useState(false);
 const [loading, setLoading] = useState(true), [busy, setBusy] = useState(false), [error, setError] = useState(''), [canceling, setCanceling] = useState(false), [now, setNow] = useState(Date.now()), [optionsRefresh, setOptionsRefresh] = useState(0);
 const [optionsFor,setOptionsFor]=useState('');
 const successfulOptions=useRef('');
 const [optionsFailed,setOptionsFailed]=useState(false);
 const [search,setSearch]=useState('');
 const [choosing,setChoosing]=useState(false);
 const [catalogAttempt,setCatalogAttempt]=useState(0),[catalogFailed,setCatalogFailed]=useState(false);
 useEffect(()=>{if(flow?.stage==='complete')setEdited(false)},[flow?.stage]);
 const optionsClient=useRef(client);
 const [accountModels,setAccountModels]=useState<ConnectionFlow['models']>([]);
 const reportBusy=useEffectEvent((value:boolean)=>onBusyChange?.(value));
 useEffect(()=>{if(!active||!edited)return;const guard=(event:Event)=>event.preventDefault();window.addEventListener('settings-navigate',guard);return()=>window.removeEventListener('settings-navigate',guard)},[active,edited]);
 const navigationBusy=busy||canceling||!!flow&&!['complete','failed','unknown'].includes(flow.stage);
 useEffect(()=>{reportBusy(navigationBusy);return()=>reportBusy(false)},[navigationBusy]);
 const alive = useRef(true), working = useRef(false), serial = useRef(0), abort = useRef<AbortController | null>(null), optionsSerial = useRef(0), modelListID = useId(), endpointListID = useId();
 useEffect(() => { const clear = () => { setAPIKey(''); setCode(''); }; window.addEventListener('settings-close', clear); return () => window.removeEventListener('settings-close', clear); }, []);
 useEffect(() => { alive.current = true; return () => { alive.current = false; serial.current++; abort.current?.abort(); }; }, []);
 useEffect(() => {
  let valid = true; const controller=new AbortController();
  setLoading(true);setCatalogFailed(false);setCatalog(emptyCatalog);setChoice(null);setFlow(null);setAPIKey('');setOptionsFor('');setError('');flowStarted.current=false;
  void recoverRead(async()=>{
   const value=await client.catalog(inline&&!onboarding&&kind==='agent'?'installed-agent':kind);
   if(value.unavailable||!value.choices.length||initialChoice&&!value.choices.some(c=>c.id===initialChoice))throw new Error('catalog_unavailable');
   return value;
  },controller.signal).then(value=>{
   if(!valid)return;setCatalog(value);
   const found=value.choices.find(c=>c.id===initialChoice);
   if(found){setChoice(found);setBaseUrl(found.id==='magpie'?'http://127.0.0.1:3425/v1':'');}
  }).catch(()=>{if(valid){setCatalogFailed(true);presentationWarning('background_read_failed');}}).finally(()=>{if(valid)setLoading(false);});
  return()=>{valid=false;controller.abort();};
 },[client,kind,initialChoice,catalogAttempt]);
 useEffect(() => {
  if (!choice || kind !== 'api-key') return;
  const key=`${choice.id}:${baseUrl}:${optionsRefresh}`;
  if(optionsClient.current===client&&optionsFor===key)return;
  const seq = ++optionsSerial.current;
  setLoading(true); setOptionsFailed(false); setError('');
  const timer = window.setTimeout(() => { void recoverRead(()=>client.apiKeyOptions(choice.id, baseUrl)).then(value => {
   if (!alive.current || seq !== optionsSerial.current) return;
   setOptions(value);
   successfulOptions.current=JSON.stringify([choice.id,baseUrl||value.endpoints[0]?.value||'']);
   optionsClient.current=client;
   setOptionsFor(`${choice.id}:${baseUrl||value.endpoints[0]?.value||''}:${optionsRefresh}`);
   if (!baseUrl && value.endpoints[0]?.value) setBaseUrl(value.endpoints[0].value);
  }).catch(() => { if (alive.current && seq === optionsSerial.current) { setOptionsFor(key); if(successfulOptions.current!==JSON.stringify([choice.id,baseUrl]))setOptions({endpoints:[],models:[]}); setOptionsFailed(true); } }).finally(() => { if (alive.current && seq === optionsSerial.current) setLoading(false); }); }, choice.custom&&baseUrl?300:0);
  return () => { clearTimeout(timer); optionsSerial.current++; };
 }, [client, choice, kind, baseUrl, optionsRefresh]);
 useEffect(() => {
  if (!active||!flow?.authorization?.expiresAt) return;
  const deadline=Date.parse(flow.authorization.expiresAt);
  const current=Date.now();
  setNow(current);
  if(!(deadline>current))return;
  const timer=window.setTimeout(()=>setNow(Date.now()),deadline-current);
  return ()=>window.clearTimeout(timer);
 }, [active,flow?.authorization?.expiresAt]);
 const expired = !!flow?.authorization?.expiresAt && Date.parse(flow.authorization.expiresAt) <= now;
 const builtinProvider=kind==='api-key'&&['deepseek','xiaomi'].includes(choice?.id||'');
 const gateway = choice?.id === 'magpie';
 const ollama=choice?.id==='ollama';
 const multipleModels=builtinProvider||gateway||ollama;
 const localGateway = localMagpie(choice?.id, baseUrl);
 const reuseAuth = options.endpoints.some(endpoint => endpoint.value === baseUrl && endpoint.reuseAuth);
 const settings=!onboarding;
 const chatGPT=kind==='account'&&choice?.id==='chatgpt';
 const connected=connectedModels(groups,kind,choice?.id||'',baseUrl);
 const existing=connected.map(m=>m.model);
 const withExisting=(items:{model:string;name:string}[])=>[
  ...connected.filter(m=>kind!=='agent'&&!items.some(item=>item.model===m.model)),...items
 ];
 const filter=(m:{model:string;name:string})=>[m.name,m.model].some(v=>v.toLowerCase().includes(search.trim().toLowerCase()));
 const searchField=settings&&<div className="profile-tools"><input type="search" aria-label={t('settings.modelSearch')} placeholder={t('settings.modelSearch')} value={search} onChange={e=>setSearch(e.target.value)}/></div>;
 const pickModels=settings&&multipleModels&&choosing;
 const needsKey=!ollama&&!reuseAuth&&!localGateway&&!apiKey.trim();
 const readyForModels=!optionsFailed&&!!baseUrl&&safeWebURL(baseUrl)&&!needsKey&&(options.models.length>0||connected.length>0);
 const validModel=multipleModels
  ?selectedModels.length>0&&selectedModels.every(id=>!existing.includes(id)&&options.models.some(m=>m.value===id))
  :!!model.trim();

 const select = (value: ConnectChoice) => { setChoice(value); setSelectedModels([]);setCompletedModels([]); setBaseUrl(value.id === 'magpie' ? 'http://127.0.0.1:3425/v1' : ''); setModel(''); setCommand(''); setContextWindow(''); setMaxOutput(''); setImageInput(false); setReasoningLevels(''); setAPIKey(''); setError(''); };
 const observe = (seq: number, update: ConnectionFlow) => {
  if (!alive.current || seq !== serial.current) return;
  setFlow(current => acceptConnectionProgress(current, update));
  if (update.installation) setDestination(current => current || update.installation!.destination);
  if (update.stage !== 'authorization' || !update.authorization?.canSubmit) setCode('');
 };
 const detailsReady = !choice || customConnectionReady(kind,choice,command,contextWindow,maxOutput);
 const run = async (action?: ConnectAction, input: FlowInput = {}) => {
  if (working.current || !choice) return;
  if (!flow && !detailsReady) return;
  abort.current?.abort();
  const seq = ++serial.current, controller = new AbortController(); abort.current = controller;
  working.current = true; setBusy(true); setError('');
  // Secret drafts are only write arguments. Never put them in a flow snapshot,
  // URL, local storage, logs, operation key or a retry closure.
  const secret = localGateway && !reuseAuth ? 'magpie' : apiKey; setAPIKey(''); setCode('');
  try {
   if(multipleModels&&!flow&&!action){
    const next=await connectModels(client,{kind,choice:choice.id,baseUrl,apiKey:secret},selectedModels,controller.signal,update=>observe(seq,update),id=>{if(alive.current&&seq===serial.current)setCompletedModels(old=>[...old,id])});
    observe(seq,next);return;
   }
   const next = flow && action ? await client.advanceConnection(flow, action, input, controller.signal, value => observe(seq, value)) :
    await client.startConnection({ kind, choice: choice.id, ...(choice.custom ? { command } : {}), ...(kind === 'api-key' ? { baseUrl, model, apiKey: secret, ...(choice.id==='custom' ? { contextWindowTokens: Number(contextWindow), maxOutputTokens: Number(maxOutput), imageInput, reasoningLevels: reasoningLevels.split(',').map(s => s.trim()).filter(Boolean) } : {}) } : {}) }, controller.signal, value => observe(seq, value));
   observe(seq, next);
  } catch {
   if (alive.current && seq === serial.current && !controller.signal.aborted) {
    setFlow(current => {
     if(!multipleModels&&current?.stage==='complete')return current;
     if(action==='refresh'&&current)return {...current,observationUnavailable:true};
     return { ...(!multipleModels?current:null), id: multipleModels ? '' : current?.id || '', revision: multipleModels ? '' : current?.revision || '', sequence: multipleModels ? 0 : current?.sequence || 0, stage: 'unknown', title: t('connections.unknownResultTitle'), message: t('connections.unknownResultMessage') };
    });
   }
  } finally { if (alive.current && seq === serial.current) { working.current = false; setBusy(false); } }
 };
 useEffect(()=>{if(flow?.stage==='models'){setAccountModels(flow.models||[]);setModel(current=>flow.models?.some(m=>m.id===current&&!existing.includes(m.id))?current:flow.models?.find(m=>!existing.includes(m.id))?.id||'')}},[flow?.stage,flow?.models]);
 const startFlow = useEffectEvent(() => { void run(); });
 const flowStarted = useRef(false);
 useEffect(() => {
  if ((onboarding&&kind==='account'&&!chatGPT||inline&&!onboarding&&kind==='agent'&&initialChoice) && choice && !loading && !flowStarted.current) {
   flowStarted.current = true;
   startFlow();
  }
 }, [onboarding, inline, initialChoice, kind, choice, loading]);
 const selectedID=selectedModels[0]||model;
 const [discoveredParameters,setDiscoveredParameters]=useState<{id:string;value:ModelOption|null}|null>(null);
 const selectedCapability=flow?.models?.find(m=>m.id===selectedID)?.parameters||options.models.find(m=>m.value===selectedID)?.parameters||(discoveredParameters?.id===selectedID?discoveredParameters.value:null);
 useEffect(()=>{
  if(onboarding&&multipleModels&&!loading&&!flow)setSelectedModels(current=>options.models.some(m=>m.value===current[0])?current:options.models.length?[options.models[0].value]:[]);
 },[onboarding,multipleModels,loading,flow,options.models]);
 useEffect(()=>{
  setParameters(current=>{
   const defaults=selectedCapability?chooseModel(selectedCapability):{model:selectedID,effort:'',serviceTier:''};
   return {...defaults,model:selectedID,effort:current.effort&&selectedCapability?.efforts.includes(current.effort)?current.effort:onboarding?onboardingEffort(selectedCapability?.efforts||[]):defaults.effort,serviceTier:current.model===selectedID&&selectedCapability?.serviceTiers.some(t=>t.id===current.serviceTier)?current.serviceTier:''};
  });
 },[selectedID,selectedCapability,onboarding]);
 useEffect(()=>{
  if(!onboarding||!choice||!selectedID||selectedCapability||!client.modelParameters)return;
  let valid=true;
  void client.modelParameters(choice.id,baseUrl,selectedID).then(value=>{if(valid)setDiscoveredParameters({id:selectedID,value})}).catch(()=>{if(valid)setDiscoveredParameters({id:selectedID,value:null})});
  return()=>{valid=false;};
 },[client,onboarding,choice,baseUrl,selectedID,selectedCapability]);
 const modelParameters=<ModelParameters model={selectedCapability||undefined} value={parameters} disabled={busy||loading||onboarding&&flow?.stage==='complete'} onChange={patch=>setParameters(current=>({...current,...patch}))}/>;
 const parameterControls=modelParameters;
 const finish = async () => {
  if(onboarding){
   try{setBusy(true);await onConnected(selectedModels[0]||model,parameters)}
   catch(e){setError(messageOf(e,actionFailed()))}
   finally{if(alive.current)setBusy(false)}
   return;
  }
  if(!inline)onClose();
  if(!inline||flow?.stage==='complete'||completedModels.length)await onConnected();
  else onClose();
 };
 const completed = useRef(false);
 useEffect(()=>{if((onboarding||inline)&&flow?.stage==='complete'&&!busy&&!completed.current){completed.current=true;void finish();}},[onboarding,inline,flow?.stage,busy]);
 const cancel = async () => {
  if (canceling) return;
  if (!flow?.id || ['complete', 'failed', 'unknown'].includes(flow.stage)) { if(onboarding)onClose();else await finish(); return; }
  setCanceling(true); setError('');
  try {
   await client.cancelConnection(flow);
   serial.current++; abort.current?.abort(); setCode(''); onClose();
  } catch { if (alive.current) setError(t('connections.cancelNotConfirmed')); }
  finally { if (alive.current) setCanceling(false); }
 };
 const open = async (url: string) => { if (!safeWebURL(url)) { setError(t('connections.invalidUrl')); return; } try { await client.openURL(url); } catch { setError(t('connections.cannotOpenBrowser')); } };
 const close = () => {
  if(pickModels&&!flow){setChoosing(false);setSearch('');return}
  setAPIKey('');setCode('');
  if(!flow)onClose();else void cancel();
 };
 const Surface = inline ? SettingsPage : SettingsDialog;
 const authorization=flow&&['authorization','unknown'].includes(flow.stage)?flow.authorization:undefined;
 const oauthPage = onboarding && !!authorization;
 const completing=onboarding&&flow?.stage==='complete';
 const submitting=busy||completing&&!error;
 const keepAPIForm=onboarding&&kind==='api-key'&&!!flow&&['preparing','complete'].includes(flow.stage);
 const showModels=flow?.stage==='models'||completing&&kind==='account';
 const modelChoices=completing?accountModels:flow?.models;
 if(onboarding&&!flow&&!error&&(!choice&&loading||choice&&kind==='api-key'&&!optionsFor.startsWith(`${choice.id}:`)))return <SetupLoading/>;
 if(onboarding&&kind==='account'&&!catalogFailed&&!error&&(loading||busy&&!flow||flow?.stage==='preparing'))return <SetupLoading/>;
 return <Surface hideHeader={hideHeader} className={`provider-connection${onboarding ? ' onboarding-connection' : ''}${oauthPage ? ' provider-oauth-page' : ''}`} title={(onboarding||chatGPT)&&choice?<span className="provider-brand-title"><ProviderLogo id={choice.id}/>{providerNames[choice.id]||(choice.id==='custom'?t('runtime.providerCustom'):choice.name)}</span>:(flow&&!['failed','unknown'].includes(flow.stage)?flow.title:'')||((inline&&choice)?providerNames[choice.id]||choice.name:t('connections.addConnection'))} description={chatGPT||inline||flow?.stage==='failed'||flow?.stage==='unknown'||flow?.stage==='complete'?undefined:flow?.message || undefined} busy={busy || canceling} onClose={close}><div data-settings-dirty={edited} onChangeCapture={event=>{if(!(event.target instanceof HTMLInputElement&&event.target.type==='search'))setEdited(true)}}>
  {settings&&inline&&<div className="profile-header"><button className="text-action" disabled={busy||canceling} onClick={close}>‹ {t('settings.setupBack')}</button><strong>{pickModels?t('settings.selectManyModels'):showModels?t('connections.selectModel'):choice&&(providerNames[choice.id]||choice.name)}</strong></div>}
  {onboarding&&!oauthPage&&flow&&!['preparing','models','complete','failed','unknown'].includes(flow.stage)&&flow.message&&<p className="settings-note" role="status">{flow.message}</p>}
  {(!flow||keepAPIForm) && <>
   {!choice && !inline && <div className="runtime-segments" aria-label={t('connections.connectionTypeAria')}>{(onboarding ? ['api-key','account'] as const : ['api-key','account','agent'] as const).map(value=><button key={value} disabled={busy} aria-pressed={kind===value} onClick={()=>setKind(value)}>{t(value==='api-key'?'connections.modelService':value==='account'?'connections.accountLogin':'connections.externalAgent')}</button>)}</div>}
   {loading && !choice && <p role="status">{t('connections.loadingChoices')}</p>}

   {!loading && !catalog.unavailable && !catalog.choices.length && <p className="settings-note">{t('connections.noChoices')}</p>}
   {!choice ? <div className="runtime-connect-catalog">{[...catalog.choices].sort((a,b)=>Number(b.id==='magpie')-Number(a.id==='magpie')).map(c => <button key={c.id} disabled={busy} onClick={() => select(c)}><ProviderLogo id={c.id}/><span><strong>{providerNames[c.id] || c.name}</strong>{c.id==='magpie'&&<small>{t('connections.magpieHint')}</small>}</span><SettingsChevron/></button>)}</div> : <>
    {!inline && !initialChoice && <><button className="text-action" disabled={busy} onClick={() => { optionsSerial.current++; setLoading(false); setChoice(null); setAPIKey(''); setError(''); }}>{t('connections.backToChoices')}</button>
    {!onboarding&&<h3 className="runtime-connect-choice">{providerNames[choice.id] || (choice.id==='custom'?t('runtime.providerCustom'):choice.name)}</h3>}</>}
    {chatGPT&&<p className="settings-note">{t('runtime.providerHintChatGPT')}</p>}
    {choice.custom && kind==='agent' && <label className="provider-command">{t('connections.startCommand')}<input disabled={busy} value={command} onChange={e => setCommand(e.target.value)} placeholder={t('connections.startCommandPlaceholder')}/></label>}
    {onboarding&&kind==='api-key'&&reuseAuth&&<p className="provider-saved-credentials">{t('settings.setupSavedCredentials')}</p>}
    {kind === 'api-key' ? <div className={onboarding?`provider-config-group${choice.id==='custom'?' provider-custom-config':''}`:'provider-settings-config'}>
     {!pickModels&&builtinProvider&&<>
      {choice.id==='xiaomi'&&<div className="provider-plan-row"><span>{t('runtime.billingMode')}</span><div className="runtime-segments provider-plan-switch" aria-label="MiMo">{options.endpoints.map(endpoint=><button key={endpoint.value} disabled={busy||loading||onboarding&&flow?.stage==='complete'} aria-pressed={baseUrl===endpoint.value} onClick={()=>{setBaseUrl(endpoint.value);setAPIKey('');setSelectedModels([]);}}>{/token.plan/i.test(endpoint.value+' '+endpoint.name)?'Token Plan':t('runtime.payAsYouGo')}</button>)}</div></div>}
      {!reuseAuth&&<label className="provider-key-row"><span>{t('connections.apiKey')}</span><input aria-label={t('connections.apiKey')} disabled={busy||loading||onboarding&&flow?.stage==='complete'} type="password" autoComplete="off" spellCheck={false} value={apiKey} onChange={e=>setAPIKey(e.target.value)} placeholder={t('connections.enterApiKey')}/></label>}
     </>}

     {!pickModels&&!builtinProvider&&<label>{t(gateway?'runtime.gatewayAddress':'connections.serviceUrl')}<input type="url" list={endpointListID} disabled={busy} value={baseUrl} onChange={e => { setBaseUrl(e.target.value); setAPIKey(''); setModel('');setSelectedModels([]); }} placeholder="https://api.example.com/v1"/><datalist id={endpointListID}>{options.endpoints.map(endpoint => <option key={endpoint.value} value={endpoint.value}>{endpoint.name}</option>)}</datalist></label>}
     {onboarding&&multipleModels?<><ModelRows models={options.models.map(m=>({model:m.value,name:friendlyModel(m.name||m.value)}))} value={selectedModels[0]||''} pending={loading} disabled={busy||loading||completing} onSelect={id=>setSelectedModels([id])}/>{parameterControls}</>:multipleModels?pickModels&&<>{searchField}<ModelRows models={withExisting(options.models.map(m=>({model:m.value,name:friendlyModel(m.name||m.value)}))).filter(filter)} value="" selected={selectedModels} unavailable={existing} disabled={busy||loading} onSelect={id=>setSelectedModels(old=>old.includes(id)?old.filter(v=>v!==id):[...old,id])}/></>:<label>{t('connections.model')}{gateway ? <SettingsSelect centered={onboarding} disabled={busy || loading} value={model} onChange={e=>setModel(e.target.value)}><option value="">{t(loading?'common.loading':'connections.selectModel')}</option>{options.models.map(m=><option key={m.value} value={m.value} title={m.value} data-description={modelDescription(m.parameters?.description,m.value,m.name,friendlyModel(m.name||m.value))}>{onboarding?friendlyModel(m.name||m.value):m.name}</option>)}</SettingsSelect> : <input disabled={busy || loading} value={model} list={modelListID} onChange={e => setModel(e.target.value)} placeholder={t('runtime.modelIdPlaceholder')}/>}<datalist id={modelListID}>{options.models.map(m => <option key={m.value} value={m.value} title={m.value} data-description={modelDescription(m.parameters?.description,m.value,m.name,friendlyModel(m.name||m.value))}>{onboarding?friendlyModel(m.name||m.value):m.name}</option>)}</datalist></label>}
     {!pickModels && gateway && !onboarding && !optionsFailed && options.models.length>0 && <div className="gateway-catalog-status">{!loading&&!error&&!options.models.length&&<p role="status">{t('connections.gatewayEmpty')}</p>}<button className="text-action" disabled={busy||loading||onboarding&&flow?.stage==='complete'} onClick={()=>setOptionsRefresh(n=>n+1)}>{t('runtime.recheck')}</button></div>}
     {!pickModels&&!builtinProvider&&!(onboarding&&reuseAuth)&&!ollama&&(!gateway || !reuseAuth && !localGateway) && <label>{t('connections.apiKey')}{reuseAuth && <small>{t('connections.reuseAuthHint')}</small>}<input disabled={busy} type="password" autoComplete="off" spellCheck={false} value={apiKey} onChange={e => setAPIKey(e.target.value)} placeholder={reuseAuth ? t('connections.handledByCaelis') : t('connections.enterApiKey')}/></label>}
     {choice.id==='custom' && <>
      <label>{t('connections.contextWindowTokens')}<div className="provider-token-field"><input disabled={busy} aria-label={t('connections.contextWindowTokens')} type="number" min="1" step="1" required value={contextWindow} onChange={e=>setContextWindow(e.target.value)} placeholder="131072"/><FieldHelpTip label={t('runtime.contextTokensHelp')} text={t('runtime.contextTokensHelp')}/></div></label>
      <label>{t('connections.maxOutputTokens')}<div className="provider-token-field"><input disabled={busy} aria-label={t('connections.maxOutputTokens')} type="number" min="1" step="1" required value={maxOutput} onChange={e=>setMaxOutput(e.target.value)} placeholder="32768"/><FieldHelpTip label={t('runtime.outputTokensHelp')} text={t('runtime.outputTokensHelp')}/></div></label>
      <label>{t('connections.reasoningLevels')}<input disabled={busy} value={reasoningLevels} onChange={e=>setReasoningLevels(e.target.value)} placeholder={t('runtime.customReasoningPlaceholder')}/></label>
      <div className="provider-plan-row"><span>{t('connections.imageInput')}</span><div className="runtime-segments provider-plan-switch"><button disabled={busy} aria-pressed={!imageInput} onClick={()=>setImageInput(false)}>{t('runtime.imageNo')}</button><button disabled={busy} aria-pressed={imageInput} onClick={()=>setImageInput(true)}>{t('runtime.imageYes')}</button></div></div>
     </>}

    </div> : null}
    {!(onboarding&&kind==='account'&&!chatGPT||settings&&inline&&kind==='agent')&&<div className="setup-end provider-config-footer">
     {onboarding&&gateway&&!optionsFailed&&options.models.length>0&&<button className="text-action" disabled={busy||loading||completing} onClick={()=>setOptionsRefresh(n=>n+1)}>{t(loading?'common.loading':'runtime.refreshModels')}</button>}
     {settings&&multipleModels&&!choosing
      ?<SetupButton className="primary" disabled={busy||loading||!readyForModels} onClick={()=>setChoosing(true)}>{t('settings.setupNext')}</SetupButton>
      :<SetupButton className="primary" busy={onboarding&&submitting}
       disabled={busy||loading||!completing&&(!detailsReady||kind==='api-key'&&(!validModel||!safeWebURL(baseUrl)||needsKey))}
       onClick={()=>completing?void finish():void run()}>
       {settings&&busy?t('connections.preparing'):chatGPT?t('runtime.loginWithChatGPT'):kind==='account'?t('connections.continueLogin'):kind==='agent'?t('connections.checkAgent'):t(onboarding?(reuseAuth?'settings.setupNext':'settings.setupConnectAndContinue'):'connections.connect')}
      </SetupButton>}
    </div>}
   </>}
  </>}

  {!onboarding&&completedModels.length>0&&<p className="settings-note" role="status">{t('settings.providerConnectedModels',{models:completedModels.map(id=>options.models.find(m=>m.value===id)?.name||id).join('、')})}</p>}
  {!onboarding&&flow?.stage === 'preparing' && <p className="settings-note" role="status">{t('connections.waitingLocalCaelis')}</p>}
  {flow?.stage === 'launcher' && <><div className="runtime-connect-catalog">{flow.launchers?.map(launcher => <button disabled={busy} key={launcher.id} onClick={() => void run('choose-launcher', { launcher: launcher.id })}><span><strong>{launcher.name || launcher.id}</strong><small>{launcher.description}</small></span><SettingsChevron/></button>)}</div></>}
  {flow?.stage === 'installation' && flow.installation && <>
   <div className="runtime-install-details"><strong>{flow.installation.platform}</strong>{flow.installation.source && <><p>{t('connections.installSource')}</p><button className="text-action runtime-url" onClick={() => void open(flow.installation!.source)}>{flow.installation.source}</button></>}</div>
   <label>{t('connections.installDirectory')}<input value={destination} disabled={busy} onChange={e => setDestination(e.target.value)}/></label>
   <p className="settings-note">{flow.installation.canInstall ? t('connections.canInstallHint') : t('connections.manualInstallHint')}</p>
   <button className="text-action" disabled={busy} onClick={() => setManual(!manual)}>{manual ? t('connections.hideManualInstructions') : t('connections.manualInstall')}</button>
   {(manual || !flow.installation.canInstall) && <pre className="runtime-install-instructions">{flow.installation.instructions}</pre>}
   <div className="setup-end"><button disabled={busy} onClick={() => void run('check-installation', { destination })}>{t('connections.checkInstallation')}</button>{!manual && <button className="primary" disabled={busy || !destination.trim() || !flow.installation.canInstall} onClick={() => void run('install', { destination })}>{busy ? t('connections.installing') : t('connections.installAndContinue')}</button>}</div>
  </>}
  {flow?.stage === 'auth-method' && <>
   <fieldset disabled={busy} className="runtime-auth-methods"><legend>{t('connections.chooseAuthMethod')}</legend>{flow.methods?.map(m => <label key={m.id}><input type="radio" name="runtime-auth-method" value={m.id} checked={method === m.id} disabled={!m.available} onChange={() => setMethod(m.id)}/><span><strong>{m.name}</strong><small>{m.reason || m.description}</small></span></label>)}</fieldset>
   <div className="setup-end"><SetupButton className="primary" busy={onboarding&&busy} disabled={busy || !flow.methods?.some(m => m.id === method && m.available)} onClick={() => void run('authenticate', { method })}>{t('connections.continueAuth')}</SetupButton></div>
  </>}
  {authorization && <section className={oauthPage?'onboarding-oauth':'runtime-authorization'} aria-label={t('connections.oauthTitle',{provider:choice?.id==='grok'?'Grok':'ChatGPT'})}>
   {oauthPage&&<><img className="onboarding-oauth-app-icon" src={appIcon} alt="Caelis Bot"/><h1>{t('connections.oauthTitle',{provider:choice?.id==='grok'?'Grok':'ChatGPT'})}</h1></>}
   <p className={oauthPage?'setup-lead':'settings-note'} role="status">{t(expired?'connections.authExpired':flow?.stage==='unknown'?'connections.authResultUnconfirmed':flow?.observationUnavailable?'connections.authObservationUnavailable':'connections.completeAuthInBrowser')}</p>
   {!expired&&authorization.userCode&&<DeviceCode key={flow?.id} code={authorization.userCode}/>}
   {!expired&&<div className="authorization-primary"><button className="primary" disabled={!safeWebURL(authorization.url)} onClick={()=>void open(authorization.url)}>{t('connections.openLoginPage')}</button>
    {!chatGPT&&<p className="runtime-url">{authorization.url}</p>}</div>}
   {authorization.expiresAt&&!expired&&<p className="settings-note authorization-expiry">{t('connections.validUntil',{time:date(new Date(authorization.expiresAt),{hour:'numeric',minute:'2-digit',second:'2-digit'})})}</p>}
   {authorization.inputLabel&&!expired&&flow?.stage==='authorization'&&<details className="oauth-manual"><summary>{t('connections.oauthManual')}</summary><form onSubmit={e=>{e.preventDefault();if(authorization.canSubmit)void run('submit-code',{code});}}><label>{t('connections.oauthResponse')}<input type="password" autoComplete="off" spellCheck={false} value={code} disabled={busy||!authorization.canSubmit} onChange={e=>setCode(e.target.value)}/></label><SetupButton busy={busy} disabled={busy||!code.trim()||!authorization.canSubmit}>{t('connections.submitAuthInfo')}</SetupButton></form></details>}
   <div className="authorization-secondary"><SetupButton className="text-action" busy={busy} disabled={busy||canceling} onClick={()=>void run('refresh')}>{t('connections.checkAuthStatus')}</SetupButton>
    {flow?.stage!=='unknown'&&<button className="text-action" disabled={canceling} onClick={()=>void cancel()}>{t(canceling?'connections.canceling':'connections.cancelConnection')}</button>}</div>
  </section>}
  {showModels && <><div className={onboarding?'provider-config-group':undefined}>{searchField}<ModelRows unavailable={existing} models={withExisting((modelChoices||[]).map(m=>({model:m.id,name:kind==='agent'?(m.name||m.id):friendlyModel(m.name||m.id)}))).filter(filter)} value={model} disabled={busy||completing} onSelect={setModel}/>{onboarding&&parameterControls}</div><div className="setup-end"><SetupButton className="primary" busy={onboarding&&submitting} disabled={busy || existing.includes(model) || !modelChoices?.some(m => m.id === model)} onClick={() => completing?void finish():void run('connect', { model })}>{t(onboarding?'settings.setupNext':'connections.connectModel')}</SetupButton></div></>}

  {flow && (!inline||flow.stage!=='complete') && ['complete', 'failed', 'unknown'].includes(flow.stage) && <div className="setup-end">{flow.stage === 'unknown' && !authorization && flow.id && <button disabled={busy} onClick={() => void run('refresh')}>{t('connections.reconcileResult')}</button>}<button className={flow.stage === 'complete' ? 'primary' : ''} disabled={busy} onClick={() => flow.stage!=='complete'&&onboarding?onClose():void finish()}>{flow.stage === 'complete' ? t('connections.done') : t('connections.closeAndRefresh')}</button></div>}
  {!inline&&!onboarding&&!authorization&&flow?.id && !['complete', 'failed', 'unknown'].includes(flow.stage) && <button className="text-action" disabled={canceling} onClick={() => void cancel()}>{canceling ? t('connections.canceling') : t('connections.cancelConnection')}</button>}
  {settings&&builtinProvider&&!loading&&!flow&&!optionsFailed&&!options.models.length&&!existing.length&&<p className="settings-note">{t('runtime.noModelsFound')}</p>}
  {!flow&&!loading&&!pickModels&&(optionsFailed||gateway&&!!optionsFor&&!options.models.length&&!existing.length)&&<div className="gateway-read-notice" role="status">
   <p>{t(optionsFailed?'connections.gatewayUnavailable':'connections.gatewayNoModels')}{isWebSurface()&&gateway&&localGateway&&<> {t('connections.gatewayServerAddress')}</>}</p>
   <button type="button" onClick={()=>setOptionsRefresh(n=>n+1)}>{t('settings.runtimeTryAgain')}</button>
  </div>}
  {catalogFailed&&<Recovery message={t('runtime.actionFailed')} onRetry={()=>setCatalogAttempt(v=>v+1)}/>}
  {error&&!catalogFailed&&<p className="settings-note" role="status">{t('runtime.actionFailed')}</p>}
  {flow&&!authorization&&['failed','unknown'].includes(flow.stage)&&<p className="settings-note" role="status">{t(flow.stage==='unknown'?'connections.unknownResultMessage':failureKeys[flow.reason as keyof typeof failureKeys]??'runtime.actionFailed')}</p>}
 </div></Surface>;
}
