import test from 'node:test';
import assert from 'node:assert/strict';
import {acceptsDiagram} from '../frontend/src/mermaid-policy.ts';

test('supported Mermaid families include branching and cycles',()=>{
 for(const source of ['graph LR;A-->B;B-->A','flowchart TD\nA{ok?} -->|yes| B','sequenceDiagram\r\nA->>B: Hi','architecture-beta\nservice a(server)[API]']){
  assert(acceptsDiagram(source),source);
 }
});
test('unsupported, interactive, configurable and resource-bearing input stays code',()=>{
 for(const line of ['click A callback','CLICK A "https://example.test"','%%{init: {}}%%','A[<script>]','A@{ img: "x" }','style A color:red','classDef red fill:red','A[&lt;img&gt;]','A[url("x")]','links A: {}','A[//example.test]']){
  assert(!acceptsDiagram('graph LR\n'+line),line);
 }
 assert(!acceptsDiagram('---\nconfig: {}\n---\ngraph LR'));
 assert(!acceptsDiagram('pie\n"test": 1'));
});
test('bound size, lines, fanout, dense edges and groups before loading',()=>{
 for(const source of ['A'.repeat(301),'A\n'.repeat(121),'A & B --> C','A-->B;'.repeat(100),'subgraph A\n'.repeat(21),('A'.repeat(200)+'\n').repeat(31)]){
  assert(!acceptsDiagram('graph TD\n'+source));
 }
});
