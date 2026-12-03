"""Print the indexes of recent paths read as NUL-delimited bytes."""

import os
import sys

paths = sys.stdin.buffer.read().split(b"\0")[:-1]
requested = sys.argv[1]
# A decimal longer than the file count already selects every file.
limit = len(paths) if len(requested) > len(str(len(paths))) else int(requested)
ordered = sorted(
    enumerate(paths),
    key=lambda entry: (-os.stat(entry[1]).st_mtime_ns, entry[1]),
)
for index, _ in ordered[:limit]:
    print(index)
