import {useLayoutEffect,useRef,useState,type KeyboardEvent} from 'react';
import {ListBulletsIcon} from '@phosphor-icons/react/dist/csr/ListBullets';
import {PlusIcon} from '@phosphor-icons/react/dist/csr/Plus';
import {XIcon} from '@phosphor-icons/react/dist/csr/X';
import {useI18n} from './i18n';
import {WorkerDetails} from './WorkerDetails';
import type {Task} from './backend/contract';
import {WorkerSpinner} from './WorkerTools';
import {useWorkerTabDrag} from './use-worker-tab-drag';
import {ChatActionMenu,useChatMenu} from './ChatActionMenu';
import type {CloseScope,WorkerTabFocusRequest,WorkerTabs} from './worker-tabs';

type TabDetails={title:string;task?:Task;running?:boolean};
type TooltipAnchor={id:number;button:HTMLButtonElement};

export function WorkerTabStrip({state,baseID,visible,focusRequest,detailsFor,select,close,move,add}:{
 state:WorkerTabs;baseID:string;visible:boolean;focusRequest?:WorkerTabFocusRequest;detailsFor:(task:string)=>TabDetails;
 select:(id:number,keyboard?:boolean)=>void;close:(id:number,restoreFocus:boolean,scope?:CloseScope)=>void;move:(id:number,to:number)=>void;add:()=>void;
}){
 const {t}=useI18n();
 const selected=useRef<HTMLButtonElement>(null);
 const bar=useRef<HTMLDivElement>(null),tooltip=useRef<HTMLDivElement>(null);
 const [hovered,setHovered]=useState<TooltipAnchor|null>(null),[focused,setFocused]=useState<TooltipAnchor|null>(null);
 const [left,setLeft]=useState(8);
 const drag=useWorkerTabDrag(state.tabs,visible,move);
 const {trigger,anchor:menu,close:dismiss}=useChatMenu();
 const targetIndex=state.tabs.findIndex(tab=>String(tab.id)===menu?.target.parentElement?.dataset.tabId);
 const target=state.tabs[targetIndex];
 useLayoutEffect(()=>{
  if(!visible||!target)dismiss();
  if(menu||drag.dragging){setHovered(null);setFocused(null);}
 },[menu,visible,target,dismiss,drag.dragging]);
 const anchor=hovered??focused;
 const tipped=visible&&!menu&&!drag.dragging&&anchor&&state.tabs.find(tab=>tab.id===anchor.id&&tab.task);
 const tipID=baseID+'-tab-tooltip';
 const lastFocusRequest=useRef(focusRequest);
 useLayoutEffect(()=>{
  if(!visible){
   lastFocusRequest.current=focusRequest;
   setHovered(null);
   setFocused(null);
   return;
  }
  const button=selected.current;
  if(!button)return;
  if(lastFocusRequest.current!==focusRequest){
   lastFocusRequest.current=focusRequest;
   // WebKit may retain keyboard modality during a programmatic Web route
   // restore. Only an explicit keyboard request should reopen details here.
   if(!focusRequest?.keyboard)button.dataset.restoringFocus='';
   button.focus({preventScroll:true});
   delete button.dataset.restoringFocus;
   // WebKit can omit :focus-visible after moving focus from a tab key handler.
   if(focusRequest?.keyboard&&state.active?.task&&button===document.activeElement){
    setFocused({id:state.active.id,button});
   }
  }
 },[state.active?.id,state.tabs.length,visible,focusRequest]);
 useLayoutEffect(()=>{
  if(!tipped||!anchor||!bar.current||!tooltip.current)return;
  const container=bar.current,button=anchor.button,popup=tooltip.current;
  const place=()=>{
   const rect=button.getBoundingClientRect(),bounds=container.getBoundingClientRect();
   setLeft(Math.max(8,Math.min(rect.left-bounds.left,bounds.width-popup.getBoundingClientRect().width-8)));
  };
  place();
  const resize=new ResizeObserver(place);
  resize.observe(container);
  resize.observe(button);
  resize.observe(popup);
  return()=>resize.disconnect();
 },[anchor,tipped,state.tabs]);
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
  <div className="worker-tab-strip" role="tablist" {...drag.strip} aria-label={t('chat.workerTabList')}>
   {state.tabs.map((tab,index)=>{
    const active=state.active?.id===tab.id;
    const {title,running}:TabDetails=tab.task?detailsFor(tab.task):{title:t('chat.workerBlankTab')};
    return <div className="worker-tab" role="presentation" {...drag.slot(index)} data-tab-id={tab.id}
     data-active={active||undefined} key={tab.id}>
     <button ref={active?selected:undefined} type="button" role="tab" {...drag.button(index)} {...trigger} id={`${baseID}-tab-${tab.id}`}
      aria-selected={active} aria-controls={`${baseID}-panel`} tabIndex={active?0:-1} aria-label={title}
      aria-describedby={tipped&&tipped.id===tab.id?tipID:undefined}
      aria-description={running?t('native.taskRunning'):undefined}
      onMouseMove={event=>{
       const button=event.currentTarget;
       if(visible&&!menu&&!drag.dragging&&tab.task)setHovered(previous=>previous?.button===button?previous:{id:tab.id,button});
      }}
      onMouseLeave={event=>{if(!(event.relatedTarget instanceof Node&&tooltip.current?.contains(event.relatedTarget)))setHovered(null);}}
      onFocus={event=>{
       const button=event.currentTarget;
       if(visible&&tab.task&&button.matches(':focus-visible:not([data-restoring-focus])'))setFocused({id:tab.id,button});
      }}
      onBlur={()=>setFocused(null)}
      onClick={()=>select(tab.id)} onKeyDown={event=>{trigger.onKeyDown(event);if(!event.defaultPrevented)key(event,index);}}>
      {!tab.task&&<ListBulletsIcon size={15} aria-hidden="true"/>}
      {running&&<span className="worker-tab-progress" aria-hidden="true"><WorkerSpinner/></span>}
      <span className="worker-tab-title">{title}</span>
     </button>
     <button type="button" className="worker-tab-close" {...trigger} tabIndex={active?0:-1}
      aria-label={t('chat.workerCloseTab',{title})} title={t('chat.workerCloseTab',{title})}
      onClick={event=>close(tab.id,event.currentTarget===document.activeElement)}><XIcon size={13} aria-hidden="true"/></button>
    </div>;
   })}
  </div>
  <button type="button" className="worker-tab-add" aria-label={t('chat.workerNewTab')} title={t('chat.workerNewTab')}
   onClick={add}><PlusIcon size={17} aria-hidden="true"/></button>
  {visible&&menu&&target&&<ChatActionMenu anchor={menu} label={target.task?detailsFor(target.task).title:t('chat.workerBlankTab')}
   close={dismiss} actions={[
    {label:t('common.close'),run:()=>close(target.id,true)},
    {label:t('chat.workerCloseOtherTabs'),disabled:state.tabs.length===1,run:()=>close(target.id,true,'others')},
    {label:t('chat.workerCloseRightTabs'),disabled:targetIndex===state.tabs.length-1,run:()=>close(target.id,true,'right')},
   ]}/>}
  {tip&&<div ref={tooltip} className="worker-tab-tooltip" id={tipID} role="tooltip"
   style={{left}} onMouseLeave={event=>{
    if(!(event.relatedTarget instanceof Node&&hovered?.button.contains(event.relatedTarget)))setHovered(null);
   }}>
   <WorkerDetails task={tip.task} title={tip.title} keyboard={!!focused&&!hovered}/>
  </div>}
 </div>;
}
