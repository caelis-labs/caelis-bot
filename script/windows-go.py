"""Build Windows with a scoped patch to the pinned Wails version.

Go overlays cannot replace module-cache files. Use the verified module archive
in a temporary directory, never edit the cache or the checked-in module files.
"""
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import zipfile

MODULE = "github.com/wailsapp/wails/v3"
VERSION = "v3.2.0-nightly.20261205"
ROOT = Path(__file__).resolve().parents[1]


def build(args):
    mod = (ROOT / "go.mod").read_text()
    if f"{MODULE} {VERSION}" not in mod:
        raise ValueError("Revalidate the Windows host patch against the pinned Wails version")
    source = json.loads(subprocess.check_output(["go", "mod", "download", "-json", MODULE]))
    if source["Version"] != VERSION or f"{MODULE} {VERSION} {source['Sum']}" not in (ROOT / "go.sum").read_text().splitlines():
        raise ValueError("Unexpected Wails dependency")
    with tempfile.TemporaryDirectory(prefix="bot-host-") as work:
        directory = Path(work)
        with zipfile.ZipFile(source["Zip"]) as archive:
            archive.extractall(directory)
        host = directory / f"{MODULE}@{VERSION}"
        subprocess.run(["git", "apply", "--no-index", str(ROOT / "script/wails-windows.patch")],
                       cwd=host, check=True)
        modfile = directory / "host.mod"
        modfile.write_text(mod + f'\nreplace {MODULE} => "{host.as_posix()}"\n', encoding="utf8")
        shutil.copyfile(ROOT / "go.sum", modfile.with_suffix(".sum"))
        subprocess.run(["go", args[0], "-modfile", str(modfile), *args[1:]], check=True)


if __name__ == "__main__":
    build(sys.argv[1:])
