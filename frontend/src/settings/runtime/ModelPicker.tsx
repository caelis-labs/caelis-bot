import {useEffect, useId, useRef, useState, type CSSProperties} from 'react';
import {Recovery} from '../../SurfaceBoundary';
import {SettingsSelect} from '../../SettingsSelect';
import {ArrowClockwiseIcon, CaretUpDownIcon, CheckIcon} from '../../SettingsIcons';
import type {ModelOption} from '../../backend/contract';
import {useI18n} from '../../i18n';
import type {ModelSelection} from './types';
import {changeModelParameters, chooseModel, defaultModel, advertisedSpeedTiers, advertisedSpeedValue, getEffortName, inheritedSelection, selectionSummary, tierName, validSelection} from './state';
import {ConfigurationError} from './client';
import {SettingsDialog} from './SettingsDialog';

export type ModelSource = {id:string; label:string; pending?:boolean; failed?:boolean};

export function ModelSummary({value, models, disabled, onClick, label, unbound = false, showDetail = true, runtimeDefault}: {
 value: ModelSelection; models: ModelOption[]; disabled?: boolean; onClick: (anchor: HTMLElement) => void; label: string; unbound?: boolean; showDetail?: boolean; runtimeDefault?: ModelSelection | null;
}) {
 const {t} = useI18n();
 const summary = unbound && !value.model ? {name:t('runtime.unbound'), detail:''} : selectionSummary(value, models, t, runtimeDefault);
 return <button className="runtime-model-summary" aria-label={t('runtime.configureModel', {label})} disabled={disabled} onClick={event=>onClick(event.currentTarget)}><span><strong>{summary.name}</strong>{showDetail&&summary.detail&&<small>{summary.detail}</small>}</span><CaretUpDownIcon aria-hidden="true" size={14} className="settings-selector-icon"/></button>;
}

export function ModelRows({models, value, disabled, pending, emptyMessage, onSelect}:{
 models:Pick<ModelOption,'model'|'name'>[]; value:string; disabled?:boolean; pending?:boolean; emptyMessage?:string; onSelect:(id:string)=>void;
}) {
 const {t}=useI18n();
 return <div className="model-picker-rows" role="group" aria-label={t('runtime.model')} aria-busy={pending}>
  {models.map(model=><button type="button" key={model.model} aria-pressed={model.model===value} title={model.name||model.model} disabled={disabled} onClick={()=>onSelect(model.model)}>
   <span>{model.name||model.model}</span>{model.model===value&&<CheckIcon size={15} weight="regular" aria-hidden="true"/>}
  </button>)}
  {!models.length&&<p className="settings-note" role="status">{pending?t('common.loading'):emptyMessage||t('runtime.noModelsFound')}</p>}
 </div>;
}

export function ModelPicker({title, description, value, models, inherited = false, onSave, onClose, onReset, onReload, anchor, runtimeDefault, sources, modelSources, initialSource, selectedSource, onSource, onRefresh, follow, emptyMessage}: {
 title:string; description?:string; value:ModelSelection; models:ModelOption[]; inherited?:boolean; anchor?:HTMLElement|null; runtimeDefault?:ModelSelection|null; emptyMessage?:string;
 sources?:readonly ModelSource[]; modelSources?:Record<string,string>; initialSource?:string; selectedSource?:string;
 onSource?:(id:string)=>void; onRefresh?:(id:string)=>void; follow?:ModelOption;
 onSave:(value:ModelSelection)=>Promise<void>; onClose:()=>void; onReset?:()=>Promise<void>; onReload?:()=>Promise<void>;
}) {
 const {t}=useI18n();
 const [source,setSource]=useState(initialSource||sources?.[0]?.id||'');
 const [focusedSource,setFocusedSource]=useState<string|null>(null);
 const sourcePanelID=useId();
 const [optimistic,setOptimistic]=useState<ModelSelection|null>(null), [busy,setBusy]=useState(false), [error,setError]=useState(false), [blocked,setBlocked]=useState(false);
 const working=useRef(false), queued=useRef<ModelSelection|null>(null), desired=useRef(value), saveRef=useRef(onSave);
 saveRef.current=onSave;
 const draft=optimistic||value;
 if(!working.current)desired.current=draft;
 const currentSource=sources?.find(item=>item.id===source);
 const visible=sources?models.filter(model=>modelSources?.[model.model]===source):models;
 const selected=visible.find(model=>model.model===draft.model);
 const model=selected||(!draft.model?defaultModel(visible,runtimeDefault):undefined);
 const tier=advertisedSpeedValue(model,draft.serviceTier||(!draft.model?runtimeDefault?.serviceTier||'':''));
 const speedUnavailable=!!model&&!!draft.serviceTier&&!tier;
 const effort=draft.effort||(!draft.model?runtimeDefault?.effort:'')||model?.defaultEffort||'';

 const commit=async(next:ModelSelection)=>{
  if(blocked||!validSelection(next,follow?[...models,follow]:models,inherited))return;
  if(next.model===desired.current.model&&next.effort===desired.current.effort&&next.serviceTier===desired.current.serviceTier)return;
  queued.current=next;desired.current=next;setOptimistic(next);setError(false);
  if(working.current)return;
  working.current=true;setBusy(true);
  try {
   while(queued.current){
    const candidate=queued.current;
    queued.current=null;
    await saveRef.current(candidate);
   }
  } catch(e) {
   queued.current=null;
   setError(true);
   if(e instanceof ConfigurationError&&(e.unknown||e.receipt.outcome==='conflicted'))setBlocked(true);
  } finally {
   working.current=false;setBusy(false);setOptimistic(null);
  }
 };
 const select=(id:string)=>{
  if(id===desired.current.model)return;
  const option=id===follow?.model?follow:visible.find(item=>item.model===id);
  if(!option){if(!id&&inherited)void commit(inheritedSelection);return;}
  const next=chooseModel(option);
  if(option.efforts.includes(desired.current.effort))next.effort=desired.current.effort;
  void commit(next);
 };
 const change=(patch:Partial<ModelSelection>)=>{
  if(!model||desired.current.model!==draft.model)return;
  // Changing another parameter must preserve an exact saved speed or effort.
  // An unavailable value is resolved explicitly before writing the selection.
  const base=advertisedSpeedValue(model,desired.current.serviceTier);
  const selection={...desired.current,effort:desired.current.effort||effort,serviceTier:base||desired.current.serviceTier};
  const next=changeModelParameters(selection,model,patch,runtimeDefault);
  void commit(next);
 };
 const reset=async()=>{
  if(working.current)return;
  working.current=true;setBusy(true);setBlocked(true);setError(false);
  try {await onReset?.();} catch {setError(true);}
  finally {working.current=false;setBusy(false);setBlocked(false);}
 };
 return <SettingsDialog className="runtime-model-picker runtime-model-popover runtime-model-compact" anchor={anchor} title={title} description={description} busy={busy} returnFocus={anchor} onClose={onClose}>
  {follow&&<div className="model-picker-follow"><ModelRows models={[follow]} value={draft.model} disabled={blocked} onSelect={select}/></div>}
  {(sources||onRefresh)&&<div className="model-picker-toolbar">
   {sources&&<div className="model-picker-sources" role="tablist" aria-label={t('runtime.modelSources')}
    onBlur={event=>{if(!event.currentTarget.contains(event.relatedTarget))setFocusedSource(null)}}
    onKeyDown={event=>{
     if(!['ArrowLeft','ArrowRight','Home','End'].includes(event.key))return;
     const tabs=[...event.currentTarget.querySelectorAll<HTMLButtonElement>('[role="tab"]')];
     const index=tabs.indexOf(event.target as HTMLButtonElement);
     const next=event.key==='Home'?0:event.key==='End'?tabs.length-1:(index+tabs.length+(event.key==='ArrowRight'?1:-1))%tabs.length;
     event.preventDefault();
     tabs[next]?.focus();
    }}>
    {sources.map(item=><button type="button" role="tab" key={item.id} id={sourcePanelID+'-'+item.id} aria-controls={sourcePanelID}
     aria-selected={item.id===source} tabIndex={item.id===(focusedSource||source)?0:-1} onFocus={()=>setFocusedSource(item.id)}
     onClick={()=>{setSource(item.id);onSource?.(item.id)}}>{item.label}</button>)}
   </div>}
   {onRefresh&&<button type="button" className="model-picker-refresh" title={t('runtime.refreshModels')} aria-label={t('runtime.refreshModels')} disabled={currentSource?.pending} onClick={()=>onRefresh(source)}><ArrowClockwiseIcon size={16} aria-hidden="true"/></button>}
  </div>}
  <div id={sources?sourcePanelID:undefined} role={sources?'tabpanel':undefined} aria-labelledby={sources?sourcePanelID+'-'+source:undefined}
   tabIndex={sources&&!visible.length?0:undefined}>
   <ModelRows models={inherited?[{model:'',name:t('runtime.default')},...visible]:visible} value={draft.model} pending={currentSource?.pending} emptyMessage={currentSource?.failed?t('settings.runtimeStatusFailed'):emptyMessage} disabled={blocked} onSelect={select}/>
   {model&&<ModelParameters key={model.model} model={model} value={{...draft,effort,serviceTier:speedUnavailable?draft.serviceTier:tier}} disabled={blocked} onChange={change}/>}
   {speedUnavailable&&<p role="status" className="settings-note">{t('runtime.savedSpeedUnavailable')}</p>}
   {draft.model&&draft.model!==follow?.model&&!currentSource?.pending&&(!sources||(modelSources?.[draft.model]||selectedSource)===source)&&!selected&&<p role="status" className="settings-note">{t('runtime.modelUnavailable')}</p>}
   {model&&draft.effort&&!model.efforts.includes(draft.effort)&&<p role="status" className="settings-note">{t('runtime.modelUnavailable')}</p>}
   {currentSource?.failed&&visible.length>0&&<p role="status" className="settings-note">{t('settings.runtimeStatusFailed')}</p>}
  </div>
  {busy&&<p role="status" className="settings-note">{t('runtime.saving')}</p>}
  {error&&<Recovery message={t('runtime.actionFailed')} onRetry={onReload?()=>{void onReload().then(()=>{setError(false);setBlocked(false)}).catch(()=>{});}:undefined}/>}
  {onReset&&<button type="button" disabled={busy||blocked} className="text-action runtime-reset-binding" onClick={()=>void reset()}>{t('runtime.resetRoleDefaultBinding')}</button>}
 </SettingsDialog>;
}

const effortOrder=['none','minimal','low','medium','high','xhigh','max','ultra'];
export function ModelParameters({model,value,disabled=false,onChange}:{
 model?:ModelOption; value:ModelSelection; disabled?:boolean; onChange:(patch:Partial<ModelSelection>)=>void;
}) {
 const {t}=useI18n();
 const efforts=[...new Set(model?.efforts.filter(Boolean)||[])].sort((a,b)=>{
  const rank=(id:string)=>effortOrder.includes(id)?effortOrder.indexOf(id):effortOrder.length;
  return rank(a)-rank(b);
 });
 const speeds=advertisedSpeedTiers(model);
 const chosenTier=value.serviceTier||advertisedSpeedValue(model,model?.defaultServiceTier||'')||speeds.find(tier=>['default','standard'].includes(tier.id))?.id||'';
 if(efforts.length<2&&speeds.length<2)return null;
 return <div className="model-parameters">
  {efforts.length>1&&<EffortScale efforts={efforts} value={value.effort||model?.defaultEffort||''} disabled={disabled} onChange={effort=>onChange({effort})}/>}
  {speeds.length>1&&<div className="runtime-speed-row">
   <span className="runtime-parameter-heading">{t('runtime.responseSpeed')}</span>
   <SettingsSelect align="end" centered={false} aria-label={t('runtime.responseSpeed')} value={chosenTier} disabled={disabled}
    onChange={event=>onChange({serviceTier:event.target.value})}>
    {speeds.map(tier=><option key={tier.id} value={tier.id} title={tier.description||undefined}>{tierName(tier.id,tier.name,t)}</option>)}
   </SettingsSelect>
  </div>}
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
 const label=preview===null&&selected<0?getEffortName(value,t):getEffortName(efforts[index],t);
 return <div className="runtime-effort-control">
  <label className="runtime-parameter-heading" htmlFor={id}>{t('runtime.reasoningEffort')}</label>
  <div className="model-effort-scale" style={{'--effort-fill':percent(index)} as CSSProperties}>
   <div className="model-effort-rail" aria-hidden="true">{efforts.map((level,i)=><span key={level} style={{left:percent(i)}} data-past={i<=index}/>)}</div>
   <input type="range" ref={input} id={id} min={0} max={efforts.length-1} step={1} value={index} disabled={disabled} aria-valuetext={label}
    onPointerDown={e=>{pointer.current=e.pointerId}}
    onChange={e=>{const n=e.currentTarget.valueAsNumber;if(pointer.current===null)onChange(efforts[n]);else setPreview(n)}}/>
  </div>
  <output htmlFor={id}>{label}</output>
 </div>;
}
