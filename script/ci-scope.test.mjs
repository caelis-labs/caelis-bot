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

test('scoped checks compose without coupling unrelated platform fixtures', () => {
  for (const [paths, expected] of [
    [['frontend/src/Panel.tsx', 'script/chat-presentation.test.mjs'], ['frontend', 'shared']],
    [['script/media-preview.test.mjs', 'script/frontend-tests.mjs', 'script/web-task-layout-browser.cjs'], ['frontend', 'shared']],
    [['script/windows-task-order.test.mjs'], ['frontend', 'shared']],
    [['frontend/public/models/example.glb'], ['art', 'frontend', 'shared']],
    [['script/asset-pack-link.test.mjs'], ['art', 'frontend', 'shared', 'windows']],
    [['internal/telegram/proxy_darwin.go'], ['macos', 'macos-go']],
    [['script/development-signing.sh', 'script/app-identity.sh'], ['identity']],
    [['internal/backend/codex/socket.go'], ['go', 'macos', 'macos-go', 'macos-worker', 'shared', 'windows']],
    [['script/telegram-keychain.test.mjs'], ['macos', 'macos-keychain']],
    [['internal/weixin/secret_darwin.m'], ['macos', 'macos-go', 'macos-keychain']],
    [['script/hotkey-native-registry_darwin.h'], ['macos', 'macos-hotkey']],
    [['internal/desktop/hotkey_darwin.m'], ['macos', 'macos-go', 'macos-hotkey']],
    [['script/capture-native-test.m'], ['macos', 'macos-capture']],
    [['script/build.sh', 'script/signing.test.mjs'], ['macos', 'macos-signing', 'release-fixtures']],
    [['script/build-worker-report-bot.mjs'], ['macos', 'macos-worker', 'shared', 'worker']],
    [['script/ssh-auth-fixture/go.mod'], ['macos', 'ssh']],
    [['internal/desktop/runtime_windows.go', 'cmd/caelis-terminal/main_windows.go'], ['windows']],
    [['script/package-nsis-windows.ps1', 'script/package.sh'], ['release-fixtures']],
    [['internal/backend/codex/owned_tools_linux_test.go'], ['go', 'shared']],
    [['internal/websurface/routes.go'], ['frontend', 'go', 'shared', 'worker']],
    [['internal/managedupdate/manager.go'], ['go', 'linux-upgrade', 'macos', 'macos-go', 'shared', 'windows']],
    [['script/prepare-linux-qa.mjs'], ['linux-upgrade', 'release-fixtures']],
    [['resources/caelis-runtime/release.json'], ['linux-runtime', 'shared', 'windows', 'windows-host']],
    [['.github/workflows/windows-preview.yml'], ['release-fixtures', 'workflow']],
    [['release-please-config.json', 'script/update.test.mjs'], ['release-fixtures']],
    [['internal/botskills/skills/bot-core/SKILL.md', 'internal/botworkspace/personal-agent.md'],
      ['frontend', 'go', 'macos', 'macos-go', 'shared', 'windows', 'windows-host', 'worker']],
    [['internal/backend/codex/transport.go'], ['go', 'macos', 'macos-go', 'shared', 'windows', 'worker']],
    [['internal/backend/codex/process_darwin.go'], ['macos', 'macos-go', 'macos-worker']],
    [['internal/machines/ssh.go'], ['go', 'macos', 'macos-go', 'shared', 'ssh', 'windows']],
    [['internal/backend/ssh.go'], ['go', 'macos', 'macos-go', 'shared', 'ssh', 'windows', 'windows-host', 'worker']],
    [['frontend/src/WindowsCapture.tsx', 'internal/desktop/capture.go', 'internal/desktop/capture_darwin.m',
      'internal/desktop/capture_windows_test.go', 'script/capture-editor.test.mjs', 'script/capture-native-test.m',
      'internal/desktop/task_dock_darwin.h', 'internal/i18n/locales/en/settings.json'],
      ['frontend', 'go', 'macos', 'macos-capture', 'macos-go', 'shared', 'windows']],
  ]) {
    for (const order of [paths, paths.toReversed()]) {
      assert.deepEqual(scope([...order, 'docs/release.md']).checks, expected, paths.join(', '));
    }
  }
  for (const path of ['some new path', '.github/workflows/new.yml', 'internal/new/data.bin', 'Makefile', 'go.sum', 'script/env.sh', '.github/workflows/ci.yml',
    'script/check.sh', 'script/ci-scope.mjs', 'script/check-native-go.mjs', '.node-version']) {
    assert.deepEqual(scope([path, 'frontend/index.html']), scope([]), path);
  }
});

test('only changes confined to the external smoke test names can narrow a Makefile diff', () => {
  const base = readFileSync('Makefile', 'utf8');
  const head = base.replace(/(smoke-caelis:\n\t[^\n]+ -run "\^\()Test/, '$1TestNewCase|Test');
  const paths = ['Makefile', 'internal/app/app.go', 'internal/backend/caelis/wire/control_v1.gen.go',
    'internal/backend/codex/subscription.go', 'internal/botskills/skills/bot-core/references/tasks.md',
    'resources/caelis-runtime/release.json', 'protocol/caelis/openapi.json', 'frontend/src/RuntimeSettings.tsx'];
  assert.deepEqual(classifyChanges(paths, () => base, () => head).checks,
    ['frontend', 'go', 'linux-runtime', 'macos', 'macos-go', 'shared', 'windows', 'windows-host', 'worker']);
  for (const changed of [head + '\ncheck-extra:\n', head.replace('test-ssh-auth:', 'disabled:'),
    head.replace('TestNewCase', '$(RUN)'), head.replace('-timeout 480s', '-timeout 1s'), '']) {
    assert.deepEqual(classifyChanges(paths, () => base, () => changed), scope([]));
  }
  assert.deepEqual(classifyChanges(paths, () => base, () => {throw Error('deleted');}), scope([]));
});

test('native fixture sources and deployment inputs retain their consumers', () => {
  const native = [
    ['macos-hotkey', ['script/hotkey-native-test.sh', 'script/hotkey-native-test.m', 'script/hotkey-native-registry_darwin.h',
      'internal/desktop/hotkey_darwin.m', 'internal/desktop/hotkey_darwin.h', 'internal/desktop/shortcut.go']],
    ['macos-capture', ['script/capture-native-test.sh', 'script/capture-native-test.m',
      ...['capture', 'capture_image', 'permission_capture'].flatMap(name => ['m', 'h'].map(ext => 'internal/desktop/' + name + '_darwin.' + ext))]],
    ['macos-keychain', ['internal/telegram/secret_darwin.m', 'internal/weixin/secret_darwin.m', 'script/telegram-keychain.test.mjs']],
    ['macos-signing', ['script/verify-signature.sh', 'script/verify-native-dependencies.sh', 'script/sign-release.sh']],
    ['ssh', ['internal/testsupport/sshd/fixture.go', 'internal/sshtransport/process_unix.go', 'internal/backend/api/ssh.go']],
    ['windows-host', ['script/windows-workspace.ps1', 'internal/backend/caelis/idle_conversation_integration_test.go', 'internal/localstate/private_windows.go']],
    ['linux-upgrade', ['internal/headless/run.go', 'internal/websurface/managed_updates.go', 'internal/app/update_runtime.go', 'script/build-managed-headless.sh']],
  ];
  for (const [check, inputs] of native) {
    for (const path of inputs) assert.ok(scope([path]).checks.includes(check), path);
  }
  for (const path of ['resources/macos/Info.plist', 'script/env.sh', 'go.mod']) {
    for (const check of scope([]).checks.filter(c => c.startsWith('macos-'))) assert.ok(scope([path]).checks.includes(check));
  }
});

test('the required gate rejects failed, missing, cancelled and unexpectedly skipped jobs', () => {
  const jobs = ['shared', 'go', 'linux-upgrade', 'macos', 'windows'];
  const all = {shared:'success', go:'success', 'linux-upgrade':'success', macos:'success', windows:'success'};
  const selection = scope([]).checks;
  requireResults(selection, 'success', all);
  requireResults(['macos', 'macos-go'], 'success', {...all, shared:'skipped', go:'skipped', 'linux-upgrade':'skipped', windows:'skipped'});
  requireResults([], 'success', Object.fromEntries(jobs.map(job => [job, 'skipped'])));
  for (const status of ['failure', 'cancelled', '', 'skipped']) {
    assert.throws(() => requireResults(selection, status, all));
    for (const job of jobs) assert.throws(() => requireResults(selection, 'success', {...all, [job]: status}));
  }
  assert.throws(() => requireResults(selection, 'success', {shared:'success', go:'success', macos:'success', windows:'success'}));
  assert.throws(() => requireResults(selection, 'success', {...all, preview:'success'}));
  assert.throws(() => requireResults([], 'success', all));
  assert.throws(() => requireResults(jobs, 'success', all), /Empty CI job/);
  for (const missingParent of ['macos-hotkey', 'macos-worker', 'ssh', 'windows-host', 'worker', 'frontend', 'linux-runtime', 'art']) {
    assert.throws(() => requireResults([missingParent], 'success', Object.fromEntries(jobs.map(job => [job, 'skipped']))));
  }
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

test('the CLI includes deleted paths and both sides of a rename', t => {
  const cwd = mkdtempSync(join(tmpdir(), 'bot-ci-rename-'));
  t.after(() => rmSync(cwd, {recursive: true, force: true}));
  const git = (...args) => execFileSync('git', args, {cwd, encoding: 'utf8'}).trim();
  git('init', '-q');
  git('config', 'user.email', 'fixture@example.invalid');
  git('config', 'user.name', 'Fixture');
  mkdirSync(join(cwd, 'internal/desktop'), {recursive: true});
  writeFileSync(join(cwd, 'internal/desktop/capture_image_darwin.h'), 'header\n');
  writeFileSync(join(cwd, 'internal/desktop/hotkey_darwin.m'), 'source\n');
  git('add', '.');
  git('commit', '-qm', 'base');
  const base = git('rev-parse', 'HEAD');
  git('mv', 'internal/desktop/capture_image_darwin.h', 'internal/desktop/capture_windows.go');
  git('rm', 'internal/desktop/hotkey_darwin.m');
  git('commit', '-qm', 'move and remove');
  const output = join(cwd, 'selection');
  const run = sha => execFileSync(process.execPath, [resolve('script/ci-scope.mjs')], {
    cwd, env: {...process.env, CI_BASE_SHA: sha, GITHUB_OUTPUT: output},
  });
  run(base);
  assert.equal(readFileSync(output, 'utf8'), 'kind=scoped\nchecks=["macos","macos-capture","macos-go","macos-hotkey","windows"]\n');
  writeFileSync(output, '');
  run('');
  assert.equal(readFileSync(output, 'utf8'), 'kind=full\nchecks=' + JSON.stringify(scope([]).checks) + '\n');
});

test('tracked platform files retain their native Go check', () => {
  const paths = execFileSync('git', ['ls-files', '-z', 'internal', 'cmd'], {encoding: 'utf8'}).split('\0');
  for (const [pattern, check] of [[/_darwin(?:_test)?\.(go|m|h)$/, 'macos-go'], [/_windows(?:_(?:live_)?test)?\.go$/, 'windows']]) {
    const platform = paths.filter(path => pattern.test(path));
    assert.ok(platform.length > 0);
    for (const path of platform) assert.ok(scope([path]).checks.includes(check), path);
  }
});

test('workflow gates each native command and keeps the portable Worker on Linux', () => {
  const workflow = readFileSync('.github/workflows/ci.yml', 'utf8').replaceAll('\r\n', '\n');
  const mac = workflow.split('\n  macos-product:')[1].split('\n  shared-product:')[0];
  const linux = workflow.split('\n  shared-product:')[1].split('\n  shared-race:')[0];
  assert.match(mac, /runs-on: macos-latest\n/);
  assert.match(mac, /darwin arm64 1/);
  assert.match(mac, /xcrun --sdk macosx/);
  assert.doesNotMatch(workflow, /continue-on-error:/);
  for (const [job, plan, command] of [
    [mac, 'macos-go', 'node script/check-native-go.mjs'],
    [mac, 'macos-hotkey', 'bash script/hotkey-native-test.sh'],
    [mac, 'macos-keychain', 'node --test script/telegram-keychain.test.mjs'],
    [mac, 'macos-signing', 'node --test script/signing.test.mjs'],
    [mac, 'macos-capture', 'bash script/capture-native-test.sh --fixture-only'],
    [mac, 'macos-worker', 'bash script/ci-worker-report.sh'],
    [mac, 'ssh', 'make test-ssh-auth'],
    [linux, 'worker', 'bash script/ci-worker-report.sh'],
    [linux, 'linux-runtime', 'stage-headless'],
  ]) {
    const steps = job.split('\n      - ').filter(step => step.includes(command));
    assert.equal(steps.length, 1, command);
    assert.ok(steps[0].includes("if: contains(fromJSON(needs.scope.outputs.checks), '" + plan + "')"), command);
  }
  assert.match(workflow, /CI_WINDOWS_HOST: .*'windows-host'/);
  assert.match(readFileSync('script/check-windows.ps1', 'utf8'), /-PinnedHost:.*CI_WINDOWS_HOST -ne 'false'/);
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

test('Go-only Linux checks retain the real bundle path and skip the JS suite', {skip: process.platform === 'win32'}, t => {
  const cwd = mkdtempSync(join(tmpdir(), 'bot-ci-commands-'));
  t.after(() => rmSync(cwd, {recursive: true, force: true}));
  mkdirSync(join(cwd, 'script'));
  mkdirSync(join(cwd, 'frontend/dist'), {recursive: true});
  copyFileSync('script/check.sh', join(cwd, 'script/check.sh'));
  writeFileSync(join(cwd, 'script/env.sh'), [
    'go() { echo "go $*"; }', 'node() { echo "node $*"; }', 'python3() { echo "python3 $*"; }',
    'npm() { echo "npm $*"; if [[ $2 == build ]]; then echo fixture > frontend/dist/a2ui-channel.js; fi; }',
  ].join('\n'));
  writeFileSync(join(cwd, 'script/check-portable-go.sh'), 'echo "partition $1"');
  const run = frontend => execFileSync('bash', ['script/check.sh', 'portable-shared'], {
    cwd, encoding: 'utf8', env: {...process.env, CI_CHECK_FRONTEND: frontend, CI_CHECK_ART: 'false'},
  });
  const go = run('false');
  assert.match(go, /npm run build\npartition portable\ngo test .*TestBundledA2UICardsUseOriginalWeixinTextAndQuota.*\npartition race-light/);
  assert.doesNotMatch(go, /frontend-tests|check:i18n|check:a2ui-reference/);
  const mixed = run('true');
  assert.match(mixed, /npm run check:a2ui-reference\nnpm run check:i18n\nnpm run build/);
  assert.equal(mixed.match(/node script\/frontend-tests.mjs/g)?.length, 1);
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
