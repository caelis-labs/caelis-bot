import {useLayoutEffect,useRef,useState,type KeyboardEvent} from 'react';
import {ListBulletsIcon} from '@phosphor-icons/react/dist/csr/ListBullets';
import {PlusIcon} from '@phosphor-icons/react/dist/csr/Plus';
import {XIcon} from '@phosphor-icons/react/dist/csr/X';
import {useI18n} from './i18n';
import {WorkerSpinner} from './WorkerTools';
import type {WorkerTabFocusRequest,WorkerTabs} from './worker-tabs';

type TabDetails={title:string;provider?:string;model?:string;running?:boolean};
type TooltipAnchor={id:number;button:HTMLButtonElement};

export function WorkerTabStrip({state,baseID,visible,focusRequest,detailsFor,select,close,add}:{
 state:WorkerTabs;baseID:string;visible:boolean;focusRequest?:WorkerTabFocusRequest;detailsFor:(task:string)=>TabDetails;
 select:(id:number,keyboard?:boolean)=>void;close:(id:number,restoreFocus:boolean)=>void;add:()=>void;
}){
 const {t}=useI18n();
 const strip=useRef<HTMLDivElement>(null),selected=useRef<HTMLButtonElement>(null);
 const bar=useRef<HTMLDivElement>(null),tooltip=useRef<HTMLDivElement>(null);
 const [hovered,setHovered]=useState<TooltipAnchor|null>(null),[focused,setFocused]=useState<TooltipAnchor|null>(null);
 const [left,setLeft]=useState(8),[inView,setInView]=useState(false);
 const anchor=hovered??focused;
 const tipped=visible&&anchor&&state.tabs.find(tab=>tab.id===anchor.id&&tab.task);
 const tipID=baseID+'-tab-tooltip';
 const lastFocusRequest=useRef(focusRequest);
 useLayoutEffect(()=>{
  if(!visible){
   lastFocusRequest.current=focusRequest;
   setHovered(null);
   setFocused(null);
   setInView(false);
   return;
  }
  if(!strip.current||!selected.current)return;
  const viewport=strip.current,button=selected.current;
  const reveal=()=>{
   const tab=button.parentElement!.getBoundingClientRect(),port=viewport.getBoundingClientRect();
   if(tab.left<port.left)viewport.scrollLeft+=tab.left-port.left;
   else if(tab.right>port.right)viewport.scrollLeft+=tab.right-port.right;
  };
  reveal();
  const resize=new ResizeObserver(reveal);
  resize.observe(viewport);
  if(lastFocusRequest.current!==focusRequest){
   lastFocusRequest.current=focusRequest;
   button.focus({preventScroll:true});
   // WebKit can omit :focus-visible after moving focus from a tab key handler.
   if(focusRequest?.keyboard&&state.active?.task&&button===document.activeElement){
    setFocused({id:state.active.id,button});
   }
  }
  return()=>resize.disconnect();
 },[state.active?.id,state.tabs.length,visible,focusRequest]);
 useLayoutEffect(()=>{
  if(!tipped||!anchor||!bar.current||!strip.current||!tooltip.current)return;
  const track=strip.current,container=bar.current,button=anchor.button,popup=tooltip.current;
  const place=()=>{
   const rect=button.getBoundingClientRect(),bounds=container.getBoundingClientRect(),port=track.getBoundingClientRect();
   setInView(rect.right>port.left&&rect.left<port.right);
   setLeft(Math.max(8,Math.min(rect.left-bounds.left,bounds.width-popup.getBoundingClientRect().width-8)));
  };
  place();
  const resize=new ResizeObserver(place);
  resize.observe(container);
  resize.observe(track);
  resize.observe(popup);
  track.addEventListener('scroll',place,{passive:true});
  return()=>{resize.disconnect();track.removeEventListener('scroll',place);};
 },[anchor,tipped]);
 const key=(event:KeyboardEvent<HTMLButtonElement>,index:number)=>{
  if(event.nativeEvent.isComposing||event.altKey||event.ctrlKey||event.metaKey)return;
  const {tabs}=state;
  switch(event.key){
   case 'ArrowLeft':select(tabs[(index+tabs.length-1)%tabs.length].id,true);break;
   case 'ArrowRight':select(tabs[(index+1)%tabs.length].id,true);break;
   case 'Home':select(tabs[0].id,true);break;
   case 'End':select(tabs[tabs.length-1].id,true);break;
   case 'Delete':close(tabs[index].id,true);break;
   case 'Escape':
    if(!tipped)return;
    setHovered(null);setFocused(null);event.stopPropagation();break;
   default:return;
  }
  event.preventDefault();
 };
 const tip=tipped?detailsFor(tipped.task!):undefined;
 return <div className="worker-tab-bar" ref={bar}>
  <div className="worker-tab-strip" ref={strip} role="tablist" aria-label={t('chat.workerTabList')}>
   {state.tabs.map((tab,index)=>{
    const active=state.active?.id===tab.id;
    const {title,running}:TabDetails=tab.task?detailsFor(tab.task):{title:t('chat.workerBlankTab')};
    return <div className="worker-tab" role="presentation" data-active={active||undefined} key={tab.id}>
     <button ref={active?selected:undefined} type="button" role="tab" id={`${baseID}-tab-${tab.id}`}
      aria-selected={active} aria-controls={`${baseID}-panel`} tabIndex={active?0:-1} aria-label={title}
      aria-describedby={inView&&tipped&&tipped.id===tab.id?tipID:undefined}
      aria-description={running?t('native.taskRunning'):undefined}
      onMouseMove={event=>{
       const button=event.currentTarget;
       if(visible&&tab.task)setHovered(previous=>previous?.button===button?previous:{id:tab.id,button});
      }}
      onMouseLeave={event=>{if(!(event.relatedTarget instanceof Node&&tooltip.current?.contains(event.relatedTarget)))setHovered(null);}}
      onFocus={event=>{
       const button=event.currentTarget;
       if(visible&&tab.task&&button.matches(':focus-visible:not([data-restoring-focus])'))setFocused({id:tab.id,button});
      }}
      onBlur={()=>setFocused(null)}
      onClick={()=>select(tab.id)} onKeyDown={event=>key(event,index)}>
      {!tab.task&&<ListBulletsIcon size={15} aria-hidden="true"/>}
      {running&&<span className="worker-tab-progress" aria-hidden="true"><WorkerSpinner/></span>}
      <span className="worker-tab-title">{title}</span>
     </button>
     <button type="button" className="worker-tab-close" tabIndex={active?0:-1}
      aria-label={t('chat.workerCloseTab',{title})} title={t('chat.workerCloseTab',{title})}
      onClick={event=>close(tab.id,event.currentTarget===document.activeElement)}><XIcon size={13} aria-hidden="true"/></button>
    </div>;
   })}
  </div>
  <button type="button" className="worker-tab-add" aria-label={t('chat.workerNewTab')} title={t('chat.workerNewTab')}
   onClick={add}><PlusIcon size={17} aria-hidden="true"/></button>
  {tip&&<div ref={tooltip} className="worker-tab-tooltip" id={tipID} role="tooltip"
   style={{left,visibility:inView?undefined:'hidden'}} onMouseLeave={()=>setHovered(null)}>
   <strong>{tip.title}</strong>
   {tip.provider&&<div>{t('chat.workerTabProvider',{provider:tip.provider})}</div>}
   {tip.model&&<div>{t('chat.workerTabModel',{model:tip.model})}</div>}
  </div>}
 </div>;
}
