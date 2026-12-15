import {useCallback,useLayoutEffect,useRef,useState,type KeyboardEvent as ReactKeyboardEvent,type MouseEvent,type ReactNode} from 'react';
import {createPortal} from 'react-dom';

export type MenuAnchor={x:number;y:number;target:HTMLElement};
type Action={label:string;disabled?:boolean;icon?:ReactNode;run:()=>void};

export function useChatMenu(){
 const [anchor,setAnchor]=useState<MenuAnchor|null>(null);
 const close=useCallback(()=>setAnchor(null),[]);
 const show=(event:MouseEvent<HTMLElement>|ReactKeyboardEvent<HTMLElement>)=>{
  event.preventDefault();event.stopPropagation();
  const target=event.currentTarget;
  if('clientX' in event&&(event.clientX||event.clientY)){
   setAnchor({x:event.clientX,y:event.clientY,target});
  }else{
   const box=target.getBoundingClientRect();
   setAnchor({x:box.left,y:box.bottom+4,target});
  }
 };
 const trigger={
  'aria-haspopup':'menu' as const,
  onContextMenu:show,
  onKeyDown:(event:ReactKeyboardEvent<HTMLElement>)=>{
   if(event.key==='ContextMenu'||event.shiftKey&&event.key==='F10')show(event);
  },
 };
 return {anchor,close,trigger};
}

export function ChatActionMenu({anchor,label,actions,close,container}:{
 anchor:MenuAnchor;label:string;actions:Action[];close:()=>void;container?:HTMLElement;
}){
 const menu=useRef<HTMLDivElement>(null);
 useLayoutEffect(()=>{
  const node=menu.current!;
  node.style.left=`${Math.max(8,Math.min(anchor.x,innerWidth-node.offsetWidth-8))}px`;
  node.style.top=`${Math.max(8,Math.min(anchor.y,innerHeight-node.offsetHeight-8))}px`;
  node.querySelector<HTMLButtonElement>('button:enabled')?.focus({preventScroll:true});
  const outside=(event:PointerEvent)=>{if(!node.contains(event.target as Node))close();};
  const keyboard=(event:KeyboardEvent)=>{
   if(event.key==='Tab'){close();anchor.target.focus({preventScroll:true});return;}
   if(!['Escape','ArrowDown','ArrowUp','Home','End'].includes(event.key))return;
   event.preventDefault();event.stopImmediatePropagation();
   if(event.key==='Escape'){close();anchor.target.focus({preventScroll:true});return;}
   const buttons=Array.from(node.querySelectorAll<HTMLButtonElement>('button:enabled'));
   const index=buttons.findIndex(button=>button===document.activeElement);
   const next=event.key==='Home'?0:event.key==='End'?buttons.length-1:
    (index+(event.key==='ArrowDown'?1:-1)+buttons.length)%buttons.length;
   buttons[next]?.focus();
  };
  window.addEventListener('pointerdown',outside,true);
  window.addEventListener('keydown',keyboard,true);
  const wheel=(event:WheelEvent)=>{if(!node.contains(event.target as Node))close();};
  window.addEventListener('wheel',wheel,true);
  window.addEventListener('history-close',close);
  window.addEventListener('conversation-reset',close);
  window.addEventListener('resize',close);
  window.addEventListener('blur',close);
  return()=>{
   window.removeEventListener('pointerdown',outside,true);
   window.removeEventListener('keydown',keyboard,true);
   window.removeEventListener('wheel',wheel,true);
   window.removeEventListener('history-close',close);
   window.removeEventListener('conversation-reset',close);
   window.removeEventListener('resize',close);
   window.removeEventListener('blur',close);
  };
 },[anchor,close]);
 return createPortal(<div ref={menu} className="message-menu" role="menu" aria-label={label} onContextMenu={event=>{event.preventDefault();event.stopPropagation();}}>
  {actions.map(action=><button type="button" role="menuitem" disabled={action.disabled} tabIndex={-1} key={action.label} onClick={event=>{
   // Portals still bubble through the React tree, including Markdown links around images.
   event.stopPropagation();close();anchor.target.focus({preventScroll:true});action.run();
  }}>{action.icon}<span>{action.label}</span></button>)}
 </div>,container??document.body);
}
