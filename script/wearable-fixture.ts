import {Scene,WebGLRenderer,OrthographicCamera,HemisphereLight} from 'three';
import {wardrobe,characterSource} from '../frontend/src/character/assets';
import {loadCharacter} from '../frontend/src/character/load';
import type {Appearance} from '../frontend/src/appearance';

export async function draw(a:Appearance,rigid:Appearance){
 const renderer=new WebGLRenderer({alpha:true});
 renderer.setSize(128,128);
 const camera=new OrthographicCamera(-1.4,1.4,2.4,-.4,.1,20);
 camera.position.z=5;
 const scene=new Scene();
 scene.add(new HemisphereLight(0xffffff,0xffffff,2));
 const gl=renderer.getContext(),pixels=new Uint8Array(128*128*4),counts=[];
 try{
  for(const key of [...wardrobe.keys(),'builtin:whale-girl/maid',a.key,rigid.key]){
   const model=await loadCharacter(characterSource(key,'',key===a.key?a:key===rigid.key?rigid:undefined),new AbortController().signal);
   try{
    if(key===a.key||key===rigid.key){
     if(key===rigid.key)model.root.getObjectByName('Caelis_clothing')!.visible=false;
     // Only count pixels from the imported geometry.
     for(const name of ['Caelis_body','Caelis_face','Caelis_hair'])model.root.getObjectByName(name)!.visible=false;
    }
    scene.add(model.root);
    renderer.render(scene,camera);
    gl.readPixels(0,0,128,128,gl.RGBA,gl.UNSIGNED_BYTE,pixels);
    counts.push(pixels.filter((n,i)=>i%4===3&&n>0).length);
   }finally{model.root.removeFromParent();model.dispose();}
  }
 }finally{renderer.dispose();renderer.forceContextLoss();}
 return counts;
}
