#!/usr/bin/env bash
# Recut into a disposable directory. Only replace the editable outfit after review.
set -euo pipefail
source "$(dirname "$0")/../../script/env.sh"
case "${1:-}" in
  star-witch) prints=(night-sky sleeve) ;;
  berry-winter) prints=(tartan knit floss) ;;
  sakura-tea) prints=(orchard eyelet) ;;
  *) echo 'Expected star-witch, berry-winter or sakura-tea' >&2; exit 2 ;;
esac
d=art/caelis/$1
mkdir -p .cache/art
out=$(mktemp -d .cache/art/cut.XXXXXXXX)
cp "$d"/*.py "$out/"
for name in "${prints[@]}"; do
  rsvg-convert "$d/$name.svg" -o "$out/$name.png"
done
run() { blender -b --factory-startup --disable-autoexec "$1" --python-exit-code 1 -P "${@:2}"; }
# The cutters use the fitted Sage panels as patterns.
master="$out/shipped-sage-dress.blend"
run art/caelis/sage/sage.blend art/caelis/wardrobe.py -- compose "$master"
run "$master" "$out/make-outfit.py"
run "$out/$1.blend" art/caelis/wardrobe.py -- detach "$out/outfit.blend"
if [[ "${2:-}" == --replace ]]; then
  cp "$out/outfit.blend" "$d/$1.blend"
  exit 0
fi
echo "Review $out/outfit.blend before replacing $d/$1.blend"
