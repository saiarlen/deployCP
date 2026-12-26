field() { sed -n "s/.*name=\"$1\" value=\"\\([^\"]*\\)\".*/\\1/p" /tmp/page | sed -n '1p'; }
page() {
  local code
  code=$(curl -sS -o /tmp/page -b /tmp/jar -c /tmp/jar -w '%{http_code}' "$url$1")
  [[ $code == 200 ]] || { echo "GET $1 returned $code"; return 1; }
}
submit() {
  local path=$1 location=$2 target
  shift 2
  curl -fsS -o /tmp/body -D /tmp/headers -b /tmp/jar -c /tmp/jar --data-urlencode "_csrf=$(field _csrf)" "$@" "$url$path"
  target=$(awk 'tolower($1)=="location:"{print $2}' /tmp/headers | tr -d '\r')
  [[ "$target" == "$location" ]] || { echo "$path unexpected redirect to $target"; return 1; }
}
auth() {
  local args=() a b op answer token=/var/lib/deploycp/db/setup-token
  if [[ $(sql 'SELECT count(*) FROM users') == 0 ]]; then
    page /setup
    if [[ -r $token ]]; then args+=("--data-urlencode" "setup_token=$(cat "$token")"); fi
    submit /setup /login -d 'name=Lab&username=labadmin&email=lab@example.invalid&password=Long-Test-Only-1983!' "${args[@]}"
    [[ ! -f $token ]]
  fi
  page /login
  read -r a op b _ <<<"$(field captcha_expression | sed 's/\&#43;/+/g')"
  [[ $a =~ ^[0-9]+$ && $b =~ ^[0-9]+$ ]]
  if [[ $op == + ]]; then answer=$((a+b)); else answer=$((a-b)); fi
  submit /login / -d "username=${1:-labadmin}&password=Long-Test-Only-1983!&captcha_answer=$answer" \
      --data-urlencode "captcha_token=$(field captcha_token)" --data-urlencode "captcha_expression=$(field captcha_expression)"
  page /profile
  echo "PASS ${1:-admin} login"
}
