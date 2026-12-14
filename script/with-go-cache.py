#!/usr/bin/env python3
"""Run one build, test or review command with a disposable Go build cache."""
from contextlib import closing
import ctypes
import os
from pathlib import Path
import shutil
import signal
import subprocess
import sys
import tempfile


def wait_darwin(group):
    # The shell may exit first. Watch remaining group members, including those
    # with redirected stdio. Re-enumerate on exit in case they forked again.
    import select
    libproc = ctypes.CDLL('/usr/lib/libproc.dylib', use_errno=True)
    pids = (ctypes.c_int * 64)()
    with closing(select.kqueue()) as queue:
        while True:
            size = libproc.proc_listpids(2, group, pids, ctypes.sizeof(pids))  # PROC_PGRP_ONLY
            if size < 0:
                raise OSError(ctypes.get_errno(), 'Cannot enumerate the build process group')
            if not size:
                try:
                    os.killpg(group, 0)
                except ProcessLookupError:
                    return
                raise RuntimeError('Cannot identify remaining build processes')
            pid = pids[0]
            try:
                event = select.kevent(pid, filter=select.KQ_FILTER_PROC,
                                      flags=select.KQ_EV_ADD | select.KQ_EV_ONESHOT,
                                      fflags=select.KQ_NOTE_EXIT)
                queue.control([event], 0)
                if os.getpgid(pid) == group:
                    queue.control(None, 1)
            except ProcessLookupError:
                continue  # Exited between enumeration and registration.


def prepare_wait():
    if sys.platform == 'darwin':
        return wait_darwin
    if sys.platform == 'linux':
        # Adopt orphaned grandchildren so wait() covers the entire task.
        if ctypes.CDLL(None, use_errno=True).prctl(36, 1, 0, 0, 0):  # PR_SET_CHILD_SUBREAPER
            raise OSError(ctypes.get_errno(), 'Cannot supervise build descendants')

        def wait_linux(group):
            while True:
                try:
                    os.wait()
                except ChildProcessError:
                    return
        return wait_linux
    if sys.platform == 'win32':
        return windows_job()
    raise SystemExit('Isolated caches require macOS, Linux or Windows')


def windows_job():
    # Join a private Job before spawning, so even a short-lived shell cannot
    # race assignment. Windows delivers console cancellation to the whole tree.
    from ctypes import wintypes as w
    kernel = ctypes.WinDLL('kernel32', use_last_error=True)
    kernel.CreateJobObjectW.restype = kernel.CreateIoCompletionPort.restype = w.HANDLE
    job = w.HANDLE(kernel.CreateJobObjectW(None, None))
    port = w.HANDLE(kernel.CreateIoCompletionPort(w.HANDLE(-1), None, 0, 1))
    association = (w.HANDLE * 2)(1, port.value)
    if not (job and port and kernel.SetInformationJobObject(
            job, 7, association, ctypes.sizeof(association))  # AssociateCompletionPortInformation
            and kernel.AssignProcessToJobObject(job, w.HANDLE(-1))):
        raise ctypes.WinError(ctypes.get_last_error())

    class BasicAccounting(ctypes.Structure):
        _fields_ = [('times', ctypes.c_int64 * 4), ('page_faults', w.DWORD),
                    ('total', w.DWORD), ('active', w.DWORD), ('terminated', w.DWORD)]

    def wait_windows(group):
        accounting = BasicAccounting()
        message, key, data = w.DWORD(), w.HANDLE(), w.HANDLE()
        while True:
            if not kernel.QueryInformationJobObject(job, 1, ctypes.byref(accounting),
                                                    ctypes.sizeof(accounting), None):
                raise ctypes.WinError(ctypes.get_last_error())
            if accounting.active == 1:  # Only this supervisor remains.
                return
            if not kernel.GetQueuedCompletionStatus(port, ctypes.byref(message), ctypes.byref(key),
                                                    ctypes.byref(data), -1):
                raise ctypes.WinError(ctypes.get_last_error())
    return wait_windows


def start_failure(error):
    print(error, file=sys.stderr)
    return 127 if isinstance(error, FileNotFoundError) else 126


def run(command):
    os.environ['GOWORK'] = 'off'
    if os.environ.get('GOCACHE'):
        # Includes nested invocations. Never assume ownership of inherited paths.
        try:
            if os.name == 'nt':
                return subprocess.call(command)
            os.execvp(command[0], command)
        except OSError as error:
            return start_failure(error)

    child = None
    cancelled = None

    def cancel(sig, frame):
        nonlocal cancelled
        cancelled = cancelled or sig
        if child is not None and os.name == 'posix':
            try:
                os.killpg(child.pid, sig)
            except ProcessLookupError:
                pass

    for sig in ([signal.SIGINT, signal.SIGBREAK] if os.name == 'nt' else
                [signal.SIGINT, signal.SIGTERM, signal.SIGHUP, signal.SIGQUIT]):
        signal.signal(sig, cancel)
    wait_tree = prepare_wait()
    cache = Path(tempfile.mkdtemp(prefix='caelis-go-')).absolute()
    # Keep the inode live even if the command removes and replaces its path.
    directory = os.open(cache, os.O_RDONLY | os.O_DIRECTORY) if os.name == 'posix' else None
    identity = os.fstat(directory) if directory is not None else cache.lstat()
    try:
        child = subprocess.Popen(command, start_new_session=os.name == 'posix',
                                 env=dict(os.environ, GOCACHE=str(cache)))
    except OSError as error:
        status = start_failure(error)
    else:
        if cancelled:
            cancel(cancelled, None)
        status = child.wait()
        # If supervision fails, leave the directory intact. A writer may remain.
        wait_tree(child.pid)
        child = None

    try:
        if os.path.samestat(identity, cache.lstat()):
            shutil.rmtree(cache)
        else:
            print(f'Preserving replaced cache path: {cache}', file=sys.stderr)
    except FileNotFoundError:
        pass
    except OSError as error:
        print(f'Cannot remove {cache}: {error}', file=sys.stderr)
    finally:
        if directory is not None:
            os.close(directory)

    if cancelled:
        status = -cancelled
    if status < 0:
        if os.name == 'posix':
            if -status not in (signal.SIGKILL, signal.SIGSTOP):
                signal.signal(-status, signal.SIG_DFL)
            os.kill(os.getpid(), -status)
        return 128 - status
    return status


if __name__ == '__main__':
    if len(sys.argv) < 2:
        sys.exit('Usage: python3 script/with-go-cache.py COMMAND [ARG ...]')
    sys.exit(run(sys.argv[1:]))
