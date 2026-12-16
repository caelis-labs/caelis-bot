import {createRoot} from 'react-dom/client';
import '../frontend/src/application.css';
import {MessageContent} from '../frontend/src/MessageContent';

const root = createRoot(document.querySelector('main')!);
Object.assign(window,{show:(text:string)=>root.render(<MessageContent text={text} report={()=>{}}/>)});
