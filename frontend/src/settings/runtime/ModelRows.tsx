import {useLayoutEffect, useRef, useState, type KeyboardEvent, type PointerEvent, type ReactNode} from 'react';
import {CheckIcon} from '../../SettingsIcons';
import type {ModelOption} from '../../backend/contract';
import {useI18n} from '../../i18n';

export function moveChoiceFocus(event:KeyboardEvent<HTMLElement>, selector:string, previous:string, next:string, viewport?:HTMLDivElement|null) {
 if(![previous,next,'Home','End'].includes(event.key))return;
 const choices=[...event.currentTarget.querySelectorAll<HTMLButtonElement>(selector)];
 const index=choices.indexOf(event.target as HTMLButtonElement);
 if(index<0)return;
 const target=event.key==='Home'?0:event.key==='End'?choices.length-1:(index+choices.length+(event.key===next?1:-1))%choices.length;
 event.preventDefault();
 const choice=choices[target];
 choice.focus({preventScroll:!!viewport});
 if(viewport)revealRow(viewport,choice);
}

function revealRow(viewport:HTMLDivElement, option:Element) {
 const row=option.getBoundingClientRect(), bounds=viewport.getBoundingClientRect();
 if(row.top<bounds.top)viewport.scrollTop+=row.top-bounds.top;
 if(row.bottom>bounds.bottom)viewport.scrollTop+=row.bottom-bounds.bottom;
}

export function ModelRows({models, selected, unavailable=[], value, disabled, pending, emptyMessage, onSelect, recovery}:{
 selected?:string[]; unavailable?:string[]; models:Pick<ModelOption,'model'|'name'>[]; value:string; disabled?:boolean; pending?:boolean; emptyMessage?:string; onSelect:(id:string)=>void; recovery?:ReactNode;
}) {
 const {t}=useI18n();
 const viewport=useRef<HTMLDivElement>(null), options=useRef<HTMLDivElement>(null);
 const thumb=useRef<HTMLSpanElement>(null);
 const drag=useRef<{id:number; offset:number}|null>(null);
 const [scroll,setScroll]=useState({max:0,thumbSize:1});
 const [focused,setFocused]=useState<string|null>(null);
 const locked=new Set(unavailable);
 const checkedIDs=new Set([...unavailable,...(selected??[value])]);
 const enabled=models.filter(m=>!locked.has(m.model));
 const active=focused!==null&&enabled.some(model=>model.model===focused)?focused
  :enabled.some(model=>model.model===value)?value:enabled[0]?.model;

 useLayoutEffect(()=>{
  const list=viewport.current!;
  const measure=()=>{
   const max=Math.max(0,list.scrollHeight-list.clientHeight);
   const thumbSize=max?Math.max(0.12,list.clientHeight/list.scrollHeight):1;
   setScroll(old=>old.max===max&&old.thumbSize===thumbSize?old:{max,thumbSize});
  };
  const observer=new ResizeObserver(measure);
  observer.observe(list);
  observer.observe(options.current!);
  measure();
  return()=>observer.disconnect();
 },[]);
 useLayoutEffect(()=>{
  const list=viewport.current!;
  const checked=options.current?.querySelector('[aria-pressed="true"]:not(:disabled)');
  if(checked)revealRow(list,checked);
 },[value,models.length]);

 // Resize controls the rail layout. Follow native scrolling synchronously
 // without rerendering every model or waiting for another React commit.
 const syncThumb=()=>{
  if(!thumb.current||!viewport.current||!scroll.max){drag.current=null;return;}
  const position=Math.min(1,Math.max(0,viewport.current.scrollTop/scroll.max));
  thumb.current.style.top=position*(1-scroll.thumbSize)*100+'%';
 };
 useLayoutEffect(syncThumb,[scroll,value,models.length]);
 const moveThumb=(event:PointerEvent<HTMLDivElement>)=>{
  if(drag.current?.id!==event.pointerId||!viewport.current)return;
  const rail=event.currentTarget.firstElementChild!.getBoundingClientRect();
  const position=(event.clientY-rail.top-drag.current.offset)/(rail.height*(1-scroll.thumbSize));
  viewport.current.scrollTop=Math.max(0,Math.min(1,position))*scroll.max;
 };
 return <div className="model-picker-list" data-overflow={scroll.max>0}>
  <div className="model-picker-rows" ref={viewport} onScroll={syncThumb}>
   <div ref={options} className="model-picker-options" role="group" aria-label={t('runtime.model')} aria-busy={pending}
    onBlur={event=>{if(!event.currentTarget.contains(event.relatedTarget))setFocused(null)}}
    onKeyDown={event=>moveChoiceFocus(event,'button[aria-pressed]:not(:disabled)','ArrowUp','ArrowDown',viewport.current)}>
    {models.map(model=><button type="button" key={model.model} aria-pressed={checkedIDs.has(model.model)}
     tabIndex={model.model===active?0:-1} onFocus={()=>setFocused(model.model)}
     title={model.name||model.model} disabled={disabled||locked.has(model.model)} onClick={()=>onSelect(model.model)}>
     <span>{model.name||model.model}</span>{(checkedIDs.has(model.model))&&<CheckIcon size={17} aria-hidden="true"/>}
    </button>)}
    {!models.length&&<div className="model-picker-empty">
     <p className="settings-note" role="status">{pending?t('common.loading'):emptyMessage||t('runtime.noModelsFound')}</p>
     {recovery}
    </div>}
   </div>
  </div>
  {scroll.max>0&&<div className="model-picker-scrollbar" aria-hidden="true"
   onPointerDown={event=>{
    if(event.button!==0)return;
    const box=thumb.current!.getBoundingClientRect();
    const offset=event.clientY>=box.top&&event.clientY<=box.bottom?event.clientY-box.top:box.height/2;
    event.preventDefault();
    event.currentTarget.setPointerCapture(event.pointerId);
    drag.current={id:event.pointerId,offset};
    moveThumb(event);
   }}
   onPointerMove={moveThumb} onLostPointerCapture={()=>{drag.current=null}}>
   <span className="model-picker-track"><span ref={thumb} className="model-picker-thumb" style={{height:scroll.thumbSize*100+'%'}}/></span>
  </div>}
 </div>;
}
