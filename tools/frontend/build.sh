#!/usr/bin/env bash
# Only development and release builders need Node. Installed hosts serve these files locally.
set -euo pipefail
cd "$(dirname "$0")/../.."
umask 022
npm ci --prefix tools/frontend --ignore-scripts --prefer-offline --no-audit --no-fund
deps=tools/frontend/node_modules
# Build a fresh tree so a failed build preserves the editor and upgrades drop stale files.
stage=$(mktemp -d "$deps/.assets.XXXXXXXX")
trap 'rm -rf -- "$stage"' EXIT
out=$stage/vendor
mkdir -p "$out"
"$deps/.bin/tailwindcss" --content 'frontend/templates/*.jet.html' --minify -o "$out/utilities.css"
cp "$deps/jquery/dist/jquery.min.js" "$deps/lucide/dist/umd/lucide.min.js" "$deps/chart.js/dist/chart.umd.min.js" "$deps/notyf/notyf.min.css" "$deps/notyf/notyf.min.js" "$out/"
mkdir -p "$out/vs"
cp -R "$deps/monaco-editor/min/vs/." "$out/vs/"
for name in jquery lucide notyf chart.js monaco-editor tailwindcss; do
  cp "$deps/$name"/LICENSE* "$out/$name.license.txt"
done
cp tools/frontend/package.json "$out/packages.json"
dest=frontend/assets/vendor
if [[ -e $dest || -L $dest ]]; then
  mv "$dest" "$stage/previous"
fi
if ! mv "$out" "$dest"; then
  if [[ -e $stage/previous ]]; then mv "$stage/previous" "$dest"; fi
  exit 1
fi
