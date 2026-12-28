import {openPortrait} from './character/portrait-renderer';
let renderer:Awaited<ReturnType<typeof openPortrait>>;
self.onmessage=async({data})=>{
 try{
  if(data.key){
   renderer=await openPortrait(data.key,new AbortController().signal);
   self.postMessage({ready:true});return;
  }
  const image=renderer.render(data.clip,data.frame) as ImageBitmap;
  self.postMessage({id:data.id,image},{transfer:[image]});
 }catch{self.postMessage({failed:true});}
};
