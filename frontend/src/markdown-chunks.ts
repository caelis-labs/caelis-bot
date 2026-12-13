import type {Extension as MarkdownExtension} from 'mdast-util-from-markdown';
import type {Element} from 'hast';
import {chatA2uiEnvelope, chatA2uiOpen, partialChatA2uiOpen} from './chat-a2ui-envelope.ts';
import {displayMathEnd} from './markdown-math.ts';

// Bound the work done when a long reply grows. A completed chunk never changes
// on an append, so React can keep its parsed Markdown and DOM in place.
// Split only at top-level blank lines; constructs that can span those lines
// stay together. Reference definitions can affect earlier blocks, so they use
// the original whole-message parser.
const targetSize = 3072;
const referenceDefinition = /^ {0,3}\[[^\]\n]+\]:/m;
const htmlBlock = /^ {0,3}(?:<!--|<\/?[A-Za-z][\w-]*(?:[ \t/>]|$))/m;
const listItem = /^ {0,3}(?:[-+*]|\d+[.)])[ \t]+/;
const heading = /^#{1,6}(?:[ \t]|$)/;
const fenceMarker = /^ {0,3}(`{3,}|~{3,})/;

// Only CommonMark knows whether a marker closes the current container's fence.
// At the closing token, the compiler is buffering a fragment inside the code node.
export function remarkCodeFences(this: {data(): object}) {
 const data = this.data() as {fromMarkdownExtensions?: MarkdownExtension[]};
 (data.fromMarkdownExtensions ??= []).push({enter: {
  codeFencedFence() {
   if (!this.data.flowCodeInside) return;
   const code = this.stack.at(-2);
   if (code?.type === 'code') code.data = {hProperties: {'data-fence-closed': true}};
  },
 }});
}

// Markdown removes the container indentation but adds a synthetic final LF to
// code. Preserve the real line ending (or unfinished last line) when copying.
export function fencedCode(source: string, text: string, node?: Element) {
 const marker = source.match(fenceMarker)?.[1];
 const first = source.search(/[\r\n]/);
 if (!marker || first < 0) return {text, closed: false};
 const last = Math.max(source.lastIndexOf('\n'), source.lastIndexOf('\r'));
 const code = node?.children[0];
 const closed = code?.type === 'element' && code.properties['data-fence-closed'] === true;
 const body = source.slice(first + (source[first] === '\r' && source[first + 1] === '\n' ? 2 : 1), closed ? last + 1 : undefined);
 const ending = body.match(/(?:\r?\n|\r)$/)?.[0] ?? '';
 return {text: text.replace(/\n$/, '') + ending, closed};
}

function independent(previous: string, next: string): boolean {
 if (heading.test(next)) return true;
 if (/^[ \t>]/.test(previous) || /^[ \t>]/.test(next)) return false;
 if (listItem.test(previous) || listItem.test(next)) return false;
 return true;
}

export function markdownChunks(text: string, chatA2ui = false): string[] {
 return messageChunks(text, chatA2ui).map(chunk => chunk.source);
}

export function messageChunks(text: string, chatA2ui = false) {
 return splitChunks(text, chatA2ui, false);
}

// The pre-math splitter defined the persisted Form request namespace. Keep its
// boundaries independent of later rendering rules, including malformed fences.
export function legacyReceiptChunks(text: string) {
 return splitChunks(text, true, true);
}

function splitChunks(text: string, chatA2ui: boolean, legacy: boolean) {
 const whole = [{source: text, start: 0, blockOffset: 0}];
 if (text.length <= targetSize || referenceDefinition.test(text) || !chatA2ui && htmlBlock.test(text)) return whole;
 const chunks: typeof whole = [];
 let blockOffset = 0, blocks = 0;
 let start = 0, lineStart = 0, previous = '', boundary = 0;
 let fence = '', fenceLength = 0;
 while (lineStart < text.length) {
  const end = text.indexOf('\n', lineStart);
  const lineEnd = end < 0 ? text.length : end;
  const line = text.slice(lineStart, lineEnd).replace(/\r$/, '');
  const blank = line.trim() === '';
  if (!fence && !blank && boundary && boundary - start >= targetSize && independent(previous, line)) {
   chunks.push({source: text.slice(start, boundary), start, blockOffset});
   start = boundary;
   blockOffset = blocks;
  }
  if (chatA2ui && !fence && (chatA2uiOpen.test(line) || end < 0 && (partialChatA2uiOpen.test(line) || line === '<a'))) {
   if (lineStart && !boundary) return whole; // Keep CommonMark's paragraph context.
   // Count the envelopes already recognized by this scan. Literal examples
   // inside fences never advance the next chunk's reply ordinal.
   blocks++;
   const envelope = chatA2uiEnvelope(text, lineStart);
   const after = text.indexOf('\n', envelope.end);
   if (envelope.close === undefined) {
    // A recovery boundary starts another Markdown block on its own line.
    if (envelope.end >= text.length) break;
    lineStart = envelope.end;
    boundary = lineStart;
   } else {
    if (after < 0) break;
    lineStart = after + 1;
    boundary = 0;
   }
   previous = line;
   continue;
  }
  if (!legacy && !fence && /^ {0,3}(?:\$\$|\\\[)/.test(line)) {
   const close = displayMathEnd(text, lineStart + line.search(/\S/));
   if (close >= 0) {
    lineStart = close + (text[close] === '\r' ? 2 : 1);
    previous = line;
    boundary = 0;
    continue;
   }
   // Do not commit a split inside an unfinished streamed display.
   if (/^ {0,3}(?:\$\$|\\\[)\s*$/.test(line)) break;
  }
  if (chatA2ui && !fence && htmlBlock.test(line)) return whole;
  if (!blank) boundary = 0;
  const marker = line.match(fenceMarker)?.[1];
  if (marker) {
   if (!legacy && !fence && marker[0] === '`' && line.slice(line.indexOf(marker) + marker.length).includes('`')) return whole;
   if (!fence) { fence = marker[0]; fenceLength = marker.length; }
   else if (marker[0] === fence && marker.length >= fenceLength && line.slice(line.indexOf(marker) + marker.length).trim() === '') { fence = ''; fenceLength = 0; }
  }
  if (!fence && blank && end >= 0) boundary = end + 1;
  if (!blank) previous = line;
  lineStart = lineEnd + 1;
 }
 chunks.push({source: text.slice(start), start, blockOffset});
 return chunks;
}
