// Contact sheets use actual decoded frames, including the shipped atlas tiles.
// Pass a proof root containing portraits, standard and transitions, then a destination.
import {mkdirSync,readFileSync,writeFileSync} from 'node:fs';
import {join} from 'node:path';
import {build} from 'vite';
import proof from './proof.mjs';

const [input,output]=process.argv.slice(2);
if(!output)throw Error('Pass the proof root and output folder');
const {chromium}=await import(process.env.PLAYWRIGHT_MODULE||'playwright');
const browser=await chromium.launch({headless:true,channel:process.env.CHROME_CHANNEL});
const clips=['poster','companion','think','scan','focus','waiting','listen','delight','dreaming'];
mkdirSync(output,{recursive:true});
try{
 const page=await browser.newPage();
 for(const suite of ['portraits','standard','transitions']){
  const portrait=suite==='portraits';
  const names=portrait?clips:Object.keys(JSON.parse(readFileSync(join(input,suite,'bounds.json'),'utf8')));
  const images=names.map(name=>{
   const ext=portrait&&name!=='poster'?'webp':'png';
   return 'data:image/'+ext+';base64,'+readFileSync(join(input,suite,name+'.'+ext)).toString('base64');
  });
  const png=await page.evaluate(async({suite,names,images,portrait})=>{
   const cols=portrait?9:suite==='standard'?8:4,rows=portrait?2:names.length/cols;
   if(!Number.isInteger(rows))throw Error('Incomplete action sheet');
   const cell=portrait?152:cols===4?305:201;
   const canvas=document.createElement('canvas'),ctx=canvas.getContext('2d');
   canvas.width=cell*cols+48;canvas.height=80+rows*260;
   ctx.imageSmoothingQuality='high';
   const ink='#4c2c3d',paper='#fcf8f3';
   ctx.fillStyle=paper;ctx.fillRect(0,0,canvas.width,canvas.height);
   ctx.fillStyle=ink;ctx.font='bold 28px Georgia,serif';
   ctx.fillText('Caelis   /   Berry Winter',44,51);
   ctx.font='500 15px system-ui';ctx.textAlign='right';
   const title=portrait?'CIRCULAR CROP    /    128 · 40 · 32 px':names.length+'    /    '+(cols===4?'INTERRUPTIONS':'ACTIONS');
   ctx.fillText(title,canvas.width-44,49);
   ctx.textAlign='center';
   for(let row=0;row<rows;row++){
    const top=80+row*260,dark=row%2;
    ctx.fillStyle=dark?'#281e2d':row?'#f9f1ec':paper;
    ctx.fillRect(0,top,canvas.width,260);
    ctx.fillStyle=dark?'#fce3d1':ink;
    for(let col=0;col<cols;col++){
     const i=portrait?col:col+row*cols,x=24+cell*(col+.5);
     const image=new Image();image.src=images[i];await image.decode();
     if(portrait){
      const frame=[0,27,60,30,60,60,51,60,60][i];
      if(image.width!==(i?1536:128)||image.height!==(i?1280:128))throw Error('Atlas size');
      for(const [cx,cy,s] of [[x,top+82,128],[x-25,top+181,40],[x+25,top+181,32]]){
       ctx.save();ctx.beginPath();ctx.arc(cx,cy,s/2,0,Math.PI*2);ctx.clip();
       ctx.fillStyle=dark?'#493446':'#f3dfd7';ctx.fillRect(cx-s/2,cy-s/2,s,s);
       ctx.drawImage(image,frame%12*128,Math.floor(frame/12)*128,128,128,cx-s/2,cy-s/2,s,s);
       ctx.restore();
      }
     }else ctx.drawImage(image,x-90,top,180,240);
     ctx.font='500 14px system-ui';
     ctx.fillText(names[i].replaceAll('_',' ').replaceAll('-',' / ').toUpperCase(),x,top+232);
    }
   }
   return canvas.toDataURL();
  },{suite,names,images,portrait});
  writeFileSync(join(output,(suite==='standard'?'motion':suite)+'.png'),Buffer.from(png.split(',')[1],'base64'));
 }
 const shots=[];
 for(const [suite,takes] of [
  ['standard',[['wave',31,'L'],['ask',44,'L'],['celebrate',25,'L'],['plane_play',60,'R']]],
  ['transitions',[['wake-work',136,'R'],['work-turn',86,'R']]],
 ]){
  const frames=JSON.parse(readFileSync(join(input,suite,'frames.json'),'utf8'));
  for(const [name,frame,side] of takes){
   const matrices=frames[name].find(([i])=>i===frame)?.[1];
   if(!matrices)throw Error('Missing '+name+' '+frame+' in full motion run');
   shots.push({name,frame,side,transition:suite==='transitions',matrices});
  }
 }
 const bundle=await build({configFile:false,publicDir:false,logLevel:'error',build:{
  write:false,lib:{entry:'art/caelis/berry-winter/hands.js',name:'Review',formats:['iife']},
 }});
 await page.addScriptTag({content:bundle[0].output.find(file=>file.isEntry).code});
 const model=name=>readFileSync('frontend/public/models/'+name+'.glb').toString('base64');
 const png=await page.evaluate(data=>Review.hands(data),{shots,model:model(proof.model),plane:model('xiaoai-paper-plane')});
 writeFileSync(join(output,'hands.png'),Buffer.from(png.split(',')[1],'base64'));
}finally{await browser.close();}
