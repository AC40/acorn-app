#!/usr/bin/env python3
"""Shares the unpacked libraries (LiveKit, 2.4 GB) between the build folders on a Mac.

    Tools/share-packages.py take <package folder>…   before a build
    Tools/share-packages.py give <package folder>…   after a build

A package folder is what Swift calls .build and Xcode calls SourcePackages.
"take" puts the shared libraries into each one that has none yet, "give" keeps
those of the first complete one for the others. They are APFS clones: each
folder has files of its own, which take no space until they change.

Swift compares the checksum of each library with the one its package asks for,
and downloads a library that does not fit. So this only saves space and time:
if anything goes wrong, the folder stays without libraries, as before, and the
build goes on. Therefore it always ends with 0.

Env: ACORN_SHARED_PACKAGES (default ~/acorn-build/packages).
"""

import json
import os
import shutil
import subprocess
import sys
import tempfile
import time
from pathlib import Path

STATE = "workspace-state.json"
shared = Path(os.environ.get("ACORN_SHARED_PACKAGES") or Path.home() / "acorn-build/packages")


def libraries(folder: Path) -> dict:
    """The state of a package folder with its libraries only, all of them inside it and there."""
    state = json.loads((folder / STATE).read_text())
    found = state["object"]["artifacts"]
    root = (folder / "artifacts").resolve()
    for one in found:
        path = Path(one["path"]).resolve()
        if root not in path.parents or not (path / "Info.plist").is_file():
            raise ValueError(f"{path} is not complete")
    if not found:
        raise ValueError(f"{folder} has no libraries")
    # Swift makes the rest again from its own cache: it is small, and full of absolute paths.
    return {**state, "object": {**state["object"], "artifacts": found, "dependencies": [], "prebuilts": []}}


def checksums(state: dict) -> list:
    return sorted((one["targetName"], one["source"].get("checksum", "")) for one in state["object"]["artifacts"])


def clone(source: Path, target: Path) -> None:
    """Clones the libraries of source to target, which must not have any."""
    state = libraries(source)
    old = (source / "artifacts").resolve()
    target.mkdir(parents=True, exist_ok=True)
    work = Path(tempfile.mkdtemp(prefix=".new-", dir=target))
    try:
        for one in state["object"]["artifacts"]:
            inside = Path(one["path"]).resolve().relative_to(old)
            (work / "artifacts" / inside).parent.mkdir(parents=True, exist_ok=True)
            # -c clones, -p keeps the times, so that nothing is built again for them.
            subprocess.run(["cp", "-cRp", str(old / inside), str(work / "artifacts" / inside)], check=True)
            one["path"] = str(target.resolve() / "artifacts" / inside)
        (work / STATE).write_text(json.dumps(state, indent=2))
        # The state comes last: without it, Swift does not look at the libraries.
        (work / "artifacts").rename(target / "artifacts")
        (work / STATE).rename(target / STATE)
    finally:
        shutil.rmtree(work, ignore_errors=True)


def take(folder: Path) -> None:
    if (folder / STATE).exists() or (folder / "artifacts").exists() or not shared.is_dir():
        return
    clone(shared, folder)
    print(f"Libraries of {folder} cloned from {shared}", file=sys.stderr)


def give(folder: Path) -> bool:
    if not (folder / STATE).exists():
        return False
    mine = checksums(libraries(folder))
    try:
        if checksums(libraries(shared)) == mine:
            return True
    except (OSError, ValueError, KeyError):
        pass  # There is none yet, or it is broken.
    shared.parent.mkdir(parents=True, exist_ok=True)
    for left in shared.parent.glob(f".{shared.name}-*"):  # of a run that was ended
        if time.time() - left.stat().st_mtime > 3600:
            shutil.rmtree(left, ignore_errors=True)
    work = Path(tempfile.mkdtemp(prefix=f".{shared.name}-", dir=shared.parent))
    try:
        clone(folder, work / "new")
        # The paths in the state are those of the final place.
        state = (work / "new" / STATE).read_text()
        (work / "new" / STATE).write_text(state.replace(str((work / "new").resolve()), str(shared.parent.resolve() / shared.name)))
        if shared.exists():
            shared.rename(work / "old")
        (work / "new").rename(shared)
    finally:
        shutil.rmtree(work, ignore_errors=True)
    print(f"Libraries of {folder} are shared now", file=sys.stderr)
    return True


def main() -> None:
    what, folders = sys.argv[1], [Path(one).absolute() for one in sys.argv[2:]]
    for folder in folders:
        try:
            if what == "take":
                take(folder)
            elif give(folder):
                return
        except (OSError, ValueError, KeyError, subprocess.CalledProcessError) as problem:
            print(f"Libraries are not shared with {folder}: {problem}", file=sys.stderr)


if __name__ == "__main__":
    if len(sys.argv) < 3 or sys.argv[1] not in ("take", "give"):
        sys.exit(__doc__)
    main()
