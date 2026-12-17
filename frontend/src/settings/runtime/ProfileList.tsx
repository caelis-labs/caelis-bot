import {useEffect,useRef,useState} from 'react';
import {TrashIcon} from '@phosphor-icons/react/dist/csr/Trash';
import {PlusIcon} from '@phosphor-icons/react/dist/csr/Plus';
import type {RuntimeConfiguration,RuntimeConnectionGroup} from '../../backend/contract';
import {useI18n} from '../../i18n';
import {SettingGroup} from '../../SettingsUI';
import {SettingsDialog} from './SettingsDialog';
import {providerNames} from './OnboardingProviders';
import {ProfileIcon} from './ModelSourceIcon';
import {friendlyModel,providerBrand} from './model-label';
import type {ConnectionKind,ConnectChoice} from './types';
import './profile-list.css';

function sourceName(group:RuntimeConnectionGroup){
 if(group.kind==='agent')return group.id==='codex'?'Codex CLI':group.id==='antigravity'?'Antigravity':group.name;
 const brand=providerBrand(group.id);
 const name=brand==='codex'?'ChatGPT':providerNames[brand];
 const endpoint=group.id.split('@')[1];
 return !name?group.name:!endpoint||endpoint==='default'?name:name+' · '+endpoint;
}
export function profileRows(config:Pick<RuntimeConfiguration,'connections'>){
 return config.connections.flatMap(group=>group.models.map(m=>({
  ...m,source:sourceName(group),brand:group.kind==='agent'?group.id:providerBrand(group.id),
  title:group.kind==='agent'?m.name.replace(/^ACP · /,'').replace(/^.*? — /,''):friendlyModel(m.name||m.id)
 })));
}
type Row=ReturnType<typeof profileRows>[number];
type Props={config:RuntimeConfiguration;busy:boolean;fresh:string[];add:()=>void;remove:(profiles:string[],revision:string)=>Promise<void>};
export function ProfileList({config,busy,fresh,add,remove}:Props){
 const {t}=useI18n();
 const [search,setSearch]=useState(''),[batch,setBatch]=useState(false),[selected,setSelected]=useState<string[]>([]);
 const [confirm,setConfirm]=useState<{rows:Row[];revision:string}|null>(null);
 const [menu,setMenu]=useState<{row:Row;x:number;y:number}|null>(null);
 const pop=useRef<HTMLDivElement>(null);
 const rows=profileRows(config).sort((a,b)=>Number(fresh.includes(b.profile||''))-Number(fresh.includes(a.profile||'')));
 const query=search.trim().toLowerCase();
 const shown=rows.filter(r=>[r.id,r.name,r.title,r.source,r.remote,query.includes(':')?r.profile:r.profile?.replace(/^provider:/,'')].some(v=>v?.toLowerCase().includes(query)));
 const ids=shown.flatMap(r=>r.profile?[r.profile]:[]);
 const marked=rows.filter(r=>r.profile&&selected.includes(r.profile));
 const all=ids.length>0&&ids.every(id=>selected.includes(id));
 function choose(list:string[],on:boolean){setSelected(old=>on?[...new Set([...old,...list])]:old.filter(id=>!list.includes(id)))}
 function ask(list:Row[]){setConfirm({rows:list,revision:config.revision});setMenu(null)}
 function manage(row?:Row){setSelected(row?.profile?[row.profile]:[]);setBatch(!batch);setMenu(null)}
 useEffect(()=>{
  if(!menu)return;
  pop.current?.querySelector('button')?.focus({preventScroll:true});
  const hide=()=>setMenu(null);
  const escape=(e:KeyboardEvent)=>{if(e.key==='Escape'){e.preventDefault();hide()}};
  window.addEventListener('keydown',escape,true);
  const outside=(e:Event)=>{if(!pop.current?.contains(e.target as Node))hide()};
  document.addEventListener('focusin',outside,true);document.addEventListener('pointerdown',outside,true);window.addEventListener('scroll',hide,true);
  return()=>{window.removeEventListener('keydown',escape,true);document.removeEventListener('focusin',outside,true);document.removeEventListener('pointerdown',outside,true);window.removeEventListener('scroll',hide,true)};
 },[menu]);
 return <div className="profile-list">
  <div className="profile-header"><strong>{t('settings.profileModels')}</strong><button className="primary" disabled={busy} onClick={add}><PlusIcon size={15}/>{t('settings.profileAdd')}</button></div>
  <div className="profile-tools"><input type="search" value={search} aria-label={t('settings.modelSearch')} placeholder={t('settings.modelSearch')} onChange={e=>setSearch(e.target.value)}/><button className="text-action" disabled={busy} onClick={()=>manage()}>{t(batch?'common.cancel':'settings.manageProfiles')}</button></div>
  {batch&&<div className="profile-tools"><label><input type="checkbox" disabled={!ids.length} checked={all} onChange={e=>choose(ids,e.target.checked)}/>{t('settings.selectShown')}</label><button className="text-action" disabled={!marked.length||busy} onClick={()=>ask(marked)}>{t('settings.removeProfiles')} ({marked.length})</button></div>}
  <SettingGroup>{shown.map(row=>{
   const id=row.profile||'';
   return <div key={id||row.id} className={'profile-row'+(fresh.includes(id)?' is-new':'')} onContextMenu={e=>{
    if(batch||busy||!id)return;
    e.preventDefault();setMenu({row,x:Math.max(0,Math.min(e.clientX,innerWidth-185)),y:Math.max(0,Math.min(e.clientY,innerHeight-100))})
   }}>
    <ProfileIcon id={row.brand}/><span title={row.title}>{row.title}</span><small title={row.source}>{row.source}</small>
    {batch?<input type="checkbox" aria-label={row.title+' · '+row.source} disabled={!id||busy} checked={selected.includes(id)} onChange={e=>choose([id],e.target.checked)}/>:<button className="profile-remove" aria-label={t('runtime.remove')+' '+row.title+' · '+row.source} disabled={busy||!id} onClick={()=>ask([row])}><TrashIcon size={16}/></button>}
   </div>;
  })}{!shown.length&&<p className="profile-empty">{t('runtime.noModelsFound')}</p>}</SettingGroup>
  {menu&&<div className="profile-menu" ref={pop} style={{left:menu.x,top:menu.y}}><button onClick={()=>ask([menu.row])}>{t('runtime.remove')}</button><button onClick={()=>manage(menu.row)}>{t('settings.manageProfiles')}</button></div>}
  {confirm&&<SettingsDialog title={t('runtime.remove')} className="profile-confirm" busy={busy} onClose={()=>setConfirm(null)}>
   {confirm.rows.map(row=><div className="profile-pair" key={row.profile}><strong>{row.title}</strong><small>{row.source}</small></div>)}
   <div className="setup-end"><button disabled={busy} onClick={()=>setConfirm(null)}>{t('common.cancel')}</button><button disabled={busy} onClick={()=>{setConfirm(null);setBatch(false);setSelected([]);void remove(confirm.rows.map(r=>r.profile!),confirm.revision)}}>{t('runtime.remove')}</button></div>
  </SettingsDialog>}
 </div>;
}

type Provider=ConnectChoice&{kind:ConnectionKind};
export function ProviderGrid({choices,open}:{choices:Provider[];open:(p:Provider)=>void}){
 const {t}=useI18n(),[search,setSearch]=useState('');
 const rank=(p:Provider)=>p.custom||p.id==='custom'?100:({codex:0,deepseek:1,grok:3,antigravity:4} as Record<string,number>)[p.id]??10;
 const visible=[...choices].sort((a,b)=>rank(a)-rank(b)).map(p=>{
  const name=p.id==='codex'?(p.kind==='agent'?'Codex CLI':'ChatGPT'):p.id==='antigravity'?'Antigravity':p.id==='custom'?t('runtime.providerCustom'):providerNames[p.id]||p.name;
  return {p,name};
 }).filter(({p,name})=>[name,p.id,p.name].join(' ').toLowerCase().includes(search.trim().toLowerCase()));
 return <div className="profile-list">
 <div className="profile-tools"><input type="search" aria-label={t('settings.sourceSearch')} placeholder={t('settings.sourceSearch')} value={search} onChange={e=>setSearch(e.target.value)}/></div>
 <div className="profile-grid">{visible.map(({p,name})=>{
  return <button key={p.kind+p.id} onClick={()=>open(p)}><ProfileIcon id={p.id}/><span>{name}<small>{p.kind==='agent'?t('settings.localProgram'):p.kind==='account'?t('connections.accountLogin'):['magpie','ollama'].includes(p.id)?t('runtime.gatewayAddress'):t('connections.apiKey')}</small></span></button>
 })}</div>
 {!visible.length&&choices.length>0&&<p className="profile-empty">{t('connections.noChoices')}</p>}
 </div>
}
