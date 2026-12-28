import {watchWebAppearance} from './appearance';
import {useEffect,useRef,useState} from 'react';
import {ContextWindow} from './ContextWindow';
import {Settings} from './Settings';
import {I18nProvider} from './i18n';
import {Recovery,SurfaceBoundary} from './SurfaceBoundary';
import {BotSetup} from './BotSetup';
import {SetupLoading} from './SetupLoading';
import {SettingsDialog} from './settings/runtime/SettingsDialog';
import {A2uiFailure, ChatA2uiBlock} from './ChatA2uiBlock';
import {DocumentReader} from './DocumentReader';
import type {DocumentPreview} from './document-format';
import {desktop} from './desktop';
import {settingsHasModal} from './context-navigation';
import type {WebClient,WebNavigation} from './web-transport';


export function WebApp({client}:{client:WebClient}){
 useEffect(watchWebAppearance,[]);
 const [nav,setNav]=useState<WebNavigation|null>(null),[retryNavigation,setRetryNavigation]=useState<(()=>void)|null>(null),[editing,setEditing]=useState<boolean|null>(null);
 const onboarding=nav?.section==='setup';
 // Settings overlays the retained workspace; it must not change its width or
 // selected result while chat scrolling/drafts remain mounted underneath.
 const retainedWorkspace=useRef<WebNavigation>({view:'chat'});
 if(nav&&nav.view!=='settings')retainedWorkspace.current=nav;
 const workspaceNav=nav?.view==='settings'?retainedWorkspace.current:nav;
 const taskOpen=workspaceNav?.view==='task'||workspaceNav?.view==='tasks';
 const retainedTasks=useRef<WebNavigation>({view:'tasks'});
 if(taskOpen&&workspaceNav)retainedTasks.current=workspaceNav;
 const navigationAttempt=useRef(0);
 const attemptNavigation=(action:()=>Promise<unknown>)=>{
  const attempt=++navigationAttempt.current;
  void action().catch(()=>{if(attempt===navigationAttempt.current)setRetryNavigation(()=>()=>attemptNavigation(action));});
 };
 const navigate=(next:WebNavigation)=>attemptNavigation(()=>client.navigation(next));
 const previewVersion=useRef(0);
 const [preview,setPreview]=useState<{id:string;name?:string;file?:DocumentPreview;failed?:boolean}|null>(null);
 const content=useRef<HTMLDivElement>(null),workspace=useRef<HTMLDivElement>(null),settingsPanel=useRef<HTMLDivElement>(null);
 const settingsOpen=nav?.view==='settings'&&!onboarding;
 const [editorGeneration,setEditorGeneration]=useState(0);const editorActive=useRef(false);
 const updateEditor=(value:boolean)=>{if(value&&!editorActive.current)setEditorGeneration(n=>n+1);editorActive.current=value;setEditing(value);};
 useEffect(()=>{
  const navigate=(event:Event)=>{navigationAttempt.current++;setRetryNavigation(null);setNav((event as CustomEvent<WebNavigation>).detail);};
  const navigationFailure=()=>setRetryNavigation(()=>()=>void client.restoreNavigation());
  const editorLost=()=>updateEditor(false);
  const showPreview=(event:Event)=>{
   const {id,name}=(event as CustomEvent<{id:string;name?:string}>).detail;
   const current=++previewVersion.current;
   setPreview({id,name});
   void desktop<DocumentPreview>('PreviewArtifact',id).then(v=>{
    if(current===previewVersion.current)setPreview({id,name,file:v});
   }).catch(()=>{if(current===previewVersion.current)setPreview({id,name,failed:true});});
  };
  window.addEventListener('web-navigation',navigate);window.addEventListener('web-preview',showPreview);
  window.addEventListener('web-navigation-failed',navigationFailure);
  window.addEventListener('web-editor-lost',editorLost);
  let active=true;const renew=()=>void client.claim().then(value=>{if(active)updateEditor(value)}).catch(()=>{if(active)setEditing(false)});
  renew();const timer=setInterval(renew,10000);
  void client.restoreNavigation();
  return()=>{previewVersion.current++;active=false;clearInterval(timer);window.removeEventListener('web-navigation',navigate);window.removeEventListener('web-preview',showPreview);window.removeEventListener('web-navigation-failed',navigationFailure);window.removeEventListener('web-editor-lost',editorLost);};
 },[client]);
 useEffect(()=>{
  if(!nav)return;
  document.body.dataset.surface=nav.view==='settings'?'settings':'history';
  if(nav.view==='settings')window.dispatchEvent(new CustomEvent('settings-open',{detail:{section:nav.section}}));
  else{window.dispatchEvent(new Event('settings-close'));window.dispatchEvent(new CustomEvent('history-open',{detail:{preservePosition:true}}));}
 },[nav]);
 useEffect(()=>{
  if(!settingsOpen)return;
  const prior=document.activeElement as HTMLElement|null;
  if(workspace.current)workspace.current.inert=true;
  const frame=requestAnimationFrame(()=>settingsPanel.current?.querySelector<HTMLElement>('.settings-navigation')?.focus());
  return()=>{
   cancelAnimationFrame(frame);
   if(workspace.current)workspace.current.inert=false;
   if(prior?.isConnected){
    // Return keyboard focus without reopening the tab's transient tooltip.
    prior.dataset.restoringFocus='';
    prior.focus({preventScroll:true});
    delete prior.dataset.restoringFocus;
   }
  };
 },[settingsOpen]);
 useEffect(()=>{
  // This only controls editing affordances. The server checks the lease and
  // epoch on every draft, upload and submit; DOM state grants no authority.
  const apply=()=>content.current?.querySelectorAll<HTMLElement>('.history-surface .compose-area').forEach(node=>{node.inert=!editing;});
  apply();const observer=new MutationObserver(apply);if(content.current)observer.observe(content.current,{childList:true,subtree:true});return()=>observer.disconnect();
 },[editing]);
 const closeSettings=()=>attemptNavigation(()=>desktop('CloseSettings'));
 const recovery=retryNavigation&&<Recovery message="暂时无法打开此页面，请重试。" onRetry={retryNavigation}/>;
 return <I18nProvider><SurfaceBoundary><div className="web-app">
  {client.fixture&&<div className="web-editing" role="status">测试后端 · 无真实模型或外部任务执行</div>}
  {editing===false&&(nav?.view==='chat'||taskOpen&&!settingsOpen)&&<div className="web-editing" role="status">另一页面正在编辑。<button onClick={()=>void client.claim(true).then(updateEditor)}>在此继续编辑</button></div>}
  <div className="web-content" ref={content}>
   {!settingsOpen&&recovery}
   {!nav&&!retryNavigation&&<SetupLoading/>}
   {onboarding?<div className="web-settings"><main className="settings-window setup-window"><div className="setup-page"><BotSetup/></div></main></div>:nav&&<>
    <div ref={workspace} className="web-workspace">
     <ContextWindow web={{open:taskOpen,route:workspaceNav,covered:settingsOpen,editing:editing===true,editorGeneration,
      toggle:()=>navigate(taskOpen?{view:'chat'}:retainedTasks.current),
      navigate}}/>
    </div>
    <div className="web-settings-layer" hidden={!settingsOpen} onPointerDown={event=>{if(event.target===event.currentTarget&&!settingsHasModal())closeSettings();}}>
     <div className="web-settings web-settings-panel" ref={settingsPanel} role="dialog" aria-modal="true" aria-label="Caelis Bot" data-settings-panel tabIndex={-1} onKeyDown={event=>{
      if(event.key!=='Tab'||settingsHasModal())return;
      const nodes=[...settingsPanel.current!.querySelectorAll<HTMLElement>('button:not(:disabled),input:not(:disabled),textarea:not(:disabled),select:not(:disabled),a[href],[tabindex="0"]')].filter(n=>n.getClientRects().length&&!n.closest('[inert]'));
      const first=nodes[0],last=nodes.at(-1);
      if(event.shiftKey&&(document.activeElement===first||document.activeElement===settingsPanel.current)){event.preventDefault();last?.focus();}
      else if(!event.shiftKey&&document.activeElement===last){event.preventDefault();first?.focus();}
     }}>{settingsOpen&&recovery}<Settings onCloseSettings={closeSettings} onNavigate={section=>navigate({view:'settings',section})}/></div>
    </div>
   </>}
  </div>
  {preview&&<SettingsDialog surfaceClassName="settings-window" portalTarget={document.body} title={preview.name||'文件预览'}
   onClose={()=>{previewVersion.current++;setPreview(null);}}>
   {!preview.file?<p role="status">{preview.failed?'此文件暂时无法预览。':'正在加载…'}</p>:
    /\.a2ui$/i.test(preview.name??'')?<div className="markdown-body web-a2ui-preview">{preview.file.truncated?<A2uiFailure attachment/>:<ChatA2uiBlock key={preview.id} source={preview.file.text} body={preview.file.text} permitted closed receiving={false}/>}</div>:
    <DocumentReader key={preview.id} name={preview.name??''} preview={preview.file}/>}
   <button onClick={()=>void desktop('SaveArtifactAs',preview.id,preview.name??'')}>下载文件</button>
  </SettingsDialog>}
 </div></SurfaceBoundary></I18nProvider>;
}
