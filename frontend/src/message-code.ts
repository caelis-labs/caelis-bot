import {createElement, memo, type ReactNode} from 'react';
import type {RootContent} from 'hast';
import {createLowlight} from 'lowlight';
import bash from 'highlight.js/lib/languages/bash';
import c from 'highlight.js/lib/languages/c';
import cpp from 'highlight.js/lib/languages/cpp';
import csharp from 'highlight.js/lib/languages/csharp';
import css from 'highlight.js/lib/languages/css';
import diff from 'highlight.js/lib/languages/diff';
import go from 'highlight.js/lib/languages/go';
import java from 'highlight.js/lib/languages/java';
import javascript from 'highlight.js/lib/languages/javascript';
import json from 'highlight.js/lib/languages/json';
import powershell from 'highlight.js/lib/languages/powershell';
import python from 'highlight.js/lib/languages/python';
import rust from 'highlight.js/lib/languages/rust';
import sql from 'highlight.js/lib/languages/sql';
import typescript from 'highlight.js/lib/languages/typescript';
import xml from 'highlight.js/lib/languages/xml';
import yaml from 'highlight.js/lib/languages/yaml';

const lowlight = createLowlight({bash, c, cpp, csharp, css, diff, go, java, javascript, json, powershell, python, rust, sql, typescript, xml, yaml});
lowlight.registerAlias('bash', 'shell');

// Only text and token colors cross the renderer boundary.
function token(node: RootContent, key: number): ReactNode {
 if (node.type === 'text') return node.value;
 if (node.type !== 'element' || node.tagName !== 'span') return null;
 const classes = node.properties.className;
 return createElement('span', {key, className: Array.isArray(classes) ? classes.join(' ') : undefined}, node.children.map(token));
}

export default memo(function MessageCode({language, text}: {language: string; text: string}) {
 try {
  if (lowlight.registered(language)) return lowlight.highlight(language, text).children.map(token);
 } catch { /* Keep the original code readable if a grammar fails. */ }
 return text;
});
