import {useCodexInstallation} from './CodexInstallation';
import {Recovery} from '../../SurfaceBoundary';
import {ProviderLogo} from './OnboardingProviders';
import {useSettingsTrail,type SettingsCrumb} from '../SettingsToolbar';
import {useEffect,useMemo,useRef,useState} from 'react';
import {backend,backendRead} from '../../desktop';
import {useI18n} from '../../i18n';
import type {RuntimeConfiguration,SetupState,SetupRequest,WorkExecutionSettings} from '../../backend/contract';
import {SettingGroup,SettingRow} from '../../SettingsUI';
import {CaretUpDownIcon,SettingsChevron} from '../../SettingsIcons';
import {AntigravitySetup} from './AntigravitySetup';
import {BuiltinRuntimePanel} from './BuiltinRuntimePanel';
import {CodexRuntimePanel} from './CodexRuntimePanel';
import {ModelPicker} from './ModelPicker';
import {ModelSourceIcon} from './ModelSourceIcon';
import {SettingsPage} from './SettingsPage';
import {SettingsDialog} from './SettingsDialog';
import {getEffortName,modelUseLabel,selectionSummary} from './state';
import {ConnectionWizard} from './ConnectionWizard';
import {TeamSettings} from './TeamSettings';
import {createRuntimeSettingsClient,ConfigurationError} from './client';
import {modelSourceStatus} from './setup-status';
import {residentModelAvailable} from './onboarding-models';
import {refreshConnection,readSelections,encodeModel as encode,workerPickerValue,runtimeIDs,type RuntimeID,type RuntimeView} from './connections-loader';
import {pickerModelNames,workerPickerModels} from './worker-picker-models';
import type {ConnectionKind,ConnectChoice} from './types';

type ID=RuntimeID;
const sourceHints={caelis:'settings.connectionBuiltinHint',codex:'settings.connectionCodexHint',antigravity:'settings.connectionAntigravityHint'} as const;
type Route={page:'home'}|{page:'runtime'|'providers'|'team';id:ID}|{page:'connect';id:ID;kind:ConnectionKind;choice:string}|{page:'provider';id:ID;group:string;kind:string};
const providerName=(id:string,label:string)=>({codex:'Codex',grok:'Grok',deepseek:'DeepSeek',xiaomi:'Xiaomi MiMo',magpie:'Magpie',ollama:'Ollama',custom:'Custom'}[id]||label||id);
const decode=(value:string):[ID,string]=>JSON.parse(value);
const emptyModel={model:'',effort:'',serviceTier:''};
function connectionModels(runtime:string,options:RuntimeView['models']){
 return options.filter(m=>m.model.trim()).map(m=>({...m,name:m.name||m.model,model:encode(runtime,m.model),runtime,selector:m.model}));
}

// A label read must never supply picker options or change the saved selection.
function useSavedModelName(runtime:ID|undefined,model:string,refreshKey:number){
 const [result,setResult]=useState<{runtime:ID;model:string;name:string}>();
 useEffect(()=>{
  if(!runtime||!model)return;
  const controller=new AbortController(),{signal}=controller;
  void backendRead<RuntimeView['models']|null>(signal,'SetupModels',runtime)
   .then(options=>pickerModelNames(connectionModels(runtime,options??[])).find(m=>m.selector===model)?.name.trim())
   .catch(()=>undefined)
   .then(name=>{if(!signal.aborted)setResult({runtime,model,name:name||model})});
  return()=>controller.abort();
 },[runtime,model,refreshKey]);
 if(!runtime||!model)return model;
 return result?.runtime===runtime&&result.model===model?result.name:undefined;
}

export function ConnectionsPage({active=true,refreshKey=0}:{active?:boolean;refreshKey?:number}){
 const {t}=useI18n();
 const [route,setRoute]=useState<Route>({page:'home'}),[views,setViews]=useState<Partial<Record<ID,RuntimeView>>>({}),[failures,setFailures]=useState<Partial<Record<ID,boolean>>>({});
 const name=(id:string)=>id==='caelis'?'Caelis':id==='codex'?'Codex':views[id as ID]?.state.agentName?.trim()||(id==='antigravity'?'Antigravity':id);
 const [bot,setBot]=useState<WorkExecutionSettings>(emptyModel),[worker,setWorker]=useState<WorkExecutionSettings>(emptyModel),[botID,setBotID]=useState(''),[workerID,setWorkerID]=useState('');
 const [config,setConfig]=useState<RuntimeConfiguration|null>(null),[error,setError]=useState(''),[busy,setBusy]=useState(false);

 const [selectionFields,setSelectionFields]=useState<number[]>([]),[selectionErrors,setSelectionErrors]=useState<number[]>([]),[refreshingIDs,setRefreshingIDs]=useState<ID[]>([]);
 type Read={controller:AbortController;pending:Promise<unknown>};
 const probes=useRef(new Map<ID,Read>()), selections=useRef<Read|null>(null);
 const [detailSource,setDetailSource]=useState<ID>();
 const [editor,setEditor]=useState<{scope:'conversation'|'work';id:number}|null>(null),nextEditor=useRef(0);
 const editing=editor?.scope;
 const [providerList,setProviderList]=useState<Array<ConnectChoice&{kind:ConnectionKind}>>([]),[providerError,setProviderError]=useState('');
 const [removing,setRemoving]=useState<{id:string;name:string;action:string}|null>(null),[removeError,setRemoveError]=useState('');
 const [notice,setNotice]=useState(''),[operation,setOperation]=useState(''),[operationError,setOperationError]=useState('');
 const [codexAuthError,setCodexAuthError]=useState(false);
 const action=useRef(false),root=useRef<HTMLElement>(null),anchor=useRef<HTMLElement|null>(null);
 const id=route.page==='home'?'caelis':route.id,view=views[id];
 const refreshFailed=!!failures[id]&&!refreshingIDs.includes(id);
 const client=useMemo(()=>createRuntimeSettingsClient(backend,view?.profile??{runtime:id,cliPath:'',caelisStore:''}),[view?.profile.cliPath,view?.profile.caelisStore,id]);
 const textError=(e:unknown)=>e instanceof Error?e.message:t('runtime.actionFailed');
 const go=(next:Route)=>{if(action.current)return;setError('');setNotice('');setRoute(next);};
 const back=()=>go(route.page==='runtime'?{page:'home'}:route.page==='connect'||route.page==='provider'?{page:'providers',id}:{page:'runtime',id});
 const cancelReads=()=>{
  selections.current?.controller.abort();selections.current=null;
  for(const read of probes.current.values())read.controller.abort();
  probes.current.clear();
 };
 const refresh=async(force=false,targets:readonly ID[]=[],readSaved=true)=>{
  if(readSaved&&!selections.current){
   const controller=new AbortController(),{signal}=controller;
   const pending=readSelections((method,...args)=>backendRead(signal,method,...args),current=>{
    if(signal.aborted)return;
    setSelectionFields(old=>[...new Set([...old,...current.flatMap((r,i)=>r?.status==='fulfilled'?[i]:[])])]);
    setSelectionErrors(current.flatMap((r,i)=>r?.status==='rejected'?[i]:[]));
    if(current[0]?.status==='fulfilled')setBotID(current[0].value.hasRuntimeChoice?current[0].value.active:'');
    if(current[1]?.status==='fulfilled')setBot(current[1].value);
    if(current[2]?.status==='fulfilled'){setWorkerID(current[2].value.runtime);setWorker(current[2].value.work);}
   }).finally(()=>{if(selections.current?.controller===controller)selections.current=null;});
   selections.current={controller,pending};
  }
  await Promise.all([selections.current?.pending,...targets.map(runtime=>{
   const prior=probes.current.get(runtime);
   if(prior&&!force)return prior.pending;
   prior?.controller.abort();
   const controller=new AbortController(),{signal}=controller;
   setRefreshingIDs(ids=>ids.includes(runtime)?ids:[...ids,runtime]);
   const pending=refreshConnection((method,...args)=>backendRead(signal,method,...args),runtime,signal,force).then(result=>{
    if(signal.aborted)return;
    if(result.state.state==='unavailable'){
     setViews(v=>{
      const previous=v[runtime];
      const sameProfile=previous?.profile.cliPath===result.profile.cliPath&&previous?.profile.caelisStore===result.profile.caelisStore;
      return {...v,[runtime]:{...result,models:sameProfile?previous?.models??[]:[]}};
     });
     setFailures(v=>({...v,[runtime]:true}));
    }else{
     setViews(v=>({...v,[runtime]:result}));
     setFailures(v=>({...v,[runtime]:!!result.state.catalogStale}));
    }
   },()=>{
    if(!signal.aborted)setFailures(v=>({...v,[runtime]:true}));
   }).finally(()=>{
    if(probes.current.get(runtime)?.controller!==controller)return;
    probes.current.delete(runtime);
    setRefreshingIDs(ids=>ids.filter(id=>id!==runtime));
   });
   probes.current.set(runtime,{controller,pending});
   return pending;
  })]);
 };
 useEffect(()=>{
  const discard=()=>setEditor(null);
  window.addEventListener('settings-close',discard);
  return()=>{window.removeEventListener('settings-close',discard);cancelReads()};
 },[]);
 useEffect(()=>{
  if(!active){
   cancelReads();setRefreshingIDs([]);setEditor(null);
   return;
  }
  let live=true;
  queueMicrotask(()=>{if(live&&!action.current)void refresh(false,route.page==='home'?[]:[id]);});
  return()=>{live=false};
 },[active,refreshKey]);
 useEffect(()=>{if(active&&route.page!=='home')void refresh(false,[id],false)},[active,route.page,id]);
 useEffect(()=>{root.current?.closest('.settings-content')?.scrollTo(0,0)},[route.page]);
 const catalogueReady=!!view&&['ready','models'].includes(view.state.state);
 useEffect(()=>{
  if(!active||route.page==='home'||id!=='caelis'||!catalogueReady)return;
  const controller=new AbortController(),{signal}=controller;
  void backendRead<RuntimeConfiguration>(signal,'ProfileConfiguration',id)
   .then(v=>{if(!signal.aborted)setConfig(v)})
   .catch(()=>{if(!signal.aborted)setError(t('settings.runtimeStatusFailed'))});
  return()=>controller.abort();
 },[active,route.page,id,catalogueReady,view?.state.catalogUpdatedAt,t]);
 useEffect(()=>{
  if(!active||route.page!=='providers')return;
  let valid=true;
  setProviderList([]);setProviderError('');
  const kinds:ConnectionKind[]=['account','api-key','agent'];
  void Promise.allSettled(kinds.map(kind=>client.catalog(kind))).then(results=>{
   if(!valid)return;
   const choices:Array<ConnectChoice&{kind:ConnectionKind}>=[];
   const errors:string[]=[];
   results.forEach((result,index)=>{
    if(result.status==='rejected'){errors.push(textError(result.reason));return;}
    if(result.value.unavailable)errors.push(result.value.unavailable);
    result.value.choices.forEach(choice=>choices.push({...choice,kind:kinds[index]}));
   });
   setProviderList(choices);setProviderError(errors.join(' '));
  });
  return()=>{valid=false};
 },[active,route.page,client]);
 const run=async(fn:()=>Promise<void>)=>{if(action.current)return;action.current=true;cancelReads();setRefreshingIDs([]);setBusy(true);setError('');setNotice('');try{await fn()}catch(e){setError(textError(e))}finally{action.current=false;setBusy(false)}};
 const codexInstall=useCodexInstallation(active&&route.page==='runtime'&&id==='codex',view?.profile??{runtime:'codex',cliPath:'',caelisStore:''},backend,()=>refresh(true,['codex']));
 const refreshSource=(runtime:ID,force=false)=>refresh(force,[runtime],false);
 const codexLoginPending=!!view?.state.loginPending;
 useEffect(()=>{
  if(!active||route.page!=='runtime'||id!=='codex'||!codexLoginPending)return;
  const controller=new AbortController(),{signal}=controller;
  let reading=false;
  const observe=()=>{
   if(signal.aborted||document.hidden||reading||action.current||probes.current.has('codex'))return;
   reading=true;
   void refreshConnection((method,...args)=>backendRead(signal,method,...args),'codex',signal).then(next=>{
    if(signal.aborted||next.state.state==='unavailable')return;
    setViews(v=>({...v,codex:next}));
    setFailures(v=>({...v,codex:false}));
   }).catch(()=>{}).finally(()=>{reading=false});
  };
  const timer=window.setInterval(observe,1000);
  const stop=()=>{controller.abort();window.clearInterval(timer);};
  document.addEventListener('visibilitychange',observe);
  window.addEventListener('settings-close',stop);
  return()=>{stop();document.removeEventListener('visibilitychange',observe);window.removeEventListener('settings-close',stop);};
 },[active,route.page,id,codexLoginPending,refreshKey]);
 const invalidateSource=(runtime:ID)=>{
  const probe=probes.current.get(runtime);
  if(probe){probe.controller.abort();probes.current.delete(runtime);setRefreshingIDs(ids=>ids.filter(id=>id!==runtime));}
  setViews(v=>({...v,[runtime]:undefined}));
  setFailures(v=>({...v,[runtime]:false}));
 };
 const apply=async(act:string,fields:Partial<SetupRequest>={})=>{
  if(id==='codex'&&['install','update'].includes(act)){await codexInstall.start(act);return;}
  return run(async()=>{
  if(!view)return;
   setOperation(act);setOperationError('');setCodexAuthError(false);
  try{
   const state=await backend<SetupState>('ApplySetup',{settings:view.profile,action:act,provider:'',model:'',baseUrl:'',apiKey:'',...fields} satisfies SetupRequest);
   setViews(v=>({...v,[id]:{...view,state}}));
   if(act!=='check-update'&&!(act==='login'&&state.loginPending)){invalidateSource(id);await refresh(true,[id]);}
   setOperation('');
  }catch(e){
   if(['login','cancel-login','api-key'].includes(act)){setOperation('');setCodexAuthError(true);invalidateSource(id);await refresh(true,[id]);}
   else if(['install','update'].includes(act)){setOperationError(textError(e));}else{setOperation('');throw e;}
  }
 });};
 const models=Object.entries(views).flatMap(([runtime,v])=>connectionModels(runtime,v?.models??[]));
 const summarySource=active&&route.page==='home'?runtimeIDs.find(runtime=>runtime===botID&&!views[runtime]):undefined;
 const savedName=useSavedModelName(summarySource,bot.model,refreshKey);
 const botModels=pickerModelNames(models.filter(m=>residentModelAvailable(m.runtime,m.selector,views.caelis?.state)));
 const workerModels=workerPickerModels(models);
 const pickerModels=editing==='work'?workerModels:botModels;
 const pickerSource=(scope:'conversation'|'work'):ID=>{
  const preferred=scope==='work'?workerID:botID;
  if(runtimeIDs.includes(preferred as ID))return preferred as ID;
  return runtimeIDs.includes(botID as ID)?botID as ID:'caelis';
 };
 const observedSource=editor&&(detailSource||pickerSource(editor.scope));
 const observingCatalog=observedSource&&views[observedSource]?.state.catalogRefreshing;
 useEffect(()=>{
  if(!active||!observedSource||!observingCatalog)return;
  const timer=window.setInterval(()=>{
   if(!document.hidden&&!action.current&&!probes.current.has(observedSource))void refreshSource(observedSource);
  },1000);
  return()=>window.clearInterval(timer);
 },[active,observedSource,observingCatalog]);
 const modelValue=(scope:'conversation'|'work')=>{
  if(scope==='work')return workerPickerValue(workerID,worker);
  const model=bot.model||views[botID as ID]?.state.selectedModel;
  return {...bot,model:botID&&model?encode(botID,model):''};
 };
 const openPicker=(scope:'conversation'|'work',element:HTMLElement,source?:ID)=>{
  anchor.current=element;
  setDetailSource(source);setEditor({scope,id:++nextEditor.current});void refreshSource(source||pickerSource(scope));
 };
 const sourceStatus=(runtime:ID)=>modelSourceStatus(views[runtime]?.state,!!failures[runtime]||refreshingIDs.includes(runtime));
 const summary=(scope:'conversation'|'work')=>{
  const required=scope==='conversation'?[0,1]:[2];
  const loaded=required.every(i=>selectionFields.includes(i)),failed=required.some(i=>selectionErrors.includes(i));
  const runtime=scope==='conversation'?botID:workerID;
  const value=modelValue(scope), found=(scope==='work'?workerModels:botModels).find(m=>m.model===value.model);
  const explicitModel=scope==='conversation'?value.model:worker.model;
  const sourceModel=scope==='work'?worker.model:value.model?decode(value.model)[1]:'';
  const label=runtime==='conversation'?t('runtime.followConversationModel'):found?.name||(scope==='conversation'?savedName:worker.model)||t(runtime?'runtime.default':'runtime.selectModel');
  const source=runtime&&runtime!=='conversation'?runtime:'';
  const provider=source==='caelis'&&sourceModel.startsWith('acp:')?t('settings.acpViaCaelis'):source?name(source):'';
  const connection=sourceStatus(runtime as ID);
  const status=connection==='runtime.connected'&&explicitModel&&!found?t('runtime.modelUnavailable'):connection==='runtime.notConnected'?t(connection):'';
  const loading=!failed&&(!loaded||scope==='conversation'&&savedName===undefined);
  const title=loading?t('common.loading'):runtime||loaded?label:t('settings.runtimeStatusFailed');
  const detail=[explicitModel?selectionSummary({...value,model:explicitModel},scope==='work'?workerModels:botModels,t).detail:'',status].filter(Boolean).join(' · ');
  const hint=status||(explicitModel&&getEffortName(value.effort||'',t));
  const description=[title,provider,detail].filter(Boolean).join(' · ');
  return <button className="runtime-model-summary" aria-busy={loading} disabled={!loaded&&!failed} aria-label={description} title={description} onClick={event=>{openPicker(scope,event.currentTarget)}}>
   <span>{source&&<ModelSourceIcon source={source}/>}<strong>{title}</strong>{hint&&<small>{hint}</small>}</span>
   <CaretUpDownIcon aria-hidden="true" size={14} className="settings-selector-icon"/>
  </button>;
 };
 const saveModel=async(scope:'conversation'|'work',value:WorkExecutionSettings)=>{
  const found=scope==='work'?models.find(model=>model.profile===value.model):undefined;
  const [runtime,model]=decode(found?.model||value.model);
  const selection={...value,model,profile:found?.profile};
  try {
   await backend('SaveSelectedModel',scope,runtime,selection);
  } finally {
   // Either reply can arrive after a later save. Read the authoritative
   // preferences without letting an older in-flight read update the summary.
   selections.current?.controller.abort();
   selections.current=null;
   await refresh();
  }
 };
 const topError=<>{error&&<Recovery message={error}/>}{notice&&<p className="settings-note" role="status">{notice}</p>}</>;
 const selectedGroup=route.page==='provider'?config?.connections.find(group=>group.id===route.group&&group.kind===route.kind):undefined;
 const connectionName=(kind:ConnectionKind,id:string,label:string,custom=id==='custom')=>kind==='agent'&&custom?t('settings.customACPAgent'):providerName(id,label);
 const providerRows=(agent:boolean)=>providerList.filter(choice=>(choice.kind==='agent')===agent).map(choice=><button className="connection-navigation-row" key={choice.kind+':'+choice.id} onClick={()=>go({page:'connect',id,kind:choice.kind,choice:choice.id})}><span className="provider-brand"><ProviderLogo id={choice.id}/><strong>{connectionName(choice.kind,choice.id,choice.name,choice.custom)}</strong></span><SettingsChevron/></button>);
 const trail:SettingsCrumb[]=[{label:t('settings.connections'),open:()=>go({page:'home'})}];
 if(route.page!=='home')trail.push({label:name(id),open:()=>go({page:'runtime',id})});
 if(['providers','provider','connect'].includes(route.page))trail.push({label:t('runtime.modelConnections'),open:()=>go({page:'providers',id})});
 if(route.page==='team')trail.push({label:t('runtime.teamSettings')});
 if(route.page==='connect')trail.push({label:connectionName(route.kind,route.choice,route.choice)});
 if(route.page==='provider')trail.push({label:selectedGroup?.name||t('settings.connectionModels')});
 const toolbar=useSettingsTrail(trail,active);
 return <section ref={root} className="connections-page">

  {route.page==='home'?<>
   <SettingGroup title={t('settings.connectionBasics')}>
    <SettingRow label={t('settings.connectionBotModel')} description={t('settings.connectionBotHint')}>{summary('conversation')}</SettingRow>
    <SettingRow label={t('settings.connectionWorkModel')} description={t('settings.connectionWorkHint')}>{summary('work')}</SettingRow>
   </SettingGroup>
   <SettingGroup title={t('settings.connectionRuntimes')}>{runtimeIDs.map(runtime=>{
    const status=sourceStatus(runtime);
    return <button key={runtime} className="connection-navigation-row model-source-row" onClick={()=>go({page:'runtime',id:runtime})}>
     <ModelSourceIcon source={runtime}/>
     <span className="model-source-description"><strong>{name(runtime)}{runtime==='caelis'&&<span>{t('runtime.default')}</span>}</strong><small>{t(sourceHints[runtime])}</small></span>
     <span className="model-source-status" data-connected={status==='runtime.connected'}>{t(status)}</span>
     <SettingsChevron/>
    </button>
   })}</SettingGroup>
  </>:route.page==='connect'?<ConnectionWizard inline onBusyChange={value=>{action.current=value;setBusy(value)}} hideHeader={!!toolbar} initialKind={route.kind} initialChoice={route.choice} client={client} active={active} onClose={()=>{action.current=false;setBusy(false);go({page:'providers',id})}} onConnected={async()=>{invalidateSource(id);await refresh(true,[id])}}/>:route.page==='team'&&config?<TeamSettings inline hideHeader={!!toolbar} onBack={back} team={config.team} models={config.team.models} client={{...client,changeTeam:async(change,revision)=>{const r=await backend<import('../../backend/contract').RuntimeMutationResult>('ChangeProfileConfiguration',id,{...change,expectedRevision:revision});if(r.outcome!=='committed')throw new ConfigurationError(r)}}} onRefresh={async()=>{const next=await backend<RuntimeConfiguration>('ProfileConfiguration',id);setConfig(next);return next.team}}/>:<SettingsPage hideHeader={!!toolbar&&['runtime','team','providers','provider','connect'].includes(route.page)} title={route.page==='runtime'?name(id):t(route.page==='providers'?'runtime.modelConnections':route.page==='team'?'runtime.teamSettings':'settings.connectionModels')} busy={busy} onClose={back}>
   {topError}
   {refreshFailed&&id!=='antigravity'&&<p className="settings-note" role="status">{t('settings.runtimeStatusFailed')} <button disabled={refreshingIDs.includes(id)} onClick={()=>void refresh(true,[id])}>{t('settings.runtimeTryAgain')}</button></p>}
   {route.page==='team'&&!config&&!error&&<p role="status" className="settings-note">{t('common.loading')}</p>}
   {route.page==='runtime'&&view?.state.state==='ready'&&<SettingGroup>
    <SettingRow label={t('settings.connectionBotModel')}><button onClick={e=>openPicker('conversation',e.currentTarget,id)}>{t('runtime.selectModel')}</button></SettingRow>
    <SettingRow label={t('settings.connectionWorkModel')}><button onClick={e=>openPicker('work',e.currentTarget,id)}>{t('runtime.selectModel')}</button></SettingRow>
   </SettingGroup>}
   {route.page==='runtime'&&id==='antigravity'&&<AntigravitySetup state={view?.state} failed={!!failures[id]&&!view} checking={refreshingIDs.includes(id)} disabled={busy} onCheck={()=>void refresh(true,[id])}/>}
   {route.page==='runtime'&&id==='codex'&&view&&view.state.state!=='catalog_pending'&&<CodexRuntimePanel state={view.state} busy={busy||codexInstall.running} error={codexAuthError} checking={operation==='check-update'} onAction={(act,fields)=>apply(act,fields)} onDetect={()=>void refresh(true,[id])}/> }
   {route.page==='runtime'&&id!=='antigravity'&&!refreshFailed&&(!view||view.state.state==='catalog_pending')&&<p role="status" className="settings-note">{t('runtime.detecting')}</p>}
   {route.page==='runtime'&&id==='caelis'&&view&&view.state.state!=='catalog_pending'&&<BuiltinRuntimePanel state={view.state} busy={busy} checking={operation==='check-update'} count={config?.models.length} onAction={act=>void apply(act)} onConnect={()=>go({page:'providers',id})} onTeam={()=>go({page:'team',id})} onDetect={()=>void refresh(true,[id])}/>}
   {route.page==='providers'&&<><div className="connection-page-heading"><p>{t('settings.connectionProviderHint')}</p></div>{config&&config.connections.length>0&&<SettingGroup title={t('settings.connectionAdded')}>{config.connections.map(g=><button className="connection-navigation-row" key={g.kind+':'+g.id} onClick={()=>go({page:'provider',id,group:g.id,kind:g.kind})}><span className="provider-brand"><ProviderLogo id={g.id}/><span><strong>{g.name}</strong><small>{t('runtime.modelCount',{count:g.models.length})}</small></span></span><SettingsChevron/></button>)}</SettingGroup>}<SettingGroup title={t('connections.addConnection')}>{providerRows(false)}</SettingGroup>{providerList.some(choice=>choice.kind==='agent')&&<SettingGroup title={t('settings.acpAgents')}>{providerRows(true)}</SettingGroup>}{providerError&&<Recovery message={providerError}/>}</>}
   {selectedGroup&&<SettingGroup title={selectedGroup.name}>{selectedGroup.models.map(m=><SettingRow key={m.id} label={m.name} description={m.unavailable?t('runtime.reauthNeeded'):<span className="model-usage-tags">{m.uses.length>0&&<span>{t('settings.modelInUse')}</span>}{[...new Set(m.uses.map(modelUseLabel))].map(u=><span className="model-usage-tag" key={u}>{u}</span>)}</span>}><button disabled={!!m.uses.length||busy} onClick={()=>{setRemoveError('');setRemoving({id:selectedGroup.kind==='agent'?selectedGroup.id:m.id,name:m.name,action:selectedGroup.kind==='agent'?'disconnect-agent':'remove-model'})}}>{t('runtime.remove')}</button></SettingRow>)}</SettingGroup>}
   {busy&&!['install','update'].includes(operation)&&<p role="status" className="settings-note">{t('runtime.processing')}</p>}
  </SettingsPage>}
  {codexInstall.dialog}
  {['install','update'].includes(operation)&&<SettingsDialog className="runtime-install-dialog" title={t(operationError?'settings.runtimeInstallFailed':operation==='install'?'settings.codexInstalling':'settings.codexUpdating',{name:name(id)})} busy={busy} onClose={()=>{if(!busy){setOperation('');setOperationError('')}}}>
   {operationError?<Recovery message={operationError}/>:<><div className="runtime-install-progress" role="progressbar" aria-label={t(operation==='install'?'settings.codexInstalling':'settings.codexUpdating',{name:name(id)})}><span/></div><p className="settings-note" role="status">{t('settings.runtimeInstallWait')}</p></>}
   {operationError&&<div className="setup-end"><button onClick={()=>{setOperation('');setOperationError('')}}>{t('common.close')}</button><button className="primary" onClick={()=>void apply(operation)}>{t('settings.runtimeTryAgain')}</button></div>}
  </SettingsDialog>}
  {removing&&<SettingsDialog title={t('runtime.removeModelPrompt',{name:removing.name})} busy={busy} onClose={()=>setRemoving(null)}><p className="settings-note">{t('runtime.removeModelNote')}</p>{removeError&&<Recovery message={removeError}/>}<div className="setup-end"><button disabled={busy} onClick={()=>setRemoving(null)}>{t('common.cancel')}</button><button disabled={busy||!!removeError} onClick={()=>void run(async()=>{try{const result=await backend<import('../../backend/contract').RuntimeMutationResult>('ChangeProfileConfiguration',id,{action:removing.action,id:removing.id,expectedRevision:config?.revision});if(result.outcome!=='committed')throw new ConfigurationError(result);setRemoving(null);invalidateSource(id);await refresh(true,[id])}catch(e){setRemoveError(textError(e))}})}>{t('runtime.remove')}</button></div></SettingsDialog>}
  {editor&&editing&&<ModelPicker key={editor.id}
   anchor={anchor.current} title={t(editing==='conversation'?'settings.connectionBotModel':'settings.connectionWorkModel')}
   value={modelValue(editing)} models={pickerModels}
   sources={runtimeIDs.map(runtime=>({id:runtime,label:{caelis:'Caelis',codex:'Codex',antigravity:'Antigravity'}[runtime],pending:refreshingIDs.includes(runtime)||views[runtime]?.state.catalogRefreshing,failed:failures[runtime]}))}
   modelSources={Object.fromEntries(pickerModels.map(m=>[m.model,m.runtime]))}
   initialSource={detailSource||pickerSource(editing)}
   selectedSource={editing==='work'?workerID:botID}
   onSource={source=>{setDetailSource(source as ID);void refreshSource(source as ID)}}
   onRetry={source=>void refreshSource(source as ID,true)}
   onClose={()=>setEditor(current=>current===editor?null:current)} onSave={value=>saveModel(editing,value)}
  /> }
 </section>
}
