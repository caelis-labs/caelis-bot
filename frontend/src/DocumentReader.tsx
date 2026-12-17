import {useEffect,useLayoutEffect,useMemo,useRef,useState} from 'react';
import Markdown from 'react-markdown';
import remarkGfm from 'remark-gfm';
import {useI18n} from './i18n';
import {delimitedTable,type DocumentPreview} from './document-format';
import {prepareReport} from './html-reader/markup';
import './styles/document-reader.css';

function PageControls({page,total,select}:{page:number;total:number;select:(page:number)=>void}){
 const {t}=useI18n();
 return <>
  <button type="button" disabled={page<=1} onClick={()=>select(page-1)} aria-label={t('chat.readerPrev')}>‹</button>
  <span>{page} / {total}</span>
  <button type="button" disabled={page>=total} onClick={()=>select(page+1)} aria-label={t('chat.readerNext')}>›</button>
 </>;
}

function Media({preview,name}:{preview:DocumentPreview;name:string}){
 const {t}=useI18n();
 const [page,select]=useState(1),[total,setTotal]=useState(0),[zoom,setZoom]=useState(0);
 const [ready,setReady]=useState(false),[failed,setFailed]=useState(false);
 const canvas=useRef<HTMLCanvasElement>(null);
 const pdf=preview.kind==='pdf';
 useEffect(()=>{
  if(!pdf||!preview.data)return;
  let active=true,dispose:(()=>void)|undefined;
  setReady(false);
  void import('./document-pdf').then(async module=>{
   if(!active)return;
   const task=module.loadPDF(preview.data!);
   dispose=()=>void task.destroy().catch(()=>{});
   const doc=await task.promise;
   if(!active)return;
   setTotal(doc.numPages);
   const sheet=await doc.getPage(page);
   if(!active||!canvas.current)return;
   await module.paintPDF(sheet,canvas.current);
   if(active)setReady(true);
  }).catch(()=>{if(active)setFailed(true);});
  return ()=>{active=false;dispose?.();};
 },[pdf,preview.data,page]);
 if(failed)return <p role="status">{t('chat.artifactUnavailable')}</p>;
 return <>
  <div className="reader-bar">
   {total>1&&<PageControls page={page} select={select} total={total}/>}
   <button type="button" onClick={()=>setZoom(0)} aria-pressed={!zoom}>{t('chat.readerFit')}</button>
   <button type="button" onClick={()=>setZoom(Math.max(25,(zoom||100)-25))} disabled={zoom===25} aria-label={t('chat.readerMinus')}>−</button>
   <button type="button" onClick={()=>setZoom(100)}>{zoom||100}%</button>
   <button type="button" onClick={()=>setZoom(Math.min(400,(zoom||100)+25))} disabled={zoom===400} aria-label={t('chat.readerPlus')}>+</button>
  </div>
  <div className="reader-media" data-fit={!zoom||undefined}>
   {!ready&&<p role="status">{t('common.loading')}</p>}
   {pdf?<canvas ref={canvas} aria-label={name} hidden={!ready} style={{width:zoom?zoom+'%':undefined}}/>:
    <img alt={name} src={preview.data} onLoad={()=>setReady(true)} onError={()=>setFailed(true)} style={{width:zoom?zoom+'%':undefined}}/>}
  </div>
 </>;
}

function Source({text}:{text:string}){
 // Avoid laying out multi-megabyte base64 lines in one text node.
 const [page,setPage]=useState(1);
 const size=128*1024,total=Math.ceil(text.length/size);
 const edge=(offset:number)=>offset>0&&/[\uDC00-\uDFFF]/.test(text[offset]||'')?offset-1:offset;
 return <>
  {total>1&&<div className="reader-bar"><PageControls page={page} total={total} select={setPage}/></div>}
  <pre className="reader-source" key={page} tabIndex={0}>{text.slice(edge((page-1)*size),edge(page*size))}</pre>
 </>;
}

// The opaque frame supplies a one-use channel before any guest code runs.
// Bind it to this document and window. A later navigation must never receive
// the preview bytes, even if it replaces the browsing context before delivery.
function InteractiveReport({name,text}:{name:string;text:string}){
 const frame=useRef<HTMLIFrameElement>(null);
 const token=useMemo(()=>crypto.getRandomValues(new Uint32Array(4)).join('-'),[text]);
 useLayoutEffect(()=>{
  function ready(event:MessageEvent){
   if(event.source!==frame.current?.contentWindow||event.origin!=='null'||event.data!==token||event.ports.length!==1)return;
   window.removeEventListener('message',ready);
   const [port]=event.ports;
   port.postMessage(text);
   port.close();
  }
  window.addEventListener('message',ready);
  return ()=>window.removeEventListener('message',ready);
 },[token,text]);
 return <iframe key={token} ref={frame} className="reader-html" title={name} sandbox="allow-scripts"
  referrerPolicy="no-referrer" src={'./reader.html#'+token}/>;
}

export function DocumentReader({preview,name}:{preview:DocumentPreview;name:string}){
 const {t}=useI18n();
 const [source,setSource]=useState(false);
 const {kind,text,truncated}=preview;
 const html=kind==='html',markdown=kind==='markdown',table=kind==='csv'||kind==='tsv';
 const report=useMemo(()=>html&&!truncated?prepareReport(text):null, [html,truncated,text]);
 const grid=useMemo(()=>table?delimitedTable(text,kind==='tsv'?'\t':','):null,[table,text,kind]);
 const tooLarge=truncated&&!!(html||kind==='image'||kind==='pdf')||html&&!report;
 const toggle=!tooLarge&&(markdown||table);
 return <div className="document-reader">
  {toggle&&<div className="reader-bar">
   <button type="button" aria-pressed={!source} onClick={()=>setSource(false)}>{t('chat.readerPreview')}</button>
   <button type="button" aria-pressed={source} onClick={()=>setSource(true)}>{t('chat.readerSource')}</button>
  </div>}
  {kind==='office'&&<p className="reader-note">{t('chat.readerOffice')}</p>}
  {(truncated||tooLarge||grid?.limited&&!source)&&<p className="reader-note" role="status">{t(tooLarge?'chat.readerLimit':truncated?'chat.artifactPreviewTruncated':'chat.readerTableLimit')}</p>}
  {tooLarge&&!text?null:source||tooLarge?<Source text={text}/>:
   report?.interactive?<InteractiveReport name={name} text={text}/>:
   report?<iframe className="reader-html" title={name} sandbox="" referrerPolicy="no-referrer" srcDoc={report.page}/>:
   markdown?<article className="artifact-preview-markdown markdown-body reader-scroll"><Markdown skipHtml remarkPlugins={[remarkGfm]} components={{
    a:({children})=><span>{children}</span>,img:({alt})=><span>{alt??''}</span>,
   }}>{text}</Markdown></article>:
   grid&&grid.rows.length?<div className="reader-scroll" tabIndex={0}><table><thead><tr>{grid.rows[0].map((cell,i)=><th key={i}>{cell}</th>)}</tr></thead>
    <tbody>{grid.rows.slice(1).map((row,i)=><tr key={i}>{row.map((cell,j)=><td key={j}>{cell}</td>)}</tr>)}</tbody>
   </table></div>:
   kind==='image'||kind==='pdf'?<Media preview={preview} name={name}/>:<Source text={text}/>}
 </div>;
}
