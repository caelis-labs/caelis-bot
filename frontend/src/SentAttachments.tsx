import type {Artifact,MediaPresentation} from './backend/contract';
import {ArtifactLink} from './ArtifactLink';
import {MessageImage} from './MediaMessage';
import {isLocalChatFile,isPreviewImageName} from './message-url';

// A file extension does not make an ordinary upload ID a media handle.
function hasImagePreview(file:Artifact):boolean{
 return (isLocalChatFile(file.id)||file.id.startsWith('task-file:'))&&isPreviewImageName(file.name);
}

export function SentAttachments({files,media,report}:{files?:Artifact[]|null;media?:MediaPresentation;report:(message:string)=>void}){
 const attachments=files??[];
 const entries=[
  ...(media?.images??[]).map(image=>({id:image.id,node:<MessageImage key={image.id} value={image} attachment report={report}/> })),
  ...attachments.map((file,index)=>({id:file.id,node:file.id&&hasImagePreview(file)
   ?<MessageImage key={file.id} value={{...file,width:0,height:0}} attachment report={report}/>
   :<ArtifactLink key={file.id||index} file={file} report={report} attachment/>})),
 ];
 if(!entries.length)return null;
 const order=new Map(media?.attachmentOrder?.map((id,index)=>[id,index]));
 entries.sort((a,b)=>(order.get(a.id)??Infinity)-(order.get(b.id)??Infinity));
 return <div className={attachments.length?'sent-files':'media-grid'}>{entries.map(({node})=>node)}</div>;
}
