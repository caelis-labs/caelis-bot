import {test} from 'node:test';
import assert from 'node:assert/strict';
import {copyFileSync, mkdirSync, mkdtempSync, readFileSync, rmSync, symlinkSync, writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {dirname, join} from 'node:path';
import {importPack, manifestPath, readManifest} from './asset-pack.mjs';

// Reject the link before validating model bytes. This also runs in native
// Windows CI without npm dependencies, a built frontend or symlink privilege.
test('asset import rejects a linked asset before changing the destination', async t => {
  const dir = mkdtempSync(join(tmpdir(), 'caelis-pack-link-'));
  t.after(() => rmSync(dir, {recursive: true, force: true}));
  const source = join(dir, 'release'), dest = join(dir, 'product');
  const first = readManifest().files[0].path;
  const file = join(source, first), original = join(dest, first);
  for (const path of [join(source, manifestPath), file, original]) mkdirSync(dirname(path), {recursive: true});
  copyFileSync(manifestPath, join(source, manifestPath));
  writeFileSync(original, 'unchanged');
  if (process.platform === 'win32') symlinkSync(dest, file, 'junction');
  else symlinkSync(original, file, 'file');
  await assert.rejects(importPack(source, dest), /symlink/);
  assert.equal(readFileSync(original, 'utf8'), 'unchanged');
});
