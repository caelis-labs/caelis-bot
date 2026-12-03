import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {test} from 'node:test';
import {platformAssets} from './release-assets.mjs';
import {promoteStable, resolveStableSource} from './stable-release.mjs';

const tag = 'v0.1.2';
const sha = 'a'.repeat(40);
const targets = ['macos', 'linux', 'windows'];
const inventory = targets.flatMap(platform => platformAssets(platform, tag, {windowsUpdates: true}));

function fixture() {
  let edits = 0;
  const release = {id: 42, tag_name: tag, draft: true, prerelease: false,
    assets: inventory.map(name => ({name, state: 'uploaded', size: 1, digest: `sha256:${'b'.repeat(64)}`}))};
  const controls = {sha, loseEditResponse: false};
  return {release, controls, edits: () => edits, run(command, args) {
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

test('release-please output must agree with the main tag and every package version', () => {
  const version = tag.slice(1);
  let lockVersion = version, onMain = true;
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
    return JSON.stringify({version, packages: {'': {version: lockVersion}}, '.': version});
  };
  assert.equal(resolveStableSource(tag, sha, git), sha);
  assert.throws(() => resolveStableSource(tag, 'b'.repeat(40), git), /expected commit/);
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
  assert.match(stable, /publish_updates: true/);
  assert.match(get('release'), /Require verified notarization before publication[\s\S]*?run: exit 1/);
});
