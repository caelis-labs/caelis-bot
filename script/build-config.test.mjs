import {test} from 'node:test';
import assert from 'node:assert/strict';
import {execFileSync, spawnSync} from 'node:child_process';
import {copyFileSync, mkdirSync, mkdtempSync, rmSync, writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {delimiter, join, resolve} from 'node:path';

function fixture(files, run) {
  const root = mkdtempSync(join(tmpdir(), 'bot-build-config-'));
  try {
    for (const file of files) {
      mkdirSync(resolve(root, file, '..'), {recursive:true});
      copyFileSync(file, join(root, file));
    }
    return run(root);
  } finally {
    rmSync(root, {recursive:true, force:true});
  }
}

test('container build arguments follow native version files without local Node or Go', {skip:process.platform === 'win32'}, () => {
  fixture(['Makefile'], root => {
    writeFileSync(join(root, '.node-version'), '24.18.7\n');
    writeFileSync(join(root, 'go.mod'), 'module example.com/fixture\n\ngo 1.26.2\n');
    const bin = join(root, 'bin');
    mkdirSync(bin);
    writeFileSync(join(bin, 'docker'), '#!/bin/sh\nprintf "%s\\n" "$@"\n', {mode:0o700});
    for (const tool of ['node', 'go']) writeFileSync(join(bin, tool), '#!/bin/sh\nexit 99\n', {mode:0o700});
    const args = execFileSync('make', ['--silent', 'build-headless-image', 'BOT_HEADLESS_IMAGE=fixture:changed'], {
      cwd:root, encoding:'utf8', env:{...process.env, PATH:bin + delimiter + process.env.PATH},
    }).trim().split('\n');
    assert.deepEqual(args, ['build', '-f', 'deploy/headless/Dockerfile', '--build-arg', 'NODE_VERSION=24.18.7', '--build-arg', 'GO_VERSION=1.26.2', '-t', 'fixture:changed', '.']);
  });
});

test('macOS cgo flags follow the bundle minimum and preserve caller flags', {skip:process.platform !== 'darwin'}, () => {
  fixture(['script/env.sh', 'resources/macos/Info.plist'], root => {
    writeFileSync(join(root, '.node-version'), '37.2.9\n');
    execFileSync('/usr/libexec/PlistBuddy', ['-c', 'Set LSMinimumSystemVersion 13.7', join(root, 'resources/macos/Info.plist')]);
    const values = execFileSync('bash', ['-euo', 'pipefail', '-c', 'source "$1"; printf "%s\\n" "$MACOSX_DEPLOYMENT_TARGET" "$CGO_CFLAGS" "$CGO_LDFLAGS" "$BOT_NODE_MAJOR" "$GOWORK"', 'fixture', join(root, 'script/env.sh')], {
      encoding:'utf8', env:{...process.env, CGO_CFLAGS:'-DBOT_FIXTURE', CGO_LDFLAGS:'-Wl,-dead_strip'},
    }).trim().split('\n');
    assert.deepEqual(values, ['13.7', '-DBOT_FIXTURE -mmacosx-version-min=13.7', '-Wl,-dead_strip -mmacosx-version-min=13.7 -Wl,-no_warn_duplicate_libraries', '37', 'off']);
  });
});

test('Codex schema generation rejects a CLI outside the manifest baseline before generating', {skip:process.platform === 'win32'}, () => {
  fixture(['script/codex-schema.mjs'], root => {
    const schema = join(root, 'internal/backend/codex/schema');
    mkdirSync(schema, {recursive:true});
    writeFileSync(join(schema, 'manifest.json'), JSON.stringify({codex:'7.8.9', files:{}}));
    const binary = join(root, 'codex');
    writeFileSync(binary, '#!/bin/sh\nif [ "$1" = --version ]; then echo "codex-cli 7.8.8"; else exit 99; fi\n', {mode:0o700});
    const result = spawnSync(process.execPath, [join(root, 'script/codex-schema.mjs')], {
      cwd:root, encoding:'utf8', env:{...process.env, CODEX_BIN:binary},
    });
    assert.notEqual(result.status, 0);
    assert.match(result.stderr, /Expected codex-cli 7\.8\.9/);
  });
});

test('portable Go test partitions cover every package exactly once', {skip:process.platform === 'win32'}, () => {
  const dir = mkdtempSync(join(tmpdir(), 'bot-go-partitions-'));
  try {
    const fixtureFile = join(dir, 'embed.txt');
    const overlay = join(dir, 'overlay.json');
    writeFileSync(fixtureFile, 'partition check\n');
    writeFileSync(overlay, JSON.stringify({Replace: {'frontend/dist/ci-compile-only.txt': fixtureFile}}));
    const env = {...process.env, GOWORK: 'off', GOFLAGS: `-overlay=${overlay}`};
    const all = execFileSync('go', ['list', './...'], {env, encoding: 'utf8'}).trim().split(/\r?\n/).filter(Boolean).sort();
    const rows = execFileSync('bash', ['script/check-portable-go.sh', 'list-partitions'], {env, encoding: 'utf8'}).trim().split(/\r?\n/).filter(Boolean);
    const seen = new Map();
    for (const row of rows) {
      const [partition, pkg] = row.split('\t');
      assert.ok(['portable', 'race-light', 'race-heavy'].includes(partition), `unexpected partition: ${partition}`);
      assert.ok(!seen.has(pkg), `duplicate package ${pkg} in ${seen.get(pkg)} and ${partition}`);
      seen.set(pkg, partition);
    }
    assert.deepEqual([...seen.keys()].sort(), all);
    assert.ok([...seen.values()].includes('race-heavy'));
    assert.ok([...seen.values()].includes('race-light'));
  } finally {
    rmSync(dir, {recursive: true, force: true});
  }
});

test('check-portable-go fails closed when initial go list fails or returns an incomplete list', {skip:process.platform === 'win32'}, () => {
  const dir = mkdtempSync(join(tmpdir(), 'bot-go-enum-fail-'));
  try {
    const scriptPath = resolve('script/check-portable-go.sh');
    const racePackages = [
      'internal/backend/codex', 'internal/app', 'internal/backend/caelis',
      'internal/machines', 'internal/sshtransport', 'internal/tasks',
      'internal/taskterminal', 'internal/weixin', 'internal/secretstore',
      'internal/chatlog', 'internal/plugins', 'internal/managedupdate',
      'internal/headless', 'internal/websurface', 'internal/localproxy',
    ];
    const fullList = ['example.invalid/bot', 'example.invalid/bot/internal/bot', ...racePackages.map(pkg => `example.invalid/bot/${pkg}`)].join('\n');
    const runCase = (name, mode, goScript) => {
      const caseDir = join(dir, name);
      const bin = join(caseDir, 'bin');
      const testLog = join(caseDir, 'go-test.log');
      mkdirSync(bin, {recursive: true});
      writeFileSync(join(bin, 'go'), `#!/usr/bin/env bash\nset -euo pipefail\n${goScript}\n`, {mode: 0o700});
      const result = spawnSync('bash', [scriptPath, mode], {
        cwd: caseDir,
        encoding: 'utf8',
        env: {...process.env, PATH: bin + delimiter + process.env.PATH, TEST_LOG: testLog, FULL_LIST: fullList},
      });
      assert.notEqual(result.status, 0, `${name} (${mode}) unexpectedly succeeded:\nstdout=${result.stdout}\nstderr=${result.stderr}`);
      const ranTests = spawnSync('test', ['-f', testLog]).status === 0;
      assert.equal(ranTests, false, `${name} (${mode}) must not invoke go test after enumeration failure`);
    };

    for (const mode of ['all', 'portable', 'list-partitions']) {
      // Only the first `go list ./...` fails (exit 1, empty stdout); subsequent calls succeed.
      runCase(`first-empty-fail-${mode}`, mode, `
if [[ "$1" == list && "$2" == "./..." ]]; then
  if [[ ! -f "$PWD/listed-once" ]]; then
    touch "$PWD/listed-once"
    exit 1
  fi
  printf '%s\\n' "$FULL_LIST"
  exit 0
fi
if [[ "$1" == list && "$2" == "-m" ]]; then echo "example.invalid/bot"; exit 0; fi
if [[ "$1" == test ]]; then printf '%s\\n' "$*" >> "$TEST_LOG"; exit 0; fi
exit 99`);

      // First `go list ./...` prints partial output then exits non-zero; subsequent calls succeed.
      runCase(`first-partial-fail-${mode}`, mode, `
if [[ "$1" == list && "$2" == "./..." ]]; then
  if [[ ! -f "$PWD/listed-once" ]]; then
    touch "$PWD/listed-once"
    echo "example.invalid/bot/internal/bot"
    exit 1
  fi
  printf '%s\\n' "$FULL_LIST"
  exit 0
fi
if [[ "$1" == list && "$2" == "-m" ]]; then echo "example.invalid/bot"; exit 0; fi
if [[ "$1" == test ]]; then printf '%s\\n' "$*" >> "$TEST_LOG"; exit 0; fi
exit 99`);

      // Enumeration exits 0 with empty stdout.
      runCase(`empty-list-${mode}`, mode, `
if [[ "$1" == list && "$2" == "./..." ]]; then exit 0; fi
if [[ "$1" == list && "$2" == "-m" ]]; then echo "example.invalid/bot"; exit 0; fi
if [[ "$1" == test ]]; then printf '%s\\n' "$*" >> "$TEST_LOG"; exit 0; fi
exit 99`);

      // Enumeration exits 0 with an incomplete package list missing declared race packages.
      runCase(`incomplete-list-${mode}`, mode, `
if [[ "$1" == list && "$2" == "./..." ]]; then echo "example.invalid/bot/internal/bot"; exit 0; fi
if [[ "$1" == list && "$2" == "-m" ]]; then echo "example.invalid/bot"; exit 0; fi
if [[ "$1" == test ]]; then printf '%s\\n' "$*" >> "$TEST_LOG"; exit 0; fi
exit 99`);
    }

    // Complete enumeration runs portable packages with -p 4 plus web-fixture.
    const okDir = join(dir, 'ok-portable');
    const okBin = join(okDir, 'bin');
    const okLog = join(okDir, 'go-test.log');
    mkdirSync(okBin, {recursive: true});
    writeFileSync(join(okBin, 'go'), `#!/usr/bin/env bash
set -euo pipefail
if [[ "$1" == list && "$2" == "./..." ]]; then printf '%s\\n' "$FULL_LIST"; exit 0; fi
if [[ "$1" == list && "$2" == "-m" ]]; then echo "example.invalid/bot"; exit 0; fi
if [[ "$1" == test ]]; then printf '%s\\n' "$*" >> "$TEST_LOG"; exit 0; fi
exit 99
`, {mode: 0o700});
    const ok = spawnSync('bash', [scriptPath, 'portable'], {
      cwd: okDir,
      encoding: 'utf8',
      env: {...process.env, PATH: okBin + delimiter + process.env.PATH, TEST_LOG: okLog, FULL_LIST: fullList},
    });
    assert.equal(ok.status, 0, ok.stdout + ok.stderr);
    const invocations = execFileSync('cat', [okLog], {encoding: 'utf8'}).trim().split('\n');
    assert.deepEqual(invocations, [
      'test -p 4 example.invalid/bot example.invalid/bot/internal/bot',
      'test -tags webfixture ./cmd/web-fixture',
    ]);
  } finally {
    rmSync(dir, {recursive: true, force: true});
  }
});
