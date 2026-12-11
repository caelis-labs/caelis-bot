import {spawnSync} from 'node:child_process';
import {pathToFileURL} from 'node:url';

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
  'script/ambient-placeholder.test.mjs',
  'script/attachment-menu.test.mjs',
  'script/codex-runtime-panel.test.mjs',
  'script/content-pack.test.mjs',
  'script/asset-pack.test.mjs',
  'script/question-presentation.test.mjs',
  'script/chat-presentation.test.mjs',
  'script/chat-observation.test.mjs',
  'script/chat-time.test.mjs',
  'script/connection-notice.test.mjs',
  'script/capture-editor.test.mjs',
  'script/capture-recovery.test.mjs',
  'script/worker-output.test.mjs',
  'script/scrollbar-visibility.test.mjs',
  'script/media-preview.test.mjs',
  'script/web-approval-url.test.mjs',
  'script/pet-hit-mask.test.mjs',
  'script/pet-resolution.test.mjs',
  'script/pet-interaction.test.mjs',
  'script/reduced-motion.test.mjs',
  'script/streaming-text.test.mjs',
  'script/markdown-chunks.test.mjs',
  'script/chat-a2ui.test.mjs',
];

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const result = spawnSync(process.execPath, ['--test', ...frontendTests], {stdio: 'inherit'});
  process.exit(result.status ?? 1);
}
