// Additional review takes at 30 Hz. Keep one actor throughout each take:
// gestures, springs, paper-plane handling and drag momentum carry over.
// Durations and peak times are in seconds. Only the inputs are staged.
export const transitionEpisodes=[
 ['wake-work',12,4.4],['wake-approval',9,3.6],['wake-drag',8,3],['wake-hover',8,2.8],
 ['toss-drag',9,2.28],['stretch-pull',10,4.12],['care-shift',10,4.32],['wave-drop',9,1.27],
 ['work-turn',12,3.82],['crossing',11,3.5],['work-rest',12,6.9],['sweep',14,9.8],
];

// Reversals and interruptions deliberately occur mid-action. Local sleep
// starts at full depth to exercise waking, independently of the clock tests.
function stimulus(name,step){
 const t=step/30;
 let activity='idle',sleep=0,gesture,preview;
 const context={actor:{x:400,y:310,width:180,height:240},
   pointer:{x:100,y:440,hovering:false},interaction:{},sampledAtUptime:t,
   activeWindow:{frame:{x:55,y:80,width:100,height:70}},desktop:{workArea:{x:0,y:0,width:1480,height:890}}};
 const hover=(phase,side=1)=>{
  const x=490+side*74*Math.cos(phase),y=455+68*Math.sin(phase*1.18);
  context.pointer={x,y,hovering:true};
 };
 const drag=phase=>{
  const x=640+310*Math.sin(phase*2.8),y=410+202*Math.sin(phase*3.4);
  context.actor={x:x-86,y:y-114,width:180,height:240};
  context.pointer={x,y,hovering:false};context.interaction={dragging:true,pressing:true};
 };
 if(name.startsWith('wake-')){
  if(t<1.9)sleep=1;
  else if(name==='wake-work'){
   activity=t<8?'working':t<11?'waiting':'idle';
   if(t>2.7&&t<7.4)hover(Math.PI+.38*t);
  }else if(name==='wake-approval'){
   activity=t<5.6?'waiting':t<8.6?'working':'idle';
   if(t>2&&t<4.7)hover(t);
  }else if(name==='wake-drag'){
   if(t<5.5)drag(t-1.9);
   else if(t<7)hover(t);
  }else if(t<6.9)hover(1.75*t);
 }else if(name==='toss-drag'){
  preview='plane_play';
  if(t>2.04&&t<4.42)drag(t-2.04);
  if(t>=4.42&&t<6.31)hover(t);
  if(t>6.31)activity='waiting';
 }else if(name==='stretch-pull'){
  preview='stretch';
  if(t>=3.93&&t<7.5)drag(t-3.93);
  if(t>=7.56)activity='working';
 }else if(name==='care-shift'){
  preview='plane_care';
  if(t>4.01&&t<5.8)activity='working';
  if(t>=5.8&&t<7.25)activity='waiting';
  if(t>7.6&&t<9.7)drag(t-7.6);
 }else if(name==='wave-drop'){
  preview='wave';
  if(t>=1.14&&t<3.6)drag(t-1.14);
  if(t>4.08&&t<8.7)hover(t*.6);
 }else if(name==='work-turn'){
  activity=t<6.2?'working':t<7.7?'waiting':t<10?'working':'idle';
  if(t>.7&&t<11.6)hover(3.2*t,-1);
 }else if(name==='crossing'){
  preview='observe';
  const x=640+584*Math.cos(t*1.2),y=380+378*Math.sin(2.2*t);
  context.activeWindow.frame={x,y,width:180,height:125};
  if(t>4.5&&t<5.9)hover(t);
  if(t>=6.62&&t<8.7)drag(t-6.62);
 }else if(name==='work-rest'){
  if(t<4.1)activity='working';
  if(step===127)gesture='celebrate';
  if(step===187)gesture='nod';
  if(t>7.2&&t<=8.8)activity='waiting';
  if(t>8.8)activity='working';
 }else if(name==='sweep'){
  if(t<=3||(t>=3.3&&t<6.2)||(t>7&&t<=12.8))drag(t);
  else hover(t);
  if(t>4.4&&t<7.8)activity='working';
  if(t>=7.8&&t<10.1)activity='waiting';
 }else throw Error('Unknown transition '+name);
 return {activity,context,sleep,gesture,preview};
}

export function transitionTake(name,motion){
 let previousActivity;
 return frame=>{
  const {activity,context,sleep,gesture,preview}=stimulus(name,frame);
  if(activity!==previousActivity){
   motion.setActivity(activity,frame>1&&!context.interaction.dragging);
   previousActivity=activity;
  }
  if(gesture)motion.react(gesture);
  if(preview&&frame===1)motion.preview(preview==='wave'?'near':'idle',preview,activity);
  motion.contextChanged(context);
  motion.update(1/30,frame*1000/30,activity,context,sleep);
 };
}
