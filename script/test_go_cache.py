"""Isolated build-cache contracts. All markers and fake Go calls stay in fixtures."""
import os
from pathlib import Path
import select
import signal
import subprocess
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]
WRAP = [sys.executable, str(ROOT / 'script/with-go-cache.py')]
POSIX = os.name == 'posix'


class CacheTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory(prefix='cache test ')
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.env = dict(os.environ, TMPDIR=tmp.name, TMP=tmp.name, TEMP=tmp.name)
        self.env.pop('GOCACHE', None)
        self.marker = self.root / 'evidence'
        self.marker.write_text('keep')

    def tearDown(self):
        self.assertEqual(self.marker.read_text(), 'keep')

    def test_nested_and_external(self):
        for external in [False, True]:
            env = self.env.copy()
            if external:
                env['GOCACHE'] = str(self.root)
            result = subprocess.check_output([
                *WRAP, sys.executable, '-c',
                "import os, subprocess, sys; print(os.environ['GOCACHE'], flush=True); "
                "subprocess.check_call(sys.argv[1:])",
                *WRAP, 'go', 'env', 'GOCACHE', 'GOWORK',
            ], env=env, text=True, timeout=30)
            outer, path, work = result.splitlines()
            self.assertEqual(outer, path)
            self.assertEqual(work, 'off')
            if external:
                self.assertEqual(Path(path), self.root)
            else:
                self.assertEqual(Path(path).parent.resolve(), self.root.resolve())
                self.assertFalse(Path(path).exists())
            self.assertEqual(list(self.root.glob('caelis-go-*')), [])

    def test_exit_status(self):
        for code in [0, 37]:
            result = subprocess.run([*WRAP, sys.executable, '-c', f'raise SystemExit({code})'],
                                    env=self.env, timeout=30)
            self.assertEqual(result.returncode, code)
            self.assertEqual(list(self.root.glob('caelis-go-*')), [])

    def test_start_failure(self):
        result = subprocess.run([*WRAP, str(self.root / 'missing')], env=self.env,
                                stderr=subprocess.PIPE, timeout=30)
        self.assertEqual(result.returncode, 127)
        self.assertEqual(list(self.root.glob('caelis-go-*')), [])

    @unittest.skipUnless(POSIX, 'POSIX signals')
    def test_signal_exit(self):
        for sig in [signal.SIGHUP, signal.SIGINT, signal.SIGTERM, signal.SIGKILL]:
            result = subprocess.run([*WRAP, 'bash', '-c', f'kill -{sig.value} $$'],
                                    env=self.env, timeout=30)
            self.assertEqual(result.returncode, -sig)
            self.assertEqual(list(self.root.glob('caelis-go-*')), [])

    def test_replaced_directory(self):
        result = subprocess.check_output([*WRAP, sys.executable, '-c', """
import os
from pathlib import Path
path = Path(os.environ['GOCACHE'])
path.rename(path.with_name('moved'))
path.mkdir()
(path / 'new-owner').write_text('safe')
print(path)
"""], env=self.env, text=True, timeout=30, stderr=subprocess.PIPE)
        self.assertEqual((Path(result.strip()) / 'new-owner').read_text(), 'safe')

    @unittest.skipUnless(POSIX, 'Bash and executable fixture')
    def test_entry_points(self):
        fake = self.root / 'go'
        fake.write_text('#!/bin/sh\necho "${GOCACHE-unset}|$GOWORK|$CGO_ENABLED" >> "$TRACE"\n')
        fake.chmod(0o700)
        trace = self.root / 'trace'
        for explicit in [False, True]:
            env = dict(self.env, PATH=str(self.root) + os.pathsep + os.environ['PATH'], TRACE=str(trace))
            if explicit:
                env['GOCACHE'] = str(self.root)
            expected = env.get('GOCACHE', 'unset')
            trace.write_text('')
            subprocess.run(['bash', '-c', """
                set -eu
                trap 'echo exit >> "$TRACE"' EXIT
                before=$(trap -p)
                source script/env.sh
                source script/env.sh
                test "$before" = "$(trap -p)"
                go version
                bash poc/eventbot/run.sh test
                node script/check-portability.mjs
            """], cwd=ROOT, env=env, check=True, stdout=subprocess.DEVNULL, timeout=30)
            rows = trace.read_text().splitlines()
            self.assertEqual(rows[-1], 'exit')
            self.assertEqual(len(rows), 12)
            self.assertEqual(rows[2:-1], [expected + '|off|0'] * 9)
            for row in rows[:2]:
                self.assertTrue(row.startswith(expected + '|off|'))

    @unittest.skipUnless(POSIX, 'Linux CI shell fixture')
    def test_linux_qa_owns_only_its_private_directory(self):
        checkout = self.root / 'clean checkout'
        (checkout / 'script').mkdir(parents=True)
        for name in ['.node-version', 'script/env.sh', 'script/ci-linux-headless.sh']:
            (checkout / name).write_bytes((ROOT / name).read_bytes())

        # Stop at the first Node call, before signing or building either package.
        # Simulate another owner winning between the existence check and mkdir.
        setup = self.root / 'fixture.sh'
        setup.write_text("""
umask 022
uname() { echo Linux; }
go() { [[ -f "$GOCACHE/evidence" && "$GOWORK" == off ]]; }
node() {
    echo fixture > "$3/qa.key"
    echo evidence > "$3/qa.pub"
    return 73
}
mkdir() {
    local target="${!#}"
    if [[ "$collision" == yes && "$target" == "$PWD/.cache/ci-linux-managed" ]]; then
        command mkdir "$target"
        echo other > "$target/qa.key"
    fi
    command mkdir "$@"
}
""")

        def run(collision='no'):
            env = dict(self.env, GOCACHE=str(self.root),
                       BASH_ENV=str(setup), collision=collision)
            return subprocess.run(['bash', 'script/ci-linux-headless.sh'], cwd=checkout,
                                  env=env, capture_output=True, text=True, timeout=10)

        base = checkout / '.cache/ci-linux-managed'
        self.assertFalse(base.parent.exists())
        result = run()
        self.assertEqual(result.returncode, 73, result.stderr)
        self.assertEqual(base.stat().st_mode & 0o777, 0o700)
        self.assertFalse((base / 'qa.key').exists())
        self.assertEqual((base / 'qa.pub').read_text(), 'evidence\n')

        (base / 'qa.key').write_text('existing')
        self.assertEqual(run().returncode, 1)
        self.assertEqual((base / 'qa.key').read_text(), 'existing')
        base.rename(base.with_name('previous'))
        self.assertEqual(run('yes').returncode, 1)
        self.assertEqual((base / 'qa.key').read_text(), 'other\n')
        self.assertEqual((base.parent / 'previous/qa.key').read_text(), 'existing')

    def event(self, task):
        self.assertTrue(select.select([task.stdout], [], [], 15)[0], 'missing worker event')
        line = task.stdout.readline()
        self.assertTrue(line, 'worker exited before its receipt')
        return line.strip()

    @unittest.skipUnless(POSIX, 'POSIX process groups')
    def test_parallel_cancellation(self):
        # Only the parent holds the writer. EOF proves that the grandchild is
        # the last remaining writer in its group before we let it finish.
        parent = self.root / 'parent.py'
        parent.write_text("""
import os, subprocess, sys
read, write = os.pipe()
sys.exit(subprocess.call([*sys.argv[1:], str(read)], pass_fds=(read,)))
""")
        worker = self.root / 'worker.py'
        worker.write_text("""
import os, signal, sys
from pathlib import Path
cache = Path(os.environ['GOCACHE'])
(cache / 'active').write_text('ready')
def holding(sig, frame):
    assert os.read(int(sys.argv[1]), 1) == b''
    print('holding', flush=True)
signal.signal(signal.SIGTERM, holding)
print(cache, flush=True)
assert sys.stdin.readline() == 'finish\\n'
assert (cache / 'active').read_text() == 'ready'
(cache / 'finished').touch()
print('finished', flush=True)
""")
        command = [*WRAP, 'bash', '-c', 'source script/env.sh; exec "$@"', 'fixture',
                   sys.executable, str(parent), *WRAP, sys.executable, str(worker)]
        with subprocess.Popen(command, env=self.env, cwd=ROOT, text=True, stdin=subprocess.PIPE,
                              stdout=subprocess.PIPE) as first, subprocess.Popen(
                command, env=self.env, cwd=ROOT, text=True, stdin=subprocess.PIPE,
                stdout=subprocess.PIPE) as other:
            try:
                a, b = [Path(self.event(p)) for p in [first, other]]
                self.assertNotEqual(a, b)
                for cache in [a, b]:
                    self.assertEqual(cache.stat().st_mode & 0o777, 0o700)
                # The other invocation must remain writable until its own exit.
                first.terminate()
                self.assertEqual(self.event(first), 'holding')
                for task, path, code in [(first, a, -signal.SIGTERM), (other, b, 0)]:
                    self.assertTrue((path / 'active').exists())
                    task.stdin.write('finish\n')
                    task.stdin.flush()
                    self.assertEqual(self.event(task), 'finished')
                    self.assertEqual(task.wait(timeout=10), code)
                    self.assertFalse(path.exists())
            finally:
                first.stdin.close()
                other.stdin.close()


if __name__ == '__main__':
    unittest.main(verbosity=2)
