import {useEffect,useLayoutEffect,useRef,useState,type KeyboardEvent} from 'react';
import {TerminalWindowIcon} from '@phosphor-icons/react/dist/csr/TerminalWindow';
import {desktop} from './desktop';
import {useI18n} from './i18n';

type TerminalChoice={id:string;name:string};

export function WorkerTerminalButton({taskID,onError}:{taskID:string;onError:(failed:boolean)=>void}){
 const {t}=useI18n();
 const [choices,setChoices]=useState<TerminalChoice[]>([]);
 const [busy,setBusy]=useState(false);
 const trigger=useRef<HTMLButtonElement>(null),menu=useRef<HTMLDivElement>(null);
 const active=useRef(false),operating=useRef(false);
 const open=choices.length>0;
 useLayoutEffect(()=>{active.current=true;return()=>{active.current=false;};},[]);
 useEffect(()=>{
  if(!open)return;
  menu.current?.querySelector('button')?.focus();
  const dismiss=(event:PointerEvent)=>{
   const target=event.target as Node;
   if(!menu.current?.contains(target)&&!trigger.current?.contains(target))setChoices([]);
  };
  const blur=()=>setChoices([]);
  window.addEventListener('pointerdown',dismiss,true);
  window.addEventListener('blur',blur);
  return()=>{window.removeEventListener('pointerdown',dismiss,true);window.removeEventListener('blur',blur);};
 },[open]);

 const operate=async(terminal?:string)=>{
  if(operating.current)return;
  operating.current=true;setBusy(true);onError(false);
  try{
   if(!terminal){
    const available=await desktop<TerminalChoice[]>('WorkerTerminalChoices',taskID);
    if(!active.current)return;
    if(available.length>1){
     if(document.activeElement===trigger.current)setChoices(available);
     return;
    }
   }
   await desktop('OpenWorkerTerminal',taskID,terminal??'system');
  }catch{if(active.current)onError(true);}
  finally{operating.current=false;if(active.current)setBusy(false);}
 };
 const choose=(terminal:string)=>{
  setChoices([]);trigger.current?.focus();
  void operate(terminal);
 };
 const navigate=(event:KeyboardEvent<HTMLDivElement>)=>{
  if(event.key==='Escape'){
   event.preventDefault();event.stopPropagation();setChoices([]);trigger.current?.focus();return;
  }
  if(!['ArrowDown','ArrowUp','Home','End'].includes(event.key))return;
  event.preventDefault();
  const buttons=Array.from(event.currentTarget.querySelectorAll('button'));
  const current=buttons.indexOf(document.activeElement as HTMLButtonElement);
  const next=event.key==='Home'?0:event.key==='End'?buttons.length-1:
   (current+(event.key==='ArrowUp'?-1:1)+buttons.length)%buttons.length;
  buttons[next]?.focus();
 };
 return <div className="worker-terminal-action" onBlur={event=>{
  if(!event.currentTarget.contains(event.relatedTarget))setChoices([]);
 }}>
  <button ref={trigger} type="button" className="chat-settings" title={t('native.openTaskInTerminal')}
   aria-label={t('native.openTaskInTerminal')} aria-haspopup="menu" aria-expanded={open}
   aria-busy={busy} aria-disabled={busy} onClick={()=>{
    trigger.current?.focus();
    if(open)setChoices([]);else void operate();
   }}>
   <TerminalWindowIcon size={19} aria-hidden="true"/>
  </button>
  {open&&<div className="worker-terminal-menu" ref={menu} role="menu" aria-label={t('native.openTaskWith')} onKeyDown={navigate}>
   <button role="menuitem" tabIndex={-1} type="button" onClick={()=>choose('system')}>{t('settings.systemTerminal')}</button>
   {choices.map(choice=><button key={choice.id} role="menuitem" tabIndex={-1} type="button" onClick={()=>choose(choice.id)}>{choice.name}</button>)}
  </div>}
 </div>;
}
