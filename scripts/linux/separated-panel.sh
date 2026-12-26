# systemd units for the controller, ingress and restricted host services.
check_separated_install() {
  local path
  for path in "$CORE_DIR" "$SITES_DIR" "$LOG_DIR" "$DATA_DIR" "$ENV_FILE" /home/deploycp/core /run/deploycp; do
    if [[ -e "$path" || -L "$path" ]]; then
      echo "Fresh v1.2 installation required. Existing path at $path" >&2
      return 1
    fi
  done
  if [[ -L $CONFIG_DIR || -e $CONFIG_DIR && ( ! -d $CONFIG_DIR || $(stat -c %u "$CONFIG_DIR") != 0 || -n $(find "$CONFIG_DIR" -maxdepth 0 -perm /022 -print -quit) ) ]]; then
    echo "Unsafe existing configuration directory" >&2
    return 1
  fi
  if id deploycp &>/dev/null || getent group deploycp >/dev/null || id deploycp-panel &>/dev/null || getent group deploycp-panel >/dev/null; then
    echo "Existing system account, refusing to change its role." >&2; return 1
  fi
  local unit
  for unit in deploycp.service deploycp-ingress.service deploycp-dbui.service deploycp-host.socket deploycp-host@.service; do
    if systemctl cat "$unit" &>/dev/null || [[ -e /etc/systemd/system/$unit || -L /etc/systemd/system/$unit ]]; then
      echo "Existing $unit, refusing to overwrite it." >&2; return 1
    fi
  done
}

install_separated_units() {
  useradd --system --user-group --no-create-home --home-dir /nonexistent --shell /usr/sbin/nologin deploycp-panel
  write_separated_units /etc/systemd/system
}

write_separated_units() {
  local units="$1"
  [[ "$release_owner" == root:root && -n "$panel_listener" ]]
  cat >"$units/deploycp.service" <<EOF
[Unit]
Description=DeployCP application controller
Requires=deploycp-host.socket
Wants=deploycp-ingress.service
After=network.target deploycp-host.socket

[Service]
User=deploycp-panel
Group=deploycp-panel
WorkingDirectory=$CORE_DIR
ExecStartPre=+/bin/bash $CORE_DIR/scripts/linux/prepare-journals.sh
ExecStart=$CORE_DIR/bin/deploycp panel-controller
EnvironmentFile=${ENV_FILE}
Environment=HOME=/nonexistent
# Limit native SQLite allocator arenas on multicore hosts.
Environment=MALLOC_ARENA_MAX=2
UnsetEnvironment=MARIADB_ADMIN_PASSWORD POSTGRES_ADMIN_PASSWORD
RuntimeDirectory=deploycp/controller
RuntimeDirectoryMode=0711
Restart=on-failure
NoNewPrivileges=true
CapabilityBoundingSet=
PrivateTmp=true
PrivateDevices=true
ProtectSystem=strict
ReadWritePaths=${DATA_DIR}/db ${LOG_DIR}/controller ${DATA_DIR}/panel-backups
RestrictSUIDSGID=true
RestrictNamespaces=true
RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6 AF_NETLINK
UMask=0077

[Install]
WantedBy=multi-user.target
EOF
  cat >"$units/deploycp-ingress.service" <<EOF
[Unit]
Description=DeployCP HTTP listener
After=deploycp.service
PartOf=deploycp.service
BindsTo=deploycp.service

[Service]
User=$panel_listener
Group=$panel_listener
ExecStart=$CORE_DIR/bin/deploycp-ingress
RuntimeDirectory=deploycp/ingress
RuntimeDirectoryMode=0711
Restart=on-failure
RestartSec=2s
CapabilityBoundingSet=
NoNewPrivileges=true
ProtectSystem=strict
PrivateTmp=true
PrivateDevices=true
RestrictSUIDSGID=true
RestrictNamespaces=true
RestrictAddressFamilies=AF_UNIX AF_INET
InaccessiblePaths=$ENV_FILE $DATA_DIR $SITES_DIR
EOF
  cat >"$units/deploycp-dbui.service" <<EOF
[Unit]
Description=DeployCP database tools
PartOf=deploycp.service

[Service]
User=$helper_user
Group=$helper_user
WorkingDirectory=$CORE_DIR
ExecStartPre=+$CORE_DIR/bin/deploycp prepare-adminer-files
StateDirectory=deploycp/dbui-sessions
StateDirectoryMode=0700
UMask=0077
ExecStart=/usr/bin/php -d session.save_path=/var/lib/deploycp/dbui-sessions -d session.gc_probability=1 -d session.gc_divisor=100 -S 127.0.0.1:8081 -t ${DATA_DIR}/generated/adminer-helper ${DATA_DIR}/generated/adminer-helper/index.php
NoNewPrivileges=true
CapabilityBoundingSet=
PrivateTmp=true
PrivateDevices=true
ProtectSystem=strict
RestrictNamespaces=true
RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6
EOF
  cat >"$units/deploycp-host.socket" <<'EOF'
[Unit]
Description=DeployCP host operation socket
[Socket]
ListenStream=/run/deploycp/host.sock
Accept=yes
SocketMode=0600
SocketUser=deploycp-panel
MaxConnections=4
RemoveOnStop=true
EOF
  cat >"$units/deploycp-host@.service" <<EOF
[Unit]
Description=DeployCP host operation
[Service]
User=root
WorkingDirectory=/
ExecStart=$CORE_DIR/bin/deploycp host-action
StandardInput=socket
StandardOutput=journal
StandardError=journal
RuntimeMaxSec=61min
EOF
}

prepare_panel_state() {
  local db="${DATA_DIR}/db/deploycp.sqlite"
  install -d -o deploycp-panel -g deploycp-panel -m 0700 "${LOG_DIR}/controller" "${DATA_DIR}/panel-backups"
  # Sticky parent protects the root-owned database and advisory lock names.
  # SQLite needs to create its own journals in the same directory.
  chown root:deploycp-panel "${DATA_DIR}/db" "$db" "$db.operations.lock"
  chmod 1770 "${DATA_DIR}/db"
  chmod 0660 "$db" "$db.operations.lock"
  if [[ -f ${DATA_DIR}/setup-token ]]; then
    mv "${DATA_DIR}/setup-token" "${DATA_DIR}/db/setup-token"
    chown deploycp-panel:deploycp-panel "${DATA_DIR}/db/setup-token"
  fi
}
