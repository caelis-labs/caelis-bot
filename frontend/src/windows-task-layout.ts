export type TaskLayout = {width:number; height:number; vertical:boolean; reverse:boolean};

export function taskCardFrames(layout:TaskLayout, count:number) {
  const {width,height,vertical,reverse} = layout;
  const pillWidth = Math.min(248,width), pillHeight = Math.min(36,height);
  const span = vertical ? height-pillHeight : width-pillWidth;
  const stride = count>1 ? span/(count-1) : 0;
  return Array.from({length:count},(_,index)=>({
    left: vertical ? 0 : index*stride,
    top: vertical ? (reverse ? Math.max(0,span-index*stride) : index*stride) : 0,
    width:pillWidth, height:pillHeight,
  }));
}
