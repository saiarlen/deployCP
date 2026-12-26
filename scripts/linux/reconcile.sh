#!/usr/bin/env bash
set -euo pipefail

source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/layout.sh"
require_managed_install

cd "$CORE_DIR"
export DEPLOYCP_ENV_FILE="${ENV_FILE}"
exec "${CORE_DIR}/bin/${BIN_NAME}" reconcile-managed "$@"
