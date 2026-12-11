import {useLayoutEffect,useRef,type ReactNode} from 'react';
import {CopyText} from './MessageContent';

type Bounds=Pick<DOMRectReadOnly,'top'|'right'|'bottom'|'left'>;

function intersectsContent(element:Element,area:Bounds,range:Range):boolean{
 const rect=element.getBoundingClientRect();
 const visible={
  top:Math.max(rect.top,area.top),right:Math.min(rect.right,area.right),
  bottom:Math.min(rect.bottom,area.bottom),left:Math.max(rect.left,area.left),
 };
 if(visible.right<=visible.left||visible.bottom<=visible.top)return false;
 // Inline controls and full-width rich blocks reserve their actual box.
 if(element.matches('button, img, svg, video, pre, table, hr'))return true;
 for(const child of element.childNodes){
  if(child instanceof Element&&intersectsContent(child,visible,range))return true;
  if(!(child instanceof Text))continue;
  const end=child.data.trimEnd().length;
  if(!end)continue;
  range.setStart(child,child.length-child.data.trimStart().length);
  range.setEnd(child,end);
  if(Array.from(range.getClientRects()).some(line=>
   line.left<visible.right&&line.right>visible.left&&line.top<visible.bottom&&line.bottom>visible.top))return true;
 }
 return false;
}

export function WorkerUserBubble({text,report,children}:{text:string;report:(error:string)=>void;children:ReactNode}){
 const content=useRef<HTMLDivElement>(null),copy=useRef<HTMLDivElement>(null);
 useLayoutEffect(()=>{
  const body=content.current,row=copy.current;
  if(!body||!row)return;
  const action=row.firstElementChild!;
  const range=document.createRange();
  const measure=()=>{
   const button=action.getBoundingClientRect();
   if(!button.width)return;
   // Test the corner on the text's last line even when the button has already wrapped.
   // Include the visible focus ring in the clearance.
   const offset=row.getBoundingClientRect().height;
   const area={top:button.top-offset-3,right:button.right+3,bottom:button.bottom-offset+3,left:button.left-3};
   row.toggleAttribute('data-wrap',intersectsContent(body,area,range));
  };
  measure();
  let frame=0;
  // The enclosing conversation also observes its height. Write after resize
  // delivery so adding a wrapped line cannot reenter that observer cycle.
  const observer=new ResizeObserver(()=>{
   cancelAnimationFrame(frame);
   frame=requestAnimationFrame(measure);
  });
  observer.observe(body);
  return()=>{
   observer.disconnect();
   cancelAnimationFrame(frame);
  };
 },[children,text]);

 return <div className="worker-user-bubble">
  <div ref={content}>{children}</div>
  {text&&<div ref={copy} className="worker-user-copy"><CopyText text={text} report={report}/></div>}
 </div>;
}
