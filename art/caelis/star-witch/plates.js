// Generate review boards from the exact release candidate, without editing
// its hierarchy. Hide connected long locks only on the construction view.
import {Scene,OrthographicCamera,WebGLRenderer} from 'three';
import {GLTFLoader} from 'three/addons/loaders/GLTFLoader.js';
import {characterProfile} from '../../../frontend/src/character/profile';
import {pruneEmptyViewTargets,ViewCorrectives} from '../../../frontend/src/character/view-correctives';

export function rearHairSwitch(root){
 const hair=root.getObjectByName('Caelis_hair').geometry;
 const position=hair.attributes.position,index=hair.index;
 const group=Array.from({length:position.count},(_,i)=>i);
 const find=i=>group[i]===i?i:(group[i]=find(group[i]));
 for(let i=0;i<index.count;i+=3){
  const a=find(index.getX(i));
  group[find(index.getX(i+1))]=a;
  group[find(index.getX(i+2))]=a;
 }
 const long=new Set();
 for(let i=0;i<position.count;i++)if(position.getY(i)<1.115)long.add(find(i));
 const retained=Array.from(index.array).filter(i=>!long.has(find(i)));
 if(!long.size||!retained.length)throw Error('Unexpected hair topology');
 hair.setIndex(retained);
 const short=hair.index;
 hair.setIndex(index);
 return hide=>hair.setIndex(hide?short:index);
}

const board=(width,height)=>{
 const canvas=document.createElement('canvas');
 canvas.width=width;canvas.height=height;
 const ctx=canvas.getContext('2d');
 ctx.fillStyle='#faf8f5';ctx.fillRect(0,0,width,height);
 ctx.imageSmoothingQuality='high';
 return ctx;
};
function caption(ctx,x,y,str){
 ctx.fillStyle='#554661';ctx.font='500 18px -apple-system, sans-serif';
 ctx.textAlign='center';ctx.fillText(str,x,y);
}

export async function render(bytes,preview,{outfit}={}){
 const {scene:root}=await new GLTFLoader().parseAsync(bytes,'');
 pruneEmptyViewTargets(root);
 const views=new ViewCorrectives(root),hideHair=rearHairSwitch(root);
 const scene=new Scene(),renderer=new WebGLRenderer({alpha:true,antialias:true,preserveDrawingBuffer:true});
 scene.add(root);
 const profile=characterProfile(renderer,scene,root,true);
 function shot(w,h,angle=0,cx=0,cy=1.07,height=2.29){
  const x=height*w/h/2,y=height/2;
  const camera=new OrthographicCamera(cx-x,cx+x,cy+y,cy-y,.1,20);
  camera.position.z=5;camera.updateMatrixWorld();
  root.rotation.y=-angle*Math.PI/180;
  views.apply(camera);
  renderer.setSize(w*2,h*2);
  renderer.shadowMap.needsUpdate=true;
  renderer.render(scene,camera);
  return renderer.domElement;
 }
 const front=shot(514,680);
 const desktopFront=await createImageBitmap(front);
 const desktopSide=await createImageBitmap(shot(514,680,90));
 const scale=board(1280,744);
 scale.fillStyle='#242134';scale.fillRect(0,412,1280,332);
 scale.fillStyle='#403557';scale.font='600 27px Georgia';scale.fillText('Caelis    /    '+(outfit?.title??'Star Witch'),55,51);
 scale.fillStyle='#766992';scale.font='500 15px -apple-system';scale.textAlign='right';
 scale.fillText('GLB     /     DESKTOP SCALE',1220,51);
 for(const [i,height] of [128,160,240].entries()){
  const x=236+i*404,zoom=height/(outfit?.stature??2.175);
  for(const [row,y] of [338,670].entries()){
   for(const [index,view] of [desktopFront,desktopSide].entries()){
    const w=2.29*514/680*zoom,h=2.29*zoom;
    scale.drawImage(view,x+(index-.5)*(.765*2*zoom+22)-w/2,y-2.215*zoom,w,h);
   }
   scale.font='500 14px -apple-system';scale.textAlign='center';
   scale.fillStyle=row?'#eddef9':'#483e5b';
   scale.fillText(height+' px',x,y+41);
   if(i<2){scale.fillStyle='#ae99be49';scale.fillRect(x+202,y-231,1,280);}
  }
 }
 await window.save('desktop.png',scale.canvas.toDataURL());
 desktopFront.close();desktopSide.close();
 for(const [file,shots] of [
  ['turnaround',[[0,'正面'],[180,'背面'],[90,'角色左侧'],[-90,'角色右侧']]],
  ['quarters',[[40,'前 3/4'],[-140,'后 3/4'],[180,'背部结构  ·  隐藏后发',true]]],
 ]){
  const w=514,h=680,ctx=board(w*shots.length,h+58);
  for(const [i,[yaw,title,hide]] of shots.entries()){
   hideHair(hide);
   ctx.drawImage(shot(w,h,yaw),w*i,0,w,h);
   caption(ctx,w*(i+.5),h+26,title);
  }
  await window.save(file+'.png',ctx.canvas.toDataURL());
 }
 hideHair(false);
 const w=576,h=390,ctx=board(w*2+72,(h+74)*3+18);
 const crops=outfit?.details??[
  [12,.285,1.971,.495,'折尖帽  ·  月牙结与悬星'],
  [0,0,.9,.286,'金星领结  ·  领缘与门襟'],
  [15,.336,.815,.352,'星纹灯笼袖  ·  折边袖口'],
  [0,0,.545,.57,'星图印花  ·  双层裙摆'],
  [180,0,.874,.349,'后领  ·  腰带扣合',true],
  [-26,0,.153,.363,'荷叶袜边  ·  镶星短靴'],
 ];
 for(const [i,[yaw,x,y,extent,title,hide]] of crops.entries()){
  hideHair(hide);
  const left=24+(i%2)*(w+24),top=24+Math.floor(i/2)*(h+74);
  ctx.fillStyle='#ebe6ef';ctx.fillRect(left,top,w,h);
  ctx.drawImage(shot(w,h,yaw,x,y,extent),left,top,w,h);
  caption(ctx,left+w/2,top+h+37,title);
 }
 await window.save('details.png',ctx.canvas.toDataURL());
 profile.dispose();renderer.dispose();
}
