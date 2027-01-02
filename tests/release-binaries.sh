#!/usr/bin/env bash
# Only execute archives built from this local source tree in an isolated runner.
set -euo pipefail

archive=${1:?provide the locally built archive}
target=${2:?provide amd64, arm64 or armv7}
case "$target" in
  amd64) machine=x86_64; triple=x86_64-linux-gnu ;;
  arm64) machine=aarch64; triple=aarch64-linux-gnu ;;
  armv7) machine=arm; triple=arm-linux-gnueabihf ;;
  *) exit 2 ;;
esac
runner=()
case "$(uname -s)-$(uname -m):$target" in
  Linux-x86_64:amd64|Linux-aarch64:arm64|Linux-armv7l:armv7) ;;
  *)
    emulator=$(command -v "qemu-$machine" || command -v "qemu-$machine-static") || {
      echo "Install qemu-user to test $target on this host" >&2
      exit 1
    }
    runner=("$emulator" -L "/usr/$triple")
    ;;
esac

dir=$(mktemp -d)
trap 'rm -rf -- "$dir"' EXIT
tar -xzf "$archive" -C "$dir"
cd "$dir/$(basename "$archive" .tar.gz)"
for file in .env.example scripts/linux/install.sh scripts/linux/install-remote.sh scripts/linux/update.sh scripts/linux/layout.sh \
            scripts/linux/{docker-hosting,install-state,profiles,separated-panel,ssh-protection,sqlite-snapshot}.sh \
            scripts/linux/{recovery-public.pem,deploycp-channel.json} \
            scripts/linux/check-backup.sh frontend/assets/vendor/packages.json frontend/templates/platform_deploy.jet.html \
            frontend/assets/vendor/{utilities.css,auth.js,auth.css,auth-icons.js,panel.js,lucide.min.js,panel.css,Dashboard-*.js,Platforms-*.js,Management-*.js,DockerWorkspace-*.js,DockerDatabase-*.js,versions-*.js,charts-*.js,client-*.js,workspace-*.js,Settings-*.js,PanelSelect*.js,TooltipContent*.js,dockerHistory-*.js,reka-ui.license.txt,reka-ui.notice.txt,inter-*.woff2,inter.license.txt} \
            frontend/assets/vendor/vs/{loader.js,editor/editor.main.js,editor/editor.main.css,base/worker/workerMain.js} \
            readme.md LICENSE CONTRIBUTING.md SECURITY.md docs/{index,install,platforms,runtimes,docker,operations,panel,security,recovery,troubleshooting,community}.html \
            docs/{app.js,search-index.js,styles.css,operator-reference.md} docs/media/{dashboard,docker,overview,platforms,review,runtimes}.png \
            docs/media/{bolt.svg,icons.svg,network.svg,inter.woff2,Inter-LICENSE.txt,Lucide-LICENSE.txt} \
            docs/{panel-ui,panel-security,separated-panel,upgrade-recovery,docker-hosting}.md frontend/assets/{platform,logs,files,docker,docker-database}.js frontend/templates/platform_docker.jet.html frontend/templates/docker_database.jet.html \
            assets/adminer/adminer.php frontend/templates/platforms_show.jet.html frontend/templates/platform_nav.jet.html \
            frontend/templates/platform_{backups,cron,operations}.jet.html frontend/assets/css/app.css sbom.cdx.json; do
  [[ -s $file && ! -L $file ]] || { echo "Invalid release file $file" >&2; exit 1; }
done
bash scripts/linux/install-remote.sh --print-public-key | openssl pkey -pubin -noout
[[ $(timeout 90 "${runner[@]}" ./deploycp-ingress --self-test) == 'deploycp-ingress v1.2.0' ]]
[[ $(timeout 90 "${runner[@]}" ./deploycp --self-test) == 'deploycp self-test ok' ]]
for binary in deploycp deploycp-ingress; do
  label=$(timeout 90 "${runner[@]}" "./$binary" --version)
  [[ $(basename "$archive") == "deploycp-$label-linux-$target.tar.gz" ]]
done
echo "PASS packaged Linux $target ingress, controller and temporary SQLite database"
