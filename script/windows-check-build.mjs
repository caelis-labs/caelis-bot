import {execFileSync} from 'node:child_process';
import {existsSync, mkdtempSync, rmSync, writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join, resolve} from 'node:path';

const directory = mkdtempSync(join(tmpdir(), 'caelis-windows-compile-'));
const env = {...process.env, GOOS: 'windows', GOARCH: 'amd64', GOAMD64: 'v1', CGO_ENABLED: '0', GOWORK: 'off'};
const build = (name, target, flags = []) => {
  console.log(`Compiling Windows release entrypoint ${target}`);
  const patched=target==='.' && existsSync('script/windows-go.py');
  const command=patched ? (process.platform==='win32'?'python':'python3') : 'go';
  execFileSync(command, [...(patched?['script/windows-go.py']:[]),'build', '-buildvcs=false', '-trimpath', ...flags, '-o', join(directory, name), target], {
    env, stdio: 'inherit',
  });
};

try {
  // The shared frontend job verifies the real assets. A Go overlay satisfies
  // go:embed for this compile/link check without building Vite again.
  const fixture = join(directory, 'embed.txt');
  const overlay = join(directory, 'overlay.json');
  writeFileSync(fixture, 'Windows CI compile-only embed fixture\n');
  writeFileSync(overlay, JSON.stringify({Replace: {[resolve('frontend/dist/ci-compile-only.txt')]: fixture}}));
  build('caelis-terminal.exe', './cmd/caelis-terminal');
  build('caelis-bot.exe', '.', ['-overlay', overlay, '-tags', 'production', '-ldflags', '-H windowsgui']);
} finally {
  rmSync(directory, {recursive: true, force: true});
}
