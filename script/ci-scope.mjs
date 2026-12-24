import {execFileSync} from 'node:child_process';
import {appendFileSync} from 'node:fs';
import {isDeepStrictEqual} from 'node:util';
import {pathToFileURL} from 'node:url';
import {frontendTests} from './frontend-tests.mjs';
import {validateTag} from './release-version.mjs';

const releaseFiles = new Set(['package.json', 'package-lock.json', '.release-please-manifest.json', 'CHANGELOG.md']);
const jobs = ['shared', 'go', 'linux-upgrade', 'macos', 'windows'];
// A step always brings its owning job. Use the same dependency rules at the
// gate, so a missing parent cannot turn a selected fixture into a green skip.
const requires = {
  frontend: ['shared'], art: ['frontend'], go: ['shared'], worker: ['shared'],
  'linux-runtime': ['shared'], 'windows-host': ['windows'],
  'macos-config': ['macos'], 'macos-go': ['macos'], 'macos-hotkey': ['macos'], 'macos-capture': ['macos'],
  'macos-keychain': ['macos'], 'macos-signing': ['macos'], 'macos-worker': ['macos'], ssh: ['macos'],
};
const full = [...new Set([...jobs, ...Object.keys(requires), 'workflow', 'release-fixtures', 'identity'])].sort();
const all = () => ({kind: 'full', checks: [...full]});
const documentation = path => path.startsWith('docs/') || /^(?:README(?:\.zh-CN)?|CHANGELOG|AGENTS)\.md$/.test(path);
const frontendTestFiles = new Set(['script/frontend-tests.mjs', 'script/i18n.test.mjs', ...frontendTests]);
const frontendScript = path => frontendTestFiles.has(path) ||
  /^script\/(?:a2ui-chat-examples|build-a2ui-authoring|check-chat-a2ui|generate-chat-a2ui-reference|i18n-catalogs|i18n-inventory)\.mjs$/.test(path) ||
  /^script\/[^/]+-(?:browser(?:-check)?\.(?:cjs|mjs)|fixture\.(?:tsx|mjs)|preview\.mjs)$/.test(path) ||
  path.startsWith('script/fixtures/a2ui/');
const releaseScript = path => /^script\/(?:check-release-fixtures|release-|stable-release|github-release|publication|download-release|(?:publish|sync)-.*|r2-client|update(?:\.test|-manifest))/.test(path) ||
  /^script\/(?:notariz|verify-notarization|dmg|verify-dmg|sparkle|prepare-appcast|updater-feed|linux-publish|(?:verify|extract)-linux)/.test(path) ||
  /^script\/(?:windows-(?:installer|portable|publication|publish|release|update|version|zip|nsis)|verify-windows|package)/.test(path) ||
  path === 'release-please-config.json';

// Only ignore edits to test names in the opt-in external Host smoke recipe.
// Changes to shell commands, shared variables, CI targets or missing blobs
// still invalidate the entire plan.
function smokeListOnly(readBase, readHead) {
  const normalize = source => source.replace(/^(smoke-caelis:\n\t[^\n]+ -run "\^\()Test\w+(?:\|Test\w+)*(\)\$\$" \.\/internal\/backend\/caelis')$/m, '$1$2');
  try {
    const before = readBase('Makefile'), after = readHead('Makefile');
    return before !== after && normalize(before) === normalize(after);
  } catch { return false; }
}

// Keep special fixtures independent of the desktop Go suite. The Worker
// driver uses serve, while SSH exercises the shipped system client and sshd.
const workerRelated = path => /^internal\/(?:app|backend|bot|botpolicy|botskills|botworkspace|chatlog|eventcallback|eventplan|headless|localipc|localstate|notebook|runtimeenv|sharedruntime|tasks|textchannel|toolcontract|websurface|worker\w+)\//.test(path) ||
  /^internal\/desktop\/(?:worker|service)/.test(path);
const sshRelated = path => /^internal\/(?:machines|sshtransport|tasks|workerpeer|workerread|workerfiles|testsupport\/sshd|sharedruntime|localstate|runtimeenv|secretstore|lockwait|diagnosticlog|backend\/api)\//.test(path) ||
  /^internal\/backend\/ssh/.test(path);
const upgradeScript = path => /^deploy\/|^script\/(?:ci-linux|linux-(?:release|update)|prepare-linux|test[-_]linux|test-managed-update-linux|build-(?:managed-)?headless|headless-notices)/.test(path);

// These packages aren't dependencies of TestNativeIdleResidentRenewal.
// Retain the real pinned Host by default for shared state and backend inputs.
const windowsHost = path => !/^internal\/(?:desktop|app|backend\/codex|windowsupdate|windowsnotifications|sshtransport|machines|workerpeer|managedupdate|updates|modelcatalog|contentpack|weixin|runtimeinstall)\/|^cmd\//.test(path);

function productChecks(path, add) {
  const windows = /_windows(?:_(?:live_)?test)?\.(?:go|rc)$/.test(path);
  const darwin = /_darwin(?:_test)?\.(?:go|m|h)$/.test(path);
  const linux = /_linux(?:_test)?\.go$/.test(path);
  if (!windows && !linux) {
    if (/^internal\/desktop\/(?:hotkey|shortcut)/.test(path)) add('macos-hotkey');
    if (/^internal\/desktop\/(?:capture|permission_capture)/.test(path)) add('macos-capture');
    if (/^internal\/(?:telegram|weixin)\/secret/.test(path)) add('macos-keychain');
    if (sshRelated(path)) add('ssh');
  }
  if (!windows && !path.endsWith('_test.go') && workerRelated(path)) {
    // Shared socket discovery and ownership also have Darwin-specific branches.
    const native = darwin || /^internal\/backend\/codex\/(?:socket|recovery|recovered_owner_unix)\.go$/.test(path);
    add(native ? 'macos-worker' : 'worker');
  }
  if (darwin) return add('macos-go');
  if (windows) return add(windowsHost(path) ? 'windows-host' : 'windows');

  if (/^internal\/(?:managedupdate\/|updates\/|localstate\/|app\/update_runtime|headless\/(?:run|managed_updates)|websurface\/managed_updates)|^cmd\/caelisbot-launcher\//.test(path)) add('linux-upgrade');
  if (/^internal\/desktop\/assets\//.test(path)) add('art');
  if (/^internal\/(?:websurface|botskills|botworkspace|i18n|contentpack)\/|^cmd\/(?:contract-gen|web-fixture)\//.test(path)) add('frontend');

  add('go');
  if (linux || /^internal\/(?:headless|websurface|localproxy|i18n\/locales)\/|^cmd\/(?:caelisbot-launcher|caelisbot-local-proxy|contract-gen|web-fixture)\//.test(path)) return;
  // Desktop tests link the shared app, backend, runtime and state owners.
  // Test helpers can also be used by platform-tagged tests in their package.
  add('macos-go', windowsHost(path) ? 'windows-host' : 'windows');
}

function selectChecks(paths, readBase, readHead) {
  const checks = new Set();
  function add(...names) {
    for (const name of names) {
      checks.add(name);
      if (requires[name]) add(...requires[name]);
    }
  }
  for (const path of paths) {
    if (documentation(path)) continue;
    if (path === 'Makefile') {
      if (!smokeListOnly(readBase, readHead)) return all();
      add('go');
      continue;
    }
    if (path === '.github/workflows/ci.yml' || path === 'resources/macos/Info.plist' ||
        /^script\/(?:ci-scope(?:\.test)?\.mjs|check\.sh|check-portable-go\.sh|check-native-go\.mjs|env\.sh)$/.test(path)) return all();
    if (/^\.github\/workflows\/(?:caelis-runtime-pin|linux-release|notarization-status|portability|release-please|release|sync-r2|windows-preview)\.yml$/.test(path)) {
      add('workflow', 'release-fixtures');
      continue;
    }
    if (['go.mod', 'go.sum', 'package.json', 'package-lock.json', '.node-version', '.npmrc', '.gitattributes'].includes(path)) return all();

    if (/^script\/(?:worker-report-resident|build-worker-report-bot)\.mjs$|^script\/ci-worker-report\.sh$/.test(path)) {
      add('worker', 'macos-worker');
    } else if (path.startsWith('script/ssh-auth-fixture/')) {
      add('ssh');
    } else if (/^script\/hotkey-native/.test(path)) {
      add('macos-hotkey');
    } else if (/^script\/capture-native/.test(path)) {
      add('macos-capture');
    } else if (path === 'script/telegram-keychain.test.mjs') {
      add('macos-keychain');
    } else if (path === 'script/app-identity.sh' || path === 'script/development-signing.sh') {
      add('identity');
    } else if (/^script\/(?:sign|verify-signature|verify-native-dependencies|build\.sh|build_and_run\.sh)/.test(path) || path === 'resources/macos/entitlements.plist') {
      add('macos-signing', 'release-fixtures');
    } else if (/^script\/(?:caelis-runtime|test_caelis_runtime|check-caelis-protocol|release-network)|^resources\/caelis-runtime\/|^protocol\/caelis\//.test(path)) {
      add('linux-runtime', 'windows-host');
      if (releaseScript(path)) add('release-fixtures');
    } else if (path.startsWith('resources/windows/')) {
      add('windows', 'release-fixtures');
    } else if (releaseScript(path)) {
      add('release-fixtures');
    } else if (upgradeScript(path)) {
      add('linux-upgrade', 'release-fixtures');
    } else if (/^(?:art\/|frontend\/public\/(?:models\/|icons\/caelis-avatar\.png)|resources\/(?:character-pack\.json|macos\/CaelisBot\.icns)|script\/(?:asset-pack|smoke-assets))/.test(path)) {
      add('art');
      if (path === 'script/asset-pack.mjs' || path === 'script/asset-pack-link.test.mjs') add('windows');
    } else if (frontendScript(path) || /^(?:frontend\/|vite\.config\.ts$|tsconfig\.json$)/.test(path)) {
      add('frontend');
      if (path === 'script/build-config.test.mjs') add('macos-config');
    } else if (/^script\/(?:windows-|diagnose-windows|wails-windows|(?:build|build_and_run|check|smoke)-windows)/.test(path)) {
      add('windows-host', 'release-fixtures');
    } else if (path === 'main.go') {
      add('go', 'macos-go', 'windows', 'macos-worker', 'ssh', 'linux-upgrade');
    } else if (/^(?:internal|cmd)\/.*\.(?:go|m|h|rc)$/.test(path) ||
        /^internal\/(?:botskills|plugins|desktop\/assets|backend\/codex\/schema|i18n\/locales|botworkspace|managedupdate|windowsupdate)\/|^internal\/.*\/testdata\//.test(path)) {
      productChecks(path, add);
    } else {
      return all();
    }
  }
  return {kind: 'scoped', checks: [...checks].sort()};
}

// Only version values may differ. Labels, authors and branch names never grant
// a fast path: a release PR that changes a dependency or script gets full checks.
export function classifyChanges(paths, readBase, readHead) {
  if (paths.length && paths.every(documentation)) return {kind: 'docs', checks: []};
  if (paths.length && paths.every(path => releaseFiles.has(path))) {
    try {
      const before = {}, after = {};
      for (const path of ['package.json', 'package-lock.json', '.release-please-manifest.json']) {
        before[path] = JSON.parse(readBase(path));
        after[path] = JSON.parse(readHead(path));
      }
      const version = after['package.json'].version;
      validateTag(`v${version}`);
      if (after['package-lock.json'].version !== version ||
          after['package-lock.json'].packages[''].version !== version ||
          after['.release-please-manifest.json']['.'] !== version) throw new Error('Version mismatch');
      for (const data of [before, after]) {
        delete data['package.json'].version;
        delete data['package-lock.json'].version;
        delete data['package-lock.json'].packages[''].version;
        delete data['.release-please-manifest.json']['.'];
      }
      if (isDeepStrictEqual(before, after)) return {kind: 'release', checks: []};
    } catch {
      // Unknown or malformed metadata must go through the normal checks.
    }
  }
  return paths.length ? selectChecks(paths, readBase, readHead) : all();
}

export function requireResults(checks, scope, results) {
  if (scope !== 'success') throw new Error('CI scope validation did not pass');
  if (!Array.isArray(checks) || new Set(checks).size !== checks.length || checks.some(check => !full.includes(check))) {
    throw new Error('Invalid CI check selection');
  }
  for (const check of checks) {
    for (const parent of requires[check] ?? []) {
      if (!checks.includes(parent)) throw new Error('Missing CI dependency for ' + check);
    }
  }
  for (const job of ['shared', 'macos']) {
    if (checks.includes(job) && !checks.some(check => requires[check]?.includes(job))) {
      throw new Error('Empty CI job: ' + job);
    }
  }
  if (Object.keys(results).sort().join(',') !== [...jobs].sort().join(',')) throw new Error('Missing CI job result');
  for (const job of jobs) {
    const expected = checks.includes(job) ? 'success' : 'skipped';
    if (results[job] !== expected) throw new Error(`Required ${job} check: expected ${expected}, got ${results[job]}`);
  }
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  if (process.argv[2] === '--gate') {
    requireResults(JSON.parse(process.env.CI_CHECKS || 'null'), process.env.CI_SCOPE_RESULT, {
      shared: process.env.CI_SHARED_RESULT,
      go: process.env.CI_SHARED_RACE_RESULT,
      'linux-upgrade': process.env.CI_LINUX_UPGRADE_RESULT,
      macos: process.env.CI_MACOS_RESULT,
      windows: process.env.CI_WINDOWS_RESULT,
    });
    console.log('Required product checks passed.');
  } else {
    const base = process.env.CI_BASE_SHA;
    let result = all();
    if (base) {
      if (!/^[a-f0-9]{40}$/.test(base)) throw new Error('Invalid CI base commit');
      const git = args => execFileSync('git', args, {encoding: 'utf8'});
      // An older PR's event base may precede both shallow merge parents.
      // Fetch that exact object; never substitute a moving branch or skip checks.
      try { execFileSync('git', ['cat-file', '-e', `${base}^{commit}`], {stdio: 'ignore'}); }
      catch { git(['fetch', '--no-tags', '--depth=1', 'origin', base]); }
      git(['diff', '--check', base, 'HEAD']);
      const paths = git(['diff', '--name-only', '--no-renames', '-z', base, 'HEAD']).split('\0').filter(Boolean);
      result = classifyChanges(paths, path => git(['show', `${base}:${path}`]), path => git(['show', `HEAD:${path}`]));
    }
    if (process.env.GITHUB_OUTPUT) appendFileSync(process.env.GITHUB_OUTPUT, `kind=${result.kind}\nchecks=${JSON.stringify(result.checks)}\n`);
    console.log(`CI scope: ${result.kind} [${result.checks.join(', ')}]`);
  }
}
