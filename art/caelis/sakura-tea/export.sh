#!/usr/bin/env bash
# Rebuild from the stock body with --cut, or export a manually edited scene.
set -euo pipefail
source "$(dirname "$0")/../../../script/env.sh"
d=art/caelis/sakura-tea
out=.cache/art/sakura
mkdir -p "$out"
run_blender() {
  blender -b --factory-startup --disable-autoexec "$1" --python-exit-code 1 --python "${@:2}"
}
if [[ "${1:-}" == --cut ]]; then
  for name in orchard eyelet; do
    rsvg-convert "$d/$name.svg" -o "$d/$name.png"
  done
  # Cut around the fitted wrists. The stock scene is also used by other generators.
  fit_dir=$(mktemp -d "$out/hand-fit.XXXXXXXX")
  master="$fit_dir/shipped-sage-dress.blend"
  trap 'rm -f "$master"; rmdir "$fit_dir"' EXIT
  run_blender art/caelis/shipped-sage-dress.blend art/caelis/fit_hands.py -- "$master"
  run_blender "$master" "$d/make-outfit.py"
elif [[ $# != 0 ]]; then
  echo 'Expected --cut or no argument' >&2
  exit 2
fi
scene="$d/sakura-tea.blend"
run_blender "$scene" art/caelis/check-body.py
run_blender "$scene" art/tools/export_glb.py -- "$out/base.glb" --caelis-base --costume-uv
run_blender "$scene" art/tools/export_face.py -- "$out/base.glb" "$out/face.glb"
node art/tools/finish-glb.mjs "$out/face.glb" "$out/caelis-sakura-tea-v1.glb"
