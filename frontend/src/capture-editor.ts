export type Point={x:number;y:number};
export type CaptureRect={x:number;y:number;width:number;height:number};
export type CaptureMark={kind:string;start:Point;end:Point;text?:string;ink:string;width:number;maxWidth?:number};
export type CaptureHistory={marks:CaptureMark[];redo:CaptureMark[];undoStack?:CaptureMark[][];redoStack?:CaptureMark[][]};
export const CAPTURE_TEXT_PAD_X=6;
export const CAPTURE_TEXT_PAD_Y=4;
export const CAPTURE_TEXT_MIN_WIDTH=80;
export const CAPTURE_TEXT_CORNER_RADIUS=6;
export const CAPTURE_TEXT_LINE_HEIGHT_RATIO=1.3;
export const CAPTURE_TEXT_FONT_FAMILY='"Microsoft YaHei UI","PingFang SC",system-ui,sans-serif';
export function captureTextFontSize(width:number):number{return Math.max(14,width*5);}
export function captureTextLineHeight(width:number):number{return Math.ceil(captureTextFontSize(width)*CAPTURE_TEXT_LINE_HEIGHT_RATIO);}
export function captureTextFont(width:number):string{return `600 ${captureTextFontSize(width)}px ${CAPTURE_TEXT_FONT_FAMILY}`;}
export function captureTextBackdrop(ink:string):string{
 const normalized=ink.trim().toLowerCase();
 return normalized==='#fff'||normalized==='#ffffff'||normalized==='white'?'rgba(24,28,36,0.84)':'rgba(255,255,255,0.88)';
}
export function wrapCaptureText(text:string,maxContentWidth:number,measure:(value:string)=>number):string[]{
 const limit=Math.max(1,maxContentWidth);
 const lines:string[]=[];
 for(const paragraph of text.split(/\r\n|\r|\n/)){
  if(!paragraph){lines.push('');continue;}
  let current='';
  for(const char of Array.from(paragraph)){
   const candidate=current+char;
   if(current&&measure(candidate)>limit){lines.push(current);current=char;}
   else current=candidate;
  }
  lines.push(current);
 }
 return lines.length?lines:[''];
}
export function captureTextBox(m:CaptureMark,measure?:(value:string)=>number,canvasWidth=1920):CaptureRect{
 const fontSize=captureTextFontSize(m.width),lineHeight=captureTextLineHeight(m.width);
 const measureWidth=measure??((value:string)=>Array.from(value).reduce((sum,ch)=>sum+(/[\u3000-\uffff]/.test(ch)?fontSize:fontSize*0.6),0));
 const maxWidth=m.maxWidth&&m.maxWidth>0?m.maxWidth:Math.max(CAPTURE_TEXT_MIN_WIDTH,canvasWidth-m.start.x);
 const lines=wrapCaptureText(m.text||'',Math.max(1,maxWidth-CAPTURE_TEXT_PAD_X*2),measureWidth);
 const contentWidth=Math.max(1,...lines.map(line=>Math.ceil(measureWidth(line))));
 return{x:m.start.x,y:m.start.y,width:contentWidth+CAPTURE_TEXT_PAD_X*2,height:Math.max(lineHeight,lines.length*lineHeight)+CAPTURE_TEXT_PAD_Y*2};
}
export function hitTestCaptureTextMark(marks:CaptureMark[],point:Point,hiddenIndex=-1,measure?:(value:string)=>number,canvasWidth=1920):number{
 for(let i=marks.length-1;i>=0;i--){
  if(i===hiddenIndex)continue;
  const mark=marks[i];
  if(mark.kind!=='text')continue;
  const box=captureTextBox(mark,measure,canvasWidth);
  if(point.x>=box.x-2&&point.x<=box.x+box.width+2&&point.y>=box.y-2&&point.y<=box.y+box.height+2)return i;
 }
 return -1;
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
 }else if(m.kind==='rectangle')ctx.strokeRect(x,y,w,h);
 else if(m.kind==='text'){
  const value=m.text||'';
  if(!value.trim())return;
  ctx.save();
  ctx.font=captureTextFont(m.width);
  ctx.textBaseline='top';
  ctx.textAlign='left';
  const measure=(s:string)=>ctx.measureText(s).width;
  const maxWidth=m.maxWidth&&m.maxWidth>0?m.maxWidth:Math.max(CAPTURE_TEXT_MIN_WIDTH,ctx.canvas.width-m.start.x);
  const lines=wrapCaptureText(value,Math.max(1,maxWidth-CAPTURE_TEXT_PAD_X*2),measure);
  const lineHeight=captureTextLineHeight(m.width);
  const contentWidth=Math.max(1,...lines.map(line=>Math.ceil(measure(line))));
  const bx=m.start.x,by=m.start.y,bw=contentWidth+CAPTURE_TEXT_PAD_X*2,bh=Math.max(lineHeight,lines.length*lineHeight)+CAPTURE_TEXT_PAD_Y*2;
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
  lines.forEach((line,i)=>ctx.fillText(line,bx+CAPTURE_TEXT_PAD_X,by+CAPTURE_TEXT_PAD_Y+i*lineHeight));
  ctx.restore();
 }
 else{
  ctx.beginPath();ctx.moveTo(m.start.x,m.start.y);ctx.lineTo(m.end.x,m.end.y);ctx.stroke();
  const a=Math.atan2(m.end.y-m.start.y,m.end.x-m.start.x),size=Math.max(12,m.width*4);
  ctx.beginPath();ctx.moveTo(m.end.x-size*Math.cos(a-.5),m.end.y-size*Math.sin(a-.5));ctx.lineTo(m.end.x,m.end.y);ctx.lineTo(m.end.x-size*Math.cos(a+.5),m.end.y-size*Math.sin(a+.5));ctx.stroke();
 }
}
