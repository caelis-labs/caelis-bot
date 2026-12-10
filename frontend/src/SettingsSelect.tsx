import { Children, isValidElement, useEffect, useId, useRef, useState, type CSSProperties, type ReactNode } from 'react';
import { createPortal } from 'react-dom';
import { useI18n } from './i18n';
import { SettingsChevron } from './SettingsIcons';

type Option = {'data-badge'?:string;'data-source'?:string;'data-description'?:string;title?:string;value:string;children:ReactNode;disabled?:boolean;hidden?:boolean};
const source=(option?:Option)=>option?.['data-source']||option?.['data-badge'];
const optionLabel=(option?:Option)=>typeof option?.children==='string'?[option.children,source(option)].filter(Boolean).join(' · '):undefined;
const optionMatches=(option:Option, query:string)=>[String(option.children),option.title,option['data-description'],source(option)].filter(Boolean).join(' ').toLocaleLowerCase().includes(query.toLocaleLowerCase());

// Keep the option markup at call sites; render every settings menu with the
// same accessible control, including menus inside dialogs.
export function SettingsSelect({id,value,disabled,onChange,children,placeholder,searchable=false,centered=true,align='start',modelLayout=false,searchLabel,onCreate,createLabel,'aria-label':ariaLabel}:{searchLabel?:string;onCreate?:(value:string)=>void;createLabel?:(value:string)=>ReactNode;placeholder?:ReactNode;centered?:boolean;align?:'start'|'end';modelLayout?:boolean;searchable?:boolean;id?:string;value:string;disabled?:boolean;onChange:(event:{target:{value:string}})=>void;children:ReactNode;'aria-label'?:string}) {
 const {t}=useI18n();
 const [query,setQuery]=useState('');
 const search=useRef<HTMLInputElement>(null);
 const nativePopover=typeof HTMLElement.prototype.showPopover==='function';
 const menuID=useId(), trigger=useRef<HTMLButtonElement>(null), menu=useRef<HTMLDivElement>(null);
 const descriptionID=useId(), valueBox=useRef<HTMLSpanElement>(null), modelMeasure=useRef<HTMLDivElement>(null);
 const [sourceWidth,setSourceWidth]=useState(0);
 const [open,setOpen]=useState(false),[position,setPosition]=useState<CSSProperties>({left:0,top:0,width:0,maxHeight:300});
 const options:Option[]=[];
 const visit=(nodes:ReactNode)=>Children.forEach(nodes,node=>{if(isValidElement<Option>(node)){if(node.type==='option')options.push(node.props);else if(node.props.children)visit(node.props.children);}});
 visit(children);
 // Empty disabled options are legacy placeholders, not menu choices. Keep
 // enabled empty values (Default / Follow conversation) and disabled real items.
 const choices=options.filter(o=>!o.hidden&&!(o.value===''&&o.disabled));
 const selected=options.find(o=>o.value===value);
 const selectedLabel=optionLabel(selected);
 const describeSelection=!!(ariaLabel&&selectedLabel);
 useEffect(()=>{
  const content=valueBox.current, measure=modelMeasure.current;
  if(!modelLayout||!content||!measure)return;
  const update=()=>{
   const badge=measure.querySelector('.settings-select-badge');
   const width=Math.ceil(badge?.getBoundingClientRect().width||0);
   setSourceWidth(content.clientWidth>=measure.offsetWidth?width:0);
  };
  update();
  const observer=new ResizeObserver(update);
  observer.observe(content);
  observer.observe(measure);
  return()=>observer.disconnect();
 },[modelLayout]);
 const sourceStyle={'--settings-select-source-width':`${sourceWidth}px`} as CSSProperties;
 const showSources=sourceWidth>0||undefined;
 // Both surfaces size the same content columns before the menu opens. Hidden
 // copies also keep the leading edge stable when selection or search changes.
 const columnSizes=centered&&choices.map(option=><span key={option.value} className="settings-select-measure" aria-hidden="true"><span className="settings-select-option-copy">{option.children}{option['data-description']&&<small className="settings-select-detail">{option['data-description']}</small>}</span><span className="settings-select-badge">{option['data-badge']&&<small className="source-badge">{option['data-badge']}</small>}</span></span>);
 const close=()=>{menu.current?.hidePopover?.();setOpen(false);trigger.current?.focus();};
 const focusSelected=()=>{if(searchable&&search.current){search.current.focus();return;}(menu.current?.querySelector('[aria-checked="true"]:not(:disabled)') as HTMLElement|null??menu.current?.querySelector<HTMLButtonElement>('button:not(:disabled)'))?.focus();};
 useEffect(()=>{
  if(!open)return;
  focusSelected();
  const dismiss=(event:PointerEvent)=>{if(!menu.current?.contains(event.target as Node)&&!trigger.current?.contains(event.target as Node)){menu.current?.hidePopover?.();setOpen(false);}};
  const reposition=()=>{menu.current?.hidePopover?.();setOpen(false);};
  document.addEventListener('pointerdown',dismiss);
  window.addEventListener('resize',reposition);
  return()=>{document.removeEventListener('pointerdown',dismiss);window.removeEventListener('resize',reposition);};
 },[open]);
 const show=()=>{
  if(open){close();return;}
  setQuery('');
  const rect=trigger.current!.getBoundingClientRect(), below=innerHeight-rect.bottom-12, above=rect.top-12;
  const height=Math.min(300,choices.length*40+12+(searchable?58:0)),up=below<height&&above>below;
  const width=Math.min(innerWidth-16,Math.max(rect.width,180));
  const vertical=up&&(modelLayout||align==='end')?{bottom:innerHeight-rect.top+6}:{top:up?Math.max(8,rect.top-height-6):rect.bottom+6};
  const availableHeight=Math.max(80,up?above:below);
  const leadingEdge=align==='end'?rect.right-width:rect.left;
  setPosition({left:Math.max(8,Math.min(leadingEdge,innerWidth-width-8)),...vertical,width,maxHeight:modelLayout?Math.min(300,availableHeight):availableHeight});
  menu.current?.showPopover?.();setOpen(true);
 };
 const popup=<div id={menuID} ref={menu} popover={nativePopover?"auto":undefined} hidden={!nativePopover&&!open} role="menu" aria-label={ariaLabel} aria-labelledby={ariaLabel?undefined:id} className={`settings-select-menu${centered?' settings-select-menu-centered':''}${modelLayout?' settings-select-model-menu':''}`} data-show-sources={showSources} style={modelLayout?{...position,...sourceStyle}:position} onToggle={()=>{if(nativePopover)setOpen(menu.current?.matches(':popover-open')??false);}} onKeyDown={event=>{
   if(event.key==='Escape'){event.preventDefault();event.stopPropagation();close();return;}
   if(event.key==='Tab'){close();return;}
   if(event.target===search.current&&event.key==='Enter'){event.preventDefault();const q=query.trim(),available=choices.filter(o=>!o.disabled&&(!q||optionMatches(o,q))),first=available.find(o=>o.value===q)||(!q?available.find(o=>o.value===value):undefined)||available[0];if(first){onChange({target:{value:first.value}});close()}else if(q&&onCreate){onCreate(q);close()}return;}
   if(event.target===search.current&&!['ArrowDown','ArrowUp','Escape','Tab'].includes(event.key))return;
   const items=[...menu.current!.querySelectorAll<HTMLButtonElement>('button:not(:disabled)')];
   const index=items.indexOf(document.activeElement as HTMLButtonElement);
   let next=-1;
   if(event.key==='ArrowDown')next=(index+1)%items.length;
   else if(event.key==='ArrowUp')next=index<0?items.length-1:(index-1+items.length)%items.length;
   else if(event.key==='Home')next=0;
   else if(event.key==='End')next=items.length-1;
   else if(event.key.length===1&&!event.ctrlKey&&!event.metaKey)next=items.findIndex((item,i)=>i>index&&item.textContent?.toLocaleLowerCase().startsWith(event.key.toLocaleLowerCase()));
   if(next>=0){event.preventDefault();items[next]?.focus();}
  }}>{searchable&&<input ref={search} className="settings-select-search" aria-label={searchLabel||t('runtime.searchModels')} placeholder={searchLabel||t('runtime.searchModels')} value={query} onChange={e=>setQuery(e.target.value)}/>}<div className="settings-select-options">{columnSizes}{choices.filter(o=>!query||optionMatches(o,query)).map(option=><button type="button" key={option.value} role="menuitemradio" aria-label={optionLabel(option)} title={modelLayout?optionLabel(option):option.title} aria-checked={option.value===value} disabled={option.disabled} tabIndex={-1} onClick={()=>{onChange({target:{value:option.value}});close();}}><span className="settings-select-option-copy">{option.children}{option['data-description']&&<small className="settings-select-detail">{option['data-description']}</small>}</span><span className="settings-select-badge">{option['data-badge']&&<small className="source-badge">{option['data-badge']}</small>}</span><span className="settings-select-check" aria-hidden="true">{option.value===value?'✓':''}</span></button>)}{onCreate&&query.trim()&&!choices.some(o=>o.value===query.trim())&&<button type="button" role="menuitem" onClick={()=>{onCreate(query.trim());close()}}><span className="settings-select-option-copy">{createLabel?createLabel(query.trim()):query.trim()}</span></button>}</div></div>;
 return <div className={`settings-select${centered?' settings-select-centered':''}${modelLayout?' settings-select-model':''}`} data-select-open={open||undefined} data-show-sources={showSources} style={modelLayout?sourceStyle:undefined}>
  {modelLayout&&<div ref={modelMeasure} className="settings-select-model-measure" aria-hidden="true">{choices.map(option=><div key={option.value}>
   <span>{option.children}</span><span className="settings-select-badge">{option['data-badge']&&<small className="source-badge">{option['data-badge']}</small>}</span>
  </div>)}</div>}
  {describeSelection&&<span id={descriptionID} className="visually-hidden">{selectedLabel}</span>}
  <button id={id} ref={trigger} className="settings-select-trigger" data-placeholder={!selected&&!value||undefined} type="button" disabled={disabled} aria-label={ariaLabel} aria-describedby={describeSelection?descriptionID:undefined} title={selected?.title||(modelLayout?selectedLabel:undefined)} aria-haspopup="menu" aria-expanded={open} aria-controls={menuID} onClick={show} onKeyDown={event=>{if(event.key==='ArrowDown'||event.key==='ArrowUp'){event.preventDefault();show();}}}><span ref={valueBox} className="settings-select-value">{columnSizes}<span className="settings-select-option-copy">{selected?.children??(value||placeholder)}</span>{modelLayout?<span className="settings-select-badge" aria-hidden="true">{selected?.['data-badge']&&<small className="source-badge">{selected['data-badge']}</small>}</span>:selected?.['data-badge']&&<small className="source-badge">{selected['data-badge']}</small>}</span><SettingsChevron open={open}/></button>
  {/* Older WebKit has no top layer. Escape scrolling/stacking ancestors while
      staying inside the active dialog layer and its existing inert boundary. */}
  {nativePopover?popup:open&&createPortal(popup,trigger.current?.closest('dialog, .runtime-dialog-scrim')??trigger.current?.closest('.settings-window')??document.body)}
 </div>;
}
