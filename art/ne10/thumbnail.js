import {AnimationMixer, Box3, OrthographicCamera, Scene, Vector3, WebGLRenderer} from 'three';
import {GLTFLoader} from 'three/addons/loaders/GLTFLoader.js';
import {characterProfile} from '../../frontend/src/character/profile';

export async function frames(bytes) {
  const {scene:actor, animations} = await new GLTFLoader().parseAsync(bytes,'');
  const renderer = new WebGLRenderer({alpha:true,antialias:true});
  renderer.setSize(512,512);
  const scene = new Scene();
  scene.add(actor);
  characterProfile(renderer,scene,actor,true);
  const mixer = new AnimationMixer(actor);
  mixer.clipAction(animations.find(a=>a.name==='idle')).play();
  mixer.update(0);
  const out = document.createElement('canvas');
  out.width = out.height = 128;
  const ctx = out.getContext('2d');
  ctx.imageSmoothingQuality = 'high';

  function tile(x,y,span) {
    const s = span/2;
    const camera = new OrthographicCamera(-s,s,s,-s,.1,10);
    camera.position.set(x,y,4);
    renderer.render(scene,camera);
    ctx.clearRect(0,0,128,128);
    ctx.drawImage(renderer.domElement,0,0,128,128);
    return out.toDataURL().split(',')[1];
  }
  const tiles = {poster:tile(0,1.56,.52),set:tile(0,.91,1.94)};
  for (const slot of ['clothing','headwear']) {
    const parts = [actor.getObjectByName('Ne10_'+slot)];
    if (slot==='clothing' && actor.getObjectByName('Ne10_accessories'))
      parts.push(actor.getObjectByName('Ne10_accessories'));
    const bounds = new Box3();
    for (const part of parts) bounds.expandByObject(part,true);
    for (const child of actor.children)
      if (child.type!=='Bone') child.visible=parts.includes(child);
    const center = bounds.getCenter(new Vector3()), size=bounds.getSize(new Vector3());
    tiles[slot] = tile(center.x,center.y,Math.max(size.x,size.y)*1.16);
  }
  renderer.dispose();
  return tiles;
}
