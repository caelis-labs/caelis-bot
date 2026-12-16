import {fromMarkdown, type Extension as MarkdownExtension} from 'mdast-util-from-markdown';
import remarkGfm from 'remark-gfm';
import remarkParse from 'remark-parse';
import {unified} from 'unified';
import {legacyReceiptChunks} from './markdown-chunks.ts';
import type {Construct, Extension, State} from 'micromark-util-types';
import {chatA2uiEnvelope, chatA2uiOpen, partialChatA2uiOpen} from './chat-a2ui-envelope.ts';

declare module 'micromark-util-types' {
 interface TokenTypeMap {
  chatA2ui: 'chatA2ui';
  chatA2uiLine: 'chatA2uiLine';
 }
}

function chatA2uiSyntax(source: string, receiving: boolean): Extension {
 const block: Construct = {
  name: 'chatA2ui',
  concrete: true,
  tokenize(effects, ok, nok) {
   // CommonMark owns code spans, code blocks, containers and other HTML.
   const {column, offset} = this.now();
   if (this.interrupt || column !== 1) return nok;
   const rest = source.slice(offset);
   const line = rest.split(/[\r\n]/, 1)[0];
   const open = chatA2uiOpen.test(line);
   if (!open && !(line.length === rest.length && partialChatA2uiOpen.test(line))) return nok;
   const range = open ? chatA2uiEnvelope(source, offset) : {end: source.length, close: undefined};
   // An interrupted final answer may resume with an ordinary sentence.
   // Only return a whole plain suffix after a blank line. Never expose a
   // growing definition or reinterpret any of its syntax as Markdown.
   if (!receiving && open && range.close === undefined) {
    const region = source.slice(offset, range.end);
    const boundary = region.trimEnd().search(/\r?\n[ \t]*\r?\n(?=\p{L}[\p{L}\p{M}\p{N} \t，。！？、：,.!?’'“”]*$)/u);
    if (boundary >= 0) range.end = offset + region.indexOf('\n', boundary) + 1;
   }
   const end = range.close === undefined && range.end < source.length
    ? range.end - (source.slice(range.end - 2, range.end) === '\r\n' ? 2 : 1)
    : range.end;
   const finished = (code: Parameters<State>[0]) => code === null || this.now().offset >= end;
   const lineEnd = (code: Parameters<State>[0]) => code === -5 || code === -4 || code === -3;
   const finish: State = code => {
    effects.exit('chatA2ui');
    return ok(code);
   };
   const next: State = code => {
    if (finished(code)) return finish(code);
    if (lineEnd(code)) {
     effects.enter('lineEnding');
     effects.consume(code);
     effects.exit('lineEnding');
     return next;
    }
    effects.enter('chatA2uiLine');
    return consume(code);
   };
   const consume: State = code => {
    if (finished(code) || lineEnd(code)) {
     effects.exit('chatA2uiLine');
     return next(code);
    }
    effects.consume(code);
    return consume;
   };
   return code => {
    effects.enter('chatA2ui');
    return next(code);
   };
  },
 };
 return {flow: {60: block}};
}

function markdownExtension(source: string, receiving: boolean, blockOffset: number): MarkdownExtension {
 let count = blockOffset;
 return {
  enter: {
   chatA2ui(token) {
    const start = token.start.offset;
    const raw = source.slice(start, token.end.offset);
    const close = chatA2uiEnvelope(raw, 0).close;
    const body = close === undefined ? '' : raw.slice('<a2ui>'.length, close).trim();
    this.enter({type: 'thematicBreak', data: {hName: 'chat-a2ui-block',
     hProperties: {source: raw, body, closed: close !== undefined, receiving, permitted: true, ordinal: count++}}}, token);
   },
  },
  exit: {chatA2ui(token) { this.exit(token); }},
 };
}

type ParserData = {micromarkExtensions?: Extension[]; fromMarkdownExtensions?: MarkdownExtension[]};

export function remarkChatA2ui(this: {data(): object}, {source, receiving = false, blockOffset = 0}: {source: string; receiving?: boolean; blockOffset?: number}) {
 const data = this.data() as ParserData;
 (data.micromarkExtensions ??= []).push(chatA2uiSyntax(source, receiving));
 (data.fromMarkdownExtensions ??= []).push(markdownExtension(source, receiving, blockOffset));
}

// Only the first six legacy slots could submit. Within a chunk the original
// parser counted real blocks, but across chunks it counted every candidate line,
// even literal examples. Match by source position, never by display ordinal.
export function inlineReceiptKeys(reply: string, text: string) {
 const legacy = new Map<number, number>();
 let base = 0;
 for (const {source, start} of legacyReceiptChunks(text)) {
  const candidates = source.match(/^<a2ui>[ \t]*\r?$/gm);
  if (!candidates) continue;
  // Keep the original remark pipeline. A GFM table can end directly at
  // a card opener that plain CommonMark treats as paragraph text.
  const tree = unified().use(remarkParse).use(remarkGfm)
   .use(remarkChatA2ui, {source, blockOffset: base}).parse(source);
  for (const node of tree.children) {
   const offset = node.position?.start.offset;
   const ordinal = node.data?.hProperties?.ordinal;
   if (node.data?.hName === 'chat-a2ui-block' && offset !== undefined && typeof ordinal === 'number' && ordinal < 6) {
    legacy.set(start + offset, ordinal);
   }
  }
  base += candidates.length;
  if (base >= 6) break;
 }
 return (offset: number) => {
  const ordinal = legacy.get(offset);
  return JSON.stringify(ordinal === undefined ? [reply, 'inline-v2', offset] : [reply, ordinal]);
 };
}

// Used by the pet bubble before text reveal, so animation never exposes DSL.
// Slice around the Markdown nodes to preserve literal examples and definitions.
export function readableChatReply(source: string, receiving: boolean, placeholder: string): string {
 if (!/^<a2/m.test(source)) return source;
 const tree = fromMarkdown(source, {extensions: [chatA2uiSyntax(source, receiving)], mdastExtensions: [markdownExtension(source, receiving, 0)]});
 let offset = 0, prose = '';
 for (const node of tree.children) {
  if (node.data?.hName !== 'chat-a2ui-block' || !node.position) continue;
  prose += source.slice(offset, node.position.start.offset);
  offset = node.position.end.offset ?? offset;
 }
 if (!offset) return source;
 prose = (prose + source.slice(offset)).replace(/^[\r\n]+|[\r\n]+$/g, '');
 return prose.trim() ? prose : (receiving ? '' : placeholder);
}
