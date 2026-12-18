import test from 'node:test';
import {documentAction} from '../frontend/src/document-format.ts';
import assert from 'node:assert/strict';
import {createHash} from 'node:crypto';
import {readFileSync} from 'node:fs';
import {newQuickJSWASMModuleFromVariant} from 'quickjs-emscripten-core';
import variant from '@jitl/quickjs-singlefile-browser-release-sync';

test('the offline HTML reader pins its only browser script',()=>{
 const page=readFileSync('frontend/dist/reader.html','utf8');
 const scripts=Array.from(page.matchAll(/<script>([\s\S]*?)<\/script>/g));
 assert.equal(scripts.length,1);
 const hash=createHash('sha256').update(scripts[0][1]).digest('base64');
 const policy=page.match(/http-equiv="Content-Security-Policy" content="([^"]+)"/)[1].split('; ');
 for(const directive of ["default-src 'none'", "connect-src 'none'", "frame-src 'none'",
  "form-action 'none'", "base-uri 'none'", "img-src data:", "script-src 'sha256-"+hash+"' 'wasm-unsafe-eval'"]){
  assert.ok(policy.includes(directive),directive);
 }
 assert.ok(!/<script\s+src=/i.test(page));
});

test('guest handlers share ephemeral storage within one preview only',async()=>{
 const engine=await newQuickJSWASMModuleFromVariant(variant);
 const guest=readFileSync('frontend/src/html-reader/guest.js','utf8');
 for(let i=0;i<2;i++){
  const vm=engine.newContext();
  try{
   const run=code=>vm.unwrapResult(vm.evalCode(code)).consume(vm.dump);
   run('globalThis.dispatch = '+guest);
   assert.equal(run("localStorage.getItem('saved')"),null);
   assert.equal(run("sessionStorage.length"),0);
   run(`document.addEventListener('click', () => sessionStorage.setItem('bubbled','yes'))`);
   assert.equal(run(`dispatch({type:'click',path:[['1',"localStorage.setItem('saved','yes');event.stopPropagation();event.preventDefault()"]]})`),true);
   assert.equal(run("localStorage.getItem('saved')"),'yes');
   assert.equal(run("sessionStorage.length"),0);
   assert.equal(run(`['parent','top','location','webkit','chrome','wails','XMLHttpRequest','fetch','FileReader','postMessage']
    .every(key => typeof globalThis[key] === 'undefined')`),true);
  }finally{vm.dispose();}
 }
});

test('only desktop HTML clicks request a browser launch',()=>{
 for(const name of ['原型 #1 + 50%.HtMl','report.HTM','report.html']){
  assert.equal(documentAction(name,false),'OpenHTMLDocument');
  assert.equal(documentAction(name,true),'ShowArtifactPreview');
 }
 for(const name of ['html','report.html.txt','report.xhtml','report.md','report.pdf','report.json']){
  assert.equal(documentAction(name,false),'ShowArtifactPreview');
 }
});
