import test from 'node:test';
import assert from 'node:assert/strict';
import {
 CAPTURE_RESIZE_BOTTOM,CAPTURE_RESIZE_LEFT,CAPTURE_RESIZE_RIGHT,CAPTURE_RESIZE_TOP,
 addCaptureMark,appendCaptureBrushPoint,applyCaptureHistoryCommand,applyCaptureSelectionMove,canRedoCapture,canUndoCapture,captureCommandKey,
 captureDimensionsBadgePosition,captureDragRect,captureKeyAction,captureMarkBounds,captureResizeCursor,captureTextBackdrop,captureTextBox,
 captureTextFontSize,captureTextLayout,captureToolbarPosition,commitCaptureTextDraft,emptyHistory,
 fitCaptureTextDraftInSelection,hitTestCaptureMark,hitTestCaptureTextMark,moveCaptureSelection,
 redoCaptureMark,removeCaptureMark,replaceCaptureMark,resizeCaptureSelection,resolveCapturePointerHit,translateCaptureMark,undoCaptureMark,wrapCaptureText,
} from '../frontend/src/capture-editor.ts';

test('clicks retain the default or current selection; drags use CSS-pixel thresholds at every DPI',()=>{
 assert.equal(captureDragRect({x:0,y:0},{x:2,y:1}),null);
 assert.equal(captureDragRect({x:0,y:0},{x:4,y:2},0.5),null);
 assert.equal(captureDragRect({x:0,y:0},{x:30,y:0}),null);
 assert.deepEqual(captureDragRect({x:80,y:60},{x:20,y:10},0.5),{x:20,y:10,width:60,height:50});
 assert.deepEqual(captureDragRect({x:0,y:0},{x:6,y:6},0.5),{x:0,y:0,width:6,height:6});
});

test('capture shortcuts match the native editor: Enter asks Bot and F3 pins',()=>{
 assert.equal(captureKeyAction('Enter',false),'send');
 assert.equal(captureKeyAction('F3',false),'pin');
 assert.equal(captureKeyAction('c',true),'copy');
 assert.equal(captureKeyAction('S',true),'save');
 assert.equal(captureKeyAction('t',true),'pin');
 assert.equal(captureKeyAction('a',true),'all');
 assert.equal(captureKeyAction('Enter',true),'send');
 assert.equal(captureKeyAction('c',false),null);
});
test('redaction history preserves marks across undo/redo and forks after a new edit',()=>{
 const mark={kind:'redact',start:{x:0,y:0},end:{x:5,y:5},ink:'#f00',width:3};
 const redacted=addCaptureMark(emptyHistory(),mark),undone=undoCaptureMark(redacted);
 assert.deepEqual(redoCaptureMark(undone),redacted);
 const branch=addCaptureMark(undone,{...mark,kind:'mosaic'});
 assert.equal(branch.redo.length,0);assert.equal(redoCaptureMark(branch),branch);
 assert.equal(redacted.marks[0].kind,'redact');
});

test('Windows IME Process keys on the canvas still execute commands without submitting candidates',()=>{
 const ime={key:'Process',code:'KeyC',keyCode:229,isComposing:false,repeat:false,ctrlKey:true};
 for(const [code,action] of [['KeyC','copy'],['KeyS','save'],['Enter','send'],['NumpadEnter','send']]){
  const key=captureCommandKey({...ime,code},false);
  assert.equal(captureKeyAction(key,ime.ctrlKey),action);
  assert.equal(captureCommandKey({...ime,code},true),null);
  assert.equal(captureCommandKey({...ime,code,isComposing:true},false),null);
 }
 assert.equal(captureCommandKey({...ime,code:'KeyQ'},false),null);
 assert.equal(captureCommandKey({...ime,ctrlKey:false},false),null);
 assert.equal(captureCommandKey({...ime,repeat:true},false),null);
});
test('keyboard selection movement keeps dimensions within captured pixels',()=>{
 const r={x:4,y:8,width:30,height:20};
 assert.deepEqual(moveCaptureSelection(r,-10,-10,100,100),{...r,x:0,y:0});
 assert.deepEqual(moveCaptureSelection(r,100,100,100,100),{...r,x:70,y:80});
 assert.deepEqual(moveCaptureSelection(r,1,-1,100,100),{...r,x:5,y:7});
});

test('floating capture tools follow the selection and flip above near the screen edge',()=>{
 const viewport={width:1280,height:720},card={width:520,height:120};
 assert.deepEqual(captureToolbarPosition({x:80,y:100,width:400,height:200},viewport,card),{x:8,y:310});
 assert.deepEqual(captureToolbarPosition({x:1000,y:500,width:200,height:200},viewport,card),{x:680,y:370});
 assert.deepEqual(captureToolbarPosition({x:0,y:0,width:1280,height:720},viewport,card),{x:752,y:592});
});

test('capture toolbar stays reachable on small viewports and negative coordinates',()=>{
 const p=captureToolbarPosition({x:-20,y:-20,width:5,height:5},{width:360,height:200},{width:344,height:160});
 assert.deepEqual(p,{x:8,y:8});
 const q=captureToolbarPosition({x:350,y:180,width:10,height:20},{width:360,height:200},{width:344,height:160});
 assert.deepEqual(q,{x:8,y:10});
});

 test('right alignment uses normalized selection for every drag direction',()=>{
  for(const [start,end] of [[{x:300,y:100},{x:1000,y:400}],[{x:1000,y:400},{x:300,y:100}],[{x:300,y:400},{x:1000,y:100}],[{x:1000,y:100},{x:300,y:400}]]){
   const selection=captureDragRect(start,end);
   assert.deepEqual(captureToolbarPosition(selection,{width:1280,height:800},{width:520,height:96}),{x:480,y:410});
  }
 });

test('multiline text marks wrap, hit-test, re-edit, delete, and undo/redo cleanly',()=>{
 const measure=(s)=>Array.from(s).length*10;
 assert.deepEqual(wrapCaptureText('第一行\n第二行测试内容',50,measure),['第一行','第二行测试','内容']);
 const mark={kind:'text',start:{x:100,y:120},end:{x:100,y:120},text:'中文标注\n第二行',ink:'#e63854',width:3,maxWidth:240};
 const box=captureTextBox(mark,measure,1280);
 assert.equal(box.x,100);assert.equal(box.y,120);
 assert.ok(box.height>36);
 let h=addCaptureMark(emptyHistory(),mark);
 assert.equal(hitTestCaptureTextMark(h.marks,{x:110,y:135},-1,measure,1280),0);
 assert.equal(hitTestCaptureTextMark(h.marks,{x:110,y:135},0,measure,1280),-1);
 assert.equal(hitTestCaptureTextMark(h.marks,{x:10,y:10},-1,measure,1280),-1);
 const edited={...mark,text:'已修改\n第二行'};
 h=replaceCaptureMark(h,0,edited);
 assert.equal(h.marks[0].text,'已修改\n第二行');
 assert.equal(canUndoCapture(h),true);assert.equal(canRedoCapture(h),false);
 const undoneEdit=undoCaptureMark(h);
 assert.equal(undoneEdit.marks[0].text,'中文标注\n第二行');
 assert.equal(canRedoCapture(undoneEdit),true);
 const redoneEdit=redoCaptureMark(undoneEdit);
 assert.equal(redoneEdit.marks[0].text,'已修改\n第二行');
 const deleted=removeCaptureMark(redoneEdit,0);
 assert.equal(deleted.marks.length,0);
 assert.equal(undoCaptureMark(deleted).marks[0].text,'已修改\n第二行');
});

test('hit-testing old text marks always measures using each mark.width',()=>{
 const measuredWidths=[];
 const measure=(value,markWidth)=>{
  measuredWidths.push(markWidth);
  return Array.from(value).length*captureTextFontSize(markWidth)*0.6;
 };
 const big={kind:'text',start:{x:100,y:100},end:{x:100,y:100},text:'BIG',ink:'#e63854',width:12,maxWidth:400};
 const small={kind:'text',start:{x:500,y:100},end:{x:500,y:100},text:'sm',ink:'#e63854',width:2,maxWidth:200};
 // Point inside the lower-right area of the width=12 mark (60px font) that would miss if measured with width=2 (14px font).
 const hit=hitTestCaptureTextMark([big,small],{x:195,y:165},-1,measure,1280);
 assert.equal(hit,0);
 assert.ok(measuredWidths.includes(12));
 assert.ok(measuredWidths.includes(2));
});

test('toolbar Ctrl+Z/Y and arrow keys commit active text draft without index desync or detachment',()=>{
 const first={kind:'text',start:{x:50,y:50},end:{x:50,y:50},text:'第一条',ink:'#e63854',width:3,maxWidth:200};
 const second={kind:'text',start:{x:50,y:120},end:{x:50,y:120},text:'第二条',ink:'#1b73e8',width:3,maxWidth:200};
 let h=addCaptureMark(addCaptureMark(emptyHistory(),first),second);
 // Re-editing mark #0 while focus moves to toolbar, then pressing Ctrl+Z:
 const draft0={origin:first.start,maxWidth:200,value:'第一条-改',index:0,original:first,ink:first.ink,width:first.width};
 const undone=applyCaptureHistoryCommand(h,draft0,false);
 assert.equal(undone.draft,null);
 assert.equal(undone.history.marks.length,2);
 assert.equal(undone.history.marks[0].text,'第一条');
 assert.equal(undone.history.marks[1].text,'第二条');
 const redone=applyCaptureHistoryCommand(undone.history,undone.draft,true);
 assert.equal(redone.history.marks[0].text,'第一条-改');
 assert.equal(redone.history.marks[1].text,'第二条');
 // Nudging selection with arrow keys while a new draft is open commits and clears draft first:
 const newDraft={origin:{x:80,y:80},maxWidth:160,value:'新标注',index:-1,original:null,ink:'#e63854',width:3};
 const moved=applyCaptureSelectionMove(redone.history,newDraft,{x:40,y:40,width:300,height:200},10,0,1280,800);
 assert.equal(moved.draft,null);
 assert.equal(moved.history.marks.length,3);
 assert.equal(moved.history.marks[2].text,'新标注');
 assert.deepEqual(moved.selection,{x:50,y:40,width:300,height:200});
});

test('narrow mixed Chinese/English wrapping breaks at word boundaries and sizes height for the last line',()=>{
 const measure=(value)=>Array.from(value).reduce((sum,ch)=>sum+(/[\u3000-\uffff]/.test(ch)?16:10),0);
 const layout=captureTextLayout('中文 hello world testing',3,112,measure);
 // Content limit = 112 - 12 = 100px: "中文 hello" = 92px, "world" = 50px, "testing" = 70px -> 3 lines.
 assert.deepEqual(layout.lines,['中文 hello','world','testing']);
 assert.equal(layout.wrapped,true);
 assert.equal(layout.boxHeight,3*layout.lineHeight+8);
 // Long unbroken Latin word still breaks cleanly within limit.
 const broken=wrapCaptureText('abcdefghijklmnop',100,measure);
 assert.deepEqual(broken,['abcdefghij','klmnop']);
 // Light inks get dark backdrop; dark inks get light backdrop.
 assert.ok(captureTextBackdrop('#ffffff').startsWith('rgba(24,'));
 assert.ok(captureTextBackdrop('#ffeb3b').startsWith('rgba(24,'));
 assert.ok(captureTextBackdrop('#000000').startsWith('rgba(252,'));
 assert.ok(captureTextBackdrop('#e63854').startsWith('rgba(252,'));
});

test('wrapCaptureText preserves NBSP and Unicode whitespace without dropping pasted characters',()=>{
 const measure=(value)=>Array.from(value).length*10;
 const pasted='Hello\u00A0World\u2003中文\u2009测试\u3000结尾';
 assert.deepEqual(wrapCaptureText(pasted,400,measure),[pasted]);
 // NBSP glues "Hello\u00A0World" together as a non-breaking unit when wrapping after a CJK prefix.
 const wrapped=wrapCaptureText('前缀 Hello\u00A0World 尾',120,measure);
 assert.deepEqual(wrapped,['前缀','Hello\u00A0World','尾']);
 assert.ok(wrapped[1].includes('\u00A0'));
});

test('small (<80px) and bottom-edge selections keep text draft, preview, and commit aligned inside bounds',()=>{
 const measure=(value)=>Array.from(value).length*10;
 const narrowSel={x:100,y:100,width:56,height:140};
 const narrowDraft={origin:{x:100,y:110},maxWidth:80,value:'中文窄框测试',index:-1,original:null,ink:'#e63854',width:3};
 const fittedNarrow=fitCaptureTextDraftInSelection(narrowDraft,narrowSel,measure);
 assert.equal(fittedNarrow.maxWidth,56);
 assert.equal(fittedNarrow.effectiveMinWidth,56);
 assert.ok(fittedNarrow.layout.boxWidth<=56);
 // Bottom-edge 3-line draft auto-shifts upward inside selection and commits with shifted origin.
 const bottomSel={x:100,y:100,width:240,height:140};
 const bottomDraft={origin:{x:110,y:225},maxWidth:230,value:'第一行\n第二行\n第三行',index:-1,original:null,ink:'#e63854',width:3};
 const fittedBottom=fitCaptureTextDraftInSelection(bottomDraft,bottomSel,measure);
 assert.equal(fittedBottom.origin.y,240-fittedBottom.layout.boxHeight);
 assert.ok(fittedBottom.origin.y>=bottomSel.y);
 const committed=commitCaptureTextDraft(emptyHistory(),bottomDraft,bottomSel,measure);
 assert.equal(committed.marks.length,1);
 assert.equal(committed.marks[0].start.y,fittedBottom.origin.y);
 assert.equal(committed.marks[0].maxWidth,230);
 // Oversized draft in a very short selection clamps top to selection.y and clips height.
 const tinySel={x:100,y:100,width:56,height:30};
 const fittedTiny=fitCaptureTextDraftInSelection(bottomDraft,tinySel,measure);
 assert.equal(fittedTiny.origin.y,100);
 assert.equal(fittedTiny.clippedHeight,30);
});

test('dimensions badge sits tightly above selection and hides on top-edge or toolbar collision',()=>{
 const viewport={width:1280,height:720},badge={width:80,height:22};
 // Normal selection with toolbar below: badge sits 6px above top-left.
 const pos=captureDimensionsBadgePosition({x:300,y:160,width:200,height:200},viewport,badge,{x:24,y:370,width:476,height:88});
 assert.deepEqual(pos,{x:300,y:132});
 // Top edge lacks room above selection -> hidden.
 assert.equal(captureDimensionsBadgePosition({x:300,y:12,width:200,height:200},viewport,badge,null),null);
 // Toolbar flipped above selection colliding with badge -> hidden.
 assert.equal(captureDimensionsBadgePosition({x:300,y:580,width:480,height:120},viewport,badge,{x:304,y:482,width:476,height:88}),null);
 // Toolbar flipped above selection far to the right without overlapping badge -> still visible.
 assert.deepEqual(captureDimensionsBadgePosition({x:100,y:580,width:700,height:120},viewport,badge,{x:324,y:482,width:476,height:88}),{x:100,y:552});
});

test('freehand brush supports multi-stroke drawing, hit-testing, moving, and undo/redo',()=>{
 let stroke1={kind:'brush',start:{x:120,y:120},end:{x:120,y:120},points:[{x:120,y:120}],ink:'#e63854',width:4};
 stroke1=appendCaptureBrushPoint(stroke1,{x:120.2,y:120.2}); // below threshold -> ignored
 assert.equal(stroke1.points.length,1);
 stroke1=appendCaptureBrushPoint(stroke1,{x:150,y:135});
 stroke1=appendCaptureBrushPoint(stroke1,{x:190,y:160});
 assert.equal(stroke1.points.length,3);
 let stroke2={kind:'brush',start:{x:240,y:200},end:{x:240,y:200},points:[{x:240,y:200}],ink:'#1b73e8',width:3};
 stroke2=appendCaptureBrushPoint(stroke2,{x:280,y:220});
 let h=addCaptureMark(addCaptureMark(emptyHistory(),stroke1),stroke2);
 assert.equal(h.marks.length,2);
 assert.equal(hitTestCaptureMark(h.marks,{x:155,y:138}),0);
 assert.equal(hitTestCaptureMark(h.marks,{x:260,y:210}),1);
 assert.equal(hitTestCaptureMark(h.marks,{x:400,y:400}),-1);
 const sel={x:100,y:100,width:300,height:200};
 const moved=translateCaptureMark(h.marks[0],30,20,sel);
 assert.deepEqual(moved.points,[{x:150,y:140},{x:180,y:155},{x:220,y:180}]);
 assert.deepEqual(moved.start,{x:150,y:140});
 assert.deepEqual(moved.end,{x:220,y:180});
 h=replaceCaptureMark(h,0,moved);
 assert.equal(hitTestCaptureMark(h.marks,{x:180,y:155}),0);
 const undone=undoCaptureMark(h);
 assert.deepEqual(undone.marks[0].points,stroke1.points);
 assert.equal(redoCaptureMark(undone).marks[0].points[0].x,150);
});

test('pointer hit priority resolves resize handles > topmost mark > selection interior > outside',()=>{
 const measure=(value)=>Array.from(value).length*10;
 const sel={x:100,y:100,width:400,height:240};
 const rect={kind:'rectangle',start:{x:140,y:140},end:{x:360,y:280},ink:'#e63854',width:3};
 const arrow={kind:'arrow',start:{x:180,y:180},end:{x:280,y:220},ink:'#e63854',width:3};
 const text={kind:'text',start:{x:200,y:185},end:{x:200,y:185},text:'标注文字',ink:'#1b73e8',width:3,maxWidth:200};
 const cornerArrow={kind:'arrow',start:{x:100,y:100},end:{x:140,y:140},ink:'#e63854',width:3};
 const marks=[rect,arrow,text,cornerArrow];

 // 1. Top-left corner handle beats an arrow starting right on the corner.
 const cornerHit=resolveCapturePointerHit(sel,marks,{x:101,y:101},{measure,canvasWidth:1280});
 assert.deepEqual(cornerHit,{target:'resize',edges:CAPTURE_RESIZE_LEFT|CAPTURE_RESIZE_TOP});
 assert.equal(captureResizeCursor(cornerHit.edges),'nwse-resize');
 const trHit=resolveCapturePointerHit(sel,marks,{x:500,y:100},{measure,canvasWidth:1280});
 assert.deepEqual(trHit,{target:'resize',edges:CAPTURE_RESIZE_RIGHT|CAPTURE_RESIZE_TOP});
 assert.equal(captureResizeCursor(trHit.edges),'nesw-resize');
 const rightEdgeHit=resolveCapturePointerHit(sel,marks,{x:502,y:220},{measure,canvasWidth:1280});
 assert.deepEqual(rightEdgeHit,{target:'resize',edges:CAPTURE_RESIZE_RIGHT});
 assert.equal(captureResizeCursor(rightEdgeHit.edges),'ew-resize');

 // 2. Topmost mark beats underlying overlapping marks and selection interior.
 const textHit=resolveCapturePointerHit(sel,marks,{x:215,y:198},{measure,canvasWidth:1280});
 assert.deepEqual(textHit,{target:'mark',index:2});
 const arrowHit=resolveCapturePointerHit(sel,marks,{x:185,y:182},{measure,canvasWidth:1280});
 assert.deepEqual(arrowHit,{target:'mark',index:1});
 // Hollow rectangle outline hits rectangle; empty interior inside rectangle falls through to move-selection.
 const rectBorderHit=resolveCapturePointerHit(sel,marks,{x:360,y:200},{measure,canvasWidth:1280});
 assert.deepEqual(rectBorderHit,{target:'mark',index:0});

 // 3. Empty space inside selection (even inside hollow rectangle) moves selection.
 const interiorHit=resolveCapturePointerHit(sel,marks,{x:320,y:250},{measure,canvasWidth:1280});
 assert.deepEqual(interiorHit,{target:'move-selection'});

 // 4. Outside selection starts a new selection.
 const outsideHit=resolveCapturePointerHit(sel,marks,{x:40,y:40},{measure,canvasWidth:1280});
 assert.deepEqual(outsideHit,{target:'new-selection'});
});

test('selection corner/edge resize and mark translation clamp cleanly inside bounds',()=>{
 const sel={x:100,y:100,width:300,height:200};
 assert.deepEqual(resizeCaptureSelection(sel,CAPTURE_RESIZE_RIGHT|CAPTURE_RESIZE_BOTTOM,{x:480,y:360},1280,800),{x:100,y:100,width:380,height:260});
 assert.deepEqual(resizeCaptureSelection(sel,CAPTURE_RESIZE_LEFT|CAPTURE_RESIZE_TOP,{x:60,y:70},1280,800),{x:60,y:70,width:340,height:230});
 // Clamping to canvas edges and minimum size.
 const tiny=resizeCaptureSelection(sel,CAPTURE_RESIZE_LEFT|CAPTURE_RESIZE_TOP,{x:400,y:300},1280,800);
 assert.ok(tiny.width>=4&&tiny.height>=4);
 // Moving arrow and text marks clamps inside selection without losing geometry.
 const arrow={kind:'arrow',start:{x:150,y:150},end:{x:220,y:190},ink:'#e63854',width:3};
 const movedArrow=translateCaptureMark(arrow,500,500,sel);
 const arrowBounds=captureMarkBounds(movedArrow);
 assert.ok(arrowBounds.x+arrowBounds.width<=sel.x+sel.width+0.5);
 assert.ok(arrowBounds.y+arrowBounds.height<=sel.y+sel.height+0.5);
 const measure=(value)=>Array.from(value).length*10;
 const text={kind:'text',start:{x:140,y:140},end:{x:140,y:140},text:'移动文本',ink:'#e63854',width:3,maxWidth:200};
 const movedText=translateCaptureMark(text,40,30,sel,measure,1280);
 assert.deepEqual(movedText.start,{x:180,y:170});
 assert.ok((movedText.maxWidth??0)<=sel.x+sel.width-movedText.start.x);
});
