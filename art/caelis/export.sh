#!/usr/bin/env bash
# Always compose outside the authoring tree. A generated preview is disposable.
set -euo pipefail
source "$(dirname "$0")/../../script/env.sh"
case "${1:-}" in
  sage) model=caelis-garden-outfit-v4 ;;
  star-witch|berry-winter|sakura-tea) model=caelis-$1-v2 ;;
  *) echo 'Expected sage, star-witch, berry-winter or sakura-tea' >&2; exit 2 ;;
esac
out=${2:-.cache/art/$1}
mkdir -p "$out"
scene="$out/$1.blend"
run() { blender -b --factory-startup --disable-autoexec "$1" --python-exit-code 1 -P "${@:2}"; }
run "art/caelis/$1/$1.blend" art/caelis/wardrobe.py -- compose "$scene"
run "$scene" art/caelis/check-body.py
run "$scene" art/tools/export_glb.py -- "$out/base.glb" --caelis-base --costume-uv
run "$scene" art/tools/export_face.py -- "$out/base.glb" "$out/face.glb"
node art/tools/finish-glb.mjs "$out/face.glb" "$out/$model.glb"
