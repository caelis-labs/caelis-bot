import DiagramWorker from './mermaid-worker?worker';

const cache = new Map<string,Promise<string>>();
let queue = Promise.resolve();
let pending = 0;

// A fresh execution context per layout. The deadline belongs to the chat
// thread so even synchronous parsing or layout can be interrupted.
function render(source:string, dark:boolean, deadline:number) {
 return new Promise<string>(resolve => {
  const remaining = deadline-performance.now();
  if (remaining<=0) return resolve('');
  const worker = new DiagramWorker();
  function finish(svg = '') {
   clearTimeout(timer);
   worker.terminate();
   resolve(svg);
  }
  const timer = setTimeout(()=>finish(),remaining);
  worker.onerror = event=>{event.preventDefault();finish();};
  worker.onmessageerror = ()=>finish();
  worker.onmessage = ({data})=>finish(typeof data==='string' && data.length<=1800000 && data.startsWith('data:image/svg+xml;charset=utf-8,') ? data : '');
  worker.postMessage({source,dark});
 });
}

// Serialize layouts, coalesce repeated history rows and bound pending work
// as well as cached images. Expired rows keep their original code block.
export function diagramImage(source:string, dark:boolean) {
 const key = Number(dark)+source;
 const hit = cache.get(key);
 if (hit) return hit;
 if (pending>=12) return Promise.resolve('');
 pending++;
 const deadline = performance.now()+1500;
 const result = queue.then(()=>render(source,dark,deadline)).catch(()=>'');
 queue = result.then(url=>{
  pending--;
  if (!url || url.length>400000) cache.delete(key);
 });
 cache.set(key,result);
 if (cache.size>16) cache.delete(cache.keys().next().value!);
 return result;
}
