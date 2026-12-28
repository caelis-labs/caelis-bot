import {createRoot} from 'react-dom/client';
import {BotAvatar} from '../frontend/src/BotAvatar';
import {acceptAppearance} from '../frontend/src/appearance';
import '../frontend/src/application.css';
const root=createRoot(document.body.appendChild(document.createElement('div')));
let revision=0;
window.show=(key='builtin:caelis',clip='scan',count=500)=>{
 acceptAppearance({revision:++revision,key,selection:{character:key,avatar:'follow'},model:'',avatar:key.includes('whale')?'/portraits/whale-girl-maid-v1/poster.png':''});
 root.render(<><div style={{display:'flex'}}><BotAvatar animate clip={clip}/><BotAvatar animate clip={clip}/></div>
 <section>{Array.from({length:count},(_,i)=><div key={i} style={{display:'flex'}}><BotAvatar/></div>)}</section></>);
};
window.hidePortrait=()=>root.render(null);
