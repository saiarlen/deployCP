# Source only after signing into a disposable VM with the panel-auth helpers.
[[ -e /lab/.disposable-deploycp-test && -b /dev/vdb && $(cat /proc/1/comm) == systemd ]]
grep -qw "labmode=$mode" /proc/cmdline
check_panel_ui() (
  set -euo pipefail
  for route in / /platforms /platforms/new /updates /profile /settings?tab={general,security,users,services,ports,events,firewall}; do
    page "$route"
    grep -q 'id="dc-shell"' /tmp/page
    grep -q '/assets/vendor/panel.js?' /tmp/page
    if grep -q 'jquery.min.js' /tmp/page; then return 1; fi
  done
  for asset in platform.js files.js logs.js log-search.js docker.js docker-database.js vendor/panel.js vendor/panel.css vendor/auth.js vendor/auth.css vendor/auth-icons.js; do
    curl -fsS "$url/assets/$asset" | cmp - "/lab/now/frontend/assets/$asset"
  done
  for file in /lab/now/frontend/assets/vendor/{charts-*.js,client-*.js,workspace-*.js,Settings-*.js,PanelSelect*.js,TooltipContent*.js,dockerHistory-*.js,reka-ui.license.txt,reka-ui.notice.txt,inter-*.woff2,inter.license.txt}; do
    curl -fsS "$url/assets/vendor/${file##*/}" | cmp - "$file"
  done
  echo 'PASS panel pages and offline assets including lazy charts'
  page /profile
  token=$(sed -n 's/.*name="csrf-token" content="\([^"]*\)".*/\1/p' /tmp/page)
  [[ -n $token ]]
  for field in theme=system accent=violet; do
    curl -fsS -b /tmp/jar -c /tmp/jar -H 'Accept: application/json' -H "X-CSRF-Token: $token" \
      -d "$field" "$url/profile/theme" | grep -q '"ok":true'
  done
  page /profile
  grep -q 'data-theme="system"' /tmp/page
  grep -q 'data-accent="violet"' /tmp/page
  status=$(curl -sS -w '%{http_code}' -o /tmp/invalid-ui -b /tmp/jar -H 'Accept: application/json' -d theme=dark "$url/profile/theme")
  [[ $status == 403 ]]
  grep -q SESSION_EXPIRED /tmp/invalid-ui
  echo 'PASS persisted personal appearance and CSRF rejection'
  for route in /dashboard/live /dashboard/summary /dashboard/health /dashboard/platforms /dashboard/history?range={1h,6h,1d,24h,7d,30d,90d} /settings/jobs /platforms/directory /updates/status; do
    curl -fsS -b /tmp/jar -H 'Accept: application/json' "$url$route" | python3 -c 'import json,sys;assert isinstance(json.load(sys.stdin),(list,dict))'
  done
  # Intentionally stop the 24-second stream after observing multiple live events.
  rc=0
  curl --no-buffer --max-time 6 -fs -b /tmp/jar "$url/dashboard/stream" >/tmp/ui-stream || rc=$?
  [[ $rc == 28 ]]
  python3 - <<'PY'
import json
events = [json.loads(line[6:]) for line in open('/tmp/ui-stream') if line.startswith('data: ')]
assert len(events) >= 2 and events[-1]['timestamp'] > events[0]['timestamp']
assert all(0 <= e['cpu_usage'] <= 100 for e in events)
PY
  echo 'PASS authenticated JSON endpoints and incremental dashboard events'
)
check_panel_ui
