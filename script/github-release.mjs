import {releaseCommand} from './release-network.mjs';

export const repository = 'caelis-labs/caelis-bot';

// Drafts can be absent from the tag endpoint even for authenticated callers.
export function findRelease(tag, run = releaseCommand) {
  const endpoint = `repos/${repository}/releases`;
  let current;
  try {
    current = JSON.parse(run('gh', ['api', `${endpoint}/tags/${tag}`]));
  } catch (error) {
    if (!String(error.stderr || error).includes('HTTP 404')) throw error;
    const drafts = JSON.parse(run('gh', ['api', `${endpoint}?per_page=100`]));
    const matches = drafts.filter(item => item.tag_name === tag);
    if (matches.length > 1) throw new Error(`Ambiguous release: ${tag}`);
    current = matches[0];
  }
  if (current && current.tag_name !== tag) throw new Error(`Unexpected release for ${tag}`);
  return current;
}

export function setReleasePublic(current, readRelease, run = releaseCommand) {
  if (!current.draft) return current;
  let failure;
  try {
    run('gh', ['release', 'edit', current.tag_name, '--repo', repository, '--draft=false',
      `--prerelease=${current.prerelease}`, '--latest=false']);
  } catch (error) {
    failure = error;
  }
  const after = readRelease();
  if (!after || after.id !== current.id || after.prerelease !== current.prerelease || after.draft) {
    throw failure || new Error('Release visibility change not confirmed');
  }
  return after;
}
