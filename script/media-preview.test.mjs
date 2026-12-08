import test from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {cleanMediaLabel,isPreviewImageName} from '../frontend/src/message-url.ts';
import {workerMessages} from '../frontend/src/worker-messages.ts';

test('cleanMediaLabel strips raw file paths and file:// URIs while preserving business labels', () => {
 assert.equal(cleanMediaLabel('顶栏效果', '01-topbar.png'), '顶栏效果');
 assert.equal(cleanMediaLabel('01-topbar-scroll-light.png'), '01-topbar-scroll-light.png');
 assert.equal(
  cleanMediaLabel('file:///Users/demo/Application%20Support/Caelis%20Bot/Tasks/task-1/demo%20shot.png'),
  'demo shot.png',
 );
 assert.equal(
  cleanMediaLabel('/Users/demo/Library/Application Support/Caelis Bot/Tasks/task-1/chart.png'),
  'chart.png',
 );
 assert.equal(cleanMediaLabel('C:\\Users\\demo\\Pictures\\screen.png'), 'screen.png');
 assert.equal(cleanMediaLabel('', 'fallback.png'), 'fallback.png');
 assert.equal(isPreviewImageName('demo.PNG'), true);
 assert.equal(isPreviewImageName('report.txt'), false);
});

test('workerMessages preserves and merges inline image links across history and live observation', () => {
 const link = {
  destination: 'file:///Users/demo/Application%20Support/Caelis%20Bot/Tasks/task-1/shot.png',
  file: {id: 'task-file:abc', name: 'shot.png'},
  image: {id: 'task-file:abc', name: 'shot.png', width: 0, height: 0},
 };
 const conversation = {
  status: 'completed',
  messages: [{
   id: 'msg-1',
   role: 'assistant',
   text: '成果：[清晰图](file:///Users/demo/Application%20Support/Caelis%20Bot/Tasks/task-1/shot.png)',
   artifacts: [{id: 'task-file:abc', name: 'shot.png'}],
   links: [link],
  }],
  history: {
   items: [{
    id: 'obs-1',
    historyId: 'msg-1',
    turnKey: 'turn-1',
    kind: 'assistant',
    status: 'completed',
    text: '成果：[清晰图](file:///Users/demo/Application%20Support/Caelis%20Bot/Tasks/task-1/shot.png)',
    artifacts: [{id: 'task-file:abc', name: 'shot.png'}],
    links: [link],
   }],
  },
 };
 const liveStaleObservation = [{
  id: 'obs-1',
  historyId: 'msg-1',
  turnKey: 'turn-1',
  kind: 'assistant',
  status: 'inProgress',
  text: '成果：[清晰图](file:///Users/demo/Application%20Support/Caelis%20Bot/Tasks/task-1/shot.png)',
  artifacts: [{id: 'task-file:abc', name: 'shot.png'}],
 }];
 const rows = workerMessages(conversation, liveStaleObservation);
 assert.equal(rows.length, 1);
 assert.equal(rows[0].links?.length, 1);
 assert.equal(rows[0].links?.[0].image?.id, 'task-file:abc');
});

test('MessageContent and MediaMessage never auto-display mediaUnavailable or raw loading text in passive states', () => {
 const messageContent = readFileSync(new URL('../frontend/src/MessageContent.tsx', import.meta.url), 'utf8');
 assert.equal(messageContent.includes("chat.mediaUnavailable"), false);
 const mediaMessage = readFileSync(new URL('../frontend/src/MediaMessage.tsx', import.meta.url), 'utf8');
 assert.equal(mediaMessage.includes("common.loading"), false);
 const workerChat = readFileSync(new URL('../frontend/src/WorkerChat.tsx', import.meta.url), 'utf8');
 assert.equal(workerChat.includes('links={message.links}'), true);
});
