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
node tools/frontend/icons.mjs "$out"
mkdir -p "$out/vs"
cp -R "$deps/monaco-editor/min/vs/." "$out/vs/"
for name in lucide monaco-editor tailwindcss vue echarts zrender tslib reka-ui; do
  cp "$deps/$name"/LICENSE* "$out/$name.license.txt"
done
cp "$deps/reka-ui/NOTICE" "$out/reka-ui.notice.txt"
for name in @floating-ui/{core,dom,utils,vue} @internationalized/{date,number} @swc/helpers @tanstack/{virtual-core,vue-virtual} @vueuse/{core,metadata,shared} aria-hidden defu ohash; do
  cp "$deps/$name/LICENSE" "$out/${name//\//-}.license.txt"
done
cp "$deps/@fontsource-variable/jetbrains-mono/LICENSE" "$out/jetbrains-mono.license.txt"
cp "$deps/@fontsource-variable/inter/LICENSE" "$out/inter.license.txt"
"$deps/.bin/vite" build --mode auth --config tools/frontend/vite.config.mjs --outDir "$PWD/$out"
"$deps/.bin/vite" build --config tools/frontend/vite.config.mjs --outDir "$PWD/$out"
if ! grep -Fq '@font-face' "$out/panel.css" || [[ -f "$out/panel2.css" ]]; then
  echo "Expected a single complete panel.css" >&2
  exit 1
fi
# A lazy import of the unversioned entry mounts the panel twice.
if grep -Fq '"./panel.js"' "$out"/*-*.js; then
  echo "Frontend chunk imports the panel entry point" >&2
  exit 1
fi
cp tools/frontend/package.json "$out/packages.json"
dest=frontend/assets/vendor
if [[ -e $dest || -L $dest ]]; then
  mv "$dest" "$stage/previous"
fi
if ! mv "$out" "$dest"; then
  if [[ -e $stage/previous ]]; then mv "$stage/previous" "$dest"; fi
  exit 1
fi
