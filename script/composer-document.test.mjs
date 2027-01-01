import {acceptsPrediction} from '../frontend/src/composer-keyboard.ts';
import {test} from 'node:test';
import assert from 'node:assert/strict';
import {readComposer} from '../frontend/src/composer-document.ts';
import {attachmentExcerpt,longPlainPaste,pastedTextThreshold} from '../frontend/src/text-attachment.ts';
// Minimal DOM nodes for deterministic CI; shapes below were captured from real
// Chromium clipboard paste. composer-paste-browser.cjs tests the full UI path.
class Element {
 constructor(tagName,children=[],dataset={}){
  this.nodeType=1;this.tagName=tagName;this.dataset=dataset;
  this.childNodes=children.map(child=>typeof child==='string'?{nodeType:3,textContent:child}:child);
  this.childNodes.forEach((child,i)=>{child.previousSibling=this.childNodes[i-1]??null;child.nextSibling=this.childNodes[i+1]??null;});
 }
}
globalThis.HTMLElement=Element;globalThis.Node={TEXT_NODE:3};
const br=()=>new Element('BR'),block=(...children)=>new Element('DIV',children),empty=()=>block(br());
test('clipboard logical lines keep empty, leading and trailing paragraphs',()=>{
 for(const [children,text] of [
  [['alpha',empty(),block('beta')],'alpha\n\nbeta'],
  [['alpha',empty(),empty(),block('beta')],'alpha\n\n\nbeta'],
  [[br(),empty(),block('alpha'),empty(),empty()],'\n\nalpha\n\n'],
  [['```go',block('func main() {'),empty(),block('\tfmt.Println("hello")'),block('}'),block('```')],'```go\nfunc main() {\n\n\tfmt.Println("hello")\n}\n```'],
  [['line one',br(),'line two',br()],'line one\nline two'],
  [[block('one'),'two'],'one\ntwo'],
  [[br()],''],
  [[br(),''],''],
  [[br(),'',br()],'\n'],
  [[br(),br()],'\n'],
  [['literal\n\ntext'],'literal\n\ntext'],
 ])assert.equal(readComposer(block(...children)).text,text);
});
test('atomic reference offset includes every preceding blank line',()=>{
 const token=new Element('SPAN',[],{reference:'plugin-original'});
 const doc=readComposer(block('😀 before',empty(),block(token,' after')));
 assert.deepEqual(doc,{text:'😀 before\n\n after',referenceIds:['plugin-original'],referencePositions:[{id:'plugin-original',offset:'😀 before\n\n'.length}]});
});

test('only one plain-text paste over the threshold becomes an attachment',()=>{
 const clipboard=(text,types=['text/plain'],files=[])=>({types,files,getData:()=>text});
 const atLimit='a'.repeat(pastedTextThreshold);
 assert.equal(longPlainPaste(clipboard(atLimit)),'');
 const original='  首段 😀\r\n\r\n'+atLimit+'\t\r\n末尾 ';
 assert.equal(longPlainPaste(clipboard(original)),original);
 assert.equal(longPlainPaste(clipboard(original,['text/plain','text/html'])),'');
 assert.equal(longPlainPaste(clipboard(original,['text/plain','application/x-caelis-composer'])),'');
 assert.equal(longPlainPaste(clipboard(original,['text/plain'],[{}])),'');
 assert.equal(longPlainPaste(clipboard(' '.repeat(pastedTextThreshold+1))),'');
 assert.equal(attachmentExcerpt('  首段第一行\r\n第二行\r\n\t\r\n其他段落'), '首段第一行 第二行');
 assert.equal(attachmentExcerpt('😀'.repeat(161)), '😀'.repeat(160)+'…');
});

test('only plain Tab accepts a prediction, including at IME boundaries',()=>{
 const tab={key:'Tab'};
 assert.equal(acceptsPrediction(tab),true);
 for(const modifier of ['repeat','isComposing','shiftKey','altKey','metaKey','ctrlKey','defaultPrevented'])
  assert.equal(acceptsPrediction({...tab,[modifier]:true}),false);
 assert.equal(acceptsPrediction({...tab,keyCode:229}),false);
 assert.equal(acceptsPrediction({key:'Enter'}),false);
});
