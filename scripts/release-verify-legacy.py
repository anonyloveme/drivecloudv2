#!/usr/bin/env python3
"""Verify the exact legacy assets to be Go-embedded, without running old installers."""
import argparse
import hashlib
import os
from pathlib import Path
import re
import sys

REQUIRED = {
    "web/templates/reset-admin.html", "web/static/favicon.ico",
    "web/static/css/tailwind.css", "web/static/css/style.min.css",
    "web/static/js/common.min.js", "web/static/js/script.min.js",
}


def inventory(root):
    paths = []
    for directory in ["web/static", "web/templates"]:
        base = root / directory
        if not base.is_dir() or base.is_symlink():
            raise ValueError("legacy assets unavailable")
        for path in base.rglob("*"):
            rel = path.relative_to(root).as_posix()
            if path.is_symlink() or not path.is_dir() and not path.is_file():
                raise ValueError("legacy assets must be regular")
            if path.is_file():
                if not rel.isascii() or any(ord(c) < 32 or ord(c) > 126 for c in rel):
                    raise ValueError("unexpected legacy asset filename")
                paths.append((rel, path))
    if not REQUIRED.issubset({rel for rel, path in paths if path.stat().st_size > 0}):
        raise ValueError("legacy reset, JS or CSS assets missing")
    lines = []
    for rel, path in sorted(paths):
        h = hashlib.sha256()
        with path.open("rb") as f:
            for chunk in iter(lambda: f.read(1 << 20), b""):
                h.update(chunk)
        lines.append(f"{h.hexdigest()}  {rel}\n")
    return "".join(lines).encode("ascii")


def main():
    p = argparse.ArgumentParser()
    p.add_argument("--print-for-independent-review", action="store_true")
    args = p.parse_args()
    manifest = inventory(Path.cwd())
    digest = hashlib.sha256(manifest).hexdigest()
    if args.print_for_independent_review:
        print(digest)
        return
    expected = os.environ.get("DRIVECLOUD_LEGACY_INVENTORY_SHA256", "")
    if not re.fullmatch("[a-f0-9]{64}", expected) or digest != expected:
        raise ValueError("legacy asset inventory does not match independently approved digest")
    print("PASS complete verified legacy assets")


if __name__ == "__main__":
    try:
        main()
    except (OSError, ValueError) as error:
        sys.exit(str(error))
