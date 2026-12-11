#!/usr/bin/env bash
set -euo pipefail
source "$(dirname "$0")/env.sh"
# Independent native WebKit fixture; never opens the daily Bot profile.
npm run build
preview_dir=$(mktemp -d "${TMPDIR:-/tmp}/bot-chat-preview.XXXXXX")
BOT_PREVIEW_SURFACE="${BOT_PREVIEW_SURFACE:-history}" node script/bubble-preview.mjs "$preview_dir/url" &
preview_server=$!
trap 'kill "$preview_server" 2>/dev/null || true; rm -rf "$preview_dir"' EXIT
preview_bundle="$BOT_ROOT/dist/Caelis Chat Preview.app"
preview_identifier=dev.caelis.chat-preview
if [[ "${BOT_PREVIEW_FIXTURE:-}" == question-lifecycle ]]; then
  preview_bundle="$BOT_ROOT/dist/Caelis Question Preview.app"
  preview_identifier="dev.caelis.question-preview.$(printf %s "$BOT_ROOT" | shasum | cut -c1-8)"
fi
if [[ "${BOT_PREVIEW_FIXTURE:-}" == ambient-placeholder ]]; then
  preview_bundle="$BOT_ROOT/dist/Caelis Ambient Placeholder Preview.app"
  preview_identifier="dev.caelis.ambient-placeholder-preview.$(printf %s "$BOT_ROOT" | shasum | cut -c1-8)"
fi
if [[ "${BOT_PREVIEW_FIXTURE:-}" == worker-tabs ]]; then
  preview_bundle="$BOT_ROOT/dist/Caelis Worker Tabs Preview.app"
  preview_identifier="dev.caelis.worker-tabs-preview.$(printf %s "$BOT_ROOT" | shasum | cut -c1-8)"
fi
if [[ "${BOT_PREVIEW_FIXTURE:-}" =~ ^(chat-media|chat-combined|chat-local-files|sent-files)$ ]]; then
  preview_bundle="$BOT_ROOT/dist/Caelis Media Preview.app"
  preview_identifier="dev.caelis.media-preview.$(printf %s "$BOT_ROOT" | shasum | cut -c1-8)"
fi
mkdir -p "$preview_bundle/Contents/MacOS" "$BOT_ROOT/.cache"
clang -fobjc-arc -fblocks -framework Cocoa -framework WebKit script/chat-preview.m -o "$preview_bundle/Contents/MacOS/chat-preview"
cat > "$preview_bundle/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?><!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd"><plist version="1.0"><dict><key>CFBundleExecutable</key><string>chat-preview</string><key>CFBundleIdentifier</key><string>$preview_identifier</string><key>CFBundleName</key><string>Caelis Chat Preview</string><key>CFBundlePackageType</key><string>APPL</string></dict></plist>
PLIST
codesign --force --sign - "$preview_bundle"
for ((attempt=0;attempt<50;attempt++)); do [[ -s "$preview_dir/url" ]] && break; sleep .1; done
[[ -s "$preview_dir/url" ]] || { echo 'Chat preview server did not start.' >&2; exit 1; }
capture_path="${BOT_PREVIEW_CAPTURE:-$BOT_ROOT/.cache/chat-preview.png}"
args=("$(cat "$preview_dir/url")" "$capture_path")
if [[ "${BOT_PREVIEW_AUTO_CAPTURE:-}" == 1 ]]; then args+=(auto); else args+=(manual); fi
args+=("${BOT_PREVIEW_APPEARANCE:-light}")
/usr/bin/open -W -n "$preview_bundle" --args "${args[@]}"
if [[ "${BOT_PREVIEW_AUTO_CAPTURE:-}" == 1 && ( -n "${BOT_PREVIEW_DRAWER_LAYOUT:-}" || "${BOT_PREVIEW_FIXTURE:-}" =~ ^(a2ui|chat-media|chat-combined|chat-local-files|sent-files|worker-tabs|ambient-placeholder)$ ) ]]; then
  node --input-type=module -e '
    import {readFileSync} from "node:fs";
    const result = JSON.parse(readFileSync(process.argv[1], "utf8")).expected;
    if (!result?.ok) throw Error(result?.error ?? "Chat preview did not finish");
    console.log(JSON.stringify(result));
  ' "$capture_path.json"
fi
