#!/usr/bin/env bash
set -euo pipefail
source "$(dirname "$0")/../../../script/env.sh"
if [[ "${1:-}" == --cut ]]; then
  bash art/caelis/cut.sh sakura-tea --replace
elif [[ $# != 0 ]]; then
  echo 'Expected --cut or no argument' >&2
  exit 2
fi
exec bash art/caelis/export.sh sakura-tea .cache/art/sakura
