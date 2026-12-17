import {useRef,useState} from 'react';
import {WindIcon} from '@phosphor-icons/react/dist/csr/Wind';
import {PlanetIcon} from '@phosphor-icons/react/dist/csr/Planet';
import {MountainsIcon} from '@phosphor-icons/react/dist/csr/Mountains';
import {ShieldCheckIcon} from '@phosphor-icons/react/dist/csr/ShieldCheck';
import {FunnelIcon} from '@phosphor-icons/react/dist/csr/Funnel';
import {SettingGroup,SettingRow} from '../../SettingsUI';
import {ModelSummary} from './ModelSummary';
import {getEffortName} from './state';
import type {RuntimeConnectionGroup} from '../../backend/contract';
import {profileRows} from './ProfileList';
const icons={breeze:WindIcon,orbit:PlanetIcon,zenith:MountainsIcon,guardian:ShieldCheckIcon,'guardian-screen':FunnelIcon};
import type {ModelOption} from '../../backend/contract';
import type {RuntimeSettingsClient,TeamRole,TeamState} from './types';
import {ModelPicker} from './ModelPicker';
import {SettingsPage} from './SettingsPage';
import {SettingsDialog} from './SettingsDialog';
import {useI18n} from '../../i18n';
import {SettingsChevron} from '../../SettingsIcons';
const roles=['breeze','orbit','zenith','guardian'] as const;
export function TeamSettings({groups=[],team,models,client,onRefresh,inline=false,onBack=()=>{},hideHeader=false}:{groups?:RuntimeConnectionGroup[];team:TeamState;models:ModelOption[];client:RuntimeSettingsClient;onRefresh:()=>Promise<TeamState>;inline?:boolean;onBack?:()=>void;hideHeader?:boolean}){
 const {t}=useI18n(),anchor=useRef<HTMLElement|null>(null),revision=useRef(team.revision);
 const previousTeam=useRef(team);
 if(previousTeam.current!==team){previousTeam.current=team;revision.current=team.revision;}
 const reload=async()=>{revision.current=(await onRefresh()).revision;};
 const [expanded,setExpanded]=useState(false),[editing,setEditing]=useState<{role:TeamRole;label:typeof roles[number]|'guardian-screen'}|null>(null);
 const profiles=profileRows({connections:groups});
 const role=editing&&team.roles.find(role=>role.id===editing.role.id);
 const Surface=inline?SettingsPage:SettingsDialog;
 return <section className="runtime-team">
  {!inline&&<button className="runtime-team-entry" onClick={()=>setExpanded(true)}>{t('runtime.teamSettings')}<SettingsChevron/></button>}
  {(inline||expanded)&&<Surface hideHeader={hideHeader} title={t('runtime.teamSettings')} className="runtime-team-dialog" blocked={!!editing} onClose={()=>inline?onBack():setExpanded(false)}>
   {!team.available?<p className="settings-note">{team.reason}</p>:([roles.slice(0,3),['guardian','guardian-screen']] as const).map((section,index)=>
    <SettingGroup title={t(index?'settings.teamSafety':'settings.teamTasks')} key={index}>{section.map(id=>{
     const role=team.roles.find(r=>r.id===id);
     if(!role)return null;
     const Icon=icons[id];
     const row=profiles.find(r=>r.profile===role.selection.model);
     const title=row?.title||models.find(m=>m.model===role.selection.model)?.name||t(id==='guardian-screen'?'settings.agentClassifierOptional':'runtime.default');
     const label=t(`settings.task_${id==='guardian-screen'?'guardianScreen':id}`);
     const hint=getEffortName(role.selection.effort||'',t);
     return <SettingRow key={id} label={<span className="task-title" data-role={id} title={id}><Icon size={18}/>{label}</span>} description={role.problem}>
      <ModelSummary title={title} description={[label,title,row?.source,hint].filter(Boolean).join(' · ')} source={row?.brand} hint={hint} open={button=>{anchor.current=button;setEditing({role,label:id})}}/>
     </SettingRow>
    })}</SettingGroup>)}
  </Surface>}
  {editing&&role&&<ModelPicker key={editing.role.id} emptyMessage={editing.label==='guardian-screen'?t('settings.agentClassifierMissing'):undefined} anchor={anchor.current} title={t(`settings.task_${editing.label==='guardian-screen'?'guardianScreen':editing.label}`)} value={role.selection} models={models.filter(m=>role.modelIds?.includes(m.model))} onClose={()=>setEditing(null)} onReload={reload} onSave={async selection=>{await client.changeTeam({action:'bind',id:editing.role.id,selection},revision.current);await reload()}} onReset={!role.inherited?async()=>{await client.changeTeam({action:'reset',id:editing.role.id},revision.current);await reload()}:undefined}/>}
 </section>;
}
