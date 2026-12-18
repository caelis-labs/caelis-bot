import {execFileSync} from 'node:child_process';
import {appendFileSync, mkdtempSync, readFileSync, rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {pathToFileURL} from 'node:url';
import {isDeepStrictEqual} from 'node:util';
import {findRelease, repository, setReleasePublic} from './github-release.mjs';
import {verifyLinux} from './linux-release.mjs';
import {receiptFor, validateReceipt} from './publication.mjs';
import {platformAssets} from './release-assets.mjs';
import {releaseCommand} from './release-network.mjs';
import {validateTag} from './release-version.mjs';
import {digest, verifyDirectory} from './update-manifest.mjs';
import {verifyPublication} from './windows-update-manifest.mjs';

const platforms = ['macos', 'linux', 'windows'];

export function resolveStableSource(tag, expected, git = args => execFileSync('git', args, {encoding: 'utf8'}).trim()) {
  const version = validateTag(tag);
  const sha = git(['rev-parse', `refs/tags/${tag}^{commit}`]);
  if (!/^[a-f0-9]{40}$/.test(sha) || (expected && sha !== expected)) {
    throw new Error('Stable release source differs from the expected commit');
  }
  git(['merge-base', '--is-ancestor', sha, 'origin/main']);
  const read = path => JSON.parse(git(['show', `${sha}:${path}`]));
  if (read('protocol/caelis/manifest.json').source) throw new Error('Stable Bot releases require a published Caelis pin');
  const pkg = read('package.json'), lock = read('package-lock.json');
  if ([pkg.version, lock.version, lock.packages[''].version, read('.release-please-manifest.json')['.']].some(v => v !== version)) {
    throw new Error('Stable release version metadata differs from the tag');
  }
  return sha;
}

function stableRelease(tag, source, run) {
  const expected = platforms.flatMap(platform => platformAssets(platform, tag, {windowsUpdates: true}));
  const verifySource = () => {
    const commit = JSON.parse(run('gh', ['api', `repos/${repository}/commits/${tag}`]));
    if (!/^[a-f0-9]{40}$/.test(source) || commit.sha !== source) throw new Error('Stable release tag moved');
  };
  const read = () => {
    const current = findRelease(tag, run);
    if (!current || current.prerelease) throw new Error('Expected an existing stable release');
    const missing = expected.filter(name => !current.assets?.some(asset => asset.name === name &&
      asset.state === 'uploaded' && Number.isSafeInteger(asset.size) && asset.size > 0 &&
      /^sha256:[a-f0-9]{64}$/.test(asset.digest)));
    if (missing.length) throw new Error(`Stable release assets incomplete: ${missing.join(', ')}`);
    return current;
  };
  verifySource();
  return {expected, read, verifySource};
}

export function promoteStable(tag, source, run = releaseCommand) {
  const {read} = stableRelease(tag, source, run);
  return setReleasePublic(read(), read, run);
}

export function recoverStable(tag, source, {sparkle, linux, windows}, run = releaseCommand) {
  const {expected, read, verifySource} = stableRelease(tag, source, run);
  const snapshot = release => {
    if (!Number.isSafeInteger(release.id) || release.id <= 0 || release.assets.length !== expected.length) {
      throw new Error('Recovery requires the exact stable release inventory');
    }
    return expected.map(name => {
      const {id, digest, size} = release.assets.find(asset => asset.name === name);
      if (!Number.isSafeInteger(id) || id <= 0) throw new Error(`Missing GitHub asset identity: ${name}`);
      return {name, id, digest, size};
    });
  };
  const release = read();
  const inventory = snapshot(release);
  const directory = mkdtempSync(join(tmpdir(), 'caelis-stable-recovery-'));
  try {
    for (const platform of platforms) {
      const names = platformAssets(platform, tag, {windowsUpdates: true});
      run('gh', ['release', 'download', tag, '--repo', repository, '--dir', directory, '--clobber',
        ...names.flatMap(name => ['--pattern', name])]);
    }
    for (const asset of inventory) {
      const bytes = readFileSync(join(directory, asset.name));
      if (bytes.length !== asset.size || `sha256:${digest(bytes)}` !== asset.digest) {
        throw new Error(`Draft asset differs from GitHub inventory: ${asset.name}`);
      }
    }

    const manifest = verifyDirectory(directory, tag, sparkle);
    if (manifest.source !== source) throw new Error('macOS release source differs from the stable tag');
    const mac = receiptFor(directory, {
      tag, source, os: 'macos', arch: 'arm64', channel: 'stable', validation: 'developer-id-notarized-stapled-gatekeeper',
    });
    const receipt = validateReceipt(JSON.parse(readFileSync(join(directory, mac.receipt), 'utf8')));
    if (!isDeepStrictEqual(receipt, mac)) throw new Error('macOS publication receipt differs from the verified assets');

    const version = validateTag(tag);
    for (const arch of ['amd64', 'arm64']) {
      const {index} = verifyLinux(directory, arch, linux);
      if (index.version !== version || index.source !== source) throw new Error(`Linux ${arch} source/version differs from the stable tag`);
    }
    verifyPublication(directory, tag, source, windows);

    // The platform publishers never replace existing assets. Recheck the tag
    // and exact verified inventory before changing visibility and on readback.
    const readVerified = () => {
      verifySource();
      const current = read();
      if (current.id !== release.id || !isDeepStrictEqual(snapshot(current), inventory)) {
        throw new Error('Stable release changed during recovery verification');
      }
      return current;
    };
    return setReleasePublic(readVerified(), readVerified, run);
  } finally {
    rmSync(directory, {recursive: true, force: true});
  }
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const {BOT_RELEASE_TAG: tag, BOT_RELEASE_SOURCE_SHA: source} = process.env;
  if (process.argv[2] === 'resolve') {
    appendFileSync(process.env.GITHUB_OUTPUT, `sha=${resolveStableSource(tag, source)}\n`);
  } else if (['promote', 'recover'].includes(process.argv[2])) {
    const release = process.argv[2] === 'recover'
      ? recoverStable(tag, source, {sparkle: process.env.BOT_SPARKLE_PUBLIC_KEY})
      : promoteStable(tag, source);
    console.log(`Stable GitHub release ${release.tag_name} (${release.id}) is public`);
  } else {
    throw new Error('Expected resolve, promote or recover');
  }
}
