import {useContext, useEffect, useState} from 'react';
import type {Artifact} from './backend/contract';
import {ArtifactLink} from './ArtifactLink';
import {A2uiFailure, ChatA2uiBlock, ChatA2uiMount} from './ChatA2uiBlock';
import {CardSlot} from './ChatA2uiViewport';
import {recoverRead} from './read-recovery';
import {desktop} from './desktop';
import {isLocalChatFile} from './message-url';

export type ArtifactPreview = {text: string; truncated: boolean};

// Trigger the owned read only once the slot approaches the viewport. The
// attachment retains the result across scrolling, including an in-flight read.
function RequestPreview({request}: {request: (value: boolean) => void}) {
 useEffect(() => request(true), [request]);
 return null;
}

export function ChatA2uiAttachment({file, replyKey, report}: {
 file: Artifact; replyKey?: string; report: (message: string) => void;
}) {
 const visible = useContext(ChatA2uiMount);
 const [requested, request] = useState(false);
 const [preview, setPreview] = useState<ArtifactPreview | null>();
 useEffect(() => {
  if (!requested || !file.id) return;
  let active = true;
  const method = isLocalChatFile(file.id) ? 'PreviewLocalChatA2UI' : 'PreviewArtifact';
  void recoverRead(() => desktop<ArtifactPreview>(method, file.id)).then(
   value => { if (active) setPreview(value); },
   () => { if (active) setPreview(null); },
  );
  return () => { active = false; };
 }, [file.id, requested]);

 return <div className="chat-a2ui-file markdown-body">
  {file.id ? <ArtifactLink file={file} report={report}/> : <span>{file.name}</span>}
  <CardSlot active={visible} key={file.id}>
   {!file.id || preview === null || preview?.truncated ? <A2uiFailure attachment/> :
    preview ? <ChatA2uiBlock source={preview.text} body={preview.text}
     permitted closed receiving={false} replyKey={replyKey && JSON.stringify([replyKey, 'file', file.id])}/> :
    <RequestPreview request={request}/>}
  </CardSlot>
 </div>;
}
