import {useId,useLayoutEffect,useRef,useState,type ReactNode} from 'react';
import {CaretDownIcon} from '@phosphor-icons/react/dist/csr/CaretDown';
import {useI18n} from './i18n';

export function UserMessageText({text,onToggle,className,children}:{text:string;onToggle:()=>void;className?:string;children?:ReactNode}){
 const {t}=useI18n();
 const id=useId(),body=useRef<HTMLDivElement>(null),plain=useRef<HTMLParagraphElement>(null);
 const [overflow,setOverflow]=useState(false),[expanded,setExpanded]=useState(false);
 useLayoutEffect(()=>{
  const node=plain.current??body.current!.firstElementChild as HTMLElement;
  const measure=()=>{
   if(!node.getClientRects().length)return;
   const content=body.current!;
   // Measure without the toggle's gutter so resizing can also make this a
   // short message again. The gutter is restored before the browser paints.
   const hasGutter=content.parentElement?.hasAttribute('data-overflow');
   if(hasGutter)content.style.marginInlineEnd='0';
   const lineHeight=parseFloat(getComputedStyle(content).lineHeight);
   const tooLong=node.scrollHeight>lineHeight*5+1;
   if(hasGutter)content.style.removeProperty('margin-inline-end');
   setOverflow(tooLong);
  };
  measure();
  const observer=new ResizeObserver(measure);
  observer.observe(node);
  return()=>observer.disconnect();
 },[text,expanded]);
 const label=t(expanded?'chat.showLessMessage':'chat.showMoreMessage');
 return <div data-overflow={overflow||undefined} className={`user-message-text${className?' '+className:''}`}>
  <div ref={body} id={id} className={children&&!expanded?'user-message-rich-clamped':undefined} inert={!!children&&overflow&&!expanded}>
   {children??<p ref={plain} className={expanded?'':'user-message-clamped'}>{text}</p>}
  </div>
  {overflow&&<button type="button" className="user-message-toggle" aria-expanded={expanded} aria-controls={id}
   aria-label={label} title={label} onClick={()=>{onToggle();setExpanded(value=>!value);}}>
   <CaretDownIcon size={14} weight="bold" aria-hidden="true"/>
  </button>}
 </div>;
}
