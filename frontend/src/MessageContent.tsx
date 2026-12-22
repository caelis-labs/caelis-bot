import { Children, createContext, isValidElement, lazy, memo, Suspense, useContext, useEffect, useMemo, useState, type ReactNode } from 'react';
import { CopyIcon } from '@phosphor-icons/react/dist/csr/Copy';
import Markdown, {type ExtraProps, type Options} from 'react-markdown';
import remarkGfm from 'remark-gfm';
import { CheckIcon } from './SettingsIcons';
import { backend, desktop } from './desktop';
import {isHTMLDocument} from './document-format';
import { cleanMediaLabel, messageURL } from './message-url';
import { useI18n } from './i18n';
import { useStreamingText } from './use-streaming-text';
import { fencedCode, messageChunks, remarkCodeFences } from './markdown-chunks';
import { remarkMessageMath } from './markdown-math';
import { inlineReceiptKeys, remarkChatA2ui } from './chat-a2ui-markdown';
import { ChatA2uiAttachment } from './ChatA2uiAttachment';
import { ChatA2uiBlock } from './ChatA2uiBlock';
import { ChatA2uiReply } from './chat-a2ui-submit';
import { ChatActionMenu, useChatMenu } from './ChatActionMenu';
import { ArtifactLink } from './ArtifactLink';
import { MessageImage } from './MediaMessage';
import type { ChatLink } from './backend/contract';

export function CopyText({text,label,report}:{text:string;label?:string;report:(error:string)=>void}) {
 const {t} = useI18n();
 const [copied,setCopied]=useState(false);
 const effectiveLabel = label ?? t('chat.copyMessage');
 useEffect(()=>{if(!copied)return;const timer=window.setTimeout(()=>setCopied(false),1800);return()=>window.clearTimeout(timer);},[copied]);
 const copy=async()=>{
  try { await desktop('CopyText',text);setCopied(true); }
  catch {report(t('chat.copyFailed'));}
 };
 return <button type="button" className="copy-text" aria-label={copied?t('chat.copied'):effectiveLabel} title={copied?t('chat.copied'):effectiveLabel} onClick={()=>void copy()} onBlur={()=>setCopied(false)}>
  {copied?<CheckIcon size={15} weight="bold" aria-hidden="true"/>:<CopyIcon size={15} aria-hidden="true"/>}
 </button>;
}
function plain(children:ReactNode):string {
 return Children.toArray(children).map(c=>isValidElement<{children?:ReactNode}>(c)?plain(c.props.children):String(c)).join('');
}
function ExternalLink({url,children,report}:{url?:string;children:ReactNode;report:(error:string)=>void}) {
 const {t} = useI18n();
 const {anchor,trigger,close}=useChatMenu();
 const safe=messageURL(url??'');
 if(!safe)return <span>{children}</span>;
 const open=()=>void backend('OpenMessageLink',safe).catch(()=>report(t('chat.openLinkFailed')));
 const copy=()=>void desktop('CopyText',safe).catch(()=>report(t('chat.copyFailed')));
 return <>
  <button type="button" role="link" className="message-link" title={safe} onClick={open} {...trigger}>{children}</button>
  {anchor&&<ChatActionMenu anchor={anchor} label={t('chat.linkActions')} close={close} actions={[
   {label:t('chat.openLink'),run:open},
   {label:t('chat.copyLink'),run:copy},
  ]}/>}
 </>;
}
type A2uiState = 'receiving' | 'final';

function A2uiSlot({node}: ExtraProps) {
 const {source, body, closed, receiving, permitted} = node?.properties ?? {};
 const {start, receiptKey} = useContext(MarkdownChunkContext);
 const offset = node?.position?.start.offset;
 if (typeof source !== 'string' || typeof body !== 'string') return null;
 return <ChatA2uiBlock source={source} body={body} closed={closed === true} receiving={receiving === true} permitted={permitted === true} replyKey={offset === undefined ? undefined : receiptKey?.(start + offset)}/>;
}

function decodedDestination(url: string) {
 try { return decodeURIComponent(url); } catch { return url; }
}

function localImageDestination(url: string, image: boolean) {
 const decoded=decodedDestination(url);
 if(/^(?:#|\/\/|\\\\)/.test(decoded))return false;
 if(/^[a-z][a-z0-9+.-]*:/i.test(decoded)&&!/^file:\/\/\//i.test(decoded)&&!(/^[a-z]:[/\\]/i.test(decoded)))return false;
 return decoded!==''&&(image||/\.(png|jpe?g|gif|webp|avif|svg|bmp|tiff?|heic)$/i.test(decoded));
}

const unavailableImage='#chat-image-unavailable';
const unavailableCard='#chat-card-unavailable';

function linkTargetOf(href: unknown, links?: ChatLink[]) {
 const match = typeof href === 'string' && href.match(/^#chat-file-(\d+)$/);
 return match ? links?.[Number(match[1])] : undefined;
}

type MarkdownChunkContextValue = {
 source: string;
 start: number;
 receiptKey?: (offset: number) => string;
 a2ui?: A2uiState;
 replyKey?: string;
 report: (error: string) => void;
 links?: ChatLink[];
};

const MarkdownChunkContext = createContext<MarkdownChunkContextValue>({ source: '', start: 0, report: () => {} });

function MarkdownLink({href, label, image=false}:{href: string|undefined; label: ReactNode; image?: boolean}) {
 const {t} = useI18n();
 const {report, links} = useContext(MarkdownChunkContext);
 const target = linkTargetOf(href, links);
 const rawLabel = plain(label);
 if(target?.image){
  const display = cleanMediaLabel(rawLabel, target.file.name || t('chat.imageOpen')) || t('chat.imageOpen');
  const caption=display===target.file.name||display!==rawLabel.trim()?undefined:display;
  return <MessageImage key={target.image.id} value={target.image} label={display} caption={caption} inline report={report}/>;
 }
 if(href===unavailableImage || target && !target.file.id && localImageDestination(target.destination,image)){
  const display = cleanMediaLabel(rawLabel, target?.file.name ?? '');
  return <span className="message-media-label">{display || label}</span>;
 }
 if(target)return <ArtifactLink key={target.file.id} file={target.file} label={label} report={report}/>;
 return <ExternalLink key={href} url={href} report={report}>{label}</ExternalLink>;
}

function MarkdownParagraph({node,children}: React.ComponentProps<'p'> & ExtraProps) {
 const {a2ui, replyKey, links} = useContext(MarkdownChunkContext);
 const child = node?.children.length === 1 ? node.children[0] : undefined;
 const target = child?.type === 'element' && child.tagName === 'a' ? linkTargetOf(child.properties.href, links) : undefined;
 if (a2ui && child?.type === 'element' && child.properties.href === unavailableCard) return null;
 if (a2ui && child?.type === 'text' && /^\[[^\]\n]*\]\([^\n)]*\.a2ui(?:#[^\n)]*)?$/i.test(child.value)) return null;
 if (a2ui && target?.file.a2ui) {
  if (a2ui !== 'final') return null;
  return <ChatA2uiAttachment key={target.file.id} file={target.file} replyKey={replyKey}/>;
 }
 return <p>{children}</p>;
}

function MarkdownAnchor({href,children,node}:React.ComponentProps<'a'> & ExtraProps) {
 const {links}=useContext(MarkdownChunkContext);
 const target=linkTargetOf(href,links);
 if(target&&isHTMLDocument(target.file.name)){
  // [![Title](screenshot.png)](prototype.html) binds two existing citations.
  const child=node?.children.length===1?node.children[0]:undefined;
  const img=child?.type==='element'&&child.tagName==='img'?child.properties:undefined;
  const preview=linkTargetOf(img?.src,links)?.image;
  const title=cleanMediaLabel(typeof img?.alt==='string'?img.alt:plain(children),target.file.name);
  return <ArtifactLink key={target.file.id} file={target.file} label={title} previewID={preview?.unavailable?undefined:preview?.id}/>;
 }
 return <MarkdownLink href={href} label={children}/>;
}

function MarkdownImage({src,alt}:React.ComponentProps<'img'>) {
 const {t} = useI18n();
 // A Markdown image can only preview bytes from its message's retained handles.
 return <MarkdownLink href={typeof src==='string'?src:undefined} label={alt||t('chat.imageOpen')} image/>;
}

const MessageMath = lazy<React.FC<{source: string}>>(() => import('./MessageMath').catch(() => ({default: ({source}) => source})));
const Diagram = lazy(() => import('./MermaidDiagram').then(m=>({default:m.MermaidDiagram}))
 .catch(()=>({default:({fallback}:{fallback:ReactNode})=><>{fallback}</>})));
const MessageCode = lazy<React.FC<{language: string; text: string}>>(() => import('./message-code').catch(() => ({default: ({text}) => text})));

function MarkdownMath({node}: ExtraProps) {
 const source = node?.properties.source;
 if (typeof source !== 'string') return null;
 if (source.length > 8192) return source;
 return <Suspense fallback={source}><MessageMath source={source}/></Suspense>;
}

function MarkdownPre({node,children}:React.ComponentProps<'pre'> & ExtraProps) {
 const {t} = useI18n();
 const {report,source} = useContext(MarkdownChunkContext);
 const {anchor,trigger,close}=useChatMenu();
 const raw = node?.position ? source.slice(node.position.start.offset, node.position.end.offset) : '';
 const {text, closed} = fencedCode(raw, plain(children), node);
 const label=t('chat.copyCode');
 const className = isValidElement<{className?: string}>(children) ? children.props.className : undefined;
 const language = className?.match(/^language-([\w+#.-]+)$/)?.[1].toLowerCase();
 // Keep the copy path independent of token spans. Defer work on a growing fence.
 const highlight = language && language !== 'mermaid' && closed && text.length <= 32768;
 const copy = <CopyText text={text} label={label} report={report}/>;
 const block = <div className="code-block">
  {copy}
  <pre tabIndex={0} {...trigger}>{highlight ? <code className={className}>
   <Suspense fallback={text}><MessageCode language={language} text={text}/></Suspense>
  </code> : children}</pre>
  {anchor&&<ChatActionMenu anchor={anchor} label={label} close={close} actions={[
   {label,run:()=>void desktop('CopyText',text).catch(()=>report(t('chat.copyFailed')))},
  ]}/>}
 </div>;
 if (!closed || language !== 'mermaid') return block;
 return <Suspense fallback={block}><Diagram source={text} fallback={block} copy={copy}/></Suspense>;
}

function MarkdownTable({children}:React.ComponentProps<'table'>) {
 return <div className="message-table" tabIndex={0}><table>{children}</table></div>;
}

// Keep component identities stable across streamed renders so React updates
// existing paragraphs in place instead of unmounting them mid-scroll.
const markdownComponents = {
 'chat-a2ui-block': A2uiSlot,
 'chat-math': MarkdownMath,
 p: MarkdownParagraph,
 a: MarkdownAnchor,
 img: MarkdownImage,
 pre: MarkdownPre,
 table: MarkdownTable,
};

const MarkdownChunk=memo(function MarkdownChunk({source,start,receiptKey,report,a2ui,blockOffset,links}:MarkdownChunkContextValue & {blockOffset:number}) {
 const plugins: Options['remarkPlugins'] = [remarkGfm, remarkCodeFences, [remarkMessageMath, source]];
 if (a2ui) plugins.push([remarkChatA2ui, {source, receiving: a2ui === 'receiving', blockOffset}]);
 const replyKey = useContext(ChatA2uiReply);
 const scopedLinks = new Map(links?.map((link,index)=>[decodedDestination(link.destination),index] as const));
 const transformURL:NonNullable<Options['urlTransform']> = (url,attribute) => {
  const external=messageURL(url);
  if(external)return external;
  const destination = decodedDestination(url);
  const index = scopedLinks.get(destination);
  // Suppress unbound card paragraphs without granting a path a file handle.
  if (a2ui && index === undefined && attribute === 'href' && /\.a2ui(?:#.*)?$/i.test(destination)) return unavailableCard;
  return index === undefined
   ? (localImageDestination(url,attribute==='src')?unavailableImage:'')
   : `#chat-file-${index}`;
 };
 const chunkContext = useMemo(() => ({source, start, receiptKey, a2ui, replyKey, report, links}), [source, start, receiptKey, a2ui, replyKey, report, links]);
 return <MarkdownChunkContext.Provider value={chunkContext}>
  <Markdown skipHtml remarkPlugins={plugins} urlTransform={transformURL} components={markdownComponents}>{source}</Markdown>
 </MarkdownChunkContext.Provider>;
});
export const MessageContent=memo(function MessageContent({text,report,animate=false,a2ui,links}:{text:string;report:(error:string)=>void;animate?:boolean;a2ui?:A2uiState;links?:ChatLink[]}) {
 const shown=useStreamingText(text,animate);
 const chunks=useMemo(()=>messageChunks(shown, !!a2ui),[shown,a2ui]);
 const reply = useContext(ChatA2uiReply);
 const receiptKey = useMemo(() => reply && a2ui === 'final' && text.includes('<a2ui>')
  ? inlineReceiptKeys(reply, text) : undefined, [reply, a2ui, text]);
 return <div className="markdown-body">{chunks.map(({source,start,blockOffset},index)=>
  <MarkdownChunk key={index} source={source} start={start} receiptKey={receiptKey} report={report} a2ui={a2ui} blockOffset={blockOffset} links={links}/>
 )}</div>;
});
