import test from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import React from 'react';
import {renderToStaticMarkup} from 'react-dom/server';
import Markdown from 'react-markdown';
import remarkGfm from 'remark-gfm';
import {fencedCode, markdownChunks, messageChunks, remarkCodeFences} from '../frontend/src/markdown-chunks.ts';
import {remarkMessageMath} from '../frontend/src/markdown-math.ts';
import {inlineReceiptKeys, remarkChatA2ui} from '../frontend/src/chat-a2ui-markdown.ts';
import MessageCode from '../frontend/src/message-code.ts';

const section='## 合成标题\n\n一段有 **强调** 的合成文本。\n\n| 列 | 值 |\n| --- | --- |\n| A | B |\n\n';
const render=source=>renderToStaticMarkup(React.createElement(Markdown,{skipHtml:true,remarkPlugins:[remarkGfm]},source));
const normalized=html=>html.replace(/>\n</g,'><');

test('growing long Markdown keeps completed chunks stable and rendered content intact',()=>{
 const original=section.repeat(150);
 const before=markdownChunks(original),after=markdownChunks(original+'\n**流式增量**');
 assert.ok(before.length>1);
 assert.ok(before.every(chunk=>chunk.length<4000));
 assert.deepEqual(after.slice(0,-1),before.slice(0,-1));
 assert.equal(after.join(''),original+'\n**流式增量**');
 assert.equal(normalized(before.map(render).join('')),normalized(render(original)));
});

test('fences, nested lists and reference definitions stay whole across apparent boundaries',()=>{
 const cases=[
  '开头。\n\n'+('```md\n\n## 代码不是标题\n\n````\n\n').repeat(55)+'结尾。',
  ('- 首项\n\n  仍在首项\n\n- 次项\n\n').repeat(70),
  section.repeat(50)+'[来源][ref]\n\n[ref]: https://example.com',
 ];
 for(const source of cases){
  const chunks=markdownChunks(source);
  assert.equal(chunks.join(''),source);
  assert.equal(normalized(chunks.map(render).join('')),normalized(render(source)));
 }
 assert.equal(markdownChunks(cases[2]).length,1);
 assert.equal(markdownChunks(section.repeat(50)+'[ref]:\n https://example.com').length,1);
});

function richMarkdown(source, receiving = false, blockOffset = 0) {
 const formulas = [], cards = [], slots = [];
 const components = {
  'chat-math': ({node}) => { formulas.push(node.properties.source); return 'formula'; },
  'chat-a2ui-block': ({node}) => {
   const {body, ordinal, permitted} = node.properties;
   cards.push(body);
   slots.push({body, ordinal, permitted});
   return 'card';
  },
 };
 const remarkPlugins = [remarkGfm, [remarkMessageMath, source], [remarkChatA2ui, {source, receiving, blockOffset}]];
 const html = renderToStaticMarkup(React.createElement(Markdown, {skipHtml: true, remarkPlugins, components}, source));
 return {html, formulas, cards, slots};
}

test('math reaches the renderer verbatim before escapes, emphasis and GFM processing', () => {
 const formulas = [String.raw`$x_1*x_2*<y$`, String.raw`\(a_{i}+b^2\)`,
  String.raw`\[历史密度=\frac{72小时前的消息数量}{历史区域持续天数}\]`,
  '$$\r\n近期密度=\\frac{最近72小时的消息数量}{3}\r\n$$'];
 const source = `**比较**${formulas[0]}，再看${formulas[1]}。\n\n${formulas[2]}\n${formulas[3]}`;
 for (const live of [true, false]) {
  const view = richMarkdown(source, live);
  assert.deepEqual(view.formulas, formulas);
  assert.match(view.html, /<strong>比较<\/strong>/);
 }
 assert.deepEqual(richMarkdown('表格\n\n|列|\n|---|\n|$x$|').formulas, ['$x$']);
});

test('amounts, literal paths, links, code and card payloads do not become formulas', () => {
 const literal = String.raw`金额 $5 到 $10，$12.99–$20，\$x\$。C:\Data\[x\]\file D:\资料\(foo\) C:\(tmp\) /a/$HOME/$name`;
 assert.deepEqual(richMarkdown(String.raw`仅 $5，再看$\frac{1}{2}$`).formulas, [String.raw`$\frac{1}{2}$`]);
 const shell = 'PLAYWRIGHT_MODULE=$HOME/WorkDir/caelis-labs/tiny-magpie/node_modules/playwright/index.mjs /opt/homebrew/opt/node@24/bin/node script/night-rest-browser.mjs settings "$(mktemp -d)" chrome';
 const shellBraces = 'DIR=$HOME/work "${TMPDIR}"';
 for (const live of [true, false]) {
  const view = richMarkdown(`已验证可用命令 ${shell} 。公式 $x+1$`, live);
  assert.deepEqual(view.formulas, ['$x+1$']);
  assert.ok(view.html.includes(shell.replaceAll('"', '&quot;')), view.html);
  assert.doesNotMatch(view.html, /<em>|<sub>/);
  const bracesView = richMarkdown(`${shellBraces} 公式 $(a+b)$`, live);
  assert.deepEqual(bracesView.formulas, ['$(a+b)$']);
  assert.ok(bracesView.html.includes(shellBraces.replaceAll('"', '&quot;')), bracesView.html);
 }
 const card = 'root = Text("$inside$")';
 const input = [literal, '`$x$ and \\(x\\)`', '```go\nvalue := "$x$"\n```',
  '    $$literal$$', '[report](https://example.com/$key$)', `<a2ui>\n${card}\n</a2ui>`,
  '<script>bad()</script>', '结果是 $x+1$。'].join('\n\n');
 const {html, formulas, cards} = richMarkdown(input);
 assert.deepEqual(formulas, ['$x+1$']);
 assert.deepEqual(cards, [card]);
 assert.ok(html.includes(literal.replaceAll('\\$', '$')));
 assert.match(html, /<code>\$x\$ and /);
 assert.match(html, /href="https:\/\/example.com\/\$key\$"/);
 assert.doesNotMatch(html, /<script|bad\(\)/);
});

test('currency preserves Markdown links and slashes between formulas remain division', () => {
 for (const live of [true, false]) {
  for (const prefix of ['Cost $5, see ', 'Cost $5 see ', 'Pay $12.50 for ', 'See $x and ']) {
   const {html, formulas} = richMarkdown(prefix + '[guide](https://example.org/?item=$) for details.', live);
   assert.deepEqual(formulas, []);
   assert.ok(html.includes('<a href="https://example.org/?item=$">guide</a>'), html);
  }
  const {html, formulas} = richMarkdown(String.raw`$a$/$b$ and $a/b$ and $5 + 10$ and \(x\)/\(y\), /a/$HOME/$name`, live);
  assert.deepEqual(formulas, ['$a$', '$b$', '$a/b$', '$5 + 10$', '\\(x\\)', '\\(y\\)']);
  assert.ok(html.includes('formula/formula') && html.includes('/a/$HOME/$name'));
 }
});

test('a price cannot consume a file label, GFM autolink or currency suffix', () => {
 for (const live of [true, false]) {
  for (const source of [
   'Spend $5 on [prices in US$](report.pdf).',
   'Spend $5 on [prices under 10$](report.pdf).',
   'Spend $5 in US$ today.',
   'Total $5 US$ or $8 CAD$.',
   'Pay $5.00 HK$ or $8 USD$.',
   'Budget $5 **https://example.org/?item=$**.',
   '预算 $5 （https://example.org/?item=$）',
   '预算 $5 见：https://example.org/?item=$',
   '价格 $5（见：https://example.org/?item=$）',
   'Total $5 see:https://example.org/?item=$',
   'Budget $5 see https://example.org/?item=$ for details.',
   'Price is $5 see <https://example.org/?item=$> now.',
   'Spend $5 (about US$) today.',
   'Total: $5.00 (USD$).',
   '总计$5（含税US$）详见[报价单](report.pdf)',
   'Prices $5-$10, $12.50 and $25.',
  ]) {
   const {html, formulas} = richMarkdown(source, live);
   assert.deepEqual(formulas, [], source);
   assert.equal(html, render(source), source);
  }
  const tex = [String.raw`$\href{https://example.com}{click}$`, '$5 + AB$'];
  const control = richMarkdown(tex.join(' and '), live);
  assert.deepEqual(control.formulas, tex);
  assert.doesNotMatch(control.html, /<a href=/);
  assert.deepEqual(richMarkdown('价格$5，公式$x^2$。$5 + 10$ and $5(x+1)$', live).formulas,
   ['$x^2$', '$5 + 10$', '$5(x+1)$']);
 }
});

for (const source of [
 '票价 $5 起，https://example.org/?currency=$',
 'Tickets $5,https://example.org/?currency=$',
]) {
 test(`price and autolink match pure GFM: ${source}`, () => {
  const expected = render(source);
  assert.ok(expected.includes('href="https://example.org/?currency=$"'));
  for (const live of [true, false]) {
   const {html, formulas} = richMarkdown(source, live);
   assert.deepEqual(formulas, []);
   assert.equal(html, expected);
  }
 });
}

test('GFM controls punctuation and URL extent after a price', () => {
 for (const prefix of ['票价 $5 起、', '价格 $5 见。', '价格 $5 见；', '票价 $5 见「', 'Tickets $5;', 'Tickets $5.', 'Tickets $5—', 'Tickets $5+']) {
  for (const url of ['HTTP://example.org', 'www.example.org']) {
   const source = prefix + url + '/?currency=$&lang=zh' + (prefix.endsWith('「') ? '」' : '');
   const expected = render(source);
   assert.match(expected, /<a href=/, source);
   for (const live of [true, false]) assert.equal(richMarkdown(source, live).html, expected, source);
  }
 }
 const linked = '票价 $5 起，https://example.org/?currency=$';
 const mixed = richMarkdown(linked + ' 另见 $x^2$');
 assert.deepEqual(mixed.formulas, ['$x^2$']);
 assert.equal(mixed.html, render(linked + ' 另见 formula'));
});

test('TeX URL arguments stay inside math even with punctuation or a www host', () => {
 const formulas = [String.raw`$\href{https://www.example.org}{click}$`, String.raw`$\url{www.example.org}$`,
  String.raw`$\text{见：https://example.org}$`, String.raw`$\href{https://example.org}{www.example.org}$`];
 const {html, formulas: actual} = richMarkdown(formulas.join(' and '));
 assert.deepEqual(actual, formulas);
 assert.doesNotMatch(html, /<a href=/);
});

test('a coefficient followed by capital variables is inline math', () => {
 assert.deepEqual(richMarkdown('$2 AB', true).formulas, []);
 for (const live of [true, false]) {
  const formulas = ['$2 AB$', '$2.5 XYZ$', '$3 CD$'];
  assert.deepEqual(richMarkdown(formulas.join(' and '), live).formulas, formulas);
  assert.deepEqual(richMarkdown('Cost $5 and $2 AB$/$3 CD$', live).formulas, ['$2 AB$', '$3 CD$']);
 }
});

test('a price before a parenthesized autolink keeps the entire GFM destination', () => {
 for (const live of [true, false]) {
  for (const url of ['https://example.org/?item=$', 'www.example.org/?item=$']) {
   const source = `Budget $5 (${url})`;
   const {html, formulas} = richMarkdown(source, live);
   assert.deepEqual(formulas, []);
   assert.equal(html, render(source));
   assert.ok(html.includes(`href="${url.startsWith('www.') ? 'http://' : ''}${url}"`));
  }
 }
});

test('long price and formula text stays intact across a streaming chunk boundary', () => {
 const prefix = 'plain text '.repeat(6000) + '\n\n';
 const price = 'Budget $5 (https://example.org/?item=$)';
 const source = prefix + price + ' and $2 AB$';
 const chunks = markdownChunks(source, true);
 assert.deepEqual(chunks, [prefix, source.slice(prefix.length)]);
 assert.equal(chunks.join(''), source);
 for (const live of [true, false]) {
  const views = chunks.map(chunk => richMarkdown(chunk, live));
  assert.deepEqual(views.flatMap(view => view.formulas), ['$2 AB$']);
  assert.ok(views[1].html.includes('href="https://example.org/?item=$"'));
 }
});

test('display blocks survive chunk boundaries, blank lines, streaming and EOF without hiding later cards', () => {
 const prefix = section.repeat(110);
 const card = '<a2ui>\nroot = Text("$card$")\n</a2ui>';
 for (const [open, close] of [['$$', '$$'], ['\\[', '\\]']]) {
  const partial = open + '\n' + 'a+'.repeat(1600) + '\n\nb';
  const formula = partial + '\n' + close;
  const before = markdownChunks(prefix + partial, true);
  const after = markdownChunks(prefix + formula + '\n\n' + card + '\n\nAfter', true);
  assert.ok(before.length > 1 && before.at(-1).includes(partial));
  assert.deepEqual(before.slice(0, -1), after.slice(0, before.length - 1));
  assert.equal(after.join(''), prefix + formula + '\n\n' + card + '\n\nAfter');
  assert.deepEqual(after.flatMap(chunk => richMarkdown(chunk).formulas), [formula]);
  assert.deepEqual(richMarkdown(formula).formulas, [formula]);
  assert.deepEqual(richMarkdown(partial, true).formulas, []);
  const mixed = richMarkdown(`${open}\nunfinished\n\n${card}\n\n${formula}`, true);
  assert.deepEqual(mixed.cards, ['root = Text("$card$")']);
  assert.deepEqual(mixed.formulas, [formula]);
 }
 for (const pending of ['$x +', '\\(x^2', '\\[x', '$$x', '```go\n$x$']) {
  const view = richMarkdown(pending, true);
  assert.deepEqual(view.formulas, []);
  assert.ok(view.html.includes(pending.split('\n').at(-1)));
 }
});

test('fenced examples spend no reply slots and actual ordinals survive chunking and replay', () => {
 const card = i => `<a2ui>\nroot = Text("Card ${i}")\n</a2ui>`;
 const cards = Array.from({length: 12}, (_, i) => card(i)).join('\n\n');
 const gap = 'a'.repeat(3600);
 const expected = richMarkdown(cards).slots;
 assert.deepEqual(expected.map(s => s.ordinal), Array.from({length: 12}, (_, i) => i));
 assert.ok(expected.every(s => s.permitted));
 for (const marker of ['```', '~~~~']) {
  const example = `${marker}text\n${card('example')}\n${marker}`;
  const input = [example, gap, cards].join('\n\n');
  assert.deepEqual(messageChunks(input, true).map(c => c.blockOffset), [0, 0]);
  for (const receiving of [true, false]) {
   const renderChunks = text => messageChunks(text, true).flatMap(({source, blockOffset}) => richMarkdown(source, receiving, blockOffset).slots);
   assert.deepEqual(renderChunks(input), expected);
   const mixed = [card(-1), gap, example, '$$x^2$$', gap, cards].join('\n\n');
   const slots = renderChunks(mixed);
   assert.deepEqual(slots, richMarkdown(mixed, receiving).slots);
   assert.equal(slots[11].permitted, true);
   assert.equal(slots[12].permitted, true);
   assert.equal(slots[12].ordinal, 12);
   assert.deepEqual(renderChunks(mixed + '\n\n' + gap + '\n\n<a2').slice(0, 13), slots);
  }
 }
});

test('Form receipts keep the original six slots independently of display ordinals', () => {
 const card = i => `<a2ui>\nroot = Form(child=TextField("${i}",$/value),title="Form ${i}")\n</a2ui>`;
 const example = '```text\n' + card('example') + '\n```';
 const forms = Array.from({length: 7}, (_, i) => card(i));
 for (const eol of ['\n', '\r\n']) {
  const text = [example, 'x'.repeat(3600), ...forms].join('\n\n').replaceAll('\n', eol);
  const keys = inlineReceiptKeys('reply', text);
  const slots = forms.map(form => text.indexOf(form.replaceAll('\n', eol)));
  assert.deepEqual(slots.map(offset => JSON.parse(keys(offset))), slots.map((offset, i) =>
   i < 5 ? ['reply', i + 1] : ['reply', 'inline-v2', offset]));
  assert.equal(new Set(slots.map(keys)).size, 7);
 }
 // A literal in the same chunk spent no legacy slot. A reference definition
 // forced one whole-message chunk, even when it appeared after the forms.
 for (const text of [example + '\n\n' + forms[0], [example, 'x'.repeat(3600), forms[0], '[doc]: /report'].join('\n\n')]) {
  assert.equal(inlineReceiptKeys('reply', text)(text.indexOf(forms[0])), '["reply",0]');
 }
});

test('GFM tables ending directly at an inline Form preserve both pre-upgrade receipt keys', () => {
 const table = '| Col1 | Col2 |\n| --- | --- |\n| 1 | 2 |\n';
 const form = title => `<a2ui>\n$/v = ""\nroot = Form(child=TextField("Q",$/v),title="${title}")\n</a2ui>`;
 for (const intro of ['', 'Intro text. '.repeat(300) + '\n\n']) {
  const text = intro + table + form('A') + '\n\n' + form('B');
  const keys = inlineReceiptKeys('reply', text);
  const offsets = ['A','B'].map(title => text.indexOf(form(title)));
  assert.deepEqual(offsets.map(keys), ['["reply",0]', '["reply",1]']);
 }
});

test('only a matching closed fence is ready for coloring and copy keeps original endings', () => {
 const read = source => {
  let result;
  const components = {pre({node,children}) {
   const raw = source.slice(node.position.start.offset, node.position.end.offset);
   result = fencedCode(raw, children.props.children ?? '', node);
   return null;
  }};
  renderToStaticMarkup(React.createElement(Markdown, {components, remarkPlugins:[remarkGfm, remarkCodeFences]}, source));
  return result;
 };
 assert.deepEqual(read('```go\r\nfunc f() {}\r\n```'), {text:'func f() {}\r\n', closed:true});
 assert.deepEqual(read('~~~sh\necho hi'), {text:'echo hi', closed:false});
 const example = '$2 AB$\r\nBudget $5 (https://example.org/?item=$)';
 for (const marker of ['```', '~~~']) {
  const partial = marker + 'text\r\n' + example;
  const complete = partial + '\r\n' + marker;
  assert.deepEqual(richMarkdown(partial, true).formulas, []);
  assert.deepEqual(richMarkdown(complete).formulas, []);
  assert.deepEqual(read(partial), {text:example, closed:false});
  assert.deepEqual(read(complete), {text:example+'\r\n', closed:true});
 }
 assert.deepEqual(read('````go\nx\n```'), {text:'x\n```', closed:false});
 assert.deepEqual(read('~~~sh\n    echo ok\n~~~~'), {text:'    echo ok\n', closed:true});
 for (const line of ['    ```', '\t```', '> ```', '``` rest', '``']) {
  const partial = '```go\nx\n' + line;
  assert.deepEqual(read(partial), {text:'x\n' + line, closed:false});
  assert.deepEqual(read(partial + '\n```'), {text:'x\n' + line + '\n', closed:true});
 }
 assert.deepEqual(read('> ```go\n> x\n> ```  '), {text:'x\n', closed:true});
 assert.deepEqual(read('- ```go\n  x\n  ```'), {text:'x\n', closed:true});
 assert.deepEqual(read('```go\nx\n'), {text:'x\n', closed:false});
});

test('lowlight uses explicit grammars and aliases, preserving code as escaped text', () => {
 const examples = {go:'func f() bool { return true }', golang:'const n = 1', js:'const x = 2', ts:'let x: number',
  python:'def f(): return True', py:'print(42)', bash:'echo "$HOME"', shell:'echo $SHELL', sh:'echo 1',
  powershell:'Write-Host $x', pwsh:'Get-Item $path', json:'{"key":1}', sql:'SELECT 1', diff:'-before\n+after'};
 for (const [language, example] of Object.entries(examples)) {
  const text = example + '\n';
  const html = renderToStaticMarkup(React.createElement(MessageCode, {language, text}));
  assert.match(html, /class="hljs-/, language);
  assert.equal(html.replace(/<\/?span[^>]*>/g, ''), renderToStaticMarkup(text), language);
 }
 for (const language of ['', 'unknown', 'constructor', '__proto__', 'text']) {
  const text = '<img src="https://example.com"> $x$\n';
  assert.equal(renderToStaticMarkup(React.createElement(MessageCode, {language, text})), renderToStaticMarkup(text));
 }
});

test('highlighted PowerShell keeps source columns and the code layout contract', () => {
 const text = [
  '# 中文注释',
  'Get-ChildItem -Path . -Recurse |',
  '    Where-Object { $_.Name -like "*.txt" }',
  '',
  '    # 保留缩进和空行',
  '\t$value = 1',
  `Write-Output "${'x'.repeat(500)}"`,
 ].join('\n') + '\n';
 const html = renderToStaticMarkup(React.createElement(MessageCode, {language: 'powershell', text}));
 assert.match(html, /class="hljs-/);
 assert.equal(html.replace(/<\/?span[^>]*>/g, ''), renderToStaticMarkup(text));
 assert.doesNotMatch(html, /<br\b/);

 // The message container allows arbitrary wrapping. Keep this CSS contract
 // close to the renderer regression so a token span cannot reintroduce it.
 const css = readFileSync(new URL('../frontend/src/styles/chat.css', import.meta.url), 'utf8');
 const preRule = css.match(/\.code-block pre\s*\{([^}]*)\}/s)?.[1] ?? '';
 const codeRule = css.match(/\.code-block code\s*\{([^}]*)\}/s)?.[1] ?? '';
 const spanRule = css.match(/\.code-block code span\s*\{([^}]*)\}/s)?.[1] ?? '';
 assert.match(preRule, /white-space:\s*pre/);
 assert.match(preRule, /overflow-wrap:\s*normal/);
 assert.match(preRule, /word-break:\s*normal/);
 assert.match(codeRule, /white-space:\s*inherit/);
 assert.match(codeRule, /overflow-wrap:\s*inherit/);
 assert.match(codeRule, /word-break:\s*inherit/);
 assert.match(codeRule, /line-height:\s*inherit/);
 assert.match(spanRule, /display:\s*inline/);
 assert.match(spanRule, /white-space:\s*inherit/);
 assert.match(spanRule, /line-height:\s*inherit/);
});
