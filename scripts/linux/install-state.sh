# Fresh installation only. No secrets or executable shell text in the journal.
pending="$CONFIG_DIR/install.pending"
db="$DATA_DIR/db/deploycp.sqlite"
install_error() { echo "Install: $*" >&2; exit 1; }

private_file() {
  [[ -f $1 && ! -L $1 && $(stat -c %u:%a:%h "$1") == 0:600:1 ]]
}

install_digest() (
  cd "$1" || exit 1
  for binary in deploycp deploycp-ingress; do
    [[ -f $binary && -x $binary && ! -L $binary ]] || exit 1
  done
  sha256sum deploycp deploycp-ingress | sha256sum | cut -d' ' -f1
)

checkpoint() {
  local tmp
  tmp=$(mktemp "$CONFIG_DIR/.install.XXXXXXXX")
  printf '%s %s %s %s %s %s %s %s\n' "$version" "$1" "$profile" "$selection" \
    "$new_varnish" "$panel_listener" "$helper_user" "$digest" >"$tmp"
  mv -T "$tmp" "$pending"
  phase=$1
}

resume_checkpoint() {
  local extra dir
  [[ -d $CONFIG_DIR && ! -L $CONFIG_DIR && $(stat -c %u "$CONFIG_DIR") == 0 &&
     -z $(find "$CONFIG_DIR" -maxdepth 0 -perm /022 -print -quit) ]] || install_error "No safe pending installation to resume."
  private_file "$pending" || install_error "No safe pending installation to resume."
  [[ -f $release_pin && ! -L $release_pin ]] || install_error "Missing original release key."
  read -r version phase profile selection new_varnish panel_listener helper_user digest extra <"$pending"
  [[ $(awk 'END {print NR}' "$pending") == 1 && -z $extra && $version =~ ^v[0-9]+[.][0-9]+[.][0-9]+$ &&
     $phase =~ ^(packages|stage|configure|services|bootstrap|database|start)$ &&
     $profile =~ ^(minimal|standard|full|custom)$ &&
     $new_varnish =~ ^(yes|no)$ && $digest =~ ^[0-9a-f]{64}$ &&
     $panel_listener =~ ^deploycp-web(-[0-9a-f]{8})?$ &&
     $helper_user =~ ^deploycp-dbui(-[0-9a-f]{8})?$ ]] || install_error "Invalid installation checkpoint."
  [[ ${DEPLOYCP_VERSION:-$version} == "$version" && ${DEPLOYCP_PROFILE:-$profile} == "$profile" ]] ||
    install_error "Resume requires the original version and profile."
  [[ $profile != custom || ${DEPLOYCP_COMPONENTS:-$selection} == "$selection" ]] || install_error "Custom components changed."
  profile_select "$profile" "$selection" fresh
  [[ $selection == "$(selected_components)" ]] || install_error "Component list changed."
  for dir in "$CORE_DIR" "$DATA_DIR" "$DATA_DIR/db" "$LOG_DIR" "$SITES_DIR"; do
    [[ ! -L $dir ]] || install_error "Unexpected link: $dir"
    [[ ! -e $dir ]] || [[ -d $dir && $(stat -c %u "$dir") == 0 &&
       ( $dir == "$DATA_DIR/db" || -z $(find "$dir" -maxdepth 0 -perm /022 -print -quit) ) ]] || install_error "Unexpected directory: $dir"
  done
  if [[ $phase != stage && $phase != packages ]]; then
    require_managed_install
    [[ $(install_digest "$CORE_DIR/bin") == "$digest" ]] || install_error "Installed binary changed."
  fi
  if [[ $phase != database && $phase != start ]]; then
    if [[ -d $DATA_DIR/db ]]; then
      [[ $(stat -c %a "$DATA_DIR/db") == 700 || $phase == stage || $phase == configure ]] ||
        install_error "Unsafe database directory."
    fi
    for path in "$db" "$db-wal" "$db-shm" "$DATA_DIR/db/setup-token"; do
      [[ ! -e $path && ! -L $path ]] || install_error "Unexpected panel state: $path"
    done
  fi
  echo "Resuming DeployCP $version ($profile) at $phase"
}

selected_components() {
  local IFS=,
  echo "${components[*]:--}"
}

# Record names before useradd. Never select an existing tenant identity.
unused_identity() {
  local name=$1
  if id -u "$name" &>/dev/null || getent group "$name" >/dev/null; then
    name="$name-$(openssl rand -hex 4)"
  fi
  echo "$name"
}

ensure_install_user() {
  local name=$1 label="DeployCP service $1"
  if ! id -u "$name" &>/dev/null; then
    useradd --system --comment "$label" --user-group --no-create-home --home-dir /nonexistent --shell /usr/sbin/nologin "$name"
  else
    [[ $(id -u "$name") != 0 && $(id -gn "$name") == "$name" &&
       $(getent passwd "$name" | cut -d: -f5-) == "$label:/nonexistent:/usr/sbin/nologin" &&
       $(getent shadow "$name" | cut -d: -f2) == '!'* ]] || install_error "Unexpected service account: $name"
  fi
}

check_install_config() {
  private_file "$ENV_FILE" &&
    awk -F= '$1 !~ /^[A-Z][A-Z0-9_]*$/ || NF < 2 || seen[$1]++ {exit 1}' "$ENV_FILE" &&
    grep -Eq '^SESSION_SECRET=[a-f0-9]{64}$' "$ENV_FILE" &&
    grep -Eq '^DATA_SECRET=[a-f0-9]{64}$' "$ENV_FILE" &&
    grep -Fxq 'APP_HOST=127.0.0.1' "$ENV_FILE" &&
    grep -Fxq 'APP_PORT=2024' "$ENV_FILE" &&
    grep -Fxq 'SETUP_TOKEN_REQUIRED=true' "$ENV_FILE" &&
    grep -Fxq "APP_VERSION=$version" "$ENV_FILE" &&
    grep -Fxq "DEPLOYCP_PROFILE=$profile" "$ENV_FILE" &&
    grep -Fxq "PANEL_RUN_AS=$panel_listener" "$ENV_FILE" &&
    grep -Fxq "ADMINER_RUN_AS=$helper_user" "$ENV_FILE" &&
    grep -Fxq "SQLITE_PATH=$db" "$ENV_FILE" || install_error "Configuration differs from pending installation."
}

valid_token() {
  [[ -f $1 && ! -L $1 && $(stat -c %a:%h:%s "$1") == 600:1:49 ]] &&
    grep -Eq '^[a-f0-9]{48}$' "$1"
}

check_reserved_state() {
  local path
  [[ -d $DATA_DIR/db && ! -L $DATA_DIR/db && $(stat -c %u "$DATA_DIR/db") == 0 &&
     ( $(stat -c %a "$DATA_DIR/db") == 700 || $(stat -c %G:%a "$DATA_DIR/db") == deploycp-panel:1770 ) ]] ||
    install_error "Invalid database directory."
  for path in "$db" "$db.operations.lock"; do
    [[ -f $path && ! -L $path && $(stat -c %u:%h "$path") == 0:1 ]] ||
      install_error "Unexpected database reservation: $path"
  done
  [[ ! -s $db && ! -e $db-wal && ! -L $db-wal && ! -e $db-shm && ! -L $db-shm ]] ||
    install_error "Unexpected database contents."
  if private_file "$DATA_DIR/setup-token" && valid_token "$DATA_DIR/setup-token"; then
    [[ ! -e $DATA_DIR/db/setup-token && ! -L $DATA_DIR/db/setup-token ]] || install_error "Conflicting setup token."
  else
    path=$DATA_DIR/db/setup-token
    [[ ! -L $DATA_DIR/setup-token && ! -e $DATA_DIR/setup-token && -f $path && ! -L $path && $(stat -c %U "$path") =~ ^(root|deploycp-panel)$ ]] && valid_token "$path" ||
      install_error "Missing or unsafe setup token."
  fi
}
