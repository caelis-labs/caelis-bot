import library from 'mermaid/dist/mermaid.min.js?url';
import bootstrap from './mermaid-frame.js?url&no-inline';

let frame: HTMLIFrameElement | undefined;
let serial = 0;
let queue = Promise.resolve();
const cache = new Map<string,Promise<string>>();

function render(source:string, dark:boolean) {
 return new Promise<string>(resolve => {
  const id = ++serial;
  function finish(url:string) {
   clearTimeout(timer);
   window.removeEventListener('message', receive);
   resolve(url);
  }
  function receive(event:MessageEvent) {
   if (event.source !== frame?.contentWindow || event.data?.id !== id) return;
   const svg = event.data.svg;
   finish(typeof svg === 'string' && svg.length <= 610000 ? 'data:image/svg+xml;charset=utf-8,'+encodeURIComponent(svg) : '');
  }
  const timer = setTimeout(()=>{
   frame?.remove();
   frame = undefined;
   finish('');
  },6000);
  window.addEventListener('message', receive);
  const send = () => frame?.contentWindow?.postMessage({source,dark,id},'*');
  if (frame) return send();
  frame = document.createElement('iframe');
  frame.sandbox.add('allow-scripts');
  frame.setAttribute('aria-hidden','true');
  frame.tabIndex = -1;
  frame.style.cssText='position:fixed;left:-9999px;top:0;width:1024px;height:768px;visibility:hidden;pointer-events:none';
  const scripts = [library,bootstrap].map(path => new URL(path,document.baseURI).href);
  frame.srcdoc = `<!doctype html><meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; script-src ${scripts.join(' ')}">
   <script src="${scripts[0]}"></script><script src="${scripts[1]}"></script>
   <body></body>`;
  frame.addEventListener('load',send,{once:true});
  document.body.append(frame);
 });
}

// One layout at a time. Coalesce duplicate history rows and bound retained output.
export function diagramImage(source:string, dark:boolean) {
 const key = Number(dark)+source;
 const hit = cache.get(key);
 if (hit) return hit;
 const result = queue.then(()=>render(source,dark)).catch(()=>'');
 queue = result.then(url=>{
  if (!url || url.length>400000) cache.delete(key);
 });
 cache.set(key,result);
 if (cache.size>16) cache.delete(cache.keys().next().value!);
 return result;
}
