import {useEffect, useState} from 'react';
import type {Artifact} from './backend/contract';
import {ArtifactLink} from './ArtifactLink';
import {ChatA2uiContent, ChatA2uiSlot} from './ChatA2uiBlock';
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
 const [requested, request] = useState(false);
 const [preview, setPreview] = useState<ArtifactPreview | null>();
 useEffect(() => {
  if (!requested || !file.id) return;
  let active = true;
  const method = isLocalChatFile(file.id) ? 'PreviewLocalChatA2UI' : 'PreviewArtifact';
  void recoverRead(() => desktop<ArtifactPreview>(method, file.id)).then(
   value => { if (active) setPreview(typeof value?.text === 'string' && value.text.trim() && !value.truncated ? value : null); },
   () => { if (active) setPreview(null); },
  );
  return () => { active = false; };
 }, [file.id, requested]);

 if (!file.id || preview === null) return null;
 return <ChatA2uiSlot file key={file.id}>
  {preview ? <ChatA2uiContent source={preview.text} body={preview.text} receiving={false}
   header={<ArtifactLink file={file} report={report}/>}
   replyKey={replyKey && JSON.stringify([replyKey, 'file', file.id])}/> :
   <RequestPreview request={request}/>}
 </ChatA2uiSlot>;
}
