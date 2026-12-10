import {useLayoutEffect,useRef,type ReactNode} from 'react';
import {createPortal} from 'react-dom';

export type MenuAnchor={x:number;y:number;target:HTMLElement};
type Action={label:string;icon?:ReactNode;run:()=>void};

export function ChatActionMenu({anchor,label,actions,close,container}:{
 anchor:MenuAnchor;label:string;actions:Action[];close:()=>void;container?:HTMLElement;
}){
 const menu=useRef<HTMLDivElement>(null);
 useLayoutEffect(()=>{
  const node=menu.current!;
  node.style.left=`${Math.max(8,Math.min(anchor.x,innerWidth-node.offsetWidth-8))}px`;
  node.style.top=`${Math.max(8,Math.min(anchor.y,innerHeight-node.offsetHeight-8))}px`;
  node.querySelector('button')?.focus({preventScroll:true});
  const outside=(event:PointerEvent)=>{if(!node.contains(event.target as Node))close();};
  const keyboard=(event:KeyboardEvent)=>{
   if(event.key==='Tab'){close();anchor.target.focus({preventScroll:true});return;}
   if(!['Escape','ArrowDown','ArrowUp','Home','End'].includes(event.key))return;
   event.preventDefault();event.stopImmediatePropagation();
   if(event.key==='Escape'){close();anchor.target.focus({preventScroll:true});return;}
   const buttons=Array.from(node.querySelectorAll('button'));
   const index=buttons.findIndex(button=>button===document.activeElement);
   const next=event.key==='Home'?0:event.key==='End'?buttons.length-1:
    (index+(event.key==='ArrowDown'?1:-1)+buttons.length)%buttons.length;
   buttons[next]?.focus({preventScroll:true});
  };
  window.addEventListener('pointerdown',outside,true);
  window.addEventListener('keydown',keyboard,true);
  window.addEventListener('scroll',close,true);
  window.addEventListener('resize',close);
  window.addEventListener('blur',close);
  return()=>{
   window.removeEventListener('pointerdown',outside,true);
   window.removeEventListener('keydown',keyboard,true);
   window.removeEventListener('scroll',close,true);
   window.removeEventListener('resize',close);
   window.removeEventListener('blur',close);
  };
 },[anchor,close]);
 return createPortal(<div ref={menu} className="message-menu" role="menu" aria-label={label} onContextMenu={event=>{event.preventDefault();event.stopPropagation();}}>
  {actions.map(action=><button type="button" role="menuitem" tabIndex={-1} key={action.label} onClick={()=>{
   close();anchor.target.focus({preventScroll:true});action.run();
  }}>{action.icon}<span>{action.label}</span></button>)}
 </div>,container??document.body);
}
