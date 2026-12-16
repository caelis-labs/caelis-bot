import {useEffect, useRef, useState, type ReactNode} from 'react';
import {useI18n} from './i18n';
import {acceptsDiagram} from './mermaid-policy';
import './mermaid.css';

// Callers own the original text, copy action and plain-code fallback.
export function MermaidDiagram({source, fallback, copy}:{source:string; fallback:ReactNode; copy:ReactNode}) {
 const host = useRef<HTMLDivElement>(null);
 const {t} = useI18n();
 const [image,setImage] = useState<{source:string; url:string}>();
 const [actual,setActual] = useState(false);
 useEffect(()=>{
  if (!acceptsDiagram(source)) return;
  let generation = 0;
  const root = document.documentElement;
  const update = async () => {
   const current = ++generation;
   const dark = root.dataset.mode === 'dark';
   try {
    const {diagramImage} = await import('./mermaid-render');
    if (current !== generation) return;
    const url = await diagramImage(source,dark);
    if (current === generation) setImage({source,url});
   } catch {
    if (current === generation) setImage(undefined);
   }
  };
  const mode = new MutationObserver(update);
  const visibility = new IntersectionObserver(([entry])=>{
   if (!entry.isIntersecting) return;
   visibility.disconnect();
   mode.observe(root,{attributes:true,attributeFilter:['data-mode']});
   void update();
  });
  visibility.observe(host.current!);
  return ()=>{generation++;visibility.disconnect();mode.disconnect();};
 },[source]);
 const url = image?.source === source && image.url;
 return <div ref={host} className="mermaid-diagram">{url ? <div className="code-block">
  {copy}
  <header>Mermaid<button type="button" onClick={()=>setActual(!actual)}>{t(actual?'chat.imageFit':'chat.imageActualSize')}</button></header>
  <div className="mermaid-scroll" tabIndex={0} data-actual={actual}>
   <img src={url} alt="Mermaid" onError={()=>setImage(undefined)}/>
  </div>
  <details><summary>&lt;/&gt;</summary>{fallback}</details>
 </div> : fallback}</div>;
}
