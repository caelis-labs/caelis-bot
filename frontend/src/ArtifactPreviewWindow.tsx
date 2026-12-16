import {A2uiFailure, ChatA2uiBlock} from './ChatA2uiBlock';
import {DocumentReader} from './DocumentReader';
import {canOpenExternally,documentText,type DocumentPreview as Preview} from './document-format';
import {isLocalChatFile} from './message-url';
import {Recovery} from './SurfaceBoundary';
import {recoverRead} from './read-recovery';
import { useCallback, useEffect, useRef, useState } from 'react';
import { backend, desktop } from './desktop';
import { useI18n } from './i18n';

type Selection = { id: string; name: string };

export function ArtifactPreviewWindow() {
 const { t } = useI18n();
 const webChrome = new URLSearchParams(location.search).get('chrome') === 'web';
 const [selection,setSelection] = useState<Selection | null>(null);
 const [preview,setPreview] = useState<Preview | null>(null);
 const [error,setError] = useState('');
 const [actionError,setActionError] = useState('');
 const generation=useRef(0);
 const load=useCallback(() => {
  const current=++generation.current;
  setSelection(null);setPreview(null);setError('');setActionError('');
  void recoverRead(()=>desktop<Selection>('CurrentArtifactPreview')).then(async value => {
   if(current!==generation.current)return;
   setSelection(value);
   if(isLocalChatFile(value.id)){
    const local=await recoverRead(()=>desktop<Preview>('PreviewLocalDocument',value.id));
    if(current===generation.current)setPreview(local);
    return;
   }
   try {
    const content=await recoverRead(()=>desktop<Preview>(value.id.startsWith('worker-read:')?'PreviewWorkerRead':'PreviewArtifact',value.id));
    if(current===generation.current)setPreview(content);
   } catch {
    if(current===generation.current)setError(t('chat.artifactUnavailable'));
   }
  }).catch(() => {
   if(current===generation.current)setError(t('chat.artifactUnavailable'));
  });
 },[t]);
 useEffect(()=>{
  window.addEventListener('artifact-preview-changed',load);
  load();
  return()=>{generation.current++;window.removeEventListener('artifact-preview-changed',load);};
 },[load]);
 useEffect(()=>{
  const action=(event:Event)=>{
   const detail=(event as CustomEvent<{action:string;id:string;name:string}>).detail;
   if(!detail?.id||detail.id!==selection?.id)return;
   const local=isLocalChatFile(detail.id);
   let result:Promise<unknown>;
   switch(detail.action){
    case 'open': result=desktop(local?'OpenLocalChatFile':'OpenArtifact',detail.id);break;
    case 'save': result=local?desktop('SaveLocalChatFileAs',detail.id):desktop('SaveArtifactAs',detail.id,selection.name);break;
    case 'path': result=desktop(local?'CopyLocalChatFilePath':'CopyArtifactPath',detail.id);break;
    case 'content':
     result=desktop(local?'CopyLocalDocumentContent':'CopyArtifactContent',detail.id);
     break;
    case 'reveal': result=local?desktop('RevealLocalChatFile',detail.id):backend('RevealArtifact',detail.id);break;
    default:return;
   }
   setActionError('');
   void result.catch(()=>setActionError(t('chat.artifactUnavailable')));
  };
  window.addEventListener('artifact-preview-toolbar-action',action);
  return()=>window.removeEventListener('artifact-preview-toolbar-action',action);
 },[t,selection]);
 const hideAction=(action:string)=>!!selection&&(
  action==='open'&&!canOpenExternally(selection.name)||
  action==='content'&&!documentText(selection.name));
 const isA2ui=/\.a2ui$/i.test(selection?.name??'');
 return <main className="artifact-preview-window">
  {webChrome&&!selection?.id.startsWith('worker-read:')&&<nav className="artifact-preview-web-toolbar" aria-label={t('chat.previewArtifact')}>
   {(['open','save','path','content','reveal'] as const).map(action=><button key={action} disabled={!selection} onClick={()=>{
    if(selection)window.dispatchEvent(new CustomEvent('artifact-preview-toolbar-action',{detail:{action,...selection}}));
   }} hidden={hideAction(action)}>{t(({open:'chat.openArtifact',save:'chat.saveArtifactAs',path:'chat.copyArtifactPath',content:'chat.copyArtifactContent',reveal:'chat.revealFile'} as const)[action])}</button>)}
  </nav>}
  {actionError&&!error&&<Recovery message={actionError}/>}
  <section className="artifact-preview-scroll" aria-label={selection?.name??t('chat.previewArtifact')}>
   {error?<Recovery message={error} onRetry={load}/>:preview?
    isA2ui?<article className="artifact-preview-markdown markdown-body">
     {preview.truncated?<A2uiFailure attachment/>:
      <ChatA2uiBlock key={selection?.id} source={preview.text} body={preview.text} permitted closed receiving={false}/>}
    </article>:<DocumentReader key={selection?.id} preview={preview} name={selection?.name??''}/>
    :<p className="artifact-preview-loading" role="status">{t('common.loading')}</p>}
  </section>
 </main>;
}
