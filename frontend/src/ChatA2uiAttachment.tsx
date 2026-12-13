import {useContext, useEffect, useState} from 'react';
import type {Artifact} from './backend/contract';
import {ArtifactLink} from './ArtifactLink';
import {A2uiFailure, ChatA2uiBlock, ChatA2uiMount} from './ChatA2uiBlock';
import {recoverRead} from './read-recovery';
import {desktop} from './desktop';
import {isLocalChatFile} from './message-url';

export type ArtifactPreview = {text: string; truncated: boolean};

export function ChatA2uiAttachment({file, replyKey, report}: {
 file: Artifact; replyKey?: string; report: (message: string) => void;
}) {
 const visible = useContext(ChatA2uiMount);
 const [preview, setPreview] = useState<ArtifactPreview | null>();
 useEffect(() => {
  if (!visible || !file.id || preview) return;
  let active = true;
  const method = isLocalChatFile(file.id) ? 'PreviewLocalChatA2UI' : 'PreviewArtifact';
  void recoverRead(() => desktop<ArtifactPreview>(method, file.id)).then(
   value => { if (active) setPreview(value); },
   () => { if (active) setPreview(null); },
  );
  return () => { active = false; };
 }, [file.id, preview, visible]);

 return <div className="chat-a2ui-file markdown-body">
  {file.id ? <ArtifactLink file={file} report={report}/> : <span>{file.name}</span>}
  {(!file.id || preview === null || preview?.truncated) && visible && <A2uiFailure attachment/>}
  {preview && !preview.truncated && <ChatA2uiBlock source={preview.text} body={preview.text}
   permitted closed receiving={false} replyKey={replyKey && JSON.stringify([replyKey, 'file', file.id])}/>}
 </div>;
}
