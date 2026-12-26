import {useEffect,useRef,useState} from 'react';
import {Box3,OrthographicCamera,Scene,Vector3,WebGLRenderer} from 'three';
import type {Appearance} from './appearance';
import {observeCharacterCanvas} from './character/canvas-resolution';
import {characterSource} from './character/assets';
import {loadCharacter,type LoadedCharacter} from './character/load';
import {characterProfile} from './character/profile';
import {useI18n} from './i18n';
import {isWebSurface} from './transport';
import {recoverRead} from './read-recovery';

// A still preview: no desktop events, hit-mask uploads or perpetual animation loop.
const previewDeadline=8000;
export function CharacterPreview({appearance}:{appearance:Appearance}) {
 if(!isWebSurface())return <ModelPreview appearance={appearance}/>;
 const {key,model}=appearance;
 const {poster}=characterSource(key,model);
 return poster?<PosterPreview key={poster} poster={poster}/>:
  <ModelPreview key={JSON.stringify([key,model])} appearance={appearance} web/>;
}

function PosterPreview({poster}:{poster:string}){
 const {t}=useI18n();
 const [status,setStatus]=useState<'loading'|'ready'|'failed'>('loading');
 const image=useRef<HTMLImageElement>(null);
 useEffect(()=>{
  const controller=new AbortController(),{signal}=controller;
  const timer=setTimeout(()=>{controller.abort();setStatus('failed');},previewDeadline);
  let url:string|undefined;
  void recoverRead(async()=>{
   const response=await fetch(poster,{signal});
   if(!response.ok)throw new Error('Poster unavailable');
   return response.blob();
  },signal).then(async blob=>{
   if(signal.aborted)return;
   const img=image.current!;
   url=URL.createObjectURL(blob);
   img.src=url;
   await img.decode();
   if(!signal.aborted)setStatus('ready');
  }).catch(()=>{if(!signal.aborted)setStatus('failed');}).finally(()=>clearTimeout(timer));
  return()=>{clearTimeout(timer);controller.abort();if(url)URL.revokeObjectURL(url);};
 },[poster]);
 return <figure className="character-preview">
  <img ref={image} hidden={status!=='ready'} alt={t('settings.characterPreview')}/>
  {status!=='ready'&&<figcaption role="status">{t(status==='failed'?'settings.previewFailed':'common.loading')}</figcaption>}
 </figure>;
}

function ModelPreview({appearance,web=false}:{appearance:Appearance;web?:boolean}) {
 const {t}=useI18n(),surface=useRef<HTMLDivElement>(null);
 const {key,model}=appearance;
 const [status,setStatus]=useState<'loading'|'ready'|'failed'|'previous'>('loading');
 // Keep the last complete frame visible until the new asset has drawn.
 const displayed=useRef<(()=>void)|undefined>(undefined);
 useEffect(()=>()=>{displayed.current?.();displayed.current=undefined;},[]);
 useEffect(()=>{
  let disposed=false,character:LoadedCharacter|undefined,profile:ReturnType<typeof characterProfile>|undefined;
  // A lost WebGL context cannot be reused, even by a new renderer. Each effect
  // owns its canvas as well as its renderer, including StrictMode effect replay.
  const unavailable=()=>setStatus(displayed.current?'previous':'failed');
  const canvas=document.createElement('canvas');
  let renderer:WebGLRenderer;
  try{renderer=new WebGLRenderer({canvas,alpha:true,antialias:true});}catch{canvas.remove();unavailable();return;}
  const scene=new Scene(),camera=new OrthographicCamera(-1,1,1,-1,.1,50);
  renderer.setClearColor(0,0);setStatus('loading');
  const draw=()=>{
   const root=character?.root;if(!root||disposed)return;
   const bounds=new Box3().setFromObject(root),size=bounds.getSize(new Vector3()),center=bounds.getCenter(new Vector3());
   const width=canvas.clientWidth,height=canvas.clientHeight;
   if(!width||!height)return;
   const half=Math.max(size.y/2,size.x/2/(width/height))*1.12;
   camera.left=-half*width/height;camera.right=-camera.left;camera.top=half;camera.bottom=-half;
   camera.position.set(center.x,center.y,center.z+Math.max(size.z,1)+5);camera.lookAt(center);camera.updateProjectionMatrix();
   renderer.shadowMap.needsUpdate=true;renderer.render(scene,camera);
  };
  let stopSizing:(()=>void)|undefined;
  const controller=web?new AbortController():undefined;
  const timer=web?setTimeout(()=>{release();unavailable();},previewDeadline):undefined;
  const release=()=>{
   clearTimeout(timer);controller?.abort();
   disposed=true;stopSizing?.();profile?.dispose();character?.dispose();
   renderer.dispose();renderer.forceContextLoss();canvas.remove();
  };
  // Retry safe reads while this selection is current. A late successful
  // load still needs to release its GL resources, even after unmount.
  const source=characterSource(key,model);
  void recoverRead(()=>disposed?Promise.resolve(null):loadCharacter(source,controller?.signal)).then(loaded=>{
   clearTimeout(timer);
   if(!loaded)return;
   if(disposed){loaded.dispose();return;}
   character=loaded;
   const root=loaded.root,size=new Box3().setFromObject(root).getSize(new Vector3());
   if(!Number.isFinite(size.length())||size.y<.001||size.x<.001)throw new Error('Invalid character bounds');
   scene.add(root);
   profile=characterProfile(renderer,scene,root,loaded.referenceLighting);
   surface.current!.append(canvas);
   stopSizing=observeCharacterCanvas(renderer,draw);
   displayed.current?.();displayed.current=release;
   setStatus('ready');
  }).catch(()=>{
   if(disposed)return;
   release();unavailable();
  });
  return()=>{if(!disposed&&displayed.current!==release)release();};
 },[key,model,web]);
 const caption=status==='previous'?'settings.previewPrevious':status==='failed'?'settings.previewFailed':'common.loading';
 return <figure className="character-preview">
  <div ref={surface} className="character-preview-surface" role="img" aria-label={t('settings.characterPreview')} hidden={status==='failed'}/>
  {status!=='ready'&&<figcaption role="status">{t(caption)}</figcaption>}
 </figure>;
}
