import { useEffect, useLayoutEffect, useRef, useState, type RefObject } from 'react';
import { createPortal } from 'react-dom';
import { PaperclipIcon } from '@phosphor-icons/react/dist/csr/Paperclip';
import { PuzzlePieceIcon } from '@phosphor-icons/react/dist/csr/PuzzlePiece';
import { desktop, backend } from './desktop';
import {
  attachmentMenuDescription,
  sameMenuPlugins,
  sharedAttachmentMenuStore,
  type BotPluginCatalog,
  type MenuPlugin,
  type NativePluginItem,
} from './attachment-menu-model';
import { attachmentMenuLayout, type MenuLayout } from './attachment-menu-layout';
import { useI18n } from './i18n';

export function AttachmentMenu({trigger,selected,onClose,onPick,onSelect}: {
 trigger:RefObject<HTMLButtonElement|null>;selected:string[];
 onClose:()=>void;onPick:()=>void;onSelect:(plugin:MenuPlugin)=>void;
}) {
 const {t,locale}=useI18n();
 const menu=useRef<HTMLElement>(null),[layout,setLayout]=useState<MenuLayout|null>(null);
 const [plugins,setPlugins]=useState<MenuPlugin[]>(()=>sharedAttachmentMenuStore.cached(locale)??[]);
 const close=useRef(onClose);close.current=onClose;
 useEffect(()=>{
  let alive=true;
  const cached=sharedAttachmentMenuStore.cached(locale);
  if(cached)setPlugins(previous=>sameMenuPlugins(previous,cached)?previous:cached);
  void sharedAttachmentMenuStore.load(locale,{
   loadBot:()=>desktop<BotPluginCatalog>('Plugins'),
   loadNative:()=>backend<NativePluginItem[]>('NativePlugins'),
  }).then(({plugins:next,stale})=>{
   if(!alive||stale)return;
   setPlugins(previous=>sameMenuPlugins(previous,next)?previous:next);
  }).catch(()=>{});
  return()=>{alive=false;};
 },[locale]);
 useLayoutEffect(()=>{
  const node=menu.current!,anchor=trigger.current?.closest('.compose-area');
  const position=()=>{
   const rect=anchor?.getBoundingClientRect();
   if(rect){
    const next=attachmentMenuLayout(rect,{width:innerWidth,height:innerHeight},Math.min(480,node.scrollHeight+2));
    setLayout(previous=>previous&&Object.keys(next).every(key=>previous[key as keyof MenuLayout]===next[key as keyof MenuLayout])?previous:next);
   }
  };
  const outside=(event:PointerEvent)=>{if(!node.contains(event.target as Node)&&!trigger.current?.contains(event.target as Node))close.current();};
  const key=(event:KeyboardEvent)=>{
   if(event.isComposing)return;
   if(event.key==='Escape'){event.preventDefault();event.stopImmediatePropagation();close.current();trigger.current?.focus();return;}
   if(event.key==='Tab'){close.current();return;}
   if(!['ArrowDown','ArrowUp','Home','End'].includes(event.key))return;
   const buttons=Array.from(node.querySelectorAll<HTMLButtonElement>('button:not(:disabled)'));
   if(!buttons.length)return;
   event.preventDefault();event.stopImmediatePropagation();
   const current=buttons.indexOf(document.activeElement as HTMLButtonElement);
   const index=event.key==='Home'?0:event.key==='End'?buttons.length-1:event.key==='ArrowDown'?(current+1)%buttons.length:(current<=0?buttons.length:current)-1;
   buttons[index].focus();
  };
  const blur=()=>close.current(),taskExpanded=()=>close.current();
  window.addEventListener('resize',position);
  window.addEventListener('scroll',position,true);
  window.addEventListener('pointerdown',outside,true);
  window.addEventListener('keydown',key,true);
  window.addEventListener('blur',blur);
  window.addEventListener('task-dock-expanded',taskExpanded);
  const observer=new ResizeObserver(position);observer.observe(node);if(anchor)observer.observe(anchor);position();
  return()=>{
   observer.disconnect();window.removeEventListener('resize',position);window.removeEventListener('scroll',position,true);
   window.removeEventListener('pointerdown',outside,true);window.removeEventListener('keydown',key,true);
   window.removeEventListener('blur',blur);window.removeEventListener('task-dock-expanded',taskExpanded);
  };
 },[trigger,plugins.length]);
 const row=(plugin:MenuPlugin)=>{
  const summary=plugin.description?attachmentMenuDescription(plugin.description):'';
  return <button role="menuitem" key={plugin.id} className="attachment-menu-row" disabled={selected.includes(plugin.id)}
   title={plugin.description?`${plugin.name} — ${plugin.description}`:plugin.name} onClick={()=>onSelect(plugin)}>
   <PuzzlePieceIcon size={16} aria-hidden="true"/>
   <span className="attachment-menu-copy"><strong>{plugin.name}</strong>{summary&&<small>{summary}</small>}</span>
  </button>;
 };
 return createPortal(<section ref={menu} id="attachment-menu" className="attachment-menu" role="menu" aria-label={t('chat.attachmentMenuAriaLabel')}
  style={layout?{left:layout.left,top:layout.top,width:layout.width,maxHeight:layout.height}:{visibility:'hidden'}}>
  <button role="menuitem" className="attachment-menu-row attachment-file" onClick={onPick}><PaperclipIcon size={16} aria-hidden="true"/><span className="attachment-menu-copy"><strong>{t('chat.addFile')}</strong></span></button>
  {!!plugins.length&&<div className="attachment-menu-group"><p className="menu-caption">{t('chat.plugins')}</p>{plugins.map(row)}</div>}
 </section>,document.body);
}
