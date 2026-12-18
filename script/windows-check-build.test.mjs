import {spawnSync} from 'node:child_process';
import assert from 'node:assert/strict';
import {mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {fileURLToPath} from 'node:url';
import {test} from 'node:test';

test('Windows entrypoint check links both apps and rejects compile errors in packages without tests', t => {
  const directory = mkdtempSync(join(tmpdir(), 'caelis-windows-compile-test-'));
  t.after(() => rmSync(directory, {force: true, recursive: true}));
  const script = fileURLToPath(new URL('./windows-check-build.mjs', import.meta.url));
  const terminal = join(directory, 'cmd/caelis-terminal');
  mkdirSync(terminal, {recursive: true});
  writeFileSync(join(directory, 'go.mod'), 'module example.invalid/compile\n\ngo 1.26.0\n');
  writeFileSync(join(directory, 'main_windows.go'), 'package main\nimport _ "embed"\n//go:embed all:frontend/dist\nvar assets string\nfunc main() {}\n');
  const helper = join(terminal, 'main_windows.go');
  const run = body => {
    writeFileSync(helper, `package main\nfunc main() { ${body} }\n`);
    return spawnSync(process.execPath, [script], {cwd: directory, encoding: 'utf8'});
  };
  const good = run('');
  assert.ifError(good.error);
  assert.equal(good.status, 0, good.stdout + good.stderr);
  assert.match(good.stdout, /entrypoint \.\/cmd\/caelis-terminal/);
  assert.match(good.stdout, /entrypoint \.$/m);
  const bad = run('missingWindowsAPI()');
  assert.ifError(bad.error);
  assert.notEqual(bad.status, 0);
  assert.match(bad.stderr, /undefined: missingWindowsAPI/);
  assert.doesNotMatch(bad.stdout, /entrypoint \.$/m);
  const check = readFileSync(new URL('./check-windows.ps1', import.meta.url), 'utf8');
  assert.match(check, /if \(\$NativeOnly\) \{\s+Invoke-BotCommand node script\/windows-check-build\.mjs\s+Invoke-BotCommand node script\/check-native-go\.mjs/);
});

test('neither Windows package may take ownership of a portable profile', async t => {
  const {installerInventory} = await import('./windows-installer.mjs');
  const dir = mkdtempSync(join(tmpdir(), 'bot-package-'));
  t.after(() => rmSync(dir, {recursive: true, force: true}));
  mkdirSync(join(dir, 'Resources'));
  for (const file of ['caelis-bot.exe', 'build.json', 'Resources/LICENSE']) writeFileSync(join(dir, file), 'fixture');
  assert.equal(installerInventory(dir).files.length, 3);
  mkdirSync(join(dir, 'dAtA'));
  assert.throws(() => installerInventory(dir), /Data is private/);
  const result = spawnSync(process.execPath, ['script/windows-portable.mjs', dir, 'dev.caelis.bot', '0.37.1', join(dir, 'unexpected.zip')], {encoding: 'utf8'});
  assert.notEqual(result.status, 0);
  assert.match(result.stderr, /Data is private/);
});
