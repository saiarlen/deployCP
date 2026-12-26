# Start a disposable host socket and submit real authenticated actions.
python3 "$release/tests/testdata/host-socket.py" &
worker=$!
trap 'kill "$worker" 2>/dev/null || true' EXIT
for _ in {1..50}; do [[ ! -S /run/deploycp/host.sock ]] || break; sleep .1; done
runtime_action() {
  local kind=$1 op=$2 version=$3 expected=$4 code
  page /profile
  code=$(curl -sS -b /tmp/jar -o /tmp/runtime-result -w '%{http_code}' -H 'X-DeployCP-Async: runtime' \
    --data-urlencode "_csrf=$(field _csrf)" --data-urlencode "version=$version" "$url/settings/runtime-versions/$kind/$op")
  [[ $code == "$expected" ]] || { echo "Unexpected $kind $op status $code"; head -c 350 /tmp/runtime-result; return 1; }
}
