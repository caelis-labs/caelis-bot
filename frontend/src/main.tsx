import { loadDisplayPreferences } from './theme/display';
import './application.css';
import React, { lazy, Suspense, useEffect, useRef, useState } from 'react';
import { createRoot } from 'react-dom/client';
import { I18nProvider, useI18n } from './i18n';
import { desktop } from './desktop';
import { SurfaceBoundary } from './SurfaceBoundary';
import { WindowsTaskDock } from './WindowsTaskDock';
import { WindowsCapture } from './WindowsCapture';
import { observeStatusMotion } from './status-motion';

void loadDisplayPreferences();

// Each native surface loads only its own UI. In particular, an explicit screen
// capture must not parse chat, markdown, settings and provider configuration.
const History=lazy(()=>import('./Panel').then(m=>({default:m.History})));
const ContextWindow=lazy(()=>import('./ContextWindow').then(m=>({default:m.ContextWindow})));
const ArtifactPreviewWindow=lazy(()=>import('./ArtifactPreviewWindow').then(m=>({default:m.ArtifactPreviewWindow})));
const WorkerTaskWindow=lazy(()=>import('./WorkerTaskWindow').then(m=>({default:m.WorkerTaskWindow})));
const Bubble=lazy(()=>import('./Bubble').then(m=>({default:m.Bubble})));

function Pet() {
  const { t } = useI18n();
  const canvas = useRef<HTMLCanvasElement>(null);
  const [failed, setFailed] = useState(false);
	const [assetAttempt, setAssetAttempt] = useState(0);
	useEffect(()=>{
		if(!failed)return;
		const timer=window.setTimeout(()=>{setFailed(false);setAssetAttempt(n=>n+1);},Math.min(30000,3000*2**Math.min(assetAttempt,4)));
		return()=>window.clearTimeout(timer);
	},[failed,assetAttempt]);
  const [dreaming,setDreaming]=useState(false);
  useEffect(()=>{
    let events=0,stopped=false;
    const change=(e:Event)=>{events++;setDreaming((e as CustomEvent<string>).detail==='dreaming');};
    window.addEventListener('pet-activity',change);
    void desktop<string>('CharacterActivity').then(value=>{if(!stopped&&!events)setDreaming(value==='dreaming');}).catch(()=>{});
    return()=>{stopped=true;window.removeEventListener('pet-activity',change);};
  },[]);
  useEffect(() => {
    let dispose: (() => void) | undefined, stopped=false;
    void import('./character/pet').then(({mountPet})=>{if(!stopped)dispose=mountPet(canvas.current!,()=>setFailed(true));}).catch(()=>{if(!stopped)setFailed(true);});
    return () => { stopped=true;dispose?.(); };
  }, [assetAttempt]);
  return <main className="pet-stage">
    <canvas ref={canvas} width="180" height="240" aria-hidden="true" />
    {dreaming&&<span className="pet-dream" role="status" aria-label={t('chat.dreaming')} title={t('chat.dreamHint')}>zzz</span>}
    <button className="pet-open" tabIndex={-1} onClick={() => void desktop('Activate')} aria-label={failed ? t('native.petLoadFailed') : t('native.petActionHint')} />
  </main>;
}
function Prop() {
 const canvas=useRef<HTMLCanvasElement>(null);
 useEffect(()=>{
  let stopped=false,dispose:(()=>void)|undefined;
  void import('./character/plane').then(({mountPlane})=>{if(!stopped)dispose=mountPlane(canvas.current!);}).catch(()=>void desktop('PlaneReady',false));
  return()=>{stopped=true;dispose?.();};
 },[]);
 return <canvas ref={canvas} style={{display:'block',width:'100vw',height:'100vh'}} aria-hidden="true"/>;
}
const surface = new URLSearchParams(location.search).get('surface');
document.body.dataset.surface = surface ?? 'pet';
const stopStatusMotion=observeStatusMotion(document.body);
if(import.meta.hot)import.meta.hot.dispose(stopStatusMotion);
// Presentation only: native capabilities and authorization stay with the host.
const platform=navigator.platform.toLowerCase();
document.documentElement.dataset.platform = platform.startsWith('win') ? 'windows' : platform.startsWith('mac') ? 'macos' : 'other';
if(document.documentElement.dataset.platform==='macos')document.documentElement.dataset.nativeWebkit='';
const root=createRoot(document.getElementById('root')!);
const render=(content:React.ReactNode)=>root.render(<I18nProvider><SurfaceBoundary>
 <React.StrictMode>{content}</React.StrictMode>
</SurfaceBoundary></I18nProvider>);
if(surface==='settings'){
 // The hidden native Settings WebView has only one entry. Resolve it before
 // mounting so opening General does not wait on a root Suspense transition.
 const FailedSettings=()=>{throw new Error('Settings could not load');};
 void import('./Settings').then(({Settings})=>{
  render(<div className="context-window" data-view="settings"><Settings/></div>);
 },()=>render(<FailedSettings/>));
}else{
 const content=surface==='capture'?<WindowsCapture/>:surface==='windows-tasks'?<WindowsTaskDock/>:
  surface==='context'?<ContextWindow/>:surface==='artifact-preview'?<ArtifactPreviewWindow/>:
  surface==='worker-task'?<WorkerTaskWindow/>:surface==='history'?<History/>:surface==='bubble'?<Bubble/>:<Pet/>;
 if(surface==='prop')root.render(<I18nProvider><SurfaceBoundary><Prop/></SurfaceBoundary></I18nProvider>);
 else render(<Suspense fallback={null}>{content}</Suspense>);
}
