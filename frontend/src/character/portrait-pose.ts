import {Euler} from 'three';
import {ease,envelope,neutralFace} from './expression-profile';
import type {PortraitClip} from '../avatar-presentation';

export function expression(name:PortraitClip,p:number,sage=false){
 const fade=envelope(p,0,1,sage?.10:.19),beat=Math.sin(2*Math.PI*p),look=Math.sin(4*Math.PI*p);
 const blink=1-ease(Math.abs(p-.29)*40);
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
  switch(name){
   case 'companion': Object.assign(pose,{yaw:.11*beat,roll:.09*beat});break;
   case 'think': Object.assign(pose,{pitch:.085,yaw:-.12,roll:.245,focus:.66,round:.32});break;
   case 'scan': Object.assign(pose,{yaw:.34*beat,raise:.54,round:.15});break;
   case 'focus': Object.assign(pose,{pitch:.22+.025*look,yaw:.07*look,focus:.91,round:.34});break;
   case 'waiting': Object.assign(pose,{pitch:-.07,roll:.21,raise:.84,smile:.18});break;
   case 'listen': Object.assign(pose,{pitch:.11*look,roll:.06*beat,smile:.7});break;
   case 'delight': Object.assign(pose,{pitch:-.055,roll:.1*beat,joy:.92});break;
   case 'dreaming': Object.assign(pose,{pitch:.18+.03*look,roll:.09,closed:ease((p-.1)*10)});break;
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
