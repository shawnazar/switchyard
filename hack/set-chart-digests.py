#!/usr/bin/env python3
"""Pin the released image digests into the chart's values.yaml before packaging.

usage: set-chart-digests.py values.yaml manager=sha256:... clone=sha256:... uploader=sha256:...

Each digest replaces the empty `digest: ""` line of its block (image, jobImages.clone,
jobImages.uploader). Any other shape is an error, so a changed values.yaml cannot be
released with an unpinned image.
"""
import re
import sys

BLOCKS = {"manager": "image:", "clone": "  clone:", "uploader": "  uploader:"}


def main() -> int:
    path, pairs = sys.argv[1], dict(a.split("=", 1) for a in sys.argv[2:])
    if set(pairs) != set(BLOCKS):
        sys.exit(f"want digests for {sorted(BLOCKS)}, got {sorted(pairs)}")
    lines = open(path, encoding="utf-8").read().split("\n")
    for name, header in BLOCKS.items():
        digest = pairs[name]
        if not re.fullmatch(r"sha256:[0-9a-f]{64}", digest):
            sys.exit(f"{name}: not a sha256 digest: {digest!r}")
        start = lines.index(header)
        indent = len(header) - len(header.lstrip()) + 2
        for i in range(start + 1, len(lines)):
            line = lines[i]
            if line.strip() and not line.startswith(" " * indent) and not line.lstrip().startswith("#"):
                sys.exit(f"{name}: no digest line in its block")
            if line == " " * indent + 'digest: ""':
                lines[i] = " " * indent + f'digest: "{digest}"'
                break
        else:
            sys.exit(f"{name}: no digest line in its block")
    open(path, "w", encoding="utf-8").write("\n".join(lines))
    return 0


if __name__ == "__main__":
    sys.exit(main())
