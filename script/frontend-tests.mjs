import {spawnSync} from 'node:child_process';
import {mkdtempSync, readFileSync, rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {pathToFileURL} from 'node:url';

const webTests = 'script/web-approval-url.test.mjs';
export const frontendTests = [
  'script/build-config.test.mjs',
  'script/windows-task-order.test.mjs',
  'script/permission-actions.test.mjs',
  'script/settings-dialog.test.mjs',
  'script/native-call.test.mjs',
  'script/web-transport.test.mjs',
  'script/telegram-link.test.mjs',
  'script/web-csrf.test.mjs',
  'script/web-operations.test.mjs',
  'script/managed-update-client.test.mjs',
  'script/read-recovery.test.mjs',
  'script/login-at-login.test.mjs',
  'script/runtime-settings.test.mjs',
  'script/remote-machines.test.mjs',
  'script/connections-loader.test.mjs',
  'script/context-navigation.test.mjs',
  'script/composer-document.test.mjs',
  'script/document-reader.test.mjs',
  'script/ambient-placeholder.test.mjs',
  'script/attachment-menu.test.mjs',
  'script/codex-runtime-panel.test.mjs',
  'script/source-quota.test.mjs',
  'script/content-pack.test.mjs',
  'script/night-rest.test.mjs',
  'script/asset-pack.test.mjs',
  'script/asset-pack-link.test.mjs',
  'script/question-presentation.test.mjs',
  'script/chat-presentation.test.mjs',
  'script/chat-observation.test.mjs',
  'script/chat-time.test.mjs',
  'script/connection-notice.test.mjs',
  'script/capture-editor.test.mjs',
  'script/capture-recovery.test.mjs',
  'script/worker-output.test.mjs',
  'script/worker-tabs.test.mjs',
  'script/history-anchor.test.mjs',
  'script/scrollbar-visibility.test.mjs',
  'script/media-preview.test.mjs',
  webTests,
  'script/pet-hit-mask.test.mjs',
  'script/pet-resolution.test.mjs',
  'script/pet-interaction.test.mjs',
  'script/reduced-motion.test.mjs',
  'script/streaming-text.test.mjs',
  'script/markdown-chunks.test.mjs',
  'script/mermaid.test.mjs',
  'script/chat-a2ui.test.mjs',
];

function requireEpochPhase(result, phase) {
  if (result.status === 0 && !result.error && !result.signal) return;
  const cause = result.error?.message ?? result.signal ?? `exit ${result.status}`;
  throw new Error(`Web epoch proof ${phase} failed (${cause})\n${result.stdout ?? ''}${result.stderr ?? ''}`);
}

const producer = 'TestChatResetCacheEpochSequence';

export function readWebEpochProof(result, file) {
  requireEpochPhase(result, 'execution');
  // A skipped or unmatched Go test also exits zero.
  if (!result.stdout.split(/\r?\n/).some(line => line.startsWith(`--- PASS: ${producer} (`))) {
    throw new Error(`Web epoch proof requires a passing ${producer}\n${result.stdout}${result.stderr}`);
  }
  const proof = JSON.parse(readFileSync(file, 'utf8'));
  if (proof?.reset_observed !== true) throw new Error('Web epoch proof lacks the SSE reset');
  return proof;
}

export function webEpochProof() {
  const directory = mkdtempSync(join(tmpdir(), 'bot-epoch-cache-'));
  const binary = join(directory, 'websurface.test');
  const proof = join(directory, 'proof.json');
  const env = {...process.env, GOWORK: 'off'};
  try {
    // Compilation and linking belong to suite preparation. The original
    // proof deadline starts only when the compiled Go test is executed.
    requireEpochPhase(spawnSync('go', ['test', '-c', '-o', binary, './internal/websurface'], {
      cwd: new URL('..', import.meta.url), env, encoding: 'utf8',
    }), 'compilation');
    const result = spawnSync(binary, [`-test.run=^${producer}$`, '-test.count=1', '-test.v'], {
      cwd: new URL('../internal/websurface/', import.meta.url),
      env: {...env, CAELIS_BOT_TEST_EPOCH_PROOF: proof}, encoding: 'utf8', timeout: 180000,
    });
    const sequence = readWebEpochProof(result, proof);
    console.log(result.stdout.trimEnd());
    return sequence;
  } finally {
    rmSync(directory, {recursive: true, force: true});
  }
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  // Keep Go compilation ahead of the other frontend workers. The Web test
  // owns its fresh proof in both direct and suite runs.
  for (const group of [[webTests], frontendTests.filter(file => file !== webTests)]) {
    const result = spawnSync(process.execPath, ['--test', ...group], {stdio: 'inherit'});
    if (result.error) throw result.error;
    if (result.status !== 0) {
      process.exitCode = result.status ?? 1;
      break;
    }
  }
}
