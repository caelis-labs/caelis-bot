import test from 'node:test';
import {documentAction} from '../frontend/src/document-format.ts';
import assert from 'node:assert/strict';
test('only desktop HTML clicks request a browser launch',()=>{
 for(const name of ['原型 #1 + 50%.HtMl','report.HTM','report.html']){
  assert.equal(documentAction(name,false),'OpenHTMLDocument');
  assert.equal(documentAction(name,true),'SaveArtifactAs');
 }
 for(const name of ['html','report.html.txt','report.xhtml','report.md','report.pdf','report.json']){
  assert.equal(documentAction(name,false),'ShowArtifactPreview');
 }
});
