import {useCallback,useEffect,useRef,useState} from 'react';
import {Box3,OrthographicCamera,Scene,Vector3,WebGLRenderer} from 'three';
import type {Appearance} from './appearance';
import {observeCharacterCanvas} from './character/canvas-resolution';
import {characterSource} from './character/assets';
import {loadCharacter,type LoadedCharacter} from './character/load';
import {characterProfile} from './character/profile';
import {useI18n} from './i18n';
import {modelQueue} from './character/model-queue';
import {PoseLayer} from './character/behavior';
import {fitSageSleeves} from './character/costume';
import {ViewCorrectives} from './character/view-correctives';
import {recoverRead} from './read-recovery';

// Event-driven turntable. A completed frame stays on screen during replacement.
const previews=modelQueue<LoadedCharacter|null>();
export function CharacterPreview({appearance,onReady}:{appearance:Appearance;onReady?:(key:string)=>void}) {
 const pointerX=useRef(0),angle=useRef(0),redraw=useRef(()=>{});
 const rotate=(delta:number)=>{angle.current+=delta;redraw.current();
  surface.current?.setAttribute('aria-valuenow',String((Math.round(angle.current*180/Math.PI)%360+360)%360));};
 const {t}=useI18n(),surface=useRef<HTMLDivElement>(null);
 const {key,model}=appearance;
 const [noGL,setNoGL]=useState(false);
 const markReady=useCallback(()=>onReady?.(key),[onReady,key]);
 const [status,setStatus]=useState<'loading'|'ready'|'failed'|'previous'>('loading');
 // Keep the last complete frame visible until the new asset has drawn.
 const displayed=useRef<(()=>void)|undefined>(undefined);
 useEffect(()=>()=>{displayed.current?.();displayed.current=undefined;},[]);
 useEffect(()=>{
  onReady?.('');
  if(noGL)return;
  let disposed=false,character:LoadedCharacter|undefined,profile:ReturnType<typeof characterProfile>|undefined;
  // A lost WebGL context cannot be reused, even by a new renderer. Each effect
  // owns its canvas as well as its renderer, including StrictMode effect replay.
  const unavailable=()=>setStatus(displayed.current?'previous':'failed');
  const canvas=document.createElement('canvas');
  let renderer:WebGLRenderer|undefined;
  const scene=new Scene(),camera=new OrthographicCamera(-1,1,1,-1,.1,50);
  setStatus('loading');
  let views:ViewCorrectives|undefined;
  const center=new Vector3(),size=new Vector3();
  const draw=()=>{
   const root=character?.root;if(!root||disposed||!renderer)return;

   const width=canvas.clientWidth,height=canvas.clientHeight;
   if(!width||!height)return;
   const half=Math.max(size.y/2,Math.max(size.x,size.z)/2/(width/height))*1.06;
   camera.left=-half*width/height;camera.right=-camera.left;camera.top=half;camera.bottom=-half;
   const radius=5+size.length();
   camera.position.set(center.x+radius*Math.sin(angle.current),center.y,center.z+radius*Math.cos(angle.current));
   camera.lookAt(center);camera.updateProjectionMatrix();views?.apply(camera);
   renderer.shadowMap.needsUpdate=true;renderer.render(scene,camera);
  };
  let stopSizing:(()=>void)|undefined;
  const timer=setTimeout(()=>{previews.cancel();release();unavailable();},12000);
  const release=()=>{
   clearTimeout(timer);
   disposed=true;stopSizing?.();profile?.dispose();character?.dispose();
   renderer?.dispose();renderer?.forceContextLoss();canvas.remove();
  };
  // Retry safe reads while this selection is current. A late successful
  // load still needs to release its GL resources, even after unmount.
  const source=characterSource(key,model,appearance);
  void previews.run(async signal=>{
   try{renderer=new WebGLRenderer({canvas,alpha:true,antialias:true});}
   catch{setNoGL(true);return null;}
   renderer.setClearColor(0,0);
   // Keep ownership through the abort check after the asynchronous parse.
   let parsed:LoadedCharacter|undefined;
   try{
    return await recoverRead(async()=>parsed=await loadCharacter(source,signal),signal);
   }catch(error){parsed?.dispose();throw error;}
  },!!displayed.current).then(loaded=>{
   clearTimeout(timer);
   if(!loaded)return;
   if(disposed){loaded.dispose();return;}
   character=loaded;
   if(!renderer)throw Error('Missing renderer');
   const root=loaded.root;
   if(loaded.presentation.rig){
    // Match the pet's first composed frame without starting a preview clock.
    fitSageSleeves(root);
    new PoseLayer(root).settle();
    views=new ViewCorrectives(root);
   }
   const bounds=new Box3().setFromObject(root,true);
   bounds.getCenter(center);bounds.getSize(size);
   if(!Number.isFinite(size.length())||size.y<.001||size.x<.001)throw new Error('Invalid character bounds');
   scene.add(root);
   profile=characterProfile(renderer,scene,root,loaded.referenceLighting);
   surface.current!.append(canvas);
   stopSizing=observeCharacterCanvas(renderer,draw);
   displayed.current?.();displayed.current=release;
   redraw.current=draw;setStatus('ready');onReady?.(key);
  }).catch(()=>{
   if(disposed)return;
   release();unavailable();
  });
  return()=>{previews.cancel();if(!disposed&&displayed.current!==release)release();};
 },[key,model,appearance.clothing?.model,appearance.headwear?.model,onReady,noGL]);
 if(noGL){
  const poster=characterSource(key,model,appearance).poster;
  return poster?<PosterPreview key={poster} poster={poster} onLoad={markReady}/>:
   <figure className="character-preview"><figcaption role="status">{t('settings.previewFailed')}</figcaption></figure>;
 }
 const caption=status==='previous'?'settings.previewPrevious':status==='failed'?'settings.previewFailed':'common.loading';
 return <figure className="character-preview">
  <div ref={surface} className="character-preview-surface" role="slider" tabIndex={0} aria-label={t('settings.rotatePreview')}
   aria-valuemin={0} aria-valuemax={359} aria-valuenow={0} hidden={status==='failed'}
   onPointerDown={e=>{if(e.button===0){pointerX.current=e.clientX;e.currentTarget.setPointerCapture(e.pointerId);}}}
   onPointerMove={e=>{if(e.currentTarget.hasPointerCapture(e.pointerId)){rotate((pointerX.current-e.clientX)*.014);pointerX.current=e.clientX;}}}
   onKeyDown={e=>{
    if(e.key==='ArrowLeft'||e.key==='ArrowRight'||e.key==='Home'){
     e.preventDefault();rotate(e.key==='Home'?-angle.current:e.key==='ArrowLeft'?-Math.PI/12:Math.PI/12);
    }
   }}/>
  {status!=='ready'&&<figcaption role="status">{t(caption)}</figcaption>}
 </figure>;
}

function PosterPreview({poster,onLoad}:{poster:string;onLoad:()=>void}){
 const {t}=useI18n();
 const [status,setStatus]=useState<'loading'|'ready'|'failed'>('loading');
 const image=useRef<HTMLImageElement>(null);
 useEffect(()=>{
  const controller=new AbortController(),{signal}=controller;
  const timer=setTimeout(()=>{controller.abort();setStatus('failed');},8000);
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
   if(!signal.aborted){setStatus('ready');onLoad();}
  }).catch(()=>{if(!signal.aborted)setStatus('failed');}).finally(()=>clearTimeout(timer));
  return()=>{clearTimeout(timer);controller.abort();if(url)URL.revokeObjectURL(url);};
 },[poster,onLoad]);
 return <figure className="character-preview">
  <img ref={image} hidden={status!=='ready'} alt={t('settings.characterPreview')}/>
  {status!=='ready'&&<figcaption role="status">{t(status==='failed'?'settings.previewFailed':'common.loading')}</figcaption>}
 </figure>;
}
