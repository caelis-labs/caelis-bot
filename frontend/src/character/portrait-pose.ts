import {Euler} from 'three';
import {ease,envelope,neutralFace} from './expression-profile';
import type {PortraitClip} from '../avatar-presentation';

export function expression(name:PortraitClip,p:number,sage=false){
 const fade=envelope(p,0,1,sage?.11:.19),beat=Math.sin(2*Math.PI*p),look=Math.sin(4*Math.PI*p);
 // Sage v3 closes twice, around atlas frames 18 and 92.
 const blink=sage?1-ease(Math.min(Math.abs(p*119-18),Math.abs(p*119-92))/3):1-ease(Math.abs(p-.29)*40);
 const pose={pitch:0,yaw:0,roll:0,smile:0,raise:0,closed:blink,focus:0,joy:0,round:0};
 switch(name){
  case 'companion': Object.assign(pose,{yaw:.08*beat,roll:.044*beat,smile:.38});break;
  case 'scan': Object.assign(pose,{pitch:.037,yaw:.19*beat,raise:.51,round:.38});break;
  case 'think': Object.assign(pose,{pitch:.068,yaw:-.085,roll:.082,focus:.59});break;
  case 'focus': Object.assign(pose,{pitch:.085+.015*look,yaw:.043*look,focus:.82});break;
  case 'waiting': Object.assign(pose,{pitch:-.038,roll:-.065,raise:.78,smile:.26});break;
  case 'listen': Object.assign(pose,{pitch:.048*look,yaw:.052,raise:.46,smile:.57});break;
  case 'delight': Object.assign(pose,{pitch:-.04,roll:.05*look,joy:.97,raise:.31});break;
  case 'dreaming': Object.assign(pose,{pitch:.133+.012*look,roll:-.094,closed:1});break;
 }
 // The original sage bust has a closer crop and much broader acting.
 if(sage){
  const nod=.15*Math.exp(-(((p*119-25)/5)**2));
  const pitch=.035*beat-.01*look;
  switch(name){
   case 'companion': Object.assign(pose,{pitch,yaw:.11*beat,roll:.12,smile:.1});break;
   case 'think': Object.assign(pose,{pitch:pitch-.09,yaw:.10*beat-.03,roll:.25,focus:.57,round:.45});break;
   case 'scan': Object.assign(pose,{pitch:pitch+.02,yaw:Math.max(-.31,Math.min(.35,.49*beat+.02)),roll:.065,raise:.54,round:0});break;
   case 'focus': Object.assign(pose,{pitch:pitch+.22+.04*beat,yaw:.1*beat,roll:-.05,focus:.85,round:.49});break;
   case 'waiting': Object.assign(pose,{pitch:pitch-.075,yaw:.08*beat-.02,roll:.22,raise:.84,smile:.12});break;
   case 'listen': Object.assign(pose,{pitch:pitch+nod-.015,yaw:.08*beat,roll:.09,focus:.36,smile:.3});break;
   case 'delight': Object.assign(pose,{pitch:pitch+nod-.075,yaw:.09*beat,roll:.13*Math.sin(3*Math.PI*p),joy:1});break;
   case 'dreaming': Object.assign(pose,{pitch:pitch+.1,yaw:.03*beat,roll:.065,closed:Math.max(blink,ease((p*119-18)/5))*ease((111-p*119)/5)});break;
  }
 }
 const weights=neutralFace();
 weights.mouthSmile=pose.smile*fade;
 weights.mouthRound=pose.round*fade;
 weights.mouthFlat=pose.focus*(1-pose.round)*fade;
 weights.mouthClosed=1-weights.mouthSmile-weights.mouthRound-weights.mouthFlat-.92*pose.joy*fade;
 if(sage&&name==='delight')weights.mouthClosed=1;
 weights.eyeSmile=pose.joy*fade;
 weights.browRaised=pose.raise*fade;
 weights.browFocused=pose.focus*.48*fade;
 weights.blinkLeft=weights.blinkRight=pose.closed*fade*(1-weights.eyeSmile);
 weights.eyeFocused=pose.focus*fade*(1-weights.blinkLeft);
 const turn=new Euler((pose.pitch+.01*look)*fade,pose.yaw*fade,pose.roll*fade);
 return {weights,turn};
}
