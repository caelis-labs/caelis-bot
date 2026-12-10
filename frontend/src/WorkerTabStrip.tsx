import {useLayoutEffect,useRef,type KeyboardEvent} from 'react';
import {ListBulletsIcon} from '@phosphor-icons/react/dist/csr/ListBullets';
import {PlusIcon} from '@phosphor-icons/react/dist/csr/Plus';
import {XIcon} from '@phosphor-icons/react/dist/csr/X';
import {useI18n} from './i18n';
import type {WorkerTabs} from './worker-tabs';

export function WorkerTabStrip({state,baseID,visible,focusRequest,titleFor,select,close,add}:{
 state:WorkerTabs;baseID:string;visible:boolean;focusRequest:number;titleFor:(task:string)=>string;
 select:(id:number)=>void;close:(id:number,restoreFocus:boolean)=>void;add:()=>void;
}){
 const {t}=useI18n();
 const strip=useRef<HTMLDivElement>(null),selected=useRef<HTMLButtonElement>(null);
 const lastFocusRequest=useRef(focusRequest);
 useLayoutEffect(()=>{
  if(!visible||!strip.current||!selected.current)return;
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
  }
  return()=>resize.disconnect();
 },[state.active.id,state.tabs.length,visible,focusRequest]);
 const key=(event:KeyboardEvent<HTMLButtonElement>,index:number)=>{
  if(event.nativeEvent.isComposing||event.altKey||event.ctrlKey||event.metaKey)return;
  const {tabs}=state;
  switch(event.key){
   case 'ArrowLeft':select(tabs[(index+tabs.length-1)%tabs.length].id);break;
   case 'ArrowRight':select(tabs[(index+1)%tabs.length].id);break;
   case 'Home':select(tabs[0].id);break;
   case 'End':select(tabs[tabs.length-1].id);break;
   case 'Delete':close(tabs[index].id,true);break;
   default:return;
  }
  event.preventDefault();
 };
 return <div className="worker-tab-bar">
  <div className="worker-tab-strip" ref={strip} role="tablist" aria-label={t('chat.workerTabList')}>
   {state.tabs.map((tab,index)=>{
    const active=state.active.id===tab.id;
    const title=tab.task?titleFor(tab.task):t('chat.workerBlankTab');
    return <div className="worker-tab" role="presentation" data-active={active||undefined} key={tab.id}>
     <button ref={active?selected:undefined} type="button" role="tab" id={`${baseID}-tab-${tab.id}`}
      aria-selected={active} aria-controls={`${baseID}-panel`} tabIndex={active?0:-1} title={title}
      onClick={()=>select(tab.id)} onKeyDown={event=>key(event,index)}>
      {!tab.task&&<ListBulletsIcon size={15} aria-hidden="true"/>}<span>{title}</span>
     </button>
     <button type="button" className="worker-tab-close" tabIndex={active?0:-1}
      aria-label={t('chat.workerCloseTab',{title})} title={t('chat.workerCloseTab',{title})}
      onClick={event=>close(tab.id,event.currentTarget===document.activeElement)}><XIcon size={13} aria-hidden="true"/></button>
    </div>;
   })}
  </div>
  <button type="button" className="worker-tab-add" aria-label={t('chat.workerNewTab')} title={t('chat.workerNewTab')}
   onClick={add}><PlusIcon size={17} aria-hidden="true"/></button>
 </div>;
}
