export type TaskLayout = {width:number; height:number; reverse:boolean};

export function taskCardStride(height:number, count:number) {
  return count>1 ? Math.max(0,height-36)/(count-1) : 0;
}

export function taskCardFrames(layout:TaskLayout, count:number) {
  const {width,height,reverse} = layout;
  const pillHeight = Math.min(36,height);
  const span = height-pillHeight;
  const stride = taskCardStride(height,count);
  return Array.from({length:count},(_,index)=>({
    left:0,
    top:reverse ? Math.max(0,span-index*stride) : index*stride,
    width, height:pillHeight,
  }));
}

type CardFrame = ReturnType<typeof taskCardFrames>[number];
function insidePill(frame:CardFrame, x:number, y:number) {
  const radius = Math.min(frame.width,frame.height)/2;
  const centerX = Math.max(radius,Math.min(x,frame.width-radius));
  const dy = y-frame.top-frame.height/2;
  return Math.hypot(x-centerX,dy)<=radius;
}

export function taskCardAtPoint(layout:TaskLayout, frames:CardFrame[], x:number, y:number, previous:number) {
  if (!frames.length) return -1;
  const stride = taskCardStride(layout.height,frames.length);
  const selected = frames[previous];
  if (selected && Math.abs(y-selected.top-selected.height/2)<=stride/2+Math.min(2,stride*0.15) &&
      insidePill(selected,x,y)) return previous;
  const firstCenter = frames[0].top+frames[0].height/2;
  const offset = layout.reverse ? firstCenter-y : y-firstCenter;
  const index = stride>0 ? Math.max(0,Math.min(frames.length-1,Math.round(offset/stride))) : 0;
  return insidePill(frames[index],x,y) ? index : -1;
}
