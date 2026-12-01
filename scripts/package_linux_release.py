#!/usr/bin/env python3
"""Package the linux/amd64 shared libraries as CLIProxyAPI store archives."""
from __future__ import annotations

import hashlib
import sys
import zipfile
from pathlib import Path

VERSION = sys.argv[1] if len(sys.argv) > 1 else "0.2.2"
ROOT = Path(__file__).resolve().parents[1]
DIST = ROOT / "dist"
PLUGINS = (
    ("vibe-cli-provider-plugin", ROOT / "build" / "vibe-cli-provider-plugin.so"),
    ("cmdgo-provider-plugin", ROOT / "build" / "cmdgo-provider-plugin.so"),
)


def make_archive(plugin_id: str, library: Path) -> Path:
    target = DIST / f"{plugin_id}_{VERSION}_linux_amd64.zip"
    info = zipfile.ZipInfo(f"{plugin_id}.so", (2020, 1, 1, 0, 0, 0))
    info.external_attr = 0o100755 << 16
    info.compress_type = zipfile.ZIP_DEFLATED
    with zipfile.ZipFile(target, "w") as output:
        output.writestr(info, library.read_bytes())
    return target


def main() -> None:
    DIST.mkdir(exist_ok=True)
    checksums: list[str] = []
    for plugin_id, library in PLUGINS:
        if not library.is_file():
            raise SystemExit(f"missing build artifact: {library}")
        target = make_archive(plugin_id, library)
        digest = hashlib.sha256(target.read_bytes()).hexdigest()
        checksums.append(f"{digest}  {target.name}")
        print(target.name)
    (DIST / "checksums.txt").write_text("\n".join(checksums) + "\n", encoding="utf-8")
    print("checksums.txt")


if __name__ == "__main__":
    main()
