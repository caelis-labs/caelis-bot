import assert from 'node:assert/strict';
import {createHash} from 'node:crypto';
import {createReadStream, lstatSync, readFileSync, readdirSync} from 'node:fs';
import {join} from 'node:path';

const [directory] = process.argv.slice(2);
const read = name => readFileSync(file(name), 'utf8');

function file(name) {
  const path = join(directory, name);
  const stat = lstatSync(path, {throwIfNoEntry: false});
  assert.ok(stat?.isFile() && stat.size > 0, `Missing or invalid checkpoint file: ${name}`);
  return path;
}

async function verifySubmission(stage, name) {
  const id = JSON.parse(read(`${stage}-submission.json`)).id;
  assert.match(id, /^[a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12}$/i, `Invalid Apple ${stage} submission ID`);
  const digest = createHash('sha256');
  for await (const chunk of createReadStream(file(name))) digest.update(chunk);
  assert.equal(read(`${stage}.sha256`).replace(/\n+$/, ''), digest.digest('hex'), `Checkpoint ${name} differs from the submitted bytes`);
}

assert.deepEqual(JSON.parse(read('context.json')), {
  version: 1,
  tag: process.env.BOT_RELEASE_TAG,
  source: process.env.BOT_RELEASE_SOURCE_SHA,
  team: process.env.BOT_SIGNING_TEAM_ID,
}, 'Notarization checkpoint does not match the release tag, source or signing team');

// Every accepted resume starts with a known app submission. A DMG may still
// need to be created, or may have been signed just before the first submission.
const entries = readdirSync(directory);
await verifySubmission('app', 'app.zip');
if (entries.some(name => name.startsWith('dmg-') || name.startsWith('dmg.'))) {
  await verifySubmission('dmg', 'release.dmg');
} else if (entries.includes('release.dmg')) {
  file('release.dmg');
}
