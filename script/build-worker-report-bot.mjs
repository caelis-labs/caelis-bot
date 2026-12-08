import {execFileSync} from 'node:child_process';
import {mkdirSync, mkdtempSync, rmSync, writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {dirname, join, resolve} from 'node:path';

const output = resolve(process.argv[2] || '.cache/worker-report-bot');
mkdirSync(dirname(output), {recursive: true});

const directory = mkdtempSync(join(tmpdir(), 'caelis-worker-report-build-'));
try {
  // worker-report-resident.mjs drives the headless serve HTTP API only; a Go
  // overlay satisfies go:embed without building Vite assets on the macOS runner.
  const fixture = join(directory, 'embed.txt');
  const overlay = join(directory, 'overlay.json');
  writeFileSync(fixture, 'macOS worker-report CI compile-only embed fixture\n');
  writeFileSync(overlay, JSON.stringify({Replace: {'frontend/dist/ci-compile-only.txt': fixture}}));
  execFileSync('go', ['build', '-overlay', overlay, '-tags', 'production', '-o', output, '.'], {
    env: {...process.env, GOWORK: 'off'},
    stdio: 'inherit',
  });
} finally {
  rmSync(directory, {recursive: true, force: true});
}
