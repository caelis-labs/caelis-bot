// The SDK emits a literal array only when the call closes. At each complete
// row, offer a disposable snapshot with just the outer delimiters supplied.
// Never complete a cell, expression, binding, child reference or action.
const string = String.raw`"(?:\\[^\r\n]|[^"\\\r\n])*"`;
const cell = String.raw`(?:${string}|-?\d+(?:\.\d+)?|true|false|null)`;
const list = String.raw`\[\s*${cell}(?:\s*,\s*${cell}){0,11}\s*\]`;
const start = new RegExp(String.raw`^<a2ui>[ \t]*[\r\n]\s*root\s*=\s*(?:(?:Status|Metrics)\s*\(|Table\s*\(\s*(?:headers\s*=\s*)?${list}\s*,)\s*(?:rows\s*=\s*)?\[\s*`);

// Keep partial traffic cheap. Larger cards wait for the ordinary final parser.
export function previewRows(source: string) {
 if (source.length > 16384) return '';
 const head = start.exec(source);
 if (!head) return '';
 const row = new RegExp(list, 'y');
 const separator = /\s*,\s*/y;
 let offset = head[0].length, end = 0;
 for (let count = 0; count < 12; count++) {
  row.lastIndex = offset;
  if (!row.test(source)) break;
  end = row.lastIndex;
  separator.lastIndex = end;
  if (!separator.test(source)) break;
  offset = separator.lastIndex;
 }
 return end ? source.slice('<a2ui>'.length, end).trimStart() : '';
}
