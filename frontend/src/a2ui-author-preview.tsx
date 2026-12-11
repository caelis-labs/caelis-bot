import {createRoot} from 'react-dom/client';
import {useRef, useState} from 'react';
import {ChatA2uiMediaScope} from './ChatA2uiMediaScope';
import {ChatA2uiBlock} from './ChatA2uiBlock';
import {maxChatSourceBytes} from './chat-a2ui-compile';
import './theme/display';
import './theme/caelis.css';

const embedded = document.getElementById('a2ui-source')?.textContent?.trim();
const decoder = new TextDecoder('utf-8', {fatal: true, ignoreBOM: true});

function AuthorPreview() {
 const [card, setCard] = useState(() => embedded
  ? {body: decoder.decode(Uint8Array.from(atob(embedded), char => char.charCodeAt(0))), revision: 0}
  : undefined);
 const choice = useRef(0);
 const [images, setImages] = useState<File[]>([]);
 const [problem, setProblem] = useState('');
 return <main>
  <label>Open .a2ui file <input type="file" accept=".a2ui" onChange={async event => {
   const file = event.currentTarget.files?.[0];
   event.currentTarget.value = '';
   if (!file) return;
   const revision = ++choice.current;
   try {
    if (file.size > maxChatSourceBytes) throw Error('File is too large.');
    const body = decoder.decode(await file.arrayBuffer());
    if (choice.current !== revision) return;
    setCard({body, revision});
    setProblem('');
   } catch {
    if (choice.current !== revision) return;
    setCard(undefined);
    setProblem('Use a UTF-8 .a2ui file of at most 256 KiB.');
   }
  }}/></label>
  <label>Choose companion images <input type="file" accept="image/*" multiple
   onChange={event => setImages(Array.from(event.currentTarget.files ?? []))}/></label>
  {problem && <p role="alert">{problem}</p>}
  <ChatA2uiMediaScope.Provider value={{authoring:true,files:images}}>
  {card && <div className="markdown-body"><ChatA2uiBlock key={card.revision} source={card.body}
   body={card.body} authoring permitted closed receiving={false}/></div>}
  </ChatA2uiMediaScope.Provider>
 </main>;
}

createRoot(document.getElementById('root')!).render(<AuthorPreview/>);
