import {execFileSync} from 'node:child_process';
import {appendFileSync} from 'node:fs';
import {pathToFileURL} from 'node:url';
import {findRelease, repository, setReleasePublic} from './github-release.mjs';
import {platformAssets} from './release-assets.mjs';
import {releaseCommand} from './release-network.mjs';
import {validateTag} from './release-version.mjs';

export function resolveStableSource(tag, expected, git = args => execFileSync('git', args, {encoding: 'utf8'}).trim()) {
  const version = validateTag(tag);
  const sha = git(['rev-parse', `refs/tags/${tag}^{commit}`]);
  if (!/^[a-f0-9]{40}$/.test(sha) || (expected && sha !== expected)) {
    throw new Error('Stable release source differs from the expected commit');
  }
  git(['merge-base', '--is-ancestor', sha, 'origin/main']);
  const read = path => JSON.parse(git(['show', `${sha}:${path}`]));
  const pkg = read('package.json'), lock = read('package-lock.json');
  if ([pkg.version, lock.version, lock.packages[''].version, read('.release-please-manifest.json')['.']].some(v => v !== version)) {
    throw new Error('Stable release version metadata differs from the tag');
  }
  return sha;
}

export function promoteStable(tag, source, run = releaseCommand) {
  const expected = ['macos', 'linux', 'windows'].flatMap(platform => platformAssets(platform, tag, {windowsUpdates: true}));
  const commit = JSON.parse(run('gh', ['api', `repos/${repository}/commits/${tag}`]));
  if (!/^[a-f0-9]{40}$/.test(source) || commit.sha !== source) throw new Error('Stable release tag moved');
  const read = () => {
    const current = findRelease(tag, run);
    if (!current || current.prerelease) throw new Error('Expected an existing stable release');
    const missing = expected.filter(name => !current.assets?.some(asset => asset.name === name &&
      asset.state === 'uploaded' && asset.size > 0 && /^sha256:[a-f0-9]{64}$/.test(asset.digest)));
    if (missing.length) throw new Error(`Stable release assets incomplete: ${missing.join(', ')}`);
    return current;
  };
  return setReleasePublic(read(), read, run);
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const {BOT_RELEASE_TAG: tag, BOT_RELEASE_SOURCE_SHA: source} = process.env;
  if (process.argv[2] === 'resolve') {
    appendFileSync(process.env.GITHUB_OUTPUT, `sha=${resolveStableSource(tag, source)}\n`);
  } else if (process.argv[2] === 'promote') {
    const release = promoteStable(tag, source);
    console.log(`Stable GitHub release ${release.tag_name} (${release.id}) is public`);
  } else {
    throw new Error('Expected resolve or promote');
  }
}
