import {lateNight} from './local-time';

// Renderer-only sleep. Visible monotonic time measures idleness. Local civil
// time gates it. The backend activity, including Dream, always takes priority.
export class NightRest {
 private since:number|undefined;
 private previous:number|undefined;
 depth=0;
 get sleeping(){return this.depth===1;}
 wake(){
  const wasResting=this.depth>0;
  this.since=this.previous=undefined;
  this.depth=0;
  return wasResting;
 }
 update(now:number,hour:number,eligible:boolean,reduced:boolean){
  if(!eligible||!lateNight(hour)){this.wake();return 0;}
  // A suspended WebView can miss the hide/show pair. Do not count the gap.
  if(this.previous===undefined||now<this.previous||now-this.previous>2000)this.since=now;
  this.previous=now;
  this.since??=now;
  const progress=Math.max(0,Math.min(1,(now-this.since-180000)/15000));
  this.depth=reduced?Number(progress===1):progress*progress*(3-2*progress);
  return this.depth;
 }
}
