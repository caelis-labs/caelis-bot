export type Point={x:number;y:number};
export type CaptureRect={x:number;y:number;width:number;height:number};
export type CaptureMark={kind:string;start:Point;end:Point;points?:Point[];text?:string;ink:string;width:number;maxWidth?:number};
export type CaptureHistory={marks:CaptureMark[];redo:CaptureMark[];undoStack?:CaptureMark[][];redoStack?:CaptureMark[][]};
export const CAPTURE_RESIZE_LEFT=1;
export const CAPTURE_RESIZE_RIGHT=2;
export const CAPTURE_RESIZE_TOP=4;
export const CAPTURE_RESIZE_BOTTOM=8;
export type CapturePointerHit=
 |{target:'resize';edges:number}
 |{target:'mark';index:number}
 |{target:'move-selection'}
 |{target:'new-selection'};
export type CaptureTextMeasure=(value:string,markWidth:number)=>number;
export type CaptureTextDraft={origin:Point;maxWidth:number;value:string;index:number;original:CaptureMark|null;ink:string;width:number};
export const CAPTURE_TEXT_PAD_X=6;
export const CAPTURE_TEXT_PAD_Y=4;
export const CAPTURE_TEXT_MIN_WIDTH=80;
export const CAPTURE_TEXT_CORNER_RADIUS=6;
export const CAPTURE_TEXT_LINE_HEIGHT_RATIO=1.3;
export const CAPTURE_TEXT_FONT_FAMILY='"Microsoft YaHei UI","PingFang SC",system-ui,sans-serif';
export function captureTextFontSize(width:number):number{return Math.max(14,width*5);}
export function captureTextLineHeight(width:number):number{return Math.ceil(captureTextFontSize(width)*CAPTURE_TEXT_LINE_HEIGHT_RATIO);}
export function captureTextFont(width:number):string{return `600 ${captureTextFontSize(width)}px ${CAPTURE_TEXT_FONT_FAMILY}`;}
function parseColorRGB(ink:string):[number,number,number]|null{
 const s=ink.trim().toLowerCase();
 if(s==='white')return[1,1,1];
 if(s==='black')return[0,0,0];
 const hex3=/^#([0-9a-f]{3})$/.exec(s);
 if(hex3){const h=hex3[1];return[parseInt(h[0]+h[0],16)/255,parseInt(h[1]+h[1],16)/255,parseInt(h[2]+h[2],16)/255];}
 const hex6=/^#([0-9a-f]{6})$/.exec(s);
 if(hex6){const h=hex6[1];return[parseInt(h.slice(0,2),16)/255,parseInt(h.slice(2,4),16)/255,parseInt(h.slice(4,6),16)/255];}
 const rgb=/^rgba?\(\s*(\d+)\s*[, ]\s*(\d+)\s*[, ]\s*(\d+)/.exec(s);
 if(rgb)return[Number(rgb[1])/255,Number(rgb[2])/255,Number(rgb[3])/255];
 return null;
}
export function captureTextBackdrop(ink:string):string{
 const rgb=parseColorRGB(ink);
 const luminance=rgb?0.2126*rgb[0]+0.7152*rgb[1]+0.0722*rgb[2]:0.35;
 return luminance>0.55?'rgba(24,28,36,0.86)':'rgba(252,252,255,0.90)';
}
const BREAKABLE_WS_RE=/^[ \t\f\v\u1680\u2000-\u200a\u205f]+$/;
const TRAILING_BREAKABLE_WS_RE=/[ \t\f\v\u1680\u2000-\u200a\u205f]+$/;
// Partition 100% of UTF-16 code units: CJK single chars | breakable spaces | non-breaking runs (including NBSP \u00A0 & NNBSP \u202F).
const WRAP_TOKEN_RE=/[\u3000-\u303f\u3040-\u30ff\u3400-\u9fff\uf900-\ufaff\uff00-\uffef]|[ \t\f\v\u1680\u2000-\u200a\u205f]+|[^ \t\f\v\u1680\u2000-\u200a\u205f\u3000-\u303f\u3040-\u30ff\u3400-\u9fff\uf900-\ufaff\uff00-\uffef]+/g;
// Match CSS `white-space: pre-wrap; overflow-wrap: break-word; word-break: normal;`
// so narrow English and mixed CJK/Latin selections wrap identically in textarea and Canvas
// without dropping NBSP or other Unicode whitespace.
export function wrapCaptureText(text:string,maxContentWidth:number,measure:(value:string)=>number):string[]{
 const limit=Math.max(1,maxContentWidth);
 const lines:string[]=[];
 const pushBrokenToken=(token:string)=>{
  let piece='';
  for(const ch of Array.from(token)){
   const next=piece+ch;
   if(piece&&measure(next)>limit){lines.push(piece);piece=ch;}
   else piece=next;
  }
  return piece;
 };
 for(const paragraph of text.split(/\r\n|\r|\n/)){
  if(!paragraph){lines.push('');continue;}
  const tokens=paragraph.match(WRAP_TOKEN_RE)??[paragraph];
  let current='';
  for(const token of tokens){
   const isSpace=BREAKABLE_WS_RE.test(token);
   const candidate=current+token;
   if(!current){
    current=measure(token)<=limit?token:pushBrokenToken(token);
   }else if(measure(candidate)<=limit){
    current=candidate;
   }else if(isSpace){
    // Breakable spaces hang at line end under CSS pre-wrap rather than indenting the next line.
    lines.push(current.replace(TRAILING_BREAKABLE_WS_RE,''));
    current='';
   }else{
    lines.push(current.replace(TRAILING_BREAKABLE_WS_RE,''));
    current=measure(token)<=limit?token:pushBrokenToken(token);
   }
  }
  if(current||!lines.length)lines.push(current);
 }
 return lines.length?lines:[''];
}
export function estimateCaptureTextWidth(value:string,markWidth:number):number{
 const fontSize=captureTextFontSize(markWidth);
 return Array.from(value).reduce((sum,ch)=>sum+(/[\u3000-\uffff]/.test(ch)?fontSize:fontSize*0.6),0);
}
export function captureTextLayout(text:string,markWidth:number,maxWidth:number,measure?:CaptureTextMeasure){
 const lineHeight=captureTextLineHeight(markWidth);
 const measureLine=(value:string)=>measure?measure(value,markWidth):estimateCaptureTextWidth(value,markWidth);
 const limit=Math.max(1,maxWidth-CAPTURE_TEXT_PAD_X*2);
 const paragraphs=text.split(/\r\n|\r|\n/);
 const lines=wrapCaptureText(text,limit,measureLine);
 const wrapped=lines.length>paragraphs.length;
 const contentWidth=Math.max(1,...lines.map(line=>Math.ceil(measureLine(line))));
 return{
  lines,
  wrapped,
  lineHeight,
  contentWidth,
  boxWidth:Math.min(maxWidth,contentWidth+CAPTURE_TEXT_PAD_X*2),
  boxHeight:Math.max(lineHeight,lines.length*lineHeight)+CAPTURE_TEXT_PAD_Y*2,
 };
}
export function fitCaptureTextDraftInSelection(draft:CaptureTextDraft,selection:CaptureRect,measure?:CaptureTextMeasure){
 const availW=Math.max(1,selection.x+selection.width-draft.origin.x);
 const maxWidth=Math.max(1,Math.min(draft.maxWidth>0?draft.maxWidth:availW,availW));
 const layout=captureTextLayout(draft.value,draft.width,maxWidth,measure);
 const selBottom=selection.y+selection.height;
 let originY=draft.origin.y;
 if(originY+layout.boxHeight>selBottom){
  originY=Math.max(selection.y,selBottom-layout.boxHeight);
 }
 const clippedHeight=Math.min(layout.boxHeight,Math.max(1,selBottom-originY));
 const effectiveMinWidth=Math.min(CAPTURE_TEXT_MIN_WIDTH,Math.max(1,selection.width));
 return{
  origin:{x:draft.origin.x,y:originY},
  maxWidth,
  layout,
  effectiveMinWidth,
  clippedHeight,
  maxHeight:Math.max(1,selBottom-originY),
 };
}
export function captureTextBox(m:CaptureMark,measure?:CaptureTextMeasure,canvasWidth=1920):CaptureRect{
 const maxWidth=m.maxWidth&&m.maxWidth>0?m.maxWidth:Math.max(1,canvasWidth-m.start.x);
 const layout=captureTextLayout(m.text||'',m.width,maxWidth,measure);
 return{x:m.start.x,y:m.start.y,width:layout.boxWidth,height:layout.boxHeight};
}
export function hitTestCaptureTextMark(marks:CaptureMark[],point:Point,hiddenIndex=-1,measure?:CaptureTextMeasure,canvasWidth=1920):number{
 for(let i=marks.length-1;i>=0;i--){
  if(i===hiddenIndex)continue;
  const mark=marks[i];
  if(mark.kind!=='text')continue;
  const box=captureTextBox(mark,measure,canvasWidth);
  if(point.x>=box.x-2&&point.x<=box.x+box.width+2&&point.y>=box.y-2&&point.y<=box.y+box.height+2)return i;
 }
 return -1;
}
export function pointToSegmentDistance(point:Point,a:Point,b:Point):number{
 const dx=b.x-a.x,dy=b.y-a.y;
 const lenSq=dx*dx+dy*dy;
 if(lenSq<=1e-6)return Math.hypot(point.x-a.x,point.y-a.y);
 const t=Math.max(0,Math.min(1,((point.x-a.x)*dx+(point.y-a.y)*dy)/lenSq));
 return Math.hypot(point.x-(a.x+t*dx),point.y-(a.y+t*dy));
}
export function captureMarkPoints(mark:CaptureMark):Point[]{
 if(mark.points&&mark.points.length)return mark.points;
 return [mark.start,mark.end];
}
export function captureMarkBounds(mark:CaptureMark,measure?:CaptureTextMeasure,canvasWidth=1920):CaptureRect{
 if(mark.kind==='text')return captureTextBox(mark,measure,canvasWidth);
 if(mark.kind==='brush'){
  const pts=captureMarkPoints(mark);
  let minX=Infinity,minY=Infinity,maxX=-Infinity,maxY=-Infinity;
  for(const p of pts){
   if(p.x<minX)minX=p.x;
   if(p.y<minY)minY=p.y;
   if(p.x>maxX)maxX=p.x;
   if(p.y>maxY)maxY=p.y;
  }
  const pad=Math.max(1,mark.width/2);
  return{x:minX-pad,y:minY-pad,width:Math.max(mark.width,maxX-minX+pad*2),height:Math.max(mark.width,maxY-minY+pad*2)};
 }
 if(mark.kind==='arrow'){
  const a=Math.atan2(mark.end.y-mark.start.y,mark.end.x-mark.start.x),size=Math.max(12,mark.width*4);
  const w1={x:mark.end.x-size*Math.cos(a-.5),y:mark.end.y-size*Math.sin(a-.5)};
  const w2={x:mark.end.x-size*Math.cos(a+.5),y:mark.end.y-size*Math.sin(a+.5)};
  const xs=[mark.start.x,mark.end.x,w1.x,w2.x],ys=[mark.start.y,mark.end.y,w1.y,w2.y];
  const minX=Math.min(...xs),maxX=Math.max(...xs),minY=Math.min(...ys),maxY=Math.max(...ys);
  const pad=Math.max(1,mark.width/2);
  return{x:minX-pad,y:minY-pad,width:Math.max(mark.width,maxX-minX+pad*2),height:Math.max(mark.width,maxY-minY+pad*2)};
 }
 const minX=Math.min(mark.start.x,mark.end.x),minY=Math.min(mark.start.y,mark.end.y);
 const w=Math.abs(mark.end.x-mark.start.x),h=Math.abs(mark.end.y-mark.start.y);
 return{x:minX,y:minY,width:w,height:h};
}
export function hitTestCaptureMark(marks:CaptureMark[],point:Point,hiddenIndex=-1,measure?:CaptureTextMeasure,canvasWidth=1920,tolerance=6):number{
 for(let i=marks.length-1;i>=0;i--){
  if(i===hiddenIndex)continue;
  const mark=marks[i];
  const strokeTol=Math.max(tolerance,mark.width/2+4);
  if(mark.kind==='text'){
   const box=captureTextBox(mark,measure,canvasWidth);
   if(point.x>=box.x-2&&point.x<=box.x+box.width+2&&point.y>=box.y-2&&point.y<=box.y+box.height+2)return i;
  }else if(mark.kind==='brush'){
   const pts=captureMarkPoints(mark);
   if(pts.length===1){
    if(Math.hypot(point.x-pts[0].x,point.y-pts[0].y)<=strokeTol)return i;
   }else{
    for(let k=0;k<pts.length-1;k++){
     if(pointToSegmentDistance(point,pts[k],pts[k+1])<=strokeTol)return i;
    }
   }
  }else if(mark.kind==='rectangle'){
   const minX=Math.min(mark.start.x,mark.end.x),maxX=Math.max(mark.start.x,mark.end.x);
   const minY=Math.min(mark.start.y,mark.end.y),maxY=Math.max(mark.start.y,mark.end.y);
   const insideOuter=point.x>=minX-strokeTol&&point.x<=maxX+strokeTol&&point.y>=minY-strokeTol&&point.y<=maxY+strokeTol;
   if(!insideOuter)continue;
   if(maxX-minX<=strokeTol*2||maxY-minY<=strokeTol*2)return i;
   const tl={x:minX,y:minY},tr={x:maxX,y:minY},br={x:maxX,y:maxY},bl={x:minX,y:maxY};
   if(Math.min(pointToSegmentDistance(point,tl,tr),pointToSegmentDistance(point,tr,br),pointToSegmentDistance(point,br,bl),pointToSegmentDistance(point,bl,tl))<=strokeTol)return i;
  }else if(mark.kind==='mosaic'||mark.kind==='redact'){
   const minX=Math.min(mark.start.x,mark.end.x),maxX=Math.max(mark.start.x,mark.end.x);
   const minY=Math.min(mark.start.y,mark.end.y),maxY=Math.max(mark.start.y,mark.end.y);
   if(point.x>=minX-2&&point.x<=maxX+2&&point.y>=minY-2&&point.y<=maxY+2)return i;
  }else{
   // Arrow: shaft or either arrowhead wing.
   const a=Math.atan2(mark.end.y-mark.start.y,mark.end.x-mark.start.x),size=Math.max(12,mark.width*4);
   const w1={x:mark.end.x-size*Math.cos(a-.5),y:mark.end.y-size*Math.sin(a-.5)};
   const w2={x:mark.end.x-size*Math.cos(a+.5),y:mark.end.y-size*Math.sin(a+.5)};
   if(Math.min(pointToSegmentDistance(point,mark.start,mark.end),pointToSegmentDistance(point,w1,mark.end),pointToSegmentDistance(point,w2,mark.end))<=strokeTol)return i;
  }
 }
 return -1;
}
export function hitTestCaptureSelectionResize(selection:CaptureRect,point:Point,tolerance=7):number{
 const left=selection.x,right=selection.x+selection.width,top=selection.y,bottom=selection.y+selection.height;
 if(point.x<left-tolerance||point.x>right+tolerance||point.y<top-tolerance||point.y>bottom+tolerance)return 0;
 let edges=0;
 if(Math.abs(point.x-left)<=tolerance)edges|=CAPTURE_RESIZE_LEFT;
 else if(Math.abs(point.x-right)<=tolerance)edges|=CAPTURE_RESIZE_RIGHT;
 if(Math.abs(point.y-top)<=tolerance)edges|=CAPTURE_RESIZE_TOP;
 else if(Math.abs(point.y-bottom)<=tolerance)edges|=CAPTURE_RESIZE_BOTTOM;
 return edges;
}
// Explicit pointer hit priority in Select mode:
// 1. Selection corner/edge resize handles
// 2. Topmost existing annotation inside the selection
// 3. Selection interior (drag selection box)
// 4. Outside selection (drag a new selection)
export function resolveCapturePointerHit(
 selection:CaptureRect|null,
 marks:CaptureMark[],
 point:Point,
 opts?:{hiddenIndex?:number;measure?:CaptureTextMeasure;canvasWidth?:number;scale?:number},
):CapturePointerHit{
 if(!selection||selection.width<=0||selection.height<=0)return{target:'new-selection'};
 const scale=Math.max(0.1,opts?.scale??1);
 const edgeTol=7/scale;
 const edges=hitTestCaptureSelectionResize(selection,point,edgeTol);
 if(edges)return{target:'resize',edges};
 const inSelection=point.x>=selection.x&&point.x<=selection.x+selection.width&&point.y>=selection.y&&point.y<=selection.y+selection.height;
 if(inSelection){
  const markIndex=hitTestCaptureMark(marks,point,opts?.hiddenIndex??-1,opts?.measure,opts?.canvasWidth??1920,6/scale);
  if(markIndex>=0)return{target:'mark',index:markIndex};
  return{target:'move-selection'};
 }
 return{target:'new-selection'};
}
export function resizeCaptureSelection(original:CaptureRect,edges:number,point:Point,canvasWidth:number,canvasHeight:number,minSize=4):CaptureRect{
 const px=Math.max(0,Math.min(canvasWidth,point.x)),py=Math.max(0,Math.min(canvasHeight,point.y));
 let x1=original.x,x2=original.x+original.width,y1=original.y,y2=original.y+original.height;
 if(edges&CAPTURE_RESIZE_LEFT)x1=px;
 if(edges&CAPTURE_RESIZE_RIGHT)x2=px;
 if(edges&CAPTURE_RESIZE_TOP)y1=py;
 if(edges&CAPTURE_RESIZE_BOTTOM)y2=py;
 let nx=Math.min(x1,x2),ny=Math.min(y1,y2),nw=Math.abs(x2-x1),nh=Math.abs(y2-y1);
 const minW=Math.min(minSize,canvasWidth),minH=Math.min(minSize,canvasHeight);
 if(nw<minW){
  nw=minW;
  if(edges&CAPTURE_RESIZE_LEFT)nx=Math.max(0,Math.min(x2-minW,canvasWidth-minW));
  else nx=Math.max(0,Math.min(nx,canvasWidth-minW));
 }
 if(nh<minH){
  nh=minH;
  if(edges&CAPTURE_RESIZE_TOP)ny=Math.max(0,Math.min(y2-minH,canvasHeight-minH));
  else ny=Math.max(0,Math.min(ny,canvasHeight-minH));
 }
 return{x:Math.round(nx),y:Math.round(ny),width:Math.round(nw),height:Math.round(nh)};
}
export function captureResizeCursor(edges:number):string{
 const horiz=(edges&(CAPTURE_RESIZE_LEFT|CAPTURE_RESIZE_RIGHT))!==0;
 const vert=(edges&(CAPTURE_RESIZE_TOP|CAPTURE_RESIZE_BOTTOM))!==0;
 if(horiz&&vert){
  const nwse=((edges&CAPTURE_RESIZE_LEFT)&&(edges&CAPTURE_RESIZE_TOP))||((edges&CAPTURE_RESIZE_RIGHT)&&(edges&CAPTURE_RESIZE_BOTTOM));
  return nwse?'nwse-resize':'nesw-resize';
 }
 if(horiz)return 'ew-resize';
 if(vert)return 'ns-resize';
 return 'default';
}
export function appendCaptureBrushPoint(mark:CaptureMark,point:Point,minDistance=1):CaptureMark{
 const prev=captureMarkPoints(mark);
 const last=prev[prev.length-1];
 if(last&&Math.hypot(point.x-last.x,point.y-last.y)<minDistance)return mark;
 const points=[...prev,point];
 return{...mark,start:points[0],end:point,points};
}
export function translateCaptureMark(mark:CaptureMark,dx:number,dy:number,bounds?:CaptureRect|null,measure?:CaptureTextMeasure,canvasWidth=1920):CaptureMark{
 let cdx=dx,cdy=dy;
 if(bounds&&bounds.width>0&&bounds.height>0){
  const box=captureMarkBounds(mark,measure,canvasWidth);
  if(box.width<=bounds.width){
   cdx=Math.max(bounds.x-box.x,Math.min(bounds.x+bounds.width-(box.x+box.width),cdx));
  }else{
   cdx=Math.max(bounds.x-(box.x+box.width)+12,Math.min(bounds.x+bounds.width-box.x-12,cdx));
  }
  if(box.height<=bounds.height){
   cdy=Math.max(bounds.y-box.y,Math.min(bounds.y+bounds.height-(box.y+box.height),cdy));
  }else{
   cdy=Math.max(bounds.y-(box.y+box.height)+12,Math.min(bounds.y+bounds.height-box.y-12,cdy));
  }
 }
 const nextStart={x:mark.start.x+cdx,y:mark.start.y+cdy};
 const nextEnd={x:mark.end.x+cdx,y:mark.end.y+cdy};
 if(mark.kind==='brush'){
  const points=captureMarkPoints(mark).map(p=>({x:p.x+cdx,y:p.y+cdy}));
  return{...mark,start:points[0],end:points[points.length-1],points};
 }
 if(mark.kind==='text'&&bounds){
  const box=captureTextBox(mark,measure,canvasWidth);
  const avail=Math.max(1,bounds.x+bounds.width-nextStart.x);
  const origMax=mark.maxWidth&&mark.maxWidth>0?mark.maxWidth:avail;
  const maxWidth=Math.max(Math.min(box.width,avail),Math.min(origMax,avail));
  return{...mark,start:nextStart,end:nextStart,maxWidth};
 }
 return{...mark,start:nextStart,end:nextEnd};
}
// A click confirms the existing selection (initially the whole screen). Use
// CSS pixels for the drag threshold so high-DPI clicks behave identically.
export function captureDragRect(start:Point,end:Point,scale=1):CaptureRect|null {
 if(Math.max(Math.abs(end.x-start.x),Math.abs(end.y-start.y))*scale<3)return null;
 const width=Math.abs(end.x-start.x),height=Math.abs(end.y-start.y);
 if(!width||!height)return null;
 return{x:Math.min(start.x,end.x),y:Math.min(start.y,end.y),width,height};
}
export function captureKeyAction(key:string,ctrl:boolean):'copy'|'save'|'pin'|'all'|'send'|null {
 if(key==='Enter')return 'send';
 if(key==='F3'&&!ctrl)return 'pin';
 if(!ctrl)return null;
 return({c:'copy',s:'save',t:'pin',a:'all'} as const)[key.toLowerCase() as 'c'|'s'|'t'|'a']??null;
}
// Windows IMEs can report Process/229 for canvas shortcuts even when no text
// composition is active. Preserve real composition and editable-field IME
// handling, but use the physical key for commands on the non-editable canvas.
export function captureCommandKey(e:{key:string;code:string;keyCode:number;isComposing:boolean;repeat:boolean;ctrlKey:boolean},editing:boolean):string|null {
 if(e.repeat||e.isComposing||editing&&e.keyCode===229)return null;
 if(!editing&&(e.key==='Process'||e.key==='Unidentified'||e.keyCode===229)){
  if(e.code==='Enter'||e.code==='NumpadEnter')return 'Enter';
  if(e.code==='Escape'||e.code==='F3')return e.code;
  if(e.ctrlKey&&/^Key[ACSTYZ]$/.test(e.code))return e.code.slice(3).toLowerCase();
  return null;
 }
 return e.key;
}
// Rectangles here are CSS viewport pixels, after the image-to-canvas transform.
// Match the native Mac panel: align to the selection's right edge, prefer below,
// then above, and keep the complete card reachable on a small display.
export function captureToolbarPosition(selection:CaptureRect,viewport:{width:number;height:number},card:{width:number;height:number}):Point {
 const edge=8,gap=10;
 const limit=(n:number,size:number,total:number)=>Math.max(edge,Math.min(n,Math.max(edge,total-size-edge)));
 const below=selection.y+selection.height+gap,above=selection.y-card.height-gap;
 return{x:limit(selection.x+selection.width-card.width,card.width,viewport.width),y:limit(below+card.height>viewport.height-edge&&above>=edge?above:below,card.height,viewport.height)};
}
// Place dimensions tightly above the selection top-left; hide if top space is
// insufficient or if it would overlap an above-selection toolbar.
export function captureDimensionsBadgePosition(
 selection:CaptureRect,
 viewport:{width:number;height:number},
 badge:{width:number;height:number},
 toolbar?:CaptureRect|null,
):Point|null {
 const gap=6,edge=4;
 const y=selection.y-badge.height-gap;
 if(y<edge)return null;
 const x=Math.max(edge,Math.min(selection.x,Math.max(edge,viewport.width-badge.width-edge)));
 if(toolbar){
  const pad=2;
  const collides=x-pad<toolbar.x+toolbar.width&&x+badge.width+pad>toolbar.x&&y-pad<toolbar.y+toolbar.height&&y+badge.height+pad>toolbar.y;
  if(collides)return null;
 }
 return{x,y};
}
export const emptyHistory=():CaptureHistory=>({marks:[],redo:[],undoStack:[],redoStack:[]});
export function canUndoCapture(h:CaptureHistory):boolean{return (h.undoStack?.length??0)>0||h.marks.length>0;}
export function canRedoCapture(h:CaptureHistory):boolean{return (h.redoStack?.length??0)>0||h.redo.length>0;}
export function addCaptureMark(h:CaptureHistory,m:CaptureMark):CaptureHistory{return{marks:[...h.marks,m],redo:[],undoStack:[...(h.undoStack??[]),h.marks],redoStack:[]};}
export function replaceCaptureMark(h:CaptureHistory,index:number,m:CaptureMark):CaptureHistory{
 if(index<0||index>=h.marks.length)return h;
 const next=h.marks.slice();next[index]=m;
 return{marks:next,redo:[],undoStack:[...(h.undoStack??[]),h.marks],redoStack:[]};
}
export function removeCaptureMark(h:CaptureHistory,index:number):CaptureHistory{
 if(index<0||index>=h.marks.length)return h;
 const next=h.marks.filter((_,i)=>i!==index);
 return{marks:next,redo:[],undoStack:[...(h.undoStack??[]),h.marks],redoStack:[]};
}
export function undoCaptureMark(h:CaptureHistory):CaptureHistory{
 if(h.undoStack&&h.undoStack.length){
  const prev=h.undoStack.at(-1)!;
  return{marks:prev,redo:[],undoStack:h.undoStack.slice(0,-1),redoStack:[...(h.redoStack??[]),h.marks]};
 }
 return h.marks.length?{marks:h.marks.slice(0,-1),redo:[...h.redo,h.marks.at(-1)!]}:h;
}
export function redoCaptureMark(h:CaptureHistory):CaptureHistory{
 if(h.redoStack&&h.redoStack.length){
  const next=h.redoStack.at(-1)!;
  return{marks:next,redo:[],undoStack:[...(h.undoStack??[]),h.marks],redoStack:h.redoStack.slice(0,-1)};
 }
 return h.redo.length?{marks:[...h.marks,h.redo.at(-1)!],redo:h.redo.slice(0,-1)}:h;
}
export function moveCaptureSelection(r:CaptureRect,dx:number,dy:number,width:number,height:number):CaptureRect{
 return{...r,x:Math.max(0,Math.min(width-r.width,r.x+dx)),y:Math.max(0,Math.min(height-r.height,r.y+dy))};
}
export function commitCaptureTextDraft(history:CaptureHistory,draft:CaptureTextDraft|null,selection?:CaptureRect|null,measure?:CaptureTextMeasure):CaptureHistory{
 if(!draft)return history;
 const trimmed=draft.value.trim();
 const fitted=selection?fitCaptureTextDraftInSelection(draft,selection,measure):null;
 const origin=fitted?fitted.origin:draft.origin;
 const maxWidth=fitted?fitted.maxWidth:draft.maxWidth;
 if(draft.index>=0&&draft.index<history.marks.length){
  if(trimmed){
   const updated:CaptureMark={kind:'text',start:origin,end:origin,text:draft.value,ink:draft.ink,width:draft.width,maxWidth};
   const orig=draft.original;
   const unchanged=orig&&orig.start.x===updated.start.x&&orig.start.y===updated.start.y&&orig.text===updated.text&&orig.ink===updated.ink&&orig.width===updated.width&&orig.maxWidth===updated.maxWidth;
   return unchanged?history:replaceCaptureMark(history,draft.index,updated);
  }
  return removeCaptureMark(history,draft.index);
 }
 if(!trimmed)return history;
 return addCaptureMark(history,{kind:'text',start:origin,end:origin,text:draft.value,ink:draft.ink,width:draft.width,maxWidth});
}
export function applyCaptureHistoryCommand(history:CaptureHistory,draft:CaptureTextDraft|null,redo:boolean,selection?:CaptureRect|null,measure?:CaptureTextMeasure):{history:CaptureHistory;draft:null}{
 const committed=commitCaptureTextDraft(history,draft,selection,measure);
 return{history:redo?redoCaptureMark(committed):undoCaptureMark(committed),draft:null};
}
export function applyCaptureSelectionMove(history:CaptureHistory,draft:CaptureTextDraft|null,selection:CaptureRect,dx:number,dy:number,width:number,height:number,measure?:CaptureTextMeasure):{history:CaptureHistory;draft:null;selection:CaptureRect}{
 return{
  history:commitCaptureTextDraft(history,draft,selection,measure),
  draft:null,
  selection:moveCaptureSelection(selection,dx,dy,width,height),
 };
}
// Original image coordinates; callers clip and export the same flattened pixels.
export function paintCaptureMark(ctx:CanvasRenderingContext2D,m:CaptureMark){
 const x=Math.floor(Math.min(m.start.x,m.end.x)),y=Math.floor(Math.min(m.start.y,m.end.y));
 const w=Math.ceil(Math.abs(m.end.x-m.start.x)),h=Math.ceil(Math.abs(m.end.y-m.start.y));
 ctx.strokeStyle=m.ink;ctx.fillStyle=m.ink;ctx.lineWidth=m.width;
 if(m.kind==='redact'){ctx.fillStyle='#000';ctx.fillRect(x,y,w,h);}
 else if(m.kind==='mosaic'){
  const block=Math.max(8,Math.round(m.width*4));
  for(let by=y;by<y+h;by+=block)for(let bx=x;bx<x+w;bx+=block){
   const bw=Math.min(block,x+w-bx,ctx.canvas.width-bx),bh=Math.min(block,y+h-by,ctx.canvas.height-by);
   if(bx<0||by<0||bw<=0||bh<=0)continue;
   const data=ctx.getImageData(bx,by,bw,bh).data;let r=0,g=0,b=0;
   for(let i=0;i<data.length;i+=4){r+=data[i];g+=data[i+1];b+=data[i+2];}
   const count=data.length/4;ctx.fillStyle=`rgb(${Math.round(r/count)} ${Math.round(g/count)} ${Math.round(b/count)})`;ctx.fillRect(bx,by,bw,bh);
  }
 }else if(m.kind==='brush'){
  const pts=captureMarkPoints(m);
  if(!pts.length)return;
  ctx.save();
  ctx.strokeStyle=m.ink;ctx.fillStyle=m.ink;ctx.lineWidth=m.width;ctx.lineCap='round';ctx.lineJoin='round';
  if(pts.length===1){
   ctx.beginPath();ctx.arc(pts[0].x,pts[0].y,Math.max(0.5,m.width/2),0,Math.PI*2);ctx.fill();
  }else if(pts.length===2){
   ctx.beginPath();ctx.moveTo(pts[0].x,pts[0].y);ctx.lineTo(pts[1].x,pts[1].y);ctx.stroke();
  }else{
   ctx.beginPath();ctx.moveTo(pts[0].x,pts[0].y);
   for(let i=1;i<pts.length-1;i++){
    const mx=(pts[i].x+pts[i+1].x)/2,my=(pts[i].y+pts[i+1].y)/2;
    ctx.quadraticCurveTo(pts[i].x,pts[i].y,mx,my);
   }
   const last=pts[pts.length-1];
   ctx.lineTo(last.x,last.y);
   ctx.stroke();
  }
  ctx.restore();
 }
 else if(m.kind==='rectangle')ctx.strokeRect(x,y,w,h);
 else if(m.kind==='text'){
  const value=m.text||'';
  if(!value.trim())return;
  ctx.save();
  ctx.font=captureTextFont(m.width);
  ctx.textBaseline='top';
  ctx.textAlign='left';
  const maxWidth=m.maxWidth&&m.maxWidth>0?m.maxWidth:Math.max(1,ctx.canvas.width-m.start.x);
  const layout=captureTextLayout(value,m.width,maxWidth,(s)=>ctx.measureText(s).width);
  const bx=m.start.x,by=m.start.y,bw=layout.boxWidth,bh=layout.boxHeight;
  const r=Math.min(CAPTURE_TEXT_CORNER_RADIUS,bw/2,bh/2);
  ctx.fillStyle=captureTextBackdrop(m.ink);
  ctx.beginPath();
  ctx.moveTo(bx+r,by);
  ctx.arcTo(bx+bw,by,bx+bw,by+bh,r);
  ctx.arcTo(bx+bw,by+bh,bx,by+bh,r);
  ctx.arcTo(bx,by+bh,bx,by,r);
  ctx.arcTo(bx,by,bx+bw,by,r);
  ctx.closePath();
  ctx.fill();
  ctx.fillStyle=m.ink;
  layout.lines.forEach((line,i)=>ctx.fillText(line,bx+CAPTURE_TEXT_PAD_X,by+CAPTURE_TEXT_PAD_Y+i*layout.lineHeight));
  ctx.restore();
 }
 else{
  ctx.save();ctx.lineCap='round';ctx.lineJoin='round';
  ctx.beginPath();ctx.moveTo(m.start.x,m.start.y);ctx.lineTo(m.end.x,m.end.y);ctx.stroke();
  const a=Math.atan2(m.end.y-m.start.y,m.end.x-m.start.x),size=Math.max(12,m.width*4);
  ctx.beginPath();ctx.moveTo(m.end.x-size*Math.cos(a-.5),m.end.y-size*Math.sin(a-.5));ctx.lineTo(m.end.x,m.end.y);ctx.lineTo(m.end.x-size*Math.cos(a+.5),m.end.y-size*Math.sin(a+.5));ctx.stroke();
  ctx.restore();
 }
}
