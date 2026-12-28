import {Recovery} from './SurfaceBoundary';
import {recoverRead} from './read-recovery';
import { lazy, Suspense, useEffectEvent, useEffect, useRef, useState } from 'react';
import { wardrobe, lookKey, outfits, characterSource, berryWinterKey, defaultCharacterKey, sakuraTeaKey, starWitchKey } from './character/assets';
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
 const run=async(method:'SelectAppearance'|'ImportContent'|'RemoveContent',...args:unknown[])=>{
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
   if(alive.current)setError(t(method==='SelectAppearance'?'settings.costumeSaveFailed':'settings.packUpdateFailed'));
  }finally{running.current=false;if(alive.current)setBusy(false);}
 };
 return {state,busy,error,run,clearError:()=>setError('')};
}

function PackManager(){
 const {t}=useI18n(),{state,busy,error,run}=useCatalog();
 return <>
  <SettingGroup><SettingRow label={t('settings.importContentPack')} description={t('settings.importContentPackDescription')}><button disabled={busy||!state} onClick={()=>void run('ImportContent')}>{busy?t('common.loading'):t('settings.importButton')}</button></SettingRow>
   {state?.packs.map(p=><SettingRow key={p.id} label={`${p.name} · ${p.version}`} description={t('settings.importedPackDetails',{author:p.author,license:p.license})}><button disabled={busy||p.active} title={p.active?t('settings.packInUseHint'):''} onClick={()=>void run('RemoveContent',p.id)}>{p.active?t('settings.packActive'):t('settings.packRemove')}</button></SettingRow>)}
  </SettingGroup>
  {error&&<Recovery message={error}/>}
 </>;
}

export function ContentPacks(){
 const {t}=useI18n(),[open,setOpen]=useState(false);
 return <details className="content-packs" onToggle={e=>setOpen(e.currentTarget.open)}>
  <summary>{t('settings.contentPacks')}</summary>
  {open&&<PackManager/>}
 </details>;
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
 const {t}=useI18n();
 const [trial,setTrial]=useState({revision:appearance.revision,key:appearance.key}),[ready,setReady]=useState('');
 const draft=trial.revision===appearance.revision?trial.key:appearance.key;
 const setDraft=(key:string)=>{onEdit();setTrial({revision:appearance.revision,key});};
 const [category,setSlot]=useState<Slot>('set');
 const slot=wardrobe.has(draft)?category:'set';
 const look=wardrobe.get(draft),changed=draft!==appearance.key;
 const selected=slot==='set'?draft:slot==='clothing'?look?.body:look?.head;
 const model=look?'':catalog.characters.find(c=>c.id===draft)?.model??(draft===appearance.key?appearance.model:'');
 const row=useRef<HTMLDivElement>(null);
 useEffect(()=>{
  const items=row.current,item=items?.querySelector<HTMLButtonElement>('[aria-pressed=true]');
  if(items&&item)items.scrollLeft=item.offsetLeft-(items.clientWidth-item.offsetWidth)/2;
 },[slot,selected]);
 const choose=(id:string)=>{
  setDraft(!look||slot==='set'?id:slot==='clothing'?lookKey(id,look.head):lookKey(look.body,id));
 };
 const outfitName=(id:string,name:string)=>{
  switch(id){
   case defaultCharacterKey:return t('settings.caelisSage');
   case starWitchKey:return t('settings.caelisStarWitch');
   case berryWinterKey:return t('settings.caelisBerryWinter');
   case sakuraTeaKey:return t('settings.caelisSakuraTea');
   case 'builtin:whale-girl/maid':return t('settings.whaleGirl');
   default:return name;
  }
 };
 return <>
  <Suspense fallback={<div className="character-preview"/>}>
   <CharacterPreview appearance={{...appearance,key:draft,model}} onReady={setReady}/>
  </Suspense>
  <div className="wardrobe-slots" role="group" aria-label={t('settings.characterAndCostume')}>
   {slots.map(id=><button key={id} disabled={busy||(!look&&id!=='set')} aria-pressed={id===slot} onClick={()=>setSlot(id)}>
    {t(id==='set'?'settings.outfitSet':id==='clothing'?'settings.clothing':'settings.headwear')}
   </button>)}
  </div>
  <div ref={row} className="wardrobe-items" key={slot}>
   {catalog.characters.filter(c=>slot==='set'||outfits.includes(c.id)).map(c=>{
    const title=outfitName(c.id,c.name)+(c.pack?' — '+c.group:'');
    const poster=characterSource(c.id,'').poster;
    const src=c.poster??poster?.replace('poster.png',slot+'.png');
    return <button key={c.id} aria-pressed={selected===c.id} disabled={busy} title={title} onClick={()=>choose(c.id)}>
     {src&&<img src={src} loading="lazy" alt="" draggable={false}/>}<span>{title}</span>
    </button>;
   })}
  </div>
  <div className="wardrobe-actions">
   <button disabled={busy||!changed} onClick={()=>{setDraft(appearance.key);if(!wardrobe.has(appearance.key))setSlot('set');}}>{t('common.cancel')}</button>
   <button className="primary" disabled={busy||!changed||ready!==draft} onClick={()=>save(draft)}>{t('settings.applyOutfit')}</button>
  </div>
 </>;
}
