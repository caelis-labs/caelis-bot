import test from 'node:test';
import assert from 'node:assert/strict';
import {HistoryAnchor} from '../frontend/src/history-anchor.ts';

test('fractional card height changes do not accumulate drift on an integer scrollport', () => {
 const anchor = new HistoryAnchor();
 let top = 400, offset = 397;
 const row = {
  getBoundingClientRect: () => ({top: offset - top, bottom: offset - top + 200}),
  querySelector: () => null,
 };
 const viewport = {
  clientHeight: 500, scrollHeight: 2400,
  get scrollTop() { return top; },
  set scrollTop(value) { top = Math.trunc(value); },
  contains: node => node === row,
  getBoundingClientRect: () => ({top: 0}),
  querySelector: () => ({children: {length: 1, 0: row, item: i => i === 0 ? row : null}}),
 };
 anchor.layout(viewport, false);
 for (let i = 0; i < 8; i++) {
  offset += 3.75;
  if (i === 3) top += 10;
  anchor.layout(viewport, false);
  const expected = i < 3 ? -3 : -13;
  assert.ok(Math.abs(row.getBoundingClientRect().top - expected) <= .5, 'lost reading position at resize ' + i);
 }
});
