import {newQuickJSWASMModuleFromVariant} from 'quickjs-emscripten-core';
import variant from '@jitl/quickjs-singlefile-browser-release-sync';
import guest from './guest.js?raw';
import {baseStyle,dialogForms,events,handlers,maxElements,parseMarkup} from './markup';

// The frame contains only this trusted bundle. Never put document scripts,
// event attributes or unsanitized HTML into a browser execution context.
async function render(text:string){
 const first=parseMarkup(text);
 if(!first)return;
 const style=document.createElement('style');
 style.textContent=baseStyle;
 document.head.append(style);
 document.body.replaceChildren(first.template.content);

 const engine=await newQuickJSWASMModuleFromVariant(variant);
 const vm=engine.newContext();
 window.addEventListener('pagehide',()=>vm.dispose(),{once:true});
 vm.runtime.setMemoryLimit(32*1024*1024);
 vm.runtime.setMaxStackSize(512*1024);
 let deadline=0,budget=0;
 vm.runtime.setInterruptHandler(()=>performance.now()>deadline);
 function begin(){
  deadline=performance.now()+250;
  budget=4*1024*1024;
 }
 const ids=new WeakMap<Element,string>();
 const nodes=new Map<string,WeakRef<Element>>();
 function identify(el:Element|null){
  if(!el||!document.body.contains(el))return '';
  let id=ids.get(el);
  if(!id){
   if(nodes.size>=maxElements)return '';
   id=String(nodes.size+1);
   ids.set(el,id);
   nodes.set(id,new WeakRef(el));
  }
  return id;
 }

 function update(el:Element,position:string,markup:string){
  const room=maxElements-document.getElementsByTagName('*').length+
   (position==='replace'?el.getElementsByTagName('*').length:0);
  const parsed=parseMarkup(markup,room);
  if(!parsed)return;
  const content=parsed.template.content;
  switch(position){
   case 'replace':el.replaceChildren(content);break;
   case 'afterbegin':el.prepend(content);break;
   case 'beforeend':el.append(content);break;
   case 'beforebegin':if(el!==document.body)el.before(content);break;
   case 'afterend':if(el!==document.body)el.after(content);break;
  }
 }

 // Keep the allowlist here, outside the guest. No computed calls, arbitrary
 // property writes or raw DOM references, even for a direct call to readerDOM.
 function operate(op:string,id:string,a:string,b:string){
  const el=nodes.get(id)?.deref();
  if(el&&!document.body.contains(el))return '';
  if(op==='find')return identify(document.getElementById(a));
  if(op==='body')return identify(document.body);
  if(op==='active')return identify(document.activeElement);
  if(op==='query')return identify((el??document).querySelector(a));
  if(op==='queryAll')return JSON.stringify(Array.from((el??document).querySelectorAll(a),identify).filter(Boolean));
  if(!el)return '';
  switch(op){
   case 'insert':update(el,a,b);break;
   case 'get':
    switch(a){
     case 'innerHTML':return el.innerHTML;
     case 'textContent':return el.textContent??'';
     case 'id':return el.id;
     case 'className':return el.getAttribute('class')??'';
     case 'scrollTop':return String(el.scrollTop);
     case 'value':case 'checked':case 'hidden':case 'disabled':case 'open':
      return String((el as HTMLInputElement&HTMLDialogElement)[a]??'');
    }
    break;
   case 'set':
    switch(a){
     case 'innerHTML':update(el,'replace',b);break;
     case 'textContent':el.textContent=b;break;
     case 'id':el.id=b;break;
     case 'className':el.setAttribute('class',b);break;
     case 'scrollTop':el.scrollTop=Number(b);break;
     case 'value':if(el instanceof HTMLInputElement||el instanceof HTMLTextAreaElement||el instanceof HTMLSelectElement)el.value=b;break;
     case 'checked':if(el instanceof HTMLInputElement)el.checked=b==='true';break;
     case 'hidden':if(el instanceof HTMLElement)el.hidden=b==='true';break;
     case 'disabled':if(el instanceof HTMLInputElement||el instanceof HTMLButtonElement)el.disabled=b==='true';break;
    }
    break;
   case 'toggle':return (b==='undefined'?el.classList.toggle(a):el.classList.toggle(a,b==='true'))?'1':'0';
   case 'contains':return el.classList.contains(a)?'1':'0';
   case 'add':el.classList.add(a);break;
   case 'remove':el.classList.remove(a);break;
   case 'showModal':if(el instanceof HTMLDialogElement)el.showModal();break;
   case 'close':if(el instanceof HTMLDialogElement)el.close();break;
   case 'focus':if(el instanceof HTMLElement)el.focus();break;
   case 'blur':if(el instanceof HTMLElement)el.blur();break;
   case 'scrollIntoView':el.scrollIntoView({block:'nearest'});break;
  }
  return '';
 }
 vm.newFunction('readerDOM',(...handles)=>{
  if(performance.now()>deadline||budget<=0||handles.length>4)return vm.newString('');
  const args=handles.map(h=>vm.typeof(h)==='string'?vm.getString(h):'');
  budget-=64+args.join('').length;
  try{
   const [op,id,a='',b='']=args;
   const result=budget>0?operate(op,id,a,b):'';
   budget-=result.length;
   return vm.newString(budget>0?result:'');
  }catch{return vm.newString('');}
 }).consume(fn=>vm.setProp(vm.global,'readerDOM',fn));

 begin();
 const dispatch=vm.unwrapResult(vm.evalCode(guest,'reader.js',{type:'global'}));
 vm.setProp(vm.global,'readerDOM',vm.undefined);
 vm.setProp(vm.global,'dispatchReaderEvent',dispatch);
 dispatch.dispose();
 function run(code:string){
  if(performance.now()>deadline)return false;
  const result=vm.evalCode(code,'document.js',{type:'global'});
  if(result.error){result.error.dispose();return false;}
  return result.value.consume(value=>vm.eq(value,vm.true));
 }
 for(const script of first.scripts)run(script);
 run('dispatchReaderEvent({type:"DOMContentLoaded",path:[]})');
 run('dispatchReaderEvent({type:"load",path:[]})');
 for(const type of events)document.addEventListener(type,event=>{
  const path=event.composedPath().filter((node):node is Element=>node instanceof Element&&document.body.contains(node));
  const payload={
   type,path:path.map(el=>[identify(el),handlers.get(el)?.get(type)]),
   ...event instanceof KeyboardEvent&&{key:event.key,code:event.code,isComposing:event.isComposing,metaKey:event.metaKey,
    ctrlKey:event.ctrlKey,altKey:event.altKey,shiftKey:event.shiftKey},
  };
  begin();
  if(run('dispatchReaderEvent('+JSON.stringify(payload)+')'))event.preventDefault();
  if(!event.defaultPrevented&&type==='click'&&path.some(el=>el instanceof HTMLButtonElement)&&path.some(el=>dialogForms.has(el))){
   path.find((el):el is HTMLDialogElement=>el instanceof HTMLDialogElement)?.close();
  }
 });
}

if(parent!==window&&location.hash){
 const {port1,port2}=new MessageChannel();
 port1.onmessage=event=>{
  port1.close();
  if(typeof event.data==='string')void render(event.data).catch(()=>{}); // Leave sanitized static content in place.
 };
 parent.postMessage(location.hash.slice(1),'*',[port2]);
}
