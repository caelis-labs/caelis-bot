import {FileIcon} from '@phosphor-icons/react/dist/csr/File';
import {FileTextIcon} from '@phosphor-icons/react/dist/csr/FileText';
import {FileImageIcon} from '@phosphor-icons/react/dist/csr/FileImage';
import {FilePdfIcon} from '@phosphor-icons/react/dist/csr/FilePdf';
import {FileArchiveIcon} from '@phosphor-icons/react/dist/csr/FileArchive';
import {FileAudioIcon} from '@phosphor-icons/react/dist/csr/FileAudio';
import {FileVideoIcon} from '@phosphor-icons/react/dist/csr/FileVideo';
import {isPreviewImageName} from './message-url';
import {useI18n} from './i18n';

export const textFile=(name:string)=>/\.(a2ui|txt|md|markdown|json|jsonl|sql|log|csv|tsv|ya?ml|xml|toml|ini|sh|py|go|swift|js|ts|tsx|css|html)$/i.test(name);

export function AttachmentPreview({name,summary,image=false}:{name:string;summary?:string;image?:boolean}){
 const {t}=useI18n();
 const extension=/\.([a-z0-9]{1,8})$/i.exec(name)?.[1]?.toLowerCase()??'';
 const Icon=image||isPreviewImageName(name)?FileImageIcon:
  textFile(name)?FileTextIcon:extension==='pdf'?FilePdfIcon:
  /^(zip|gz|tar|7z|rar)$/.test(extension)?FileArchiveIcon:
  /^(mp3|wav|aac|m4a|ogg|flac)$/.test(extension)?FileAudioIcon:
  /^(mp4|mkv|mov|avi|webm)$/.test(extension)?FileVideoIcon:FileIcon;
 return <><Icon size={16} aria-hidden="true"/><span className="attachment-excerpt">{summary||(extension?extension.toUpperCase():t('chat.attachmentFile'))}</span></>;
}
