#!/bin/bash
set -euo pipefail

DATA_DIR="${HYPERRELAY_DATA_DIR:-/app/data}"
SECRETS_DIR="${DATA_DIR}/secrets"
CONFIG_FILE="${DATA_DIR}/config.yml"
PUBLIC_DIR="/app/public"
DOWNLOAD_DIR="${PUBLIC_DIR}/download"

mkdir -p "$DATA_DIR" "$SECRETS_DIR" /etc/hyperrelay
chmod 0700 "$SECRETS_DIR"

# 1. Generate or reuse RSA-4096 node release signing key (persisted in volume)
KEY_FILE="${SECRETS_DIR}/release-signing.key"
PUB_FILE="${SECRETS_DIR}/release-signing.pub"
if [ ! -f "$KEY_FILE" ]; then
    echo "[HyperRelay] Generating RSA-4096 release signing key in ${KEY_FILE}..."
    openssl genpkey -algorithm RSA -pkeyopt rsa_keygen_bits:4096 -out "$KEY_FILE" >/dev/null 2>&1
    chmod 0600 "$KEY_FILE"
fi
openssl rsa -pubout -in "$KEY_FILE" -out "$PUB_FILE" >/dev/null 2>&1
chmod 0644 "$PUB_FILE"
cp -f "$PUB_FILE" /etc/hyperrelay/release-signing.pub
cp -f "$PUB_FILE" "${DOWNLOAD_DIR}/release-signing.pub"

# 2. Sign node_linux_{amd64,arm64} and pack offline tarballs when missing or updated
SIGN_STAMP="${SECRETS_DIR}/.signed-bins.sha256"
CUR_STAMP=$(sha256sum "${DOWNLOAD_DIR}/node_linux_amd64" "${DOWNLOAD_DIR}/node_linux_arm64" /app/offline.sh "$PUB_FILE" | sha256sum | awk '{print $1}')
NEED_SIGN=0
if [ ! -f "$SIGN_STAMP" ] || [ "$(cat "$SIGN_STAMP" 2>/dev/null || true)" != "$CUR_STAMP" ]; then
    NEED_SIGN=1
fi
for arch in amd64 arm64; do
    if [ ! -f "${DOWNLOAD_DIR}/node_linux_${arch}.sig" ] || [ ! -f "${DOWNLOAD_DIR}/hyperrelay-offline-linux-${arch}.tar.gz" ]; then
        NEED_SIGN=1
    fi
done

if [ "$NEED_SIGN" = "1" ]; then
    echo "[HyperRelay] Signing amd64/arm64 node binaries and packaging offline bundles..."
    tmp_pkg=$(mktemp -d /tmp/hr-pkg.XXXXXXXX)
    trap 'rm -rf "$tmp_pkg"' EXIT
    cp /app/offline.sh "$tmp_pkg/offline.sh"
    chmod 0755 "$tmp_pkg/offline.sh"
    for arch in amd64 arm64; do
        bin="${DOWNLOAD_DIR}/node_linux_${arch}"
        sig="${bin}.sig"
        openssl dgst -sha256 -sign "$KEY_FILE" -out "${sig}.new" "$bin"
        openssl dgst -sha256 -verify "$PUB_FILE" -signature "${sig}.new" "$bin" >/dev/null
        mv -f "${sig}.new" "$sig"
        cp "$bin" "$tmp_pkg/rel_nodeclient"
        cp "$sig" "$tmp_pkg/rel_nodeclient.sig"
        tar -C "$tmp_pkg" -czf "${DOWNLOAD_DIR}/hyperrelay-offline-linux-${arch}.tar.gz.new" offline.sh rel_nodeclient rel_nodeclient.sig
        mv -f "${DOWNLOAD_DIR}/hyperrelay-offline-linux-${arch}.tar.gz.new" "${DOWNLOAD_DIR}/hyperrelay-offline-linux-${arch}.tar.gz"
    done
    rm -rf "$tmp_pkg"
    trap - EXIT
    echo "$CUR_STAMP" > "$SIGN_STAMP"
fi

# 3. Create default config.yml if absent
if [ ! -f "$CONFIG_FILE" ]; then
    cat << EOF > "$CONFIG_FILE"
database-path: "sqlite3://${DATA_DIR}/data.db"
listen: "${HYPERRELAY_LISTEN:-0.0.0.0:18888}"
listen-network: "tcp"
html-path: "${PUBLIC_DIR}"
debug: false
default-rate-limit: 120
user-rate-limit: 60
allow-origins: ""
trusted-proxies:
  - "127.0.0.1"
tls-cert: ""
tls-key: ""
EOF
    chmod 0600 "$CONFIG_FILE"
fi

# 4. Initialize database on first start with secure random password if ADMIN_PASS is unset
if [ ! -f "${DATA_DIR}/data.db" ]; then
    INIT_ADMIN="${ADMIN:-admin}"
    INIT_PASS="${ADMIN_PASS:-}"
    GENERATED=0
    if [ -z "$INIT_PASS" ]; then
        INIT_PASS=$(openssl rand -base64 24 | tr -dc 'A-Za-z0-9' | head -c 18)
        GENERATED=1
    fi
    MIGRATE=1 ADMIN="$INIT_ADMIN" ADMIN_PASS="$INIT_PASS" /app/master -config "$CONFIG_FILE"
    chmod 0600 "${DATA_DIR}/data.db"
    echo "============================================================"
    echo "  HyperRelay Master Initialized (Docker)"
    echo "  Console URL : http://<your-host>:18888/console/"
    echo "  Admin User  : ${INIT_ADMIN}"
    if [ "$GENERATED" = "1" ]; then
        echo "  Admin Pass  : ${INIT_PASS}  (auto-generated, please save!)"
    else
        echo "  Admin Pass  : <from ADMIN_PASS env>"
    fi
    echo "  Signing Pub : ${PUB_FILE}"
    echo "============================================================"
fi

exec /app/master -config "$CONFIG_FILE" "$@"
