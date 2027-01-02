#!/usr/bin/env bash
# Run from a development checkout with Docker and the Go module cache populated.
# No host mounts, production environment, SSH agent or external network in tests.
set -euo pipefail
cd "$(dirname "$0")/.."
bash tools/frontend/build.sh
scratch=$(mktemp -d "${TMPDIR:-/tmp}/deploycp-tests.XXXXXXXX")
prefix="deploycp-tests:$(basename "$scratch" | tr '[:upper:]' '[:lower:]')"
trial=
cleanup() {
  if [[ -n $trial ]]; then docker rm -f "$trial" >/dev/null || true; fi
  for stage in recovery databases php host compiler; do
    docker image rm "$prefix-$stage" >/dev/null 2>&1 || true
  done
  rm -rf -- "$scratch"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
mkdir "$scratch/src" "$scratch/pkg"
# Use an explicit source list. Never copy the working installation, .env or .git.
COPYFILE_DISABLE=1 tar --exclude=.DS_Store --exclude=__pycache__ -cf - \
  go.mod go.sum main*.go cmd/ingress cmd/release-channel internal scripts tests .env.example readme.md \
  assets docs frontend database/migrations/README.md .github/workflows | tar -C "$scratch/src" -xf -
(
  cd "$scratch/src"
  GOWORK=off GOPROXY=off GOCACHE="$scratch/cache" go mod vendor
)
# Optional prior trusted source root for cross-build upgrade rehearsal.
if [[ -n ${DEPLOYCP_PRIOR_SOURCE:-} ]]; then
  mkdir "$scratch/prior"
  COPYFILE_DISABLE=1 tar -C "$DEPLOYCP_PRIOR_SOURCE" -cf - go.mod go.sum main.go cmd/ingress internal scripts/linux | tar -C "$scratch/prior" -xf -
  (cd "$scratch/prior" && GOWORK=off GOPROXY=off GOCACHE="$scratch/cache" go mod vendor)
fi
for stage in compiler host php databases recovery; do
  docker build --target "$stage" -t "$prefix-$stage" - <tests/testdata/isolated.Dockerfile
done

start_trial() {
  trial=$(docker run --rm -d --memory="${3:-4g}" --hostname localhost --network none -e GOPROXY=off -e GOTOOLCHAIN=local \
    -e DEPLOYCP_DISPOSABLE_TEST=1 "$prefix-$1" sleep infinity)
  [[ $(docker inspect -f '{{.HostConfig.NetworkMode}} {{len .Mounts}}' "$trial") == 'none 0' ]]
  docker cp "$scratch/$2" "$trial":/lab
}
finish_trial() {
  docker rm -f "$trial" >/dev/null
  trial=
}
host_check() {
  echo "Testing $*"
  local limit=2g
  case "$*" in
    'install-linux minimal') limit=1g ;;
    'install-linux full') limit=4g ;;
  esac
  local stage=host
  case "$*" in 'install-linux standard'|'install-linux full'|profile-dashboard-linux) stage=php ;; esac
  start_trial "$stage" pkg "$limit"
  if [[ $1 == upgrade-linux && -n ${DEPLOYCP_PRIOR_SOURCE:-} && -f $DEPLOYCP_PRIOR_SOURCE/frontend/assets/vendor/packages.json ]]; then
    docker cp "$DEPLOYCP_PRIOR_SOURCE/frontend" "$trial":/lab/prior-frontend
  fi
  local env=(-e DEPLOYCP_DISPOSABLE_TEST=1)
  if [[ $1 == install-linux ]]; then env=(-e DEPLOYCP_VERSION=v1.4.4); fi
  docker exec "${env[@]}" -w /lab "$trial" bash "tests/$1.sh" "${@:2}"
  finish_trial
}

start_trial compiler src
docker exec -w /lab "$trial" bash -ec '
  go test -c -o /tmp/check-channel ./internal/services
  go build -o /tmp/channel ./cmd/release-channel
  go build -ldflags="-s -w" -o /tmp/deploycp .
  CGO_ENABLED=0 go build -ldflags="-s -w" -o /tmp/deploycp-ingress ./cmd/ingress
  [[ $(/tmp/deploycp --version) == "v1.4.4" && $(/tmp/deploycp-ingress --version) == "$(/tmp/deploycp --version)" ]]
  /tmp/deploycp --self-test
  /tmp/deploycp-ingress --self-test
'
if [[ -d "$scratch/prior" ]]; then
  docker cp "$scratch/prior" "$trial":/prior
  docker exec -w /prior "$trial" go build -o /tmp/previous .
  docker cp "$trial:/tmp/previous" "$scratch/pkg/prior-controller"
fi
for binary in deploycp deploycp-ingress channel check-channel; do
  docker cp "$trial:/tmp/$binary" "$scratch/pkg/"
done
docker exec -w /lab -e DEPLOYCP_DISPOSABLE_OWNER_TEST=1 "$trial" bash tests/site-process-linux.sh
docker exec -w /lab -e DEPLOYCP_RENDER_FIXTURES=/tmp "$trial" go test -count=1 -run "^(TestBypassAndWorkingDirectories|TestSiteIPAccess)$" ./internal/hostops
docker cp "$trial:/tmp/maintenance.conf" "$scratch/pkg/"
docker cp "$trial:/tmp/ip-access.conf" "$scratch/pkg/"
finish_trial
for item in scripts tests .env.example readme.md assets docs frontend; do
  cp -R "$scratch/src/$item" "$scratch/pkg/"
done
host_check ssh-protection-linux
for profile in minimal standard full custom; do host_check install-linux "$profile"; done
host_check maintenance-linux
host_check ip-access-linux
host_check ip-access-panel-linux
host_check profile-dashboard-linux
host_check snapshot-linux
host_check upgrade-linux
host_check recovery-linux
host_check signatures-linux
host_check bootstrap-linux
start_trial databases src
docker exec -w /lab -e DEPLOYCP_DISPOSABLE_DB_TEST=1 "$trial" bash tests/adminer-linux.sh
finish_trial
start_trial recovery src
docker exec -w /lab -e DEPLOYCP_RESTORE_LAB=1 "$trial" bash tests/restore-lab.sh
finish_trial
echo 'PASS isolated Linux integration suite'
