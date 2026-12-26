#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
umask 077

if [ ! -f .env ]; then
  cp .env.example .env
  echo "Created .env from .env.example"
fi

mkdir -p storage/db storage/logs storage/sites tmp bin

go mod download
bash tools/frontend/build.sh

echo "Setup complete. From the project root run: PLATFORM_MODE=dryrun go run ."
