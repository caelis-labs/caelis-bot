import {useEffect, useId, useLayoutEffect, useRef, useState, type CSSProperties} from 'react';
import {Recovery} from '../../SurfaceBoundary';
import {CaretUpDownIcon, LightningIcon} from '../../SettingsIcons';
import {DotsThreeIcon} from '@phosphor-icons/react/dist/csr/DotsThree';
import {GaugeIcon} from '@phosphor-icons/react/dist/csr/Gauge';
import caelisIcon from './provider-icons/caelis.svg';
import codexIcon from './provider-icons/codex.png';
import antigravityIcon from './provider-icons/antigravity.svg';
import {ModelRows, moveChoiceFocus} from './ModelRows';
import type {ModelOption} from '../../backend/contract';
import {useI18n} from '../../i18n';
import type {ModelSelection} from './types';
import {changeModelParameters, chooseModel, defaultModel, advertisedSpeedTiers, advertisedSpeedValue, getEffortName, inheritedSelection, selectionSummary, tierName, validSelection} from './state';
import {ConfigurationError} from './client';
import {SettingsDialog} from './SettingsDialog';
import {modelPickerErrorKey} from './model-picker-errors';

export {ModelRows} from './ModelRows';

export type ModelSource = {id:string; label:string; pending?:boolean; failed?:boolean};

export function ModelSummary({value, models, disabled, onClick, label, unbound = false, showDetail = true, runtimeDefault}: {
 value: ModelSelection; models: ModelOption[]; disabled?: boolean; onClick: (anchor: HTMLElement) => void; label: string; unbound?: boolean; showDetail?: boolean; runtimeDefault?: ModelSelection | null;
}) {
 const {t} = useI18n();
 const summary = unbound && !value.model ? {name:t('runtime.unbound'), detail:''} : selectionSummary(value, models, t, runtimeDefault);
 return <button className="runtime-model-summary" aria-label={t('runtime.configureModel', {label})} disabled={disabled} onClick={event=>onClick(event.currentTarget)}><span><strong>{summary.name}</strong>{showDetail&&summary.detail&&<small>{summary.detail}</small>}</span><CaretUpDownIcon aria-hidden="true" size={14} className="settings-selector-icon"/></button>;
}

const providerIcons:Partial<Record<string,string>>={caelis:caelisIcon,codex:codexIcon,antigravity:antigravityIcon};

function ModelSourceIcon({source}:{source:string}) {
 const icon=providerIcons[source];
 if(source==='caelis')return <span className="model-picker-source-icon" aria-hidden="true" style={{maskImage:`url("${caelisIcon}")`}}/>;
 return icon?<img className="model-picker-source-icon" src={icon} alt=""/>:null;
}

function SourceActions({name,pending,disabled,onRefresh}:{name:string;pending?:boolean;disabled:boolean;onRefresh:()=>void}) {
 const {t}=useI18n();
 const disclosure=useRef<HTMLDetailsElement>(null);
 useEffect(()=>{
  const dismiss=(event:PointerEvent)=>{
   const details=disclosure.current;
   if(details?.open&&!details.contains(event.target as Node))details.open=false;
  };
  document.addEventListener('pointerdown',dismiss,true);
  return()=>document.removeEventListener('pointerdown',dismiss,true);
 },[]);
 const close=(details:HTMLDetailsElement)=>{
  details.open=false;
  details.querySelector('summary')?.focus();
 };
 const label=t('runtime.providerModelActions',{name});
 return <details className="model-picker-source-actions" ref={disclosure}
  onBlur={event=>{if(event.relatedTarget&&!event.currentTarget.contains(event.relatedTarget))event.currentTarget.open=false;}}
  onKeyDown={event=>{
   if(event.key!=='Escape'||!event.currentTarget.open)return;
   event.preventDefault();
   event.stopPropagation();
   close(event.currentTarget);
  }}>
  <summary aria-label={label} title={label}><DotsThreeIcon size={19} weight="bold" aria-hidden="true"/></summary>
  <div className="model-picker-source-menu">
   <button type="button" className="model-picker-refresh" disabled={pending||disabled} onPointerDown={event=>event.preventDefault()} onClick={event=>{
    close(event.currentTarget.closest('details')!);
    onRefresh();
   }}>{t('runtime.refreshProviderModels',{name})}</button>
  </div>
 </details>;
}

export function ModelPicker({title, description, value, models, inherited = false, onSave, onClose, onReset, onReload, anchor, runtimeDefault, sources, modelSources, initialSource, selectedSource, onSource, onRefresh, emptyMessage}: {
 title:string; description?:string; value:ModelSelection; models:ModelOption[]; inherited?:boolean; anchor?:HTMLElement|null; runtimeDefault?:ModelSelection|null; emptyMessage?:string;
 sources?:readonly ModelSource[]; modelSources?:Record<string,string>; initialSource?:string; selectedSource?:string;
 onSource?:(id:string)=>void; onRefresh?:(id:string)=>void;
 onSave:(value:ModelSelection)=>Promise<void>; onClose:()=>void; onReset?:()=>Promise<void>; onReload?:()=>Promise<void>;
}) {
 const {t}=useI18n();
 const [source,setSource]=useState(initialSource||sources?.[0]?.id||'');
 const [focusedSource,setFocusedSource]=useState<string|null>(null);
 const sourcePanelID=useId();
 const sourceTabs=useRef<HTMLDivElement>(null);
 useLayoutEffect(()=>{
  sourceTabs.current?.querySelector<HTMLButtonElement>('[aria-selected="true"]')?.focus({preventScroll:true});
 },[]);
 const [edited,setDraft]=useState<ModelSelection|null>(null);
 const [busy,setBusy]=useState(false), [error,setError]=useState(''), [blocked,setBlocked]=useState(false);
 const working=useRef(false);
 const draft=edited??value;
 const currentSource=sources?.find(item=>item.id===source);
 const visible=sources?models.filter(model=>modelSources?.[model.model]===source):models;
 const selected=visible.find(model=>model.model===draft.model);
 const model=selected||(!draft.model?defaultModel(visible,runtimeDefault):undefined);
 const tier=advertisedSpeedValue(model,draft.serviceTier||(!draft.model?runtimeDefault?.serviceTier||'':''));
 const speedUnavailable=!!model&&!!draft.serviceTier&&!tier;
 const effort=draft.effort||(!draft.model?runtimeDefault?.effort:'')||model?.defaultEffort||'';

 const valid=(!sources||!!selected)&&validSelection(draft,models,inherited);
 const changed=draft.model!==value.model||draft.effort!==value.effort||draft.serviceTier!==value.serviceTier;
 const confirm=async()=>{
  if(working.current||blocked||!valid||!changed)return;
  working.current=true;setBusy(true);setError('');
  try {
   await onSave(draft);
   onClose();
  } catch(e) {
   setError(t(modelPickerErrorKey(e)));
   if(e instanceof ConfigurationError&&(e.unknown||e.receipt.outcome==='conflicted'))setBlocked(true);
  } finally {
   working.current=false;setBusy(false);
  }
 };
 const select=(id:string)=>{
  if(id===draft.model||working.current)return;
  const option=visible.find(item=>item.model===id);
  if(!option){if(!id&&inherited)setDraft(inheritedSelection);return;}
  const next=chooseModel(option);
  if(option.efforts.includes(draft.effort))next.effort=draft.effort;
  setError('');setDraft(next);
 };
 const change=(patch:Partial<ModelSelection>)=>{
  if(!model||working.current)return;
  const base=advertisedSpeedValue(model,draft.serviceTier);
  const selection={...draft,effort:draft.effort||effort,serviceTier:base||draft.serviceTier};
  setError('');setDraft(changeModelParameters(selection,model,patch,runtimeDefault));
 };
 const reset=async()=>{
  if(working.current)return;
  working.current=true;setBusy(true);setError('');
  try {await onReset?.();onClose();} catch {setError(t('runtime.actionFailed'));}
  finally {working.current=false;setBusy(false);}
 };
 const failed=!!currentSource?.failed&&!currentSource.pending;
 const retry=failed&&onRefresh&&<button type="button" className="text-action" disabled={busy} onClick={()=>onRefresh(source)}>{t('settings.runtimeTryAgain')}</button>;
 const header=sources&&<div className="model-picker-toolbar">
  <div className="model-picker-sources" ref={sourceTabs} role="tablist" aria-label={t('runtime.modelSources')}
   onBlur={event=>{if(!event.currentTarget.contains(event.relatedTarget))setFocusedSource(null)}}
   onKeyDown={event=>moveChoiceFocus(event,'[role="tab"]','ArrowLeft','ArrowRight')}>
   {sources.map(item=><button type="button" role="tab" key={item.id} id={sourcePanelID+'-'+item.id} aria-controls={sourcePanelID}
    aria-selected={item.id===source} tabIndex={item.id===(focusedSource||source)?0:-1} onFocus={()=>setFocusedSource(item.id)}
    onClick={()=>{setSource(item.id);onSource?.(item.id)}}><ModelSourceIcon source={item.id}/><span>{item.label}</span></button>)}
  </div>
  {onRefresh&&currentSource&&<SourceActions key={source} name={currentSource.label} pending={currentSource.pending} disabled={busy} onRefresh={()=>onRefresh(source)}/>}
 </div>;
 return <SettingsDialog className="runtime-model-picker runtime-model-popover runtime-model-compact" anchor={anchor} title={title} description={description} headerContent={header} busy={busy} returnFocus={anchor} onClose={onClose}>
  <div className="model-picker-panel" id={sources?sourcePanelID:undefined} role={sources?'tabpanel':undefined} aria-labelledby={sources?sourcePanelID+'-'+source:undefined}
   tabIndex={sources&&!visible.length?0:undefined}>
   <ModelRows key={source} models={inherited?[{model:'',name:t('runtime.default')},...visible]:visible} value={draft.model} pending={currentSource?.pending} emptyMessage={failed?t('settings.runtimeStatusFailed'):emptyMessage} recovery={retry} disabled={blocked||busy} onSelect={select}/>
   {model&&<ModelParameters key={model.model} model={model} value={{...draft,effort,serviceTier:speedUnavailable?draft.serviceTier:tier}} disabled={blocked||busy} onChange={change}/>}
   {speedUnavailable&&<p role="status" className="settings-note">{t('runtime.savedSpeedUnavailable')}</p>}
   {draft.model&&!currentSource?.pending&&(!sources||(modelSources?.[draft.model]||selectedSource)===source)&&!selected&&<p role="status" className="settings-note">{t('runtime.modelUnavailable')}</p>}
   {model&&draft.effort&&!model.efforts.includes(draft.effort)&&<p role="status" className="settings-note">{t('runtime.modelUnavailable')}</p>}
   {failed&&visible.length>0&&<div className="model-picker-recovery"><p role="status" className="settings-note">{t('runtime.catalogStale')}</p>{retry}</div>}
  </div>
  {busy&&<p role="status" className="settings-note">{t('runtime.saving')}</p>}
  {error&&<Recovery message={error} onRetry={onReload?()=>{void onReload().then(()=>{setError('');setDraft(null);setBlocked(false)}).catch(()=>{});}:undefined}/>}
  {onReset&&<button type="button" disabled={busy||blocked} className="text-action runtime-reset-binding" onClick={()=>void reset()}>{t('runtime.resetRoleDefaultBinding')}</button>}
  <div className="setup-end model-picker-actions">
   <button type="button" disabled={busy} onClick={onClose}>{t('common.cancel')}</button>
   <button type="button" className="primary" disabled={busy||blocked||!valid||!changed} onClick={()=>void confirm()}>{t('runtime.confirmModel')}</button>
  </div>
 </SettingsDialog>;
}

const effortOrder=['none','minimal','low','medium','high','xhigh','max','ultra'];
export function ModelParameters({model,value,disabled=false,onChange}:{
 model?:ModelOption; value:ModelSelection; disabled?:boolean; onChange:(patch:Partial<ModelSelection>)=>void;
}) {
 const efforts=[...new Set(model?.efforts.filter(Boolean)||[])].sort((a,b)=>{
  const rank=(id:string)=>effortOrder.includes(id)?effortOrder.indexOf(id):effortOrder.length;
  return rank(a)-rank(b);
 });
 const speeds=advertisedSpeedTiers(model);
 const defaultTier=model?.defaultServiceTier;
 const chosenTier=value.serviceTier||(defaultTier?advertisedSpeedValue(model,defaultTier)||undefined:speeds.find(tier=>['','default','standard'].includes(tier.id))?.id);
 if(efforts.length<2&&speeds.length<2)return null;
 return <div className="model-parameters">
  {efforts.length>1&&<EffortScale efforts={efforts} value={value.effort||model?.defaultEffort||''} disabled={disabled} onChange={effort=>onChange({effort})}/>}
  {speeds.length>1&&<SpeedSegments tiers={speeds} value={chosenTier} disabled={disabled} onChange={serviceTier=>onChange({serviceTier})}/>}
 </div>;
}

function speedIcon(tier:string) {
 if(tier==='ultrafast')return <span className="model-speed-double"><LightningIcon size={17}/><LightningIcon size={17}/></span>;
 if(tier==='fast'||tier==='priority')return <LightningIcon size={19}/>;
 if(!tier||tier==='standard'||tier==='default')return <GaugeIcon size={19}/>;
 return null;
}

function SpeedSegments({tiers,value,disabled,onChange}:{
 tiers:ReturnType<typeof advertisedSpeedTiers>; value?:string; disabled:boolean; onChange:(tier:string)=>void;
}) {
 const {t}=useI18n();
 const id=useId();
 return <div className="runtime-speed-row">
  <span className="runtime-parameter-heading" id={id}>{t('runtime.responseSpeed')}</span>
  <div className="model-speed-segments" role="radiogroup" aria-labelledby={id}>
   {tiers.map(tier=>{
    const name=tierName(tier.id,tier.name,t);
    const tip=[name,tier.description].filter(Boolean).join(' — ');
    const icon=speedIcon(tier.id);
    return <label key={tier.id} title={tip} className={icon?undefined:'model-speed-named'}>
     <input type="radio" name={id} value={tier.id} checked={value===tier.id} aria-label={name}
      disabled={disabled} onChange={()=>onChange(tier.id)}/>
     <span className="model-speed-icon" aria-hidden="true">{icon||name}</span>
    </label>;
   })}
  </div>
 </div>;
}

function EffortScale({efforts,value,disabled,onChange}:{efforts:string[];value:string;disabled:boolean;onChange:(effort:string)=>void}) {
 const {t}=useI18n();
 const id=useId(), input=useRef<HTMLInputElement>(null), pointer=useRef<number|null>(null);
 const [preview,setPreview]=useState<number|null>(null);
 const onRelease=useRef(onChange);
 onRelease.current=onChange;
 useEffect(()=>{
  const end=(event:PointerEvent)=>{
   if(event.pointerId!==pointer.current)return;
   pointer.current=null;
   if(event.type==='pointerup'&&input.current&&!input.current.disabled)onRelease.current(efforts[input.current.valueAsNumber]);
   setPreview(null);
  };
  window.addEventListener('pointerup',end);
  window.addEventListener('pointercancel',end);
  return()=>{window.removeEventListener('pointerup',end);window.removeEventListener('pointercancel',end)};
 },[efforts.join('\x00')]);
 const selected=efforts.indexOf(value), index=preview??Math.max(0,selected);
 const percent=(i:number)=>100*i/(efforts.length-1)+'%';
 const hasValue=preview!==null||selected>=0;
 const label=(hasValue?getEffortName(efforts[index],t):getEffortName(value,t))||t('runtime.default');
 return <div className="runtime-effort-control">
  <div className="model-effort-label">
   <label className="runtime-parameter-heading" htmlFor={id}>{t('runtime.reasoningEffort')}</label>
   <span className="model-effort-value" aria-hidden="true">{label}</span>
  </div>
  <div className="model-effort-scale" data-value={hasValue} style={{'--effort-fill':percent(hasValue?index:0)} as CSSProperties}>
   <div className="model-effort-rail" aria-hidden="true">{efforts.map((level,i)=><span key={level} style={{left:percent(i)}} data-past={hasValue&&i<=index}/>)}</div>
   <input type="range" ref={input} id={id} min={0} max={efforts.length-1} step={1} value={index} disabled={disabled} aria-valuetext={label} title={label}
    onPointerDown={e=>{pointer.current=e.pointerId}}
    onChange={e=>{const n=e.currentTarget.valueAsNumber;if(pointer.current===null)onChange(efforts[n]);else setPreview(n)}}/>
  </div>
 </div>;
}
