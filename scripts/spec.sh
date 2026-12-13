#!/usr/bin/env bash
# Reads the MVP spec (docs/spec.md) one section at a time through scripts/doc.sh.
# SPEC_FILE overrides the path for tests.
set -euo pipefail

[ $# -le 1 ] || { echo 'Usage: scripts/spec.sh [<section heading text>]' >&2; exit 2; }
here=$(cd "$(dirname "$0")" && pwd)
exec "$here/doc.sh" "${SPEC_FILE:-$here/../docs/spec.md}" "$@"
