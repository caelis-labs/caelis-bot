import {execFileSync} from 'node:child_process';
import {appendFileSync} from 'node:fs';
import {isDeepStrictEqual} from 'node:util';
import {pathToFileURL} from 'node:url';
import {frontendTests} from './frontend-tests.mjs';
import {validateTag} from './release-version.mjs';

const releaseFiles = new Set(['package.json', 'package-lock.json', '.release-please-manifest.json', 'CHANGELOG.md']);
const jobs = ['shared', 'go', 'linux-upgrade', 'macos', 'windows'];
const full = ['shared', 'go', 'macos', 'macos-capture', 'windows', 'worker', 'ssh', 'linux-upgrade', 'art', 'workflow', 'release-fixtures'];
const frontendTestFiles = new Set(['script/frontend-tests.mjs', 'script/i18n.test.mjs', ...frontendTests]);
const documentation = path => (/\.md$/i.test(path) && !path.startsWith('internal/botskills/')) || path.startsWith('docs/');
const macosOnly = path => path.startsWith('resources/macos/') || /_darwin(?:_test)?\.(?:go|m|h)$/.test(path) ||
  /^script\/(?:build\.sh|build_and_run\.sh|dmg-requirements\.txt|prepare-appcast\.sh|telegram-keychain\.test\.mjs|desktop-probe\.swift|export-ui-icons\.swift|verify-caelis-runtime\.sh|verify-native-dependencies\.sh|verify-notarization-run\.mjs|updater-feed-test\.sh)$/.test(path) ||
  /^script\/(?:capture-native|hotkey-native|attachment-clipboard-native|pet-visibility-native|dmg|sign|notariz|sparkle|package|app-identity|development-signing|verify-signature|verify-dmg|updater-native)[^/]*\.(?:sh|mjs|m|py|swift)$/.test(path) ||
  /^script\/[^/]+-preview\.(?:m|sh)$/.test(path);
const macosReleaseFixture = path => /^script\/(?:dmg|sign|notariz|sparkle|package|development-signing|verify-signature|verify-dmg|verify-notarization-run|prepare-appcast|updater-(?:native|feed))/.test(path);
const windowsOnly = path => path.startsWith('resources/windows/') || /_windows(?:_(?:live_)?test)?\.(?:go|rc)$/.test(path) ||
  /^script\/(?:windows-|diagnose-windows|verify-windows)[^/]*\.(?:ps1|mjs)$/.test(path) ||
  /^script\/(?:build|build_and_run|check|smoke|package(?:-nsis|-zip)?)-windows\.ps1$/.test(path);
const linuxOnly = path => /_linux(?:_test)?\.go$|^deploy\/|^internal\/(?:headless|managedupdate|websurface|localproxy)\/|^cmd\/caelisbot-launcher\//.test(path) ||
  /^script\/(?:ci-linux|linux-|(?:verify|extract)-linux|prepare-linux|test[-_]linux|test-managed-update-linux|build-(?:managed-)?headless|headless-notices)/.test(path);
const dependency = path => ['go.mod', 'go.sum', 'package.json', 'package-lock.json', '.node-version', '.npmrc', '.gitattributes'].includes(path);
const sharedGo = path => /^(?:internal|cmd|protocol)\//.test(path) || path === 'main.go';
const workerRelated = path => /^(?:internal\/(?:app|backend|bot|botskills|chatlog|tasks|textchannel|workerpeer)\/|internal\/desktop\/worker|script\/worker-report-resident)/.test(path);
const sshRelated = path => /^(?:internal\/(?:machines|sshtransport|tasks|workerpeer|testsupport\/sshd)\/|internal\/backend\/(?:ssh\.go|api\/)|script\/ssh-auth-fixture)/.test(path);
const releaseScript = path => /^script\/(?:check-release-fixtures|release-|stable-release|github-release|publication|download-release|(?:publish|sync)-.*|r2-client|update(?:\.test|-manifest))/.test(path) ||
  path === 'release-please-config.json';
const frontendScript = path => frontendTestFiles.has(path) ||
  /^script\/(?:a2ui-chat-examples|build-a2ui-authoring|check-chat-a2ui|generate-chat-a2ui-reference|i18n-catalogs|i18n-inventory)\.mjs$/.test(path) ||
  /^script\/[^/]+-(?:browser(?:-check)?\.(?:cjs|mjs)|fixture\.(?:tsx|mjs)|preview\.mjs)$/.test(path) ||
  path.startsWith('script/fixtures/a2ui/');
const all = () => ({kind: 'full', checks: [...full]});

function selectChecks(paths) {
  const checks = new Set();
  const add = (...names) => names.forEach(name => checks.add(name));
  for (const path of paths) {
    if (documentation(path)) continue;
    if (/^script\/capture-native-test\.|^internal\/desktop\/(?:capture|permission_capture)/.test(path) && !windowsOnly(path)) {
      add('macos', 'macos-capture');
    }
    if (path === '.github/workflows/ci.yml' || path === 'Makefile' || /^script\/(?:check\.sh|check-portable-go\.sh|check-native-go\.mjs|ci-scope(?:\.test)?\.mjs|env\.sh)$/.test(path)) return all();
    if (path.startsWith('.github/workflows/')) {
      add('workflow', 'release-fixtures');
    } else if (dependency(path)) {
      for (const check of full) if (check !== 'workflow') add(check);
    } else if (path === 'script/build-worker-report-bot.mjs') {
      add('macos', 'worker');
    } else if (path === 'script/check-caelis-protocol.mjs') {
      add('shared', 'go', 'macos', 'windows');
    } else if (path === 'script/test_caelis_runtime.py') {
      add('shared', 'go', 'macos', 'windows', 'linux-upgrade');
    } else if (linuxOnly(path)) {
      add('shared', 'go', 'linux-upgrade');
      if (path.startsWith('script/')) add('release-fixtures');
    } else if (macosOnly(path)) {
      add('macos');
      if (workerRelated(path)) add('worker');
      if (macosReleaseFixture(path)) add('release-fixtures');
    } else if (windowsOnly(path)) {
      add('windows');
      if (path.startsWith('script/') || path.startsWith('resources/')) add('release-fixtures');
    } else if (releaseScript(path)) {
      add('release-fixtures');
    } else if (path.startsWith('internal/i18n/locales/')) {
      add('shared', 'go');
    } else if (sharedGo(path) || path.startsWith('resources/caelis-runtime/') || /^script\/(?:caelis-runtime|worker-report-resident|ssh-auth-fixture)/.test(path)) {
      add('shared', 'go', 'macos', 'windows');
      if (workerRelated(path)) add('worker');
      if (sshRelated(path)) add('ssh');
      if (path.startsWith('resources/caelis-runtime/') || path.startsWith('script/caelis-runtime') || path === 'main.go') add('linux-upgrade');
    } else if (/^(?:art\/|frontend\/public\/models\/|resources\/character-pack\.json$|script\/(?:asset-pack|smoke-assets))/.test(path)) {
      add('shared', 'art');
    } else if (frontendScript(path) || /^(?:frontend\/|vite\.config\.ts$|tsconfig\.json$)/.test(path)) {
      add('shared');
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
  return paths.length ? selectChecks(paths) : all();
}

export function requireResults(checks, scope, results) {
  if (scope !== 'success') throw new Error('CI scope validation did not pass');
  if (!Array.isArray(checks) || new Set(checks).size !== checks.length || checks.some(check => !full.includes(check))) {
    throw new Error('Invalid CI check selection');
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
