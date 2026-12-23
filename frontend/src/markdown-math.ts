import type {Extension as MarkdownExtension} from 'mdast-util-from-markdown';
import type {Construct, Extension, State} from 'micromark-util-types';

declare module 'micromark-util-types' {
 interface TokenTypeMap {
  chatMath: 'chatMath';
  chatMathLine: 'chatMathLine';
 }
}

function priceWithSuffix(value: string): boolean {
 // A coefficient and uppercase variables (2 AB) look like a bare price.
 // Require a familiar dollar marker when there is no other prose or parenthesis.
 const bare = /^\d[\d,.]*\s+([A-Z]+)$/.exec(value);
 if (bare) return /^(?:US|CA|AU|NZ|HK|SG|TW|NT)D?$/.test(bare[1]);
 return /^\d[\d,.]*[\s(（][\p{L}\s(（]*[A-Z]{2,3}$/u.test(value);
}

function hasAutolink(value: string): boolean {
 if (!/(?:https?:\/\/|www\.)/i.test(value)) return false;
 // Ignore URLs inside TeX arguments, including nested groups and escaped braces.
 let depth = 0;
 const tokens = /\\[{}\\]|\\[a-z]+\s*\{|\}\s*\{|[{}]|https?:\/\/|www\./gi;
 for (const match of value.matchAll(tokens)) {
  const token = match[0];
  if (token.startsWith('\\')) {
   if (/^\\[a-z]/i.test(token)) depth++;
  } else if (token === '{') {
   if (depth) depth++;
  } else if (token.startsWith('}')) {
   if (depth && token === '}') depth--;
  } else if (!depth && match.index) {
   // Micromark blocks HTTP(S) only after ASCII letters. The GFM text
   // transform recognizes www after whitespace, punctuation or symbols.
   const before = value[match.index - 1];
   if (/^www/i.test(token) ? /[\s\p{P}\p{S}]/u.test(before) : !/[a-z]/i.test(before)) return true;
  }
 }
 return false;
}

// Match against the original input, before CommonMark consumes backslash escapes.
// Only display blocks may cross blank lines. Never look through a code or card boundary.
function mathEnd(source: string, start: number, block: boolean): number {
 const pair = source.slice(start, start + 2);
 const close = pair === '\\[' ? '\\]' : pair === '$$' ? '$$' : pair === '\\(' ? '\\)' : '$';
 const dollar = close === '$';
 const body = start + close.length;
 if (dollar && (source[start] !== '$' || /[\s$]/.test(source[body] ?? '') || /[\w$]/.test(source[start - 1] ?? ''))) return -1;
 // Keep path components literal, but a slash following a closed formula is division.
 const before = source.slice(Math.max(0, start - 128), start);
 if (!block && !/(?:\$|\\\))\/$/.test(before) && /(?:[a-z]:|[/\\])[\p{L}\p{N}_./\\-]*$/iu.test(before)) return -1;
 if (dollar && /^\d[\d,.]*[,;:]\s/.test(source.slice(body, body + 64))) return -1;
 for (let i = body; i < source.length; i++) {
  const ch = source[i];
  if (ch === '`' || source.startsWith('~~~', i) || source.startsWith('<a2ui>', i)) return -1;
  // An unmatched opener in prose must not capture a dollar inside a link target.
  if (!block && ch === ']' && (source[i + 1] === '(' || source[i + 1] === '[')) return -1;
  if (ch === '\n' || ch === '\r') {
   if (!block) return -1;
   continue;
  }
  if (source.startsWith(close, i)) {
   const value = source.slice(body, i);
   if (!value.trim()) return -1;
   // A price can also precede a real formula without a space in Chinese prose.
   if (dollar && (/\s/.test(source[i - 1]) || /[\w$]/.test(source[i + 1] ?? '') ||
    /^\d[\d,.]*[，。！？、；：]/.test(value))) return -1;
   // Keep shell command and parameter expansions literal (e.g. $HOME ... "$(mktemp -d)" or "${VAR}").
   if (dollar && (source[i + 1] === '(' || source[i + 1] === '{')) return -1;
   // Leave links to Markdown, including a dollar before the label closes.
   if (dollar && hasAutolink(value)) return -1;
   if (dollar && /^\d/.test(value) && value.lastIndexOf('[') > value.lastIndexOf(']')) return -1;
   if (dollar && priceWithSuffix(value)) return -1;
   return i + close.length;
  }
  if (ch === '\\') {
   if (source.startsWith(pair, i) && !dollar) return -1;
   if (source[i + 1] !== '\n' && source[i + 1] !== '\r') i++;
  }
 }
 return -1;
}

// Shared with the streaming chunker so both agree on the exact extent of a block.
export function displayMathEnd(source: string, start: number): number {
 if (!source.startsWith('$$', start) && !source.startsWith('\\[', start)) return -1;
 const end = mathEnd(source, start, true);
 if (end < 0) return -1;
 let lineEnd = end;
 while (source[lineEnd] === ' ' || source[lineEnd] === '\t') lineEnd++;
 return lineEnd === source.length || /[\r\n]/.test(source[lineEnd]) ? lineEnd : -1;
}

function mathSyntax(source: string, block: boolean): Construct {
 return {
  name: block ? 'chatDisplayMath' : 'chatInlineMath',
  concrete: block,
  tokenize(effects, ok, nok) {
   const {offset, column} = this.now();
   if (block && (column > 4 || !/^ *$/.test(source.slice(offset - column + 1, offset)))) return nok;
   const end = block ? displayMathEnd(source, offset) : mathEnd(source, offset, false);
   // A partial TeX opener should remain legible while the message grows.
   const literal = !block && end < 0 && /^\\[()\[\]]/.test(source.slice(offset, offset + 2));
   if (end < 0 && !literal) return nok;
   const type = literal ? 'data' : 'chatMath';
   const until = literal ? offset + 2 : end;
   // Micromark splices flow events one line at a time, including the final
   // line at EOF. Give each nonempty line its own token and expose every EOL.
   let inLine = false;
   const consume: State = code => {
    const done = this.now().offset >= until;
    const newline = code === -5 || code === -4 || code === -3;
    if (inLine && (done || newline)) {
     effects.exit('chatMathLine');
     inLine = false;
    }
    if (done) {
     effects.exit(type);
     return ok(code);
    }
    if (code === null) return nok(code);
    if (newline) effects.enter('lineEnding');
    else if (block && !inLine) {
     effects.enter('chatMathLine');
     inLine = true;
    }
    effects.consume(code);
    if (newline) effects.exit('lineEnding');
    return consume;
   };
   return code => {
    effects.enter(type);
    return consume(code);
   };
  },
 };
}

type ParserData = {micromarkExtensions?: Extension[]; fromMarkdownExtensions?: MarkdownExtension[]};

export function remarkMessageMath(this: {data(): object}, source: string) {
 if (!/\$|\\[()\[\]]/.test(source)) return;
 const data = this.data() as ParserData;
 const text = mathSyntax(source, false), flow = mathSyntax(source, true);
 (data.micromarkExtensions ??= []).push({text: {36: text, 92: text}, flow: {36: flow, 92: flow}});
 (data.fromMarkdownExtensions ??= []).push({
  enter: {
   chatMath(token) {
    const raw = source.slice(token.start.offset, token.end.offset).trimEnd();
    this.enter({type: 'inlineCode', value: raw, data: {hName: 'chat-math', hProperties: {source: raw}}}, token);
   },
  },
  exit: {chatMath(token) { this.exit(token); }},
 });
}
