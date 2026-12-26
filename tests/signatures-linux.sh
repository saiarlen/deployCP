#!/usr/bin/env bash
set -euo pipefail
[[ -f /.dockerenv && "${DEPLOYCP_DISPOSABLE_TEST:-}" == 1 && $EUID == 0 ]] || exit 2
export fixture="$(mktemp -d)" DEPLOYCP_VERSION=v0.0.0-fixture
export PATH="$fixture:$PATH" DEPLOYCP_RELEASE_PUBLIC_KEY="$fixture/public.pem"
umask 077
case "$(uname -m)" in
  aarch64) suffix=linux-arm64 ;;
  x86_64) suffix=linux-amd64 ;;
  *) exit 2 ;;
esac
name="deploycp-$DEPLOYCP_VERSION-$suffix"
mkdir -p "$fixture/$name/scripts/linux"
cp scripts/linux/recovery-public.pem "$fixture/$name/scripts/linux/"
printf '%s\n' 'echo verified > "$fixture/success"' > "$fixture/$name/scripts/linux/install.sh"
cat > "$fixture/curl" <<'SH'
#!/usr/bin/env bash
set -eu
while [[ "$1" != -o ]]; do shift; done
cp "$fixture/$(basename "$2")" "$2"
SH
chmod +x "$fixture/curl"
(
 cd "$fixture"
 openssl ecparam -name prime256v1 -genkey -noout -out private.pem
 openssl pkey -in private.pem -pubout -out public.pem
 tar -czf "$name.tar.gz" "$name"
 sha256sum "$name.tar.gz" > "$name.tar.gz.sha256"
 openssl dgst -sha256 -sign private.pem -out "$name.tar.gz.sha256.sig" "$name.tar.gz.sha256"
)
if DEPLOYCP_RELEASE_PUBLIC_KEY="$fixture/missing" bash scripts/linux/install-remote.sh --profile minimal; then exit 1; fi
chmod 0666 "$fixture/public.pem"
if bash scripts/linux/install-remote.sh --profile minimal; then exit 1; fi
chmod 0644 "$fixture/public.pem"
[[ ! -e "$fixture/success" ]]
bash scripts/linux/install-remote.sh --profile minimal
[[ -f "$fixture/success" ]]
mv "$fixture/success" "$fixture/verified"
printf 'changed' >> "$fixture/$name.tar.gz"
(cd "$fixture" && sha256sum "$name.tar.gz" > "$name.tar.gz.sha256")
if bash scripts/linux/install-remote.sh --profile minimal >/dev/null 2>&1; then exit 1; fi
[[ ! -e "$fixture/success" ]]
mv "$fixture/$name.tar.gz.sha256.sig" "$fixture/old.sig"
if bash scripts/linux/install-remote.sh --profile minimal >/dev/null 2>&1; then exit 1; fi
[[ ! -e "$fixture/success" ]]
echo 'PASS pinned signature, altered archive and checksum refusal, missing signature refusal'
