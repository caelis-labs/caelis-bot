import {SettingGroup,SettingRow} from './SettingsUI';
import {ArrowUpRightIcon} from '@phosphor-icons/react/dist/csr/ArrowUpRight';
import {SettingsChevron} from './SettingsIcons';
import {SettingsActionMenu} from './settings/SettingsActionMenu';
import {SettingsPageActions,useSettingsTrail} from './settings/SettingsToolbar';
import {Recovery} from './SurfaceBoundary';
import {recoverRead} from './read-recovery';
import {SettingsDialog} from './settings/runtime/SettingsDialog';
import {useLayoutEffect,useEffect, useRef, useState} from 'react';
import {CaretRightIcon} from '@phosphor-icons/react/dist/csr/CaretRight';
import {DotsThreeIcon} from '@phosphor-icons/react/dist/csr/DotsThree';
import {backend, desktop} from './desktop';
import {useI18n} from './i18n';

type Issue={component:string;name:string;message:string};
type Contribution={id:string;name:string;description?:string;nameZh?:string;descriptionZh?:string};
type Connection={kind:string;state:string;stored?:boolean;helpUrl?:string;trustCA?:boolean;hasCA?:boolean;mode?:string;oauthAvailable?:boolean;installUrl?:string;oauthError?:boolean;userCode?:string};
type Plugin={icon?:string;id:string;title:string;titleZh?:string;version:string;description:string;publisher?:string;publisherUrl?:string;sourceUrl?:string;bundled?:boolean;builtin?:boolean;skills?:Contribution[];mcpServers?:Contribution[];connection?:Connection;installed:boolean;enabled:boolean;status:string;issues?:Issue[]};
type Snapshot={revision:number;items:Plugin[];syncState?:'pending'|'failed'};
type Tool={name:string;title?:string;description?:string;readOnlyHint?:boolean;destructiveHint?:boolean;idempotentHint?:boolean;openWorldHint?:boolean};
type ServerDetail={state:string;tools:Tool[];error?:string;truncated?:boolean;preview?:boolean};
type SkillDetail={body:string};
type Action='retry'|'install'|'update'|'uninstall'|'enable'|'disable';


function needsSecret(connection?:Connection){
 return (connection?.kind==='api-key'||connection?.kind==='token')&&connection.state==='not_configured';
}

function statusLabel(status:string,t:ReturnType<typeof useI18n>['t']){
 switch(status){case 'ready':case 'enabled':return t('settings.pluginStatus_enabled');case 'pending':return t('settings.pluginStatus_pending');case 'disabled':return t('settings.pluginStatus_disabled');case 'failed':return t('settings.pluginStatus_failed');case 'needs_connection':return t('settings.pluginStatus_needs_connection');case 'update_available':return t('settings.pluginStatus_update_available');case 'unavailable':return t('settings.pluginOAuthUnavailableShort');default:return t('settings.pluginStatus_available')}
}
function connectionLabel(state:string,t:ReturnType<typeof useI18n>['t']){
 switch(state){case 'connected':return t('settings.pluginConnection_connected');case 'disabled':return t('settings.pluginConnection_disabled');case 'not_configured':return t('settings.pluginConnection_not_configured');case 'not_started':return t('settings.pluginConnection_not_started');case 'trust_blocked':return t('settings.pluginConnection_trust_blocked');case 'pending':return t('settings.pluginConnection_pending');case 'authentication_required':return t('settings.pluginConnection_authentication_required');case 'failed':return t('settings.pluginConnection_failed');default:return t('settings.pluginConnection_unknown')}
}
function PluginIcon({title,icon}:{title:string;icon?:string}){
 const initial=Array.from(title.trim())[0]||'·';
 return <span className="plugin-icon" aria-hidden="true">{icon?<img src={icon} alt=""/>:initial.toLocaleUpperCase()}</span>;
}

function ToolEntry({tool,t}:{tool:Tool;t:ReturnType<typeof useI18n>['t']}){
 return <details className="plugin-tool">
  <summary><span>{tool.title||tool.name}</span>{tool.description&&<small className="plugin-tool-preview">{tool.description}</small>}</summary>
  <div>{tool.title&&tool.title!==tool.name&&<strong>{tool.name}</strong>}{tool.description&&<p>{tool.description}</p>}{([[t('settings.pluginHintReadOnly'),tool.readOnlyHint],[t('settings.pluginHintDestructive'),tool.destructiveHint],[t('settings.pluginHintIdempotent'),tool.idempotentHint],[t('settings.pluginHintOpenWorld'),tool.openWorldHint]] as const).filter(([,value])=>value!==undefined).map(([label,value])=><small key={label}>{label}: {value?t('settings.pluginHintYes'):t('settings.pluginHintNo')}</small>)}</div>
 </details>;
}

export function PluginSettings({visible:windowVisible=true}:{visible?:boolean}={}){
 const {locale,t}=useI18n();
 const [snapshot,setSnapshot]=useState<Snapshot|null>(null),[selected,setSelected]=useState<string|null>(null);
 const [busy,setBusy]=useState<{id:string;action:Action}|null>(null),[error,setError]=useState(''),[actionError,setActionError]=useState<{id:string;action:Action}|null>(null),[confirmRemove,setConfirmRemove]=useState(false);
 const [connectionInput,setConnectionInput]=useState(''),[caInput,setCAInput]=useState(''),[connectionOpen,setConnectionOpen]=useState(false),[connectionBusy,setConnectionBusy]=useState(false),[connectionError,setConnectionError]=useState(false);
 const [more,setMore]=useState<HTMLButtonElement|null>(null),[detail,setDetail]=useState<{kind:'skill'|'server';entry:Contribution}|null>(null),[detailData,setDetailData]=useState<ServerDetail|SkillDetail|null>(null),[detailError,setDetailError]=useState(false),[detailBusy,setDetailBusy]=useState(false),[pendingChecks,setPendingChecks]=useState(0);
 const titleRef=useRef<HTMLHeadingElement>(null),moreRef=useRef<HTMLButtonElement>(null),connectionButtonRef=useRef<HTMLButtonElement>(null),detailOrigin=useRef<HTMLElement|null>(null),detailSequence=useRef(0),keyboardNav=useRef(false);
 const root=useRef<HTMLElement>(null),origin=useRef<{id:string;top:number}|null>(null);

 const readSequence=useRef(0),mutating=useRef(false);
 const accept=(next:Snapshot)=>setSnapshot(current=>!current||next.revision>=current.revision?next:current);
 useEffect(()=>{const guard=(event:Event)=>{if(busy||connectionBusy||connectionOpen||detail||confirmRemove)event.preventDefault()};window.addEventListener('settings-navigate',guard);return()=>window.removeEventListener('settings-navigate',guard)},[busy,connectionBusy,connectionOpen,detail,confirmRemove]);
 const load=async()=>{if(mutating.current)return;const ticket=++readSequence.current;try{const next=await recoverRead(()=>desktop<Snapshot>('Plugins'));if(ticket===readSequence.current){accept(next);setError('')}}catch{if(ticket===readSequence.current)setError(t('settings.pluginsLoadFailed'))}};
 useEffect(()=>()=>{readSequence.current++},[]);
 useEffect(()=>{if(windowVisible)void load()},[t,windowVisible]);
 useEffect(()=>{if(!windowVisible||snapshot?.syncState!=='pending')return;const timer=window.setTimeout(()=>{void load()},3000);return()=>window.clearTimeout(timer)},[windowVisible,snapshot]);
 useLayoutEffect(()=>{
  const content=root.current?.closest('.settings-content');
  if(!content||!origin.current)return;
  content.scrollTop=selected?0:origin.current.top;
  if(selected){
   if(keyboardNav.current)titleRef.current?.focus({preventScroll:true});
  }else{
   const row=Array.from(root.current!.querySelectorAll<HTMLButtonElement>('.plugin-row-open')).find(node=>node.dataset.id===origin.current?.id);
   (row??root.current)?.focus({preventScroll:true});
   if(!row)content.scrollTop=0;
   else{
    const rect=row.getBoundingClientRect(),bounds=content.getBoundingClientRect();
    if(rect.bottom<=bounds.top||rect.top>=bounds.bottom)row.scrollIntoView({block:'nearest'});
   }
   origin.current=null;
  }
 },[selected]);
 useEffect(()=>{
  const onKey=(event:KeyboardEvent)=>{
   if(event.key!=='Escape'||event.isComposing||detail||more||confirmRemove||!selected)return;
   event.stopImmediatePropagation();event.preventDefault();
   if(connectionBusy||busy)return;
   if(connectionOpen){
    if(!connectionInput&&!caInput)cancelConnection();
   }else goBack();
  };
  window.addEventListener('keydown',onKey,true);
  return()=>window.removeEventListener('keydown',onKey,true);
 });
 const change=async(id:string,action:Action,fromList=false)=>{
  if(mutating.current)return;
  mutating.current=true;readSequence.current++;setBusy({id,action});setActionError(null);
  try{
   const next=await desktop<Snapshot>('PluginAction',id,action);
   accept(next);setConfirmRemove(false);setMore(null);setDetail(null);
   setConnectionOpen(false);setConnectionInput('');setCAInput('');
   if(action==='uninstall')setSelected(null);
   if(fromList&&action==='install'){
    const installed=next.items.find(item=>item.id===id&&item.installed);
    if(installed&&needsSecret(installed.connection))open(installed,true);
   }
  }catch{
   setConfirmRemove(false);setActionError({id,action});
   try{accept(await desktop<Snapshot>('Plugins'))}catch{ /* Keep the last confirmed snapshot. */ }
  }finally{mutating.current=false;readSequence.current++;setBusy(null)}
 };
 const openLink=async(url:string)=>{try{await backend('OpenMessageLink',url)}catch{setError(t('settings.pluginOpenLinkFailed'))}};
 const items=snapshot?.items||[];
 const active=items.find(item=>item.id===selected);
 const groups=[{label:t('settings.pluginsInstalled'),items:items.filter(item=>item.installed)},
  {label:t('settings.pluginsAvailable'),items:items.filter(item=>!item.installed)}];
 const descriptions=new Map([
  ['github',t('settings.pluginGH')],['notion',t('settings.pluginNotion')],['obsidian',t('settings.pluginObsidian')],
  ['brave-search',t('settings.pluginBrave')],['amap',t('settings.pluginAmap')],['tencent-docs',t('settings.pluginTencent')],['markdown-work',t('settings.pluginMarkdown')],
 ]);
 const description=(item:Plugin)=>descriptions.get(item.id)??item.description;
 const goBack=()=>{setSelected(null);setConfirmRemove(false);setMore(null);setDetail(null);setConnectionOpen(false);setConnectionInput('');setCAInput('');setConnectionError(false);setError('')};
 const open=(item:Plugin,keyboard:boolean)=>{origin.current={id:item.id,top:root.current?.closest('.settings-content')?.scrollTop??0};keyboardNav.current=keyboard;setSelected(item.id);setConfirmRemove(false);setMore(null);setDetail(null);setConnectionOpen(false);setConnectionInput('');setCAInput('');setConnectionError(false);setError('')};
 const mainAction=(item:Plugin):Action|null=>item.status==='failed'&&item.issues?.some(i=>i.component==='runtime')?'retry':item.builtin?(item.enabled?'disable':'enable'):item.status==='update_available'?'update':!item.installed||!item.enabled?'install':null;
 const actionLabel=(action:Action)=>({retry:t('settings.pluginRetry'),install:t('settings.pluginInstall'),update:t('settings.pluginUpdate'),uninstall:t('settings.pluginRemove'),enable:t('settings.pluginEnable'),disable:t('settings.pluginDisable')})[action];
 const busyLabel=(action:Action)=>({retry:t('settings.pluginStatus_pending'),install:t('settings.pluginBusy_install'),update:t('settings.pluginBusy_update'),uninstall:t('settings.pluginBusy_uninstall'),enable:t('settings.pluginEnable'),disable:t('settings.pluginDisable')})[action];
 const actionButton=(item:Plugin,compact=false)=>{const action=mainAction(item);if(!action)return null;const working=busy?.id===item.id&&busy.action===action,unsupported=item.connection?.state==='unsupported';return <button type="button" className={compact?'plugin-row-action':item.installed?'plugin-secondary':'plugin-primary primary'} disabled={!!busy||connectionBusy||unsupported} aria-busy={working} onClick={()=>void change(item.id,action,compact)}>{unsupported?t('settings.pluginOAuthUnavailableShort'):working?busyLabel(action):actionLabel(action)}</button>};
 const cancelConnection=()=>{setConnectionOpen(false);setConnectionInput('');setCAInput('');setConnectionError(false);requestAnimationFrame(()=>{if(document.activeElement===document.body)(connectionButtonRef.current??moreRef.current??titleRef.current)?.focus()})};
 const beginConnection=()=>{setConnectionOpen(true);setConnectionError(false)};
 const saveConnection=async(item:Plugin,clear:boolean)=>{if(mutating.current)return;mutating.current=true;readSequence.current++;setConnectionBusy(true);setConnectionError(false);try{const next=await desktop<Snapshot>('PluginConnection',item.id,clear?'':connectionInput,clear?'':caInput,clear);accept(next);setConnectionInput('');setCAInput('');setConnectionOpen(false);setPendingChecks(0);detailSequence.current++;setDetail(null);if(!clear&&item.enabled&&item.mcpServers?.length){detailOrigin.current=titleRef.current;setDetailData(null);setDetail({kind:'server',entry:item.mcpServers[0]})}}catch{setConnectionError(true)}finally{mutating.current=false;readSequence.current++;setConnectionBusy(false)}};
 const oauthAction=async(item:Plugin,action:'PluginOAuthStart'|'PluginOAuthCancel')=>{if(mutating.current)return;mutating.current=true;readSequence.current++;setConnectionBusy(true);setConnectionError(false);try{accept(await desktop<Snapshot>(action,item.id))}catch{setConnectionError(true);try{accept(await desktop<Snapshot>('Plugins'))}catch{ /* Keep confirmed snapshot. */ }}finally{mutating.current=false;readSequence.current++;setConnectionBusy(false)}};
 useEffect(()=>{if(!windowVisible||!['oauth','oauth-or-token'].includes(active?.connection?.kind||'')||active?.connection?.state!=='pending')return;const timer=window.setInterval(()=>{void load()},2000);return()=>window.clearInterval(timer)},[windowVisible,active?.id,active?.connection?.state]);
 const contribution=(item:Contribution)=>{const zh=locale==='zh-CN';return {name:(zh&&item.nameZh)||item.name,description:(zh&&item.descriptionZh)||item.description}};
 const title=(item:Plugin)=>(locale==='zh-CN'&&item.titleZh)||item.title;
 const showDetail=(kind:'skill'|'server',entry:Contribution,event:React.MouseEvent<HTMLButtonElement>)=>{detailSequence.current++;detailOrigin.current=event.currentTarget;setDetail({kind,entry});setDetailData(null);setDetailError(false);setPendingChecks(0)};
 const section=(label:string,kind:'skill'|'server',entries:Contribution[])=>entries.length>0&&<section className="plugin-contributions" aria-label={label}>{(kind!=='server'||entries.length>1)&&<h2>{label}</h2>}<div className="plugin-contribution-list">{entries.map(entry=>{const copy=contribution(entry);return <button type="button" className="plugin-contribution" key={entry.id} onClick={event=>showDetail(kind,entry,event)}><span><strong>{kind==='server'&&entries.length===1?t('settings.pluginTools'):copy.name}</strong>{copy.description&&copy.description.trim()!==active?.description.trim()&&(!active||copy.description.trim()!==description(active))&&<small>{copy.description}</small>}</span><CaretRightIcon size={15} aria-hidden="true"/></button>})}</div></section>;
 const fetchDetail=async(kind:'skill'|'server',entry:Contribution,refresh=false)=>{if(!active)return;const sequence=++detailSequence.current;setDetailBusy(true);setDetailError(false);try{const data=kind==='skill'?await desktop<SkillDetail>('PluginSkillDetail',active.id,entry.id):await desktop<ServerDetail>('PluginServerDetail',active.id,entry.id,refresh);if(sequence===detailSequence.current)setDetailData(data)}catch{if(sequence===detailSequence.current)setDetailError(true)}finally{if(sequence===detailSequence.current)setDetailBusy(false)}};
 useEffect(()=>{if(!detail||!active)return;void fetchDetail(detail.kind,detail.entry)},[detail?.kind,detail?.entry.id,active?.id,active?.version,active?.status,snapshot?.revision]);
 useEffect(()=>{if(!windowVisible||detail?.kind!=='server'||!detailData||!('state' in detailData)||detailData.state!=='pending'||pendingChecks>=4||detailBusy)return;const timer=window.setTimeout(()=>{setPendingChecks(n=>n+1);void fetchDetail('server',detail.entry,true)},2000);return()=>window.clearTimeout(timer)},[windowVisible,detail?.entry.id,detailData,detailBusy,pendingChecks]);
 const issueLabels=(item:Plugin)=>[...new Set((item.issues||[]).map(issue=>{
  const skill=issue.component==='skill'&&item.skills?.find(entry=>entry.id===issue.name);
  if(skill)return t('settings.pluginIssueSkill',{name:contribution(skill).name});
  const server=issue.component==='server'&&item.mcpServers?.find(entry=>entry.id===issue.name);
  if(server)return t('settings.pluginIssueServer',{name:contribution(server).name});
  return '';
 }).filter(Boolean))];
 useSettingsTrail(active?[{label:t('settings.plugins'),open:goBack},{label:title(active)}]:[],windowVisible);
 const activeIssueLabels=active?issueLabels(active):[];
 const connection=active?.connection;
 const device=connection?.kind==='oauth-or-token';
 const canOAuth=connection?.kind==='oauth'||(device&&connection.oauthAvailable);
 const pending=connection?.state==='pending';
 const configured=connection?.state==='configured';
 const usingOAuth=connection?.kind==='oauth'||connection?.mode==='oauth';
 const savedToken=configured&&!usingOAuth;
 const locked=!!busy||connectionBusy;
 const repository=device?connection?.installUrl:undefined;
 const help=connection?.helpUrl!==repository?connection?.helpUrl:undefined;
 const directEntry=needsSecret(connection);
 const editing=directEntry||connectionOpen;
 const showHelp=active?.installed&&(editing||(!pending&&connection?.kind==='oauth'&&connection.state!=='unsupported'));
 const external=<ArrowUpRightIcon size={14} aria-hidden="true"/>;
 const manage=[];
 const installAction=active&&!connectionOpen&&!pending&&mainAction(active);
 if(active?.installed){
  if(device&&configured&&usingOAuth)manage.push({label:t('settings.pluginGitHubTokenOption'),action:beginConnection});
  if(configured&&canOAuth)manage.push({label:<>{t(usingOAuth?'settings.pluginAuthorizeAgain':'settings.pluginGitHubOAuthStart')} {external}</>,action:()=>void oauthAction(active,'PluginOAuthStart')});
  if(connection?.stored&&!pending)manage.push({label:t(usingOAuth?'settings.pluginRemoveAuthorization':'settings.pluginClearConnection'),action:()=>void saveConnection(active,true)});
  if(!active.builtin)manage.push({label:actionLabel('uninstall'),action:()=>setConfirmRemove(true)});
 }
 const source=active?.sourceUrl;
 const publisher=active?.publisherUrl;
 const link=(url:string,label:string)=><button type="button" className="plugin-link" onClick={()=>void openLink(url)}>{label} {external}</button>;
 // Package selection, saved credentials and live server connectivity are distinct facts.
 const status=(item:Plugin)=>{
  const c=item.connection;
  if(c?.state==='unsupported')return {tone:'unavailable',label:t('settings.pluginOAuthUnavailableShort')};
  if(!item.installed||!c||['failed','disabled','pending','update_available'].includes(item.status))
   return {tone:item.status,label:statusLabel(item.status,t)};
  switch(c.state){
   case 'configured':return {tone:'enabled',label:t(c.kind==='oauth'||c.mode==='oauth'?'settings.pluginOAuthConnected':'settings.pluginCredentialSaved')};
   case 'pending':return {tone:'pending',label:t('settings.pluginOAuthPending')};
   case 'not_configured':
   case 'authentication_required':return {tone:'needs_connection',label:t('settings.pluginStatus_needs_connection')};
   default:return {tone:c.state==='connected'?'enabled':c.state,label:connectionLabel(c.state,t)};
  }
 };
 const badge=(item:Plugin)=>{
  const {tone,label}=status(item);
  return <span role={item===active?'status':undefined} className="plugin-row-status" data-status={tone}>{label}</span>;
 };
 const helpLabel=t(connection?.kind==='oauth'?'settings.pluginOAuthHelp':'settings.pluginConnectionHelp');
 return <section ref={root} tabIndex={-1} className="plugin-settings">
  {active?<div className="plugin-detail">
   {!!manage.length&&<SettingsPageActions>
    <button type="button" ref={moreRef} className="plugin-more" aria-label={t('settings.pluginMore')} aria-expanded={!!more} onClick={event=>setMore(event.currentTarget)} disabled={locked||connectionOpen}><DotsThreeIcon size={18} weight="bold" aria-hidden="true"/></button>
    {more&&<SettingsActionMenu anchor={more} title={t('settings.pluginMore')} items={manage} onClose={()=>setMore(null)}/>}
   </SettingsPageActions>}
   {confirmRemove&&<SettingsDialog title={t('settings.pluginConfirmRemove')} busy={!!busy} onClose={()=>setConfirmRemove(false)}>
    <p>{title(active)}</p>
    <button type="button" disabled={!!busy} onClick={()=>setConfirmRemove(false)}>{t('settings.pluginCancelRemove')}</button>
    <button type="button" disabled={!!busy} onClick={()=>void change(active.id,'uninstall')}>{busy?.action==='uninstall'?busyLabel('uninstall'):actionLabel('uninstall')}</button>
   </SettingsDialog>}
   <header className="plugin-detail-head telegram-heading">
    <PluginIcon title={title(active)} icon={active.icon}/>
    <div><h1 ref={titleRef} tabIndex={-1}>{title(active)}</h1><p>{description(active)}</p></div>
    {badge(active)}
   </header>
   {installAction&&installAction!=='retry'&&<div className="plugin-install">
    {actionButton(active)}
    {!active.installed&&connection&&connection.state!=='unsupported'&&<span>{t('settings.pluginInstallFirst')}</span>}
   </div>}
   {connection&&active.installed&&connection.state!=='unsupported'&&<SettingGroup title={t('settings.pluginConnection')}>
    <div className="plugin-connect">
     {connection.state==='authentication_required'&&<p>{t('settings.pluginOAuthReauthorize')}</p>}
     {pending?<div>
      {device&&connection.userCode&&<p>{t('settings.pluginGitHubOAuthCode')} <strong className="plugin-device-code">{connection.userCode}</strong></p>}
      <button type="button" disabled={locked} onClick={()=>void oauthAction(active,'PluginOAuthCancel')}>{t('common.cancel')}</button>
     </div>:<>
      {!editing&&<>
       {configured&&usingOAuth?<SettingRow label={t(device?'settings.pluginGrantSummary':'settings.pluginWorkspaceSummary')}>
        {repository?<button disabled={locked} onClick={()=>void openLink(repository)}>{t('settings.pluginRepos')} {external}</button>:help&&link(help,helpLabel)}
       </SettingRow>:savedToken?<SettingRow label={<span className="plugin-credential-row">{t(connection.kind==='api-key'?'settings.pluginAPIKey':'settings.pluginToken')} <small>••••••••</small></span>}>
        <button ref={connectionButtonRef} onClick={beginConnection} disabled={locked}>{t('settings.pluginChangeConnection')}</button>
       </SettingRow>:<>
        {device&&canOAuth&&repository?<ol className="plugin-steps">
         <li><span>{t('settings.pluginChoose')}</span><button disabled={locked} onClick={()=>void openLink(repository)}>{t('settings.pluginGitHubSelectRepositories')} {external}</button></li>
         <li><span>{t('settings.pluginGrant')}</span><button className="primary" disabled={locked} onClick={()=>void oauthAction(active,'PluginOAuthStart')}>{t('settings.pluginGitHubOAuthStart')} {external}</button></li>
        </ol>:<>
         {device&&!canOAuth&&<p>{t('settings.pluginGitHubOAuthSetup')}</p>}
         {!device&&canOAuth&&<p>{t('settings.pluginOAuthIntro')}</p>}
         {repository&&link(repository,t('settings.pluginGitHubSelectRepositories'))}
         {canOAuth&&<button className="primary" disabled={locked} onClick={()=>void oauthAction(active,'PluginOAuthStart')}>
          {t(device?'settings.pluginGitHubOAuthStart':'settings.pluginConnect')} {external}
         </button>}
         {!device&&help&&link(help,helpLabel)}
        </>}
        {device&&<button ref={connectionButtonRef} type="button" className={'plugin-connect-start '+(canOAuth?'plugin-link':'primary')} disabled={locked} onClick={beginConnection}>
         {t(canOAuth?'settings.pluginGitHubTokenOption':'settings.pluginUseToken')}
        </button>}
       </>}
      </>}
      {editing&&<form className="plugin-connect-editor" onSubmit={event=>{event.preventDefault();if(!locked&&connectionInput.trim())void saveConnection(active,false)}}>
        <div className="plugin-field"><label htmlFor="plugin-secret">{connection.kind==='api-key'?t('settings.pluginAPIKey'):t('settings.pluginToken')}</label>{help&&link(help,helpLabel)}</div>
        <input id="plugin-secret" type="password" autoComplete="off" autoFocus={!directEntry} value={connectionInput} onChange={event=>{setConnectionOpen(true);setConnectionInput(event.target.value)}} disabled={connectionBusy} />
        {connection.trustCA&&<details><summary><SettingsChevron/>{t('settings.pluginAdvanced')}</summary><label className="plugin-ca-input"><span>{t('settings.pluginTrustedCA')}{connection.hasCA&&` · ${t('settings.pluginCASaved')}`}</span><textarea rows={3} value={caInput} onChange={event=>{setConnectionOpen(true);setCAInput(event.target.value)}} disabled={connectionBusy} /></label></details>}
        <div className="plugin-connect-editor-actions">
         {connectionOpen&&<button type="button" disabled={connectionBusy} onClick={cancelConnection}>{t('common.cancel')}</button>}
         <button type="submit" className="primary" disabled={locked||!connectionInput.trim()}>{connectionBusy?t('settings.pluginSaving'):t('settings.pluginSaveConnection')}</button>
        </div>
       </form>}
     </>}
     {connection.oauthError&&<p role="alert">{t('settings.pluginGitHubOAuthFailed')}</p>}
     {connectionError&&<p role="alert">{t('settings.pluginConnectionSaveFailed')}</p>}
    </div></SettingGroup>}
   {section(t('settings.pluginSkills'),'skill',active.skills||[])}
   {section(t('settings.pluginMCPServers'),'server',active.mcpServers||[])}
   {!!active.issues?.length&&<div className="plugin-issues" role="status"><span>{activeIssueLabels.length?activeIssueLabels.join(' · '):t('settings.pluginIssue')}</span><button type="button" onClick={()=>void (active.issues?.some(i=>i.component==='runtime')?change(active.id,'retry'):load())} disabled={!!busy}>{t('settings.pluginRetry')}</button></div>}
   <details className="plugin-info" key={active.id}>
    <summary><SettingsChevron/>{t('settings.pluginInfo')}</summary>
    {active.installed&&<span>{t('settings.pluginsInstalled')}</span>}
    {help&&!showHelp&&link(help,helpLabel)}
    <span>{t('settings.pluginVersion')} {active.version}</span>
    {active.publisher&&active.publisher!==title(active)&&(!publisher||publisher===source||publisher===help||publisher===repository)&&<span>{active.publisher}</span>}
    {active.bundled&&<span>{t('settings.pluginBundledSource')}</span>}
    {source&&source!==repository&&source!==help&&link(source,t('settings.pluginSourceLink'))}
    {publisher&&publisher!==source&&publisher!==repository&&publisher!==help&&link(publisher,active.publisher||title(active))}
   </details>
  </div>:<>
   {groups.map(group=>group.items.length>0&&<section className="plugin-group" key={group.label}>
    <h2>{group.label}</h2>
    <div className="plugin-list">{group.items.map(item=>{
    return <div className="plugin-row" key={item.id}>
     <button type="button" className="plugin-row-open" data-id={item.id} onClick={event=>open(item,event.detail===0)} aria-label={`${t('settings.pluginOpenDetails',{name:title(item)})} ${status(item).label}`}>
      <PluginIcon title={title(item)} icon={item.icon}/>
      <span className="plugin-row-main"><strong>{title(item)}</strong><small>{description(item)}</small></span>
      {item.installed&&badge(item)}
      {item.installed&&<CaretRightIcon className="plugin-chevron" size={15} aria-hidden="true"/>}
     </button>
     {(!item.installed||item.status==='failed')&&actionButton(item,true)}
     {actionError?.id===item.id&&<span className="plugin-action-error" role="alert">{t('settings.pluginsChangeFailed')} <button onClick={()=>void change(item.id,actionError.action,true)}>{t('settings.pluginRetry')}</button></span>}
    </div>;
   })}</div></section>)}
   {snapshot&&!items.length&&<p className="plugin-empty">{t('settings.pluginsNoneAvailable')}</p>}
  </>}
  {active&&actionError?.id===active.id&&<p className="plugin-error" role="alert">{t('settings.pluginsChangeFailed')} <button onClick={()=>actionError.action==='uninstall'?setConfirmRemove(true):void change(active.id,actionError.action)}>{t('settings.pluginRetry')}</button></p>}
  {error&&<Recovery message={error} onRetry={()=>void load()}/>}
  {snapshot?.syncState==='failed'&&!snapshot.items.some(item=>item.installed&&item.status==='failed')&&<div className="plugin-error" role="status"><span>{t('settings.pluginSyncFailed')}</span><button type="button" onClick={()=>void load()}>{t('settings.pluginRefresh')}</button></div>}
  {snapshot?.syncState==='pending'&&!snapshot.items.some(item=>item.installed&&item.status==='pending')&&<p className="plugin-sync" role="status">{t('settings.pluginSyncPending')}</p>}
  {detail&&<SettingsDialog className="plugin-dialog" eyebrow={detail.kind==='skill'?t('settings.pluginSkills'):t('settings.pluginMCPServers')} title={detail.kind==='server'&&active?.mcpServers?.length===1?title(active):contribution(detail.entry).name} closeLabel={t('settings.pluginCloseDetail')} returnFocus={detailOrigin.current} onClose={()=>{detailSequence.current++;setDetail(null)}}>
   {contribution(detail.entry).description&&contribution(detail.entry).description!==active?.description&&<p className="plugin-dialog-description">{contribution(detail.entry).description}</p>}
   {detailBusy&&<p role="status">{t('settings.pluginDetailLoading')}</p>}
   {detailError&&<p role="alert">{t('settings.pluginDetailFailed')} <button type="button" onClick={()=>void fetchDetail(detail.kind,detail.entry,true)}>{t('settings.pluginRetry')}</button></p>}
   {detail.kind==='skill'&&detailData&&'body'in detailData&&detailData.body&&<div className="plugin-skill-body">{detailData.body}</div>}
   {detail.kind==='server'&&detailData&&'state'in detailData&&<><div className="plugin-connection-state">{t('settings.pluginConnection')}: {detailData.state==='pending'&&pendingChecks>=4?t('settings.pluginConnection_not_ready'):connectionLabel(detailData.state,t)}</div>{detailData.preview&&<p className="plugin-tool-limit">{t('settings.pluginToolsPreview')}</p>}{detailData.error&&<Recovery message={detailData.error}/>}{detailData.truncated&&<p className="plugin-tool-limit">{t('settings.pluginToolsTruncated')}</p>}{detailData.tools.length>0&&<div className="plugin-tool-list">{detailData.tools.map(tool=><ToolEntry key={tool.name} tool={tool} t={t}/>)}</div>}{active?.enabled&&detailData.state!=='not_configured'&&<button type="button" className="plugin-refresh-tools" disabled={detailBusy} onClick={()=>{setPendingChecks(0);void fetchDetail('server',detail.entry,true)}}>{t('settings.pluginRefreshTools')}</button>}</>}
  </SettingsDialog>}
 </section>;
}
