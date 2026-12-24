import assert from 'node:assert/strict';
import {generateKeyPairSync, sign} from 'node:crypto';
import {mkdtempSync, readFileSync, rmSync, writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {linuxNames, distributionNames} from './linux-release.mjs';
import {receiptFor} from './publication.mjs';
import {test} from 'node:test';
import {platformAssets} from './release-assets.mjs';
import {promoteStable, recoverStable, resolveStableSource} from './stable-release.mjs';
import {digest} from './update-manifest.mjs';
import {qualify} from './windows-update-manifest.mjs';

const tag = 'v0.1.2';
const sha = 'a'.repeat(40);
const targets = ['macos', 'linux', 'windows'];
const inventory = targets.flatMap(platform => platformAssets(platform, tag, {windowsUpdates: true}));

function fixture(bytes = new Map()) {
  let edits = 0;
  const info = (name, index) => ({id: index + 100, name, state: 'uploaded', size: bytes.get(name)?.length ?? 1,
    digest: `sha256:${bytes.has(name) ? digest(bytes.get(name)) : 'b'.repeat(64)}`});
  const release = {id: 42, tag_name: tag, draft: true, prerelease: false, assets: inventory.map(info)};
  const controls = {sha, loseEditResponse: false};
  const downloaded = new Set();
  return {release, controls, downloaded, edits: () => edits, run(command, args) {
    assert.equal(command, 'gh');
    const [verb, endpoint, read] = args;
    if (verb === 'api' && endpoint.endsWith(`/commits/${tag}`)) return JSON.stringify({sha: controls.sha});
    if (verb === 'api' && endpoint.endsWith(`/releases/tags/${tag}`)) {
      if (release.draft) throw Object.assign(new Error('draft'), {stderr: 'HTTP 404'});
      return JSON.stringify(release);
    }
    if (verb === 'api' && endpoint.endsWith('/releases?per_page=100')) {
      return JSON.stringify([{id: 41, tag_name: 'v0.1.1', draft: true}, release]);
    }
    assert.equal(verb, 'release');
    if (endpoint === 'download') {
      assert.equal(read, tag);
      const destination = args[args.indexOf('--dir') + 1];
      for (const [index, option] of args.entries()) {
        if (option !== '--pattern') continue;
        const name = args[index + 1];
        writeFileSync(join(destination, name), controls.patchDownload?.(name) ?? bytes.get(name));
        downloaded.add(name);
      }
      if (downloaded.size === inventory.length) controls.afterDownload?.();
      return '';
    }

    assert.equal(endpoint, 'edit');
    assert.equal(read, tag);
    assert.ok(args.includes('--draft=false') && args.includes('--latest=false'));
    edits++;
    release.draft = false;
    if (controls.loseEditResponse) throw new Error('Response lost');
  }};
}

test('promotion requires complete, uploaded Mac, Linux and signed Windows inventories', () => {
  assert.equal(inventory.length, 30);
  assert.equal(new Set(inventory).size, inventory.length);
  for (const platform of targets) {
    const f = fixture();
    const missing = platform === 'windows' ? 'windows-update.json.sig' : platformAssets(platform, tag)[0];
    f.release.assets = f.release.assets.filter(asset => asset.name !== missing);
    assert.throws(() => promoteStable(tag, sha, f.run), /assets incomplete/);
    assert.equal(f.edits(), 0);
  }
  const f = fixture();
  f.release.assets[0].state = 'starter';
  assert.throws(() => promoteStable(tag, sha, f.run), /assets incomplete/);
  f.controls.sha = 'c'.repeat(40);
  assert.throws(() => promoteStable(tag, sha, f.run), /tag moved/);
  assert.equal(f.edits(), 0);
});

test('an unknown visibility change is reconciled by release identity and never repeated', () => {
  const f = fixture();
  f.controls.loseEditResponse = true;
  assert.equal(promoteStable(tag, sha, f.run).id, 42);
  assert.equal(promoteStable(tag, sha, f.run).draft, false);
  assert.equal(f.edits(), 1);
});

function signedFixture(t, sources = {}) {
  const directory = mkdtempSync(join(tmpdir(), 'caelis-signed-recovery-'));
  t.after(() => rmSync(directory, {recursive: true, force: true}));
  const keys = {}, signers = {}, assets = new Map();
  for (const platform of targets) {
    const {privateKey, publicKey} = generateKeyPairSync('ed25519');
    const rawKey = publicKey.export({format: 'der', type: 'spki'}).subarray(-32).toString('base64');
    signers[platform] = bytes => sign(null, Buffer.from(bytes), privateKey).toString('base64');
    if (platform === 'macos') keys.sparkle = rawKey;
    else {
      keys[platform] = join(directory, platform + '.key');
      writeFileSync(keys[platform], rawKey);
    }
  }
  const version = tag.slice(1);
  const put = (name, bytes) => assets.set(name, Buffer.from(bytes));
  const json = (name, value) => put(name, JSON.stringify(value) + '\n');
  const checksum = name => `${digest(assets.get(name))}  ${name}\n`;
  const signedJSON = (platform, name, value) => {
    json(name, value);
    put(name + '.sig', signers[platform](assets.get(name)) + '\n');
  };

  const macName = `Caelis-Bot-${version}-macos-arm64.dmg`;
  put(macName, 'fixture DMG');
  put(macName + '.sha256', checksum(macName));
  const dmg = assets.get(macName);
  const feed = `<sparkle:version>${version}</sparkle:version><enclosure url="https://releases.caelis.dev/caelis-bot/releases/${tag}/${macName}" length="${dmg.length}" sparkle:edSignature="${signers.macos(dmg)}"/>\n`;
  put('appcast.xml', feed + `<!-- sparkle-signatures: edSignature: ${signers.macos(feed)} length: ${Buffer.byteLength(feed)} -->\n`);
  const macSource = sources.macos ?? sha;
  signedJSON('macos', 'latest.json', {schema: 1, tag, version, file: macName, source: macSource, length: dmg.length,
    sha256: digest(dmg), appcastSHA256: digest(assets.get('appcast.xml'))});
  for (const [name, bytes] of assets) writeFileSync(join(directory, name), bytes);
  const receipt = receiptFor(directory, {tag, source: macSource, os: 'macos', arch: 'arm64',
    channel: 'stable', validation: 'developer-id-notarized-stapled-gatekeeper'});
  json(receipt.receipt, receipt);

  for (const arch of ['amd64', 'arm64']) {
    const n = linuxNames(version, arch);
    const source = sources[arch] ?? sha;
    put(n.archive, 'fixture Linux archive ' + arch);
    const launcher = Buffer.alloc(64);
    Buffer.from('7f454c460201', 'hex').copy(launcher);
    launcher.writeUInt16LE(arch === 'amd64' ? 62 : 183, 18);
    put(n.launcher, launcher);
    put(n.script, 'fixture shell installer');
    put(n.installer, 'fixture Python installer');
    const identity = {schema: 1, product: 'caelisbot', channel: 'stable', buildKind: 'release', platform: n.platform, version, source};
    signedJSON('linux', n.manifest, {...identity, flavor: 'bundled', launcher: 1, stateSchema: 1, file: n.archive,
      length: assets.get(n.archive).length, sha256: digest(assets.get(n.archive))});
    const members = distributionNames(version, arch).filter(name => ![n.bootstrap, n.bootstrap + '.sig'].includes(name));
    put(n.checksum, members.filter(name => name !== n.checksum).map(checksum).join(''));
    signedJSON('linux', n.bootstrap, {...identity, assets: members.map(name => ({
      name, length: assets.get(name).length, sha256: digest(assets.get(name)),
    }))});
  }

  const windowsSource = sources.windows ?? sha;
  for (const [format, ext] of [['nsis', '-Setup.exe'], ['zip', '.zip']]) {
    const file = `Caelis-Bot-${version}-windows-amd64-stable${ext}`;
    put(file, 'Windows build fixture ' + format);
    put(file + '.sha256', checksum(file));
    json(file + '.build.json', {schema: 1, version, source: windowsSource, channel: 'stable', platform: 'windows-amd64',
      format, dirty: false, signed: false, signingPolicy: 'unsigned-stable', sha256: digest(assets.get(file))});
    for (const name of [file, file + '.sha256', file + '.build.json']) writeFileSync(join(directory, name), assets.get(name));
  }
  signedJSON('windows', 'windows-update.json', qualify(directory, tag, windowsSource));
  assert.deepEqual([...assets.keys()].sort(), [...inventory].sort());
  return {assets, keys, signers};
}

test('recovery verifies the complete signed draft and reconciles a lost promotion response', t => {
  const {assets, keys} = signedFixture(t);
  const f = fixture(assets);
  f.controls.loseEditResponse = true;
  assert.equal(recoverStable(tag, sha, keys, f.run).draft, false);
  assert.equal(f.downloaded.size, inventory.length);
  assert.equal(f.edits(), 1);
  const current = fixture(assets);
  current.release.draft = false;
  assert.equal(recoverStable(tag, sha, keys, current.run).draft, false);
  assert.equal(current.edits(), 0);
});

test('recovery rejects bad signatures despite matching GitHub inventory digests', t => {
  const {assets, keys} = signedFixture(t);
  for (const [name, error] of [
    ['latest.json.sig', /Invalid update signature/],
    ['linux-amd64-install.json.sig', /Invalid manifest signature/],
    ['linux-arm64-update.json.sig', /Invalid manifest signature/],
    ['windows-update.json.sig', /Windows update signature mismatch/],
  ]) {
    const changed = new Map(assets);
    changed.set(name, Buffer.from(Buffer.alloc(64).toString('base64') + '\n'));
    const f = fixture(changed);
    assert.throws(() => recoverStable(tag, sha, keys, f.run), error);
    assert.equal(f.edits(), 0);
    assert.equal(f.release.draft, true);
  }
});

test('recovery rejects valid signatures bound to another source or a mismatched macOS receipt', t => {
  for (const [platform, error] of [
    ['macos', /macOS release source/], ['amd64', /Linux amd64 source/],
    ['arm64', /Linux arm64 source/], ['windows', /Exact clean unsigned channel artifacts required/],
  ]) {
    const {assets, keys} = signedFixture(t, {[platform]: 'c'.repeat(40)});
    const f = fixture(assets);
    assert.throws(() => recoverStable(tag, sha, keys, f.run), error);
    assert.equal(f.edits(), 0);
  }
  const {assets, keys} = signedFixture(t);
  const name = inventory.find(asset => asset.endsWith('publication.json'));
  const receipt = JSON.parse(assets.get(name));
  receipt.assets[0].length++;
  assets.set(name, Buffer.from(JSON.stringify(receipt)));
  const f = fixture(assets);
  assert.throws(() => recoverStable(tag, sha, keys, f.run), /receipt differs/);
  assert.equal(f.edits(), 0);
});

test('recovery rejects signed metadata for the wrong version or tag', t => {
  const {assets, keys, signers} = signedFixture(t);
  for (const [platform, file, change, error] of [
    ['macos', 'latest.json', {version: '0.1.1'}, /Invalid update manifest/],
    ['windows', 'windows-update.json', {tag: 'v0.1.1'}, /artifact\/source mismatch/],
  ]) {
    const changed = new Map(assets);
    const signed = Buffer.from(JSON.stringify({...JSON.parse(changed.get(file)), ...change}));
    changed.set(file, signed);
    changed.set(file + '.sig', Buffer.from(signers[platform](signed) + '\n'));
    const f = fixture(changed);
    assert.throws(() => recoverStable(tag, sha, keys, f.run), error);
    assert.equal(f.edits(), 0);
  }
});

test('recovery refuses download mismatches or a changed release, tag or asset identity', t => {
  const {assets, keys} = signedFixture(t);
  for (const mutate of [
    f => f.release.id++,
    f => f.release.assets[0].id++,
    f => {f.controls.sha = 'b'.repeat(40);},
  ]) {
    const f = fixture(assets);
    f.controls.afterDownload = () => mutate(f);
    assert.throws(() => recoverStable(tag, sha, keys, f.run), /changed during recovery|tag moved/);
    assert.equal(f.edits(), 0);
  }
  const f = fixture(assets);
  f.controls.patchDownload = name => name === 'windows-update.json' ? Buffer.from('wrong download') : undefined;
  assert.throws(() => recoverStable(tag, sha, keys, f.run), /Draft asset differs/);
  assert.equal(f.edits(), 0);
});

test('release-please output must agree with the main tag and every package version', () => {
  const version = tag.slice(1);
  let lockVersion = version, onMain = true, development = false;
  const git = ([command, arg, source, target]) => {
    if (command === 'rev-parse') {
      assert.equal(arg, `refs/tags/${tag}^{commit}`);
      return sha;
    }
    if (command === 'merge-base') {
      assert.deepEqual([arg, source, target], ['--is-ancestor', sha, 'origin/main']);
      if (!onMain) throw new Error('Release is outside main');
      return '';
    }
    assert.equal(command, 'show');
    assert.ok(arg.startsWith(sha + ':'));
    if (arg.endsWith(':protocol/caelis/manifest.json')) return JSON.stringify(development ? {source: {commit: sha}} : {});
    return JSON.stringify({version, packages: {'': {version: lockVersion}}, '.': version});
  };
  assert.equal(resolveStableSource(tag, sha, git), sha);
  assert.throws(() => resolveStableSource(tag, 'b'.repeat(40), git), /expected commit/);
  development = true;
  assert.throws(() => resolveStableSource(tag, sha, git), /published Caelis pin/);
  development = false;
  lockVersion = '0.0.0';
  assert.throws(() => resolveStableSource(tag, sha, git), /version metadata/);
  onMain = false;
  assert.throws(() => resolveStableSource(tag, sha, git), /outside main/);
});

test('only the protected workflow coordinates stable visibility and R2 after staging', () => {
  const get = name => readFileSync(`.github/workflows/${name}.yml`, 'utf8');
  const stable = get('release-please');
  assert.match(stable, /push:\n    branches: \[main\]/);
  assert.doesNotMatch(stable, /^  (?:pull_request|release):/m);
  assert.match(stable, /needs: \[source, dmg, linux, windows\][\s\S]*?needs\.dmg\.result == 'success' && needs\.linux\.result == 'success' && needs\.windows\.result == 'success'/);
  assert.match(stable, /needs: \[source, promote\][\s\S]*?fail-fast: false/);
  for (const name of ['release', 'linux-release', 'windows-preview']) {
    assert.match(stable, new RegExp(`uses: \\./\\.github/workflows/${name}\\.yml[\\s\\S]*?tag: \\$\\{\\{ needs\\.source\\.outputs\\.tag \\}\\}[\\s\\S]*?source: \\$\\{\\{ needs\\.source\\.outputs\\.sha \\}\\}`));
    assert.match(get(name), /workflow_call:/);
    assert.match(get(name), /workflow_dispatch:/);
    assert.match(get(name), /needs\.publish\.outputs\.public == 'true'/);
  }
  assert.match(stable, /validate_only: \$\{\{ inputs\.promote_tag != '' \}\}/);
  assert.match(stable, /needs\.source\.outputs\.sha != '' &&\s+needs\.dmg\.outputs\.validated_sha == needs\.source\.outputs\.sha &&/);
  assert.match(stable, /inputs\.promote_tag != '' && needs\.dmg\.result == 'success' && needs\.linux\.result == 'skipped'/);
  assert.match(stable, /publish_updates: true/);
  assert.match(stable, /if: inputs\.promote_tag == ''[\s\S]*?run: node script\/stable-release\.mjs promote/);
  assert.match(stable, /name: Verify existing artifacts and publish the recovered draft\n        if: inputs\.promote_tag != ''[\s\S]*?run: node script\/stable-release\.mjs recover/);
  assert.match(get('release'), /Require verified notarization before publication[\s\S]*?run: exit 1/);
});
