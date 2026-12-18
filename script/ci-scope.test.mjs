import {test} from 'node:test';
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {copyFileSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join, resolve} from 'node:path';
import {classifyChanges, requireResults} from './ci-scope.mjs';

function metadata(version = '0.6.0') {
  return {
    'package.json': {version, scripts: {build: 'vite build'}, dependencies: {react: '19.3.0'}},
    'package-lock.json': {version, packages: {'': {version, dependencies: {react: '19.3.0'}}, 'node_modules/react': {version: '19.3.0', integrity: 'fixture'}}},
    '.release-please-manifest.json': {'.': version},
  };
}
function scope(paths, modify = () => {}) {
  const before = metadata(), after = metadata('0.7.0');
  modify(after);
  return classifyChanges(paths, path => JSON.stringify(before[path]), path => JSON.stringify(after[path]));
}
const files = ['package.json', 'package-lock.json', '.release-please-manifest.json', 'CHANGELOG.md'];

test('stable version and changelog updates need only the scope and gate', () => {
  assert.deepEqual(scope(files), {kind: 'release', checks: []});
  assert.deepEqual(scope(['README.md', 'docs/evidence/image.png']), {kind: 'docs', checks: []});
  assert.equal(scope([]).kind, 'full');
});

test('the version fast path compares real dependency and manifest content', () => {
  for (const modify of [
    data => {data['package.json'].dependencies.react = '20.0.0';},
    data => {data['package.json'].scripts.build = 'different command';},
    data => {data['package-lock.json'].packages['node_modules/react'].integrity = 'changed';},
    data => {data['package-lock.json'].packages[''].dependencies.react = '20.0.0';},
    data => {data['.release-please-manifest.json'].extra = '0.7.0';},
    data => {data['package-lock.json'].packages[''].version = '0.8.0';},
    data => {delete data['package-lock.json'].packages;},
    data => {data['package.json'].version = 'not-semver';},
  ]) {
    const {checks} = scope(files, modify);
    for (const job of ['shared', 'macos', 'windows', 'linux-upgrade']) assert.ok(checks.includes(job));
  }
  assert.ok(scope([...files, 'internal/bot/bot.go']).checks.includes('go'));
  for (const read of [() => {throw new Error('missing');}, () => '{broken']) {
    assert.ok(classifyChanges(files, read, read).checks.includes('shared'));
  }
});

test('scope selects affected platforms and fixtures and combines mixed changes', () => {
  const mixedCapture = ['frontend/src/WindowsCapture.tsx', 'internal/desktop/capture.go',
    'internal/desktop/capture_darwin.m', 'internal/desktop/capture_windows_test.go',
    'script/capture-editor.test.mjs', 'script/capture-native-test.m', 'internal/desktop/task_dock_darwin.h',
    'internal/i18n/locales/en/settings.json'];
  for (const [paths, expected] of [
    [['frontend/src/Panel.tsx', 'script/chat-presentation.test.mjs'], ['shared']],
    [['script/media-preview.test.mjs', 'script/frontend-tests.mjs', 'script/web-task-layout-browser.cjs'], ['shared']],
    [['frontend/public/models/example.glb'], ['art', 'shared']],
    [['internal/telegram/proxy_darwin.go'], ['macos']],
    [['script/telegram-keychain.test.mjs', 'script/build.sh'], ['macos']],
    [['script/build-worker-report-bot.mjs'], ['macos', 'worker']],
    [['internal/desktop/runtime_windows.go'], ['windows']],
    [['cmd/caelis-terminal/main_windows.go'], ['windows']],
    [['script/package-nsis-windows.ps1'], ['release-fixtures', 'windows']],
    [['script/package.sh'], ['macos', 'release-fixtures']],
    [['internal/backend/codex/owned_tools_linux_test.go'], ['go', 'linux-upgrade', 'shared']],
    [['internal/managedupdate/manager.go'], ['go', 'linux-upgrade', 'shared']],
    [['.github/workflows/windows-preview.yml'], ['release-fixtures', 'workflow']],
    [['release-please-config.json', 'script/update.test.mjs'], ['release-fixtures']],
    [['internal/botskills/skills/bot-core/SKILL.md'], ['go', 'macos', 'shared', 'windows', 'worker']],
    [['internal/backend/codex/transport.go'], ['go', 'macos', 'shared', 'windows', 'worker']],
    [['internal/machines/ssh.go'], ['go', 'macos', 'shared', 'ssh', 'windows']],
    [['internal/backend/ssh.go'], ['go', 'macos', 'shared', 'ssh', 'windows', 'worker']],
    [mixedCapture, ['go', 'macos', 'macos-capture', 'shared', 'windows']],
  ]) {
    assert.deepEqual(scope([...paths, 'docs/release.md']).checks, expected, paths.join(', '));
  }
  assert.equal(scope(['some new path']).kind, 'full');
  assert.equal(scope(['.github/workflows/ci.yml']).kind, 'full');
});

test('the required gate rejects failed, missing, cancelled and unexpectedly skipped jobs', () => {
  const jobs = ['shared', 'go', 'linux-upgrade', 'macos', 'windows'];
  const all = {shared:'success', go:'success', 'linux-upgrade':'success', macos:'success', windows:'success'};
  requireResults(jobs, 'success', all);
  requireResults(['macos'], 'success', {...all, shared:'skipped', go:'skipped', 'linux-upgrade':'skipped', windows:'skipped'});
  requireResults([], 'success', Object.fromEntries(jobs.map(job => [job, 'skipped'])));
  for (const status of ['failure', 'cancelled', '', 'skipped']) {
    assert.throws(() => requireResults(jobs, status, all));
    for (const job of jobs) assert.throws(() => requireResults(jobs, 'success', {...all, [job]: status}));
  }
  assert.throws(() => requireResults(jobs, 'success', {shared:'success', go:'success', macos:'success', windows:'success'}));
  assert.throws(() => requireResults(jobs, 'success', {...all, preview:'success'}));
  assert.throws(() => requireResults([], 'success', all));
  for (const bad of [null, ['unknown'], ['shared', 'shared']]) {
    assert.throws(() => requireResults(bad, 'success', all));
  }
});

test('CLI classifies the real git diff and writes bounded step outputs', () => {
  const directory = mkdtempSync(join(tmpdir(), 'bot-ci-scope-'));
  try {
    const git = args => execFileSync('git', args, {cwd: directory, encoding: 'utf8'}).trim();
    git(['init', '-q']); git(['config', 'user.email', 'fixture@example.invalid']); git(['config', 'user.name', 'Fixture']);
    for (const [path, data] of Object.entries(metadata())) writeFileSync(join(directory, path), JSON.stringify(data));
    git(['add', '.']); git(['commit', '-qm', 'base']); const base = git(['rev-parse', 'HEAD']);
    for (const [path, data] of Object.entries(metadata('0.7.0'))) writeFileSync(join(directory, path), JSON.stringify(data));
    git(['add', '.']); git(['commit', '-qm', 'version']);
    const output = join(directory, 'output');
    execFileSync(process.execPath, [resolve('script/ci-scope.mjs')], {cwd: directory, env: {...process.env, CI_BASE_SHA: base, GITHUB_OUTPUT: output}});
    assert.equal(readFileSync(output, 'utf8'), 'kind=release\nchecks=[]\n');
    writeFileSync(join(directory, 'runtime 变更.js'), 'changed');
    git(['add', 'runtime 变更.js']); git(['commit', '-qm', 'runtime']);
    writeFileSync(output, '');
    execFileSync(process.execPath, [resolve('script/ci-scope.mjs')], {cwd: directory, env: {...process.env, CI_BASE_SHA: base, GITHUB_OUTPUT: output}});
    assert.match(readFileSync(output, 'utf8'), /^kind=full\nchecks=\[.+\]\n$/);
  } finally {rmSync(directory, {recursive: true, force: true});}
});

test('lightweight public-tree guard runs without installing the GLB validator', () => {
  const directory = mkdtempSync(join(tmpdir(), 'bot-ci-public-tree-'));
  try {
    for (const folder of ['script', 'resources', 'frontend/public/models', 'node_modules/gltf-validator']) mkdirSync(join(directory, folder), {recursive: true});
    for (const path of ['script/check-public-tree.mjs', 'script/asset-pack.mjs', 'script/avatar-svg.mjs', 'resources/character-pack.json']) copyFileSync(path, join(directory, path));
    // If a static/transitive import reaches this package, Node must fail.
    writeFileSync(join(directory, 'node_modules/gltf-validator/package.json'), JSON.stringify({name: 'gltf-validator', type: 'module', exports: './not-installed.mjs'}));
    const pack = JSON.parse(readFileSync('resources/character-pack.json', 'utf8'));
    for (const file of pack.files.filter(file => file.path.startsWith('frontend/public/models/'))) writeFileSync(join(directory, file.path), 'public fixture');
    execFileSync('git', ['init', '-q'], {cwd: directory});
    execFileSync(process.execPath, ['script/check-public-tree.mjs'], {cwd: directory, encoding: 'utf8'});
  } finally {rmSync(directory, {recursive: true, force: true});}
});

test('CLI fetches an older event base missing from a shallow PR checkout', () => {
  const directory = mkdtempSync(join(tmpdir(), 'bot-ci-shallow-'));
  try {
    const origin = join(directory, 'origin'), checkout = join(directory, 'checkout');
    mkdirSync(origin);
    const git = args => execFileSync('git', args, {cwd: origin, encoding: 'utf8'}).trim();
    git(['init', '-q']); git(['config', 'user.email', 'fixture@example.invalid']); git(['config', 'user.name', 'Fixture']);
    for (const [path, data] of Object.entries(metadata())) writeFileSync(join(origin, path), JSON.stringify(data));
    git(['add', '.']); git(['commit', '-qm', 'base']); const base = git(['rev-parse', 'HEAD']);
    for (let i = 0; i < 3; i++) {
      writeFileSync(join(origin, 'runtime.js'), String(i));
      git(['add', '.']); git(['commit', '-qm', `product ${i}`]);
    }
    execFileSync('git', ['clone', '-q', '--depth=2', `file://${origin}`, checkout]);
    assert.throws(() => execFileSync('git', ['cat-file', '-e', `${base}^{commit}`], {cwd: checkout, stdio: 'ignore'}));
    const output = join(directory, 'output');
    execFileSync(process.execPath, [resolve('script/ci-scope.mjs')], {cwd: checkout, env: {...process.env, CI_BASE_SHA: base, GITHUB_OUTPUT: output}});
    assert.match(readFileSync(output, 'utf8'), /^kind=full\nchecks=\[.+\]\n$/);
    execFileSync('git', ['cat-file', '-e', `${base}^{commit}`], {cwd: checkout});
  } finally {rmSync(directory, {recursive: true, force: true});}
});

test('PR workflow has only scoped product jobs; publishing owns package creation', () => {
  const workflow = readFileSync('.github/workflows/ci.yml', 'utf8').replaceAll('\r\n', '\n');
  assert.doesNotMatch(workflow, /^  (?:macos|windows)-preview:/m);
  assert.doesNotMatch(workflow, /inputs\.preview|windowsPreview|CI_PREVIEW/);
  assert.match(workflow, /needs: \[scope, shared-product, shared-race, linux-upgrade, macos-product, windows-product\][\s\S]*?if: always\(\)/);
  for (const [job, check] of [
    ['shared-product', 'shared'],
    ['shared-race', 'go'],
    ['linux-upgrade', 'linux-upgrade'],
    ['macos-product', 'macos'],
    ['windows-product', 'windows'],
  ]) {
    assert.ok(workflow.includes(`  ${job}:\n    needs: scope\n    if: contains(fromJSON(needs.scope.outputs.checks), '${check}')`), `missing gated job ${job}`);
  }
  const release = readFileSync('.github/workflows/windows-preview.yml', 'utf8');
  assert.match(release, /workflow_call:/);
  assert.match(release, /workflow_dispatch:/);
  assert.doesNotMatch(release, /^  pull_request:/m);
  assert.doesNotMatch(release, /check-windows\.ps1/);
  assert.match(release, /package-nsis-windows/);
  assert.match(release, /package-zip-windows/);
});

test('portable Go race partitions are non-empty and pairwise disjoint', () => {
  const script = readFileSync('script/check-portable-go.sh', 'utf8');
  const extract = name => {
    const match = script.match(new RegExp(`${name}=\\(([^)]*)\\)`));
    assert.ok(match, `missing ${name} array`);
    return match[1].trim().split(/\s+/).filter(Boolean);
  };
  const heavy = extract('race_heavy');
  const light = extract('race_light');
  assert.ok(heavy.length > 0 && light.length > 0);
  const overlap = heavy.filter(pkg => light.includes(pkg));
  assert.deepEqual(overlap, []);
  assert.equal(new Set([...heavy, ...light]).size, heavy.length + light.length);
});
