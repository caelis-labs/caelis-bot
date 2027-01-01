import {formatMessage} from './i18n/core';
import {Recovery} from './SurfaceBoundary';
import {recoverRead} from './read-recovery';
import { lazy, Suspense, useEffectEvent, useEffect, useRef, useState } from 'react';
import { wardrobe, outfitKey, headwearKey, outfits, characterSource, sets } from './character/assets';
import { desktop } from './desktop';
import { notifyWebAppearance, acceptAppearance, useAppearance, type ContentState, type Appearance } from './appearance';
import { SettingGroup, SettingRow } from './SettingsUI';
import { useI18n } from './i18n';

const CharacterPreview=lazy(()=>import('./CharacterPreview').then(m=>({default:m.CharacterPreview})));

function useCatalog(){
 const {t}=useI18n();
 const loadFailed=useEffectEvent(()=>t('settings.appearanceLoadFailed'));
 const [state,setState]=useState<ContentState|null>(null),[busy,setBusy]=useState(false),[error,setError]=useState('');
 const running=useRef(false),alive=useRef(true);
 const receive=(next:ContentState)=>{
  acceptAppearance(next.appearance);
  if(alive.current)setState(old=>!old||next.appearance.revision>=old.appearance.revision?next:old);
 };
 useEffect(()=>{
  alive.current=true;
  const controller=new AbortController();
  let request=0;
  const refresh=()=>{
   const mine=++request;
   void recoverRead(()=>desktop<ContentState>('ContentState'),controller.signal).then(next=>{
    if(request===mine){receive(next);setError('');}
   }).catch(()=>{if(!controller.signal.aborted&&request===mine)setError(loadFailed());});
  };
  refresh();
  window.addEventListener('appearance-changed',refresh);
  return()=>{
   alive.current=false;
   controller.abort();
   window.removeEventListener('appearance-changed',refresh);
  };
 },[]);
 const run=async(method:'SelectAppearance'|'ImportContent'|'RemoveContent'|'SetContentEnabled',...args:unknown[])=>{
  if(running.current)return;
  running.current=true;setBusy(true);setError('');
  try{receive(await desktop<ContentState>(method,...args));notifyWebAppearance();}
  catch{
   // A missing response may follow a completed write. Only re-read the selection.
   if(method==='SelectAppearance'){
    try{
     const next=await recoverRead(()=>desktop<ContentState>('ContentState'));
     receive(next);
     if(next.appearance.selection.character===args[0]&&next.appearance.selection.avatar===args[1]){notifyWebAppearance();return;}
    }catch{/* Keep the last confirmed selection. */}
   }
   if(method!=='SelectAppearance'){
    try{receive(await recoverRead(()=>desktop<ContentState>('ContentState')));notifyWebAppearance();}catch{/* Preserve prior view. */}
   }
   if(alive.current)setError(t(method==='SelectAppearance'?'settings.costumeSaveFailed':'settings.packUpdateFailed'));
  }finally{running.current=false;if(alive.current)setBusy(false);}
 };
 return {state,busy,error,run,clearError:()=>setError('')};
}

export function ContentPacks(){
 const {t}=useI18n(),{state,busy,error,run}=useCatalog();
 return <>
  <SettingGroup><SettingRow label={t('settings.importContentPack')} description={t('settings.importContentPackDescription')}><button disabled={busy||!state} onClick={()=>void run('ImportContent')}>{busy?t('common.loading'):t('settings.importButton')}</button></SettingRow>
   {state?.packs.map(p=><SettingRow key={p.id} label={p.name+' · '+p.version+(p.active?' · '+t('settings.packActive'):'')}
     description={[t('settings.importedPackDetails',{author:p.author,license:p.license}),p.items.join('、'),p.active?t('settings.packInUseHint'):''].filter(Boolean).join(' · ')}>
     <button disabled={busy} onClick={()=>void run('SetContentEnabled',p.id,!p.enabled)}>{t(p.enabled?'settings.disableExtension':'settings.enableExtension')}</button>
     <button disabled={busy||p.active} onClick={()=>void run('RemoveContent',p.id)}>{t('settings.packRemove')}</button>
   </SettingRow>)}
  </SettingGroup>
  {error&&<Recovery message={error}/>}
 </>;
}

export function AppearanceSettings(){
 const {state,busy,error,run,clearError}=useCatalog(),appearance=useAppearance();
 return <section className="appearance-settings">
  {state&&<Wardrobe appearance={appearance} catalog={state} busy={busy} onEdit={clearError}
    save={id=>void run('SelectAppearance',id,'follow')}/>}
  {error&&<Recovery message={error}/>}
 </section>;
}

const slots=['set','clothing','headwear'] as const;
type Slot=typeof slots[number];
function Wardrobe({appearance,catalog,busy,onEdit,save}:{appearance:Appearance;catalog:ContentState;busy:boolean;onEdit:()=>void;save:(id:string)=>void}){
 const {t,locale}=useI18n();
 const [trial,setTrial]=useState({revision:appearance.revision,key:appearance.key}),[ready,setReady]=useState('');
 const draft=trial.revision===appearance.revision?trial.key:appearance.key;
 const setDraft=(key:string)=>{onEdit();setTrial({revision:appearance.revision,key});};
 const [category,setSlot]=useState<Slot>('set');
 const [body,head]=draft.split('+');
 const look=wardrobe.get(draft)??(head?{body,head}:undefined),changed=draft!==appearance.key;
 const slot=look?category:'set';
 const clothing=catalog.characters.find(c=>c.id===look?.body);
 const headwear=catalog.characters.find(c=>c.id===look?.head);
 const compatible=(id:string,base?:string)=>(sets[id]?.clothing.base??base)===(sets[look?.body??'']?.clothing.base??clothing?.base);
 const selected=slot==='set'?draft:slot==='clothing'?look?.body:look&&headwearKey(look.head);
 const model=look?'':catalog.characters.find(c=>c.id===draft)?.model??(draft===appearance.key?appearance.model:'');
 const row=useRef<HTMLDivElement>(null);
 useEffect(()=>{
  const items=row.current,item=items?.querySelector<HTMLButtonElement>('[aria-pressed=true]');
  if(items&&item)items.scrollLeft=item.offsetLeft-(items.clientWidth-item.offsetWidth)/2;
 },[slot,selected]);
 const choose=(id:string)=>{
  setDraft(!look||slot==='set'?id:slot==='clothing'?outfitKey(id,look.head):outfitKey(look.body,id));
 };
 const outfitName=(id:string,name:string)=>{
  if(slot==='headwear'&&id==='builtin:ne10/prism')return t('settings.neStar');
  const label=sets[id]?.label;
  if(label)return formatMessage(locale,label);
  return id==='builtin:whale-girl/maid'?t('settings.whaleGirl'):name;
 };
 return <>
  <Suspense fallback={<div className="character-preview"/>}>
   <CharacterPreview appearance={{...appearance,key:draft,model,clothing,headwear}} onReady={setReady}/>
  </Suspense>
  <div className="wardrobe-slots" role="group" aria-label={t('settings.characterAndCostume')}>
   {slots.map(id=><button key={id} disabled={busy||(!look&&id!=='set')} aria-pressed={id===slot} onClick={()=>setSlot(id)}>
    {t(id==='set'?'settings.outfitSet':id==='clothing'?'settings.clothing':'settings.headwear')}
   </button>)}
  </div>
  <div ref={row} className="wardrobe-items" key={slot}>
   {catalog.characters.filter(c=>{
    if(slot==='set')return !c.slot||c.slot==='set';
    if(slot==='headwear'&&headwearKey(c.id)!==c.id)return false;
    return compatible(c.id,c.base)&&(outfits.includes(c.id)||c.slot===slot);
   }).map(c=>{
    const title=outfitName(c.id,c.name)+(c.pack?' — '+c.group:'');
    const poster=characterSource(c.id,'').poster;
    const src=c.poster??poster?.replace('poster.png',slot+'.png');
    return <button key={c.id} aria-pressed={selected===c.id} disabled={busy} title={title} onClick={()=>choose(c.id)}>
     {src&&<img src={src} loading="lazy" alt="" draggable={false}/>}<span>{title}</span>
    </button>;
   })}
  </div>
  <div className="wardrobe-actions">
   <button disabled={busy||!changed} onClick={()=>{setDraft(appearance.key);if(!wardrobe.has(appearance.key)&&!appearance.key.includes("+"))setSlot('set');}}>{t('common.cancel')}</button>
   <button className="primary" disabled={busy||!changed||ready!==draft} onClick={()=>save(draft)}>{t('settings.applyOutfit')}</button>
  </div>
 </>;
}
