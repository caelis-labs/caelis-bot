// Offline camera sheets. Use the shipped lighting, skinning and face corrections.
import {Box3, OrthographicCamera, Scene, WebGLRenderer} from 'three';
import {GLTFLoader} from 'three/addons/loaders/GLTFLoader.js';
import {characterProfile} from '../../../frontend/src/character/profile';
import {pruneEmptyViewTargets, ViewCorrectives} from '../../../frontend/src/character/view-correctives';
import {rearHairSwitch} from '../star-witch/plates';

const paper='#fffaf5', ink='#5a3440', berry='#a94d61', rule='#ebd6cf', dark='#27232e';
function board(w,h){
 const canvas=document.createElement('canvas');
 canvas.width=w;canvas.height=h;
 const c=canvas.getContext('2d',{willReadFrequently:true});
 c.fillStyle=paper;c.fillRect(0,0,w,h);c.imageSmoothingQuality='high';
 return c;
}
function text(c,x,y,s,size=22,color=ink,align='center',weight=500){
 c.font=weight+' '+size+'px "PingFang SC", -apple-system, sans-serif';
 c.fillStyle=color;c.textAlign=align;c.fillText(s,x,y);
}
function header(c,name,extra){
 const w=c.canvas.width;
 text(c,42,67,'樱粉茶会',37,ink,'left',600);
 c.font='italic 31px Georgia, serif';c.fillStyle=berry;c.fillText('Sakura Tea',221,66);
 text(c,w-40,45,name,22,ink,'right',600);
 text(c,w-40,74,extra,15,berry,'right');
 c.fillStyle=rule;c.fillRect(40,100,w-80,1);
}
const save=(name,c)=>window.save(name+'.png',c.canvas.toDataURL());

export async function render(bytes){
 const {scene:root}=await new GLTFLoader().parseAsync(bytes,'');
 pruneEmptyViewTargets(root);
 const views=new ViewCorrectives(root),hideHair=rearHairSwitch(root);
 const scene=new Scene(),renderer=new WebGLRenderer({alpha:true,antialias:true,preserveDrawingBuffer:true});
 scene.add(root);
 const profile=characterProfile(renderer,scene,root,true);
 function shot(w,h,yaw=0,cx=0,cy=1.036,extent=2.25,ss=2){
  const x=extent*w/h/2,y=extent/2;
  const camera=new OrthographicCamera(cx-x,cx+x,cy+y,cy-y,.1,20);
  camera.position.z=5;camera.updateMatrixWorld();
  root.rotation.y=-yaw*Math.PI/180;
  views.apply(camera);
  renderer.setSize(w*ss,h*ss);
  renderer.shadowMap.needsUpdate=true;
  renderer.render(scene,camera);
  return renderer.domElement;
 }
 const hero=board(1200,1500);
 header(hero,'Caelis','01    /    SAKURA TEA');
 hero.drawImage(shot(1160,1350,14),20,97,1160,1350);
 text(hero,600,1461,'樱花发结    ·    豆沙缎带    ·    草莓与樱桃',21,berry);
 await save('poster',hero);
 for(const [name,title,subtitle,shots] of [
  ['turnaround','四面视图','02    /    ORTHOGRAPHIC',[[0,'正面'],[180,'背面'],[90,'角色左侧'],[-90,'角色右侧']]],
  ['quarters','斜角与背部结构','03    /    CONSTRUCTION',[[38,'左前'],[-38,'右前'],[139,'左后'],[180,'背部细节 · 隐去后发',true]]],
 ]){
  const w=608,h=808,c=board(w*shots.length,h+191);
  header(c,title,subtitle);
  for(const [i,[yaw,label,hide]] of shots.entries()){
   hideHair(hide);
   c.drawImage(shot(w,h,yaw),i*w,112,w,h);
   text(c,(i+.5)*w,h+153,label,23);
  }
  await save(name,c);
 }
 hideHair(false);
 const crops=[
  [36,.142,1.656,.424,'樱花发结与珠绣飘带'],
  [0,0,.925,.247,'奶白蕾丝领与包金胸针'],
  [18,.305,.816,.361,'双段泡袖与回折花边'],
  [0,0,.615,.599,'豆沙腰结与双层果花裙摆'],
  [180,0,.879,.348,'背扣与后领 · 隐去后发',true],
  [-31,0,.157,.364,'花边短袜与粉色玛丽珍鞋'],
 ];
 const w=728,h=464,details=board(w*2+120,130+3*(h+86));
 header(details,'面料与配饰','04    /    DETAILS');
 for(const [i,[yaw,x,y,extent,title,hide]] of crops.entries()){
  hideHair(hide);
  const left=40+(i%2)*(w+40),top=136+Math.floor(i/2)*(h+86);
  details.fillStyle='#f2e6e4';details.fillRect(left,top,w,h);
  details.drawImage(shot(w,h,yaw,x,y,extent),left,top,w,h);
  text(details,left+w/2,top+h+42,title,22);
 }
 await save('details',details);
 hideHair(false);
 // Render at native resolution. Assert the opaque extent, independent of
 // the surrounding canvas. No rescaling or replacement art on this sheet.
 root.rotation.y=0;root.updateMatrixWorld(true);
 const box=new Box3().setFromObject(root,true);
 const height=box.max.y-box.min.y,mid=(box.min.y+box.max.y)/2;
 const sizes=[128,160,240],cw=450,mock=board(cw*3,815);
 header(mock,'桌面像素对照','05    /    LIGHT & DARK     ·     1×');
 mock.fillStyle=dark;mock.fillRect(0,456,cw*3,359);
 for(const [i,size] of sizes.entries()){
  const n=size+12;
  for(const [j,yaw] of [0,90].entries()){
   const canvas=shot(n,n,yaw,0,mid,height*n/size,1);
   const proof=board(n,n);
   proof.clearRect(0,0,n,n);proof.drawImage(canvas,0,0);
   const rgba=proof.getImageData(0,0,n,n).data;
   let min=n,max=-1;
   for(let p=0;p<n*n;p++)if(rgba[4*p+3]>0){
    min=Math.min(min,Math.floor(p/n));max=Math.max(max,Math.floor(p/n));
   }
   if(max-min+1!==size||min!==6)throw Error('Unexpected rendered height '+[size,yaw,min,max]);
   const x=Math.round((i+.5)*cw+(j-.5)*(.76*size+17)-n/2);
   for(const base of [382,739])mock.drawImage(proof.canvas,x,base-size-6);
  }
  text(mock,(i+.5)*cw,424,size+' px',18,berry);
  text(mock,(i+.5)*cw,780,size+' px',18,'#ffe4df');
 }
 await save('desktop',mock);
 profile.dispose();renderer.dispose();
}
