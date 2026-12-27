// Inspect the finished WebPs and the peak poses saved by the shared motion probe.
import {readFileSync,writeFileSync} from 'node:fs';
import {join} from 'node:path';

const {chromium}=await import(process.env.PLAYWRIGHT_MODULE||'playwright');
const folder=process.argv[2];
if(!folder)throw Error('Pass the folder containing standard/ and transitions/');
const manifest=JSON.parse(readFileSync('resources/character-pack.json'));
const portrait=manifest.characters.find(c=>c.id==='caelis').variants.find(v=>v.id==='sakura-tea').portrait;
const inputs={portraits:portrait.clips};
for(const suite of ['standard','transitions']){
 const dir=join(folder,suite),poses=JSON.parse(readFileSync(join(dir,'bounds.json')));
 inputs[suite]=Object.fromEntries(Object.keys(poses).map(key=>[key,join(dir,key+'.png')]));
}
const browser=await chromium.launch({headless:true,channel:process.env.CHROME_CHANNEL});
try{
 const page=await browser.newPage();
 for(const [group,images] of Object.entries(inputs)){
  const entries=Object.entries(images).map(([name,path])=>[name,readFileSync(path).toString('base64')]);
  const url=await page.evaluate(async({entries,group})=>{
   const portrait=group==='portraits',dark='#27232e',rose='#a94d61',ink='#5a3440',paper='#fffaf5';
   const cols=group==='transitions'?6:8,width=portrait?174:190;
   const board=document.createElement('canvas');
   board.width=width*cols+40;
   board.height=portrait?674:108+Math.ceil(entries.length/cols)*268;
   const ctx=board.getContext('2d');
   ctx.imageSmoothingQuality='high';
   const label=(s,x,y,color,size=16,align='center')=>{
    ctx.font='500 '+size+'px "PingFang SC", -apple-system, sans-serif';
    ctx.fillStyle=color;ctx.textAlign=align;ctx.fillText(s,x,y);
   };
   ctx.fillStyle=paper;ctx.fillRect(0,0,board.width,board.height);
   label('樱粉茶会',38,55,ink,30,'left');
   const title={portraits:'圆形头像   /   128、40、26 px',standard:'动作抽帧   /   32 组',transitions:'动作过渡   /   12 组'}[group];
   label(title,board.width-38,51,rose,20,'right');
   ctx.fillStyle='#ebd6cf';ctx.fillRect(38,78,board.width-76,1);
   if(portrait){ctx.fillStyle=dark;ctx.fillRect(0,382,board.width,board.height-382);}
   const tile=document.createElement('canvas');
   tile.width=tile.height=128;
   const pixels=tile.getContext('2d',{willReadFrequently:true});
   for(const [i,[key,data]] of entries.entries()){
    const img=new Image();
    img.src='data:image/'+(portrait?'webp':'png')+';base64,'+data;
    await img.decode();
    const x=20+(i%cols+.5)*width;
    if(!portrait){
     const y=85+Math.floor(i/cols)*268;
     ctx.drawImage(img,x-90,y,180,240);
     label(key,x,y+244,ink);
     continue;
    }
    if(img.width!==1536||img.height!==1280)throw Error('Incorrect atlas '+key);
    for(let n=0;n<120;n++){
     pixels.clearRect(0,0,128,128);
     pixels.drawImage(img,n%12*128,Math.floor(n/12)*128,128,128,0,0,128,128);
     const alpha=pixels.getImageData(0,0,128,128).data;
     if(alpha[4*(64*128+64)+3]===0)throw Error('Empty portrait '+key+' '+n);
     if(n!==30&&n!==60)continue;
     const y=n===30?182:467;
     for(const [offset,down,size] of [[0,0,128],[-22,102,40],[26,102,26]]){
      ctx.save();ctx.beginPath();
      ctx.arc(x+offset,y+down,size/2,0,Math.PI*2);ctx.clip();
      ctx.fillStyle=n===30?'#efe9ea':'#403b48';ctx.fill();
      ctx.drawImage(tile,x+offset-size/2,y+down-size/2,size,size);
      ctx.restore();
     }
     label(key,x,y+161,n===30?ink:'#ffe4df');
    }
   }
   return board.toDataURL();
  },{entries,group});
  writeFileSync(join(folder,group+'.png'),Buffer.from(url.split(',')[1],'base64'));
  console.log(group,entries.length);
 }
}finally{await browser.close();}
