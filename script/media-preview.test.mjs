import test from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {createElement} from 'react';
import {renderToStaticMarkup} from 'react-dom/server';
import {createServer} from 'vite';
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

test('SentAttachments renders restored image history with a null file list', async () => {
 const server = await createServer({server:{middlewareMode:true,watch:null,hmr:false}});
 try {
  const {SentAttachments} = await server.ssrLoadModule('/src/SentAttachments.tsx');
  const image = {id:'retained-image',name:'retained.png',width:16,height:12};
  const file = {id:'retained-file',name:'notes.txt'};
  const media = {images:[image]};
  const render = props => renderToStaticMarkup(createElement(SentAttachments,{report:()=>{},...props}));

  // Go sends an explicit JSON null for a nil artifact slice. Image-only
  // history still has media, so this branch runs even without any file rows.
  const imageOnly = render({files:null,media});
  assert.match(imageOnly,/class="media-grid"/);
  assert.match(imageOnly,/aria-label="retained\.png"/);
  assert.equal(render({media}),imageOnly);
  assert.equal(render({files:[],media}),imageOnly);

  const mixed = render({files:[file],media:{...media,attachmentOrder:[file.id,image.id]}});
  assert.match(mixed,/class="sent-files"/);
  const fileAt = mixed.indexOf('aria-label="notes.txt"');
  assert.ok(fileAt >= 0 && fileAt < mixed.indexOf('aria-label="retained.png"'));
  assert.equal(render({files:null}),'');

  // The original upload remains openable even when it has no separate
  // thumbnail in the image store. File extensions do not grant that lookup.
  const upload = {id:'upload-file:retained-reference',name:'older.png'};
  assert.match(render({files:[upload]}),/<button[^>]+class="sent-file"[^>]+aria-label="older\.png"/);
  assert.doesNotMatch(render({files:[upload]}),/media-thumbnail/);

  const taskImage = {id:'task-file:retained-image',name:'worker.png'};
  assert.match(render({files:[taskImage]}),/media-thumbnail/);

 } finally {
  await server.close();
 }
});
