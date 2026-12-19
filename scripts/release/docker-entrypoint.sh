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
    cp -f "$PUB_FILE" "$tmp_pkg/release-signing.pub"
    chmod 0755 "$tmp_pkg/offline.sh"
    for arch in amd64 arm64; do
        bin="${DOWNLOAD_DIR}/node_linux_${arch}"
        sig="${bin}.sig"
        openssl dgst -sha256 -sign "$KEY_FILE" -out "${sig}.new" "$bin"
        openssl dgst -sha256 -verify "$PUB_FILE" -signature "${sig}.new" "$bin" >/dev/null
        mv -f "${sig}.new" "$sig"
        cp "$bin" "$tmp_pkg/rel_nodeclient"
        cp "$sig" "$tmp_pkg/rel_nodeclient.sig"
        tar -C "$tmp_pkg" -czf "${DOWNLOAD_DIR}/hyperrelay-offline-linux-${arch}.tar.gz.new" offline.sh rel_nodeclient rel_nodeclient.sig release-signing.pub
        mv -f "${DOWNLOAD_DIR}/hyperrelay-offline-linux-${arch}.tar.gz.new" "${DOWNLOAD_DIR}/hyperrelay-offline-linux-${arch}.tar.gz"
    done
    rm -rf "$tmp_pkg"
    trap - EXIT
    echo "$CUR_STAMP" > "$SIGN_STAMP"
fi

# 3. Auto-provision persistent self-signed IP HTTPS on fresh install (unless HYPERRELAY_TLS_MODE=http)
TLS_DIR="${DATA_DIR}/tls"
TLS_CERT="${TLS_DIR}/tls.crt"
TLS_KEY="${TLS_DIR}/tls.key"
TLS_MODE="${HYPERRELAY_TLS_MODE:-self-signed}"
DETECTED_IP="${HYPERRELAY_PUBLIC_IP:-}"

generate_docker_self_signed_tls() {
    mkdir -p "$TLS_DIR"
    chmod 0700 "$TLS_DIR"
    if [ -z "$DETECTED_IP" ]; then
        DETECTED_IP=$(curl -fsSL --max-time 4 https://api.ipify.org 2>/dev/null || curl -fsSL --max-time 4 https://ifconfig.me 2>/dev/null || true)
    fi
    if [ -z "$DETECTED_IP" ]; then
        DETECTED_IP=$(hostname -i 2>/dev/null | awk '{print $1}' || echo "127.0.0.1")
    fi
    local san_items=()
    local candidate
    for candidate in "$DETECTED_IP" $(hostname -i 2>/dev/null || true) "127.0.0.1"; do
        if [[ "$candidate" =~ ^([0-9]{1,3}\.){3}[0-9]{1,3}$ ]]; then
            local seen=0 item
            for item in "${san_items[@]}"; do
                if [ "$item" = "IP:${candidate}" ]; then
                    seen=1
                    break
                fi
            done
            if [ "$seen" = "0" ]; then
                san_items+=("IP:${candidate}")
            fi
        fi
    done
    if [ ${#san_items[@]} -eq 0 ]; then
        san_items=("IP:127.0.0.1")
    fi
    local san_line
    san_line=$(IFS=','; echo "${san_items[*]}")
    local ext_cfg
    ext_cfg=$(mktemp /tmp/hr-docker-ssl.XXXXXXXX)
    cat << EOF > "$ext_cfg"
[req]
distinguished_name = dn
x509_extensions = v3_ca
prompt = no

[dn]
CN = HyperRelay Master (${DETECTED_IP})
O = HyperRelay Self-Signed CA

[v3_ca]
basicConstraints = critical, CA:TRUE, pathlen:0
keyUsage = critical, digitalSignature, keyEncipherment, keyCertSign
extendedKeyUsage = serverAuth
subjectKeyIdentifier = hash
authorityKeyIdentifier = keyid:always,issuer
subjectAltName = ${san_line}
EOF
    echo "[HyperRelay] Generating 10-year self-signed HTTPS certificate (SAN: ${san_line})..."
    openssl req -x509 -newkey rsa:2048 -sha256 -nodes \
        -days 3650 \
        -keyout "${TLS_KEY}.new" \
        -out "${TLS_CERT}.new" \
        -config "$ext_cfg" >/dev/null 2>&1
    rm -f "$ext_cfg"
    chmod 0600 "${TLS_KEY}.new"
    chmod 0644 "${TLS_CERT}.new"
    mv -f "${TLS_KEY}.new" "$TLS_KEY"
    mv -f "${TLS_CERT}.new" "$TLS_CERT"
}

# Create default config.yml if absent (never overwrite existing user config on upgrade)
CFG_TLS_CERT=""
CFG_TLS_KEY=""
if [ ! -f "$CONFIG_FILE" ]; then
    if [ "$TLS_MODE" != "http" ] && [ "$TLS_MODE" != "HTTP" ]; then
        if [ ! -f "$TLS_CERT" ] || [ ! -f "$TLS_KEY" ]; then
            generate_docker_self_signed_tls
        fi
        CFG_TLS_CERT="$TLS_CERT"
        CFG_TLS_KEY="$TLS_KEY"
    fi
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
tls-cert: "${CFG_TLS_CERT}"
tls-key: "${CFG_TLS_KEY}"
EOF
    chmod 0600 "$CONFIG_FILE"
fi

# Publish master-ca.crt whenever active config uses the persisted self-signed TLS cert
ACTIVE_TLS_CERT=$(awk -F'"' '/^tls-cert:/ {print $2; exit}' "$CONFIG_FILE" 2>/dev/null || true)
if [ -n "$ACTIVE_TLS_CERT" ] && [ "$ACTIVE_TLS_CERT" = "$TLS_CERT" ]; then
    if [ ! -f "$TLS_CERT" ] || [ ! -f "$TLS_KEY" ]; then
        generate_docker_self_signed_tls
    elif [ -n "${HYPERRELAY_PUBLIC_IP:-}" ] && ! openssl x509 -in "$TLS_CERT" -noout -ext subjectAltName 2>/dev/null | grep -Fq "IP Address:${HYPERRELAY_PUBLIC_IP}"; then
        echo "[HyperRelay] HYPERRELAY_PUBLIC_IP (${HYPERRELAY_PUBLIC_IP}) not in existing SAN; regenerating self-signed certificate..."
        generate_docker_self_signed_tls
    fi
    cp -f "$TLS_CERT" /etc/hyperrelay/master-ca.crt
    cp -f "$TLS_CERT" "${DOWNLOAD_DIR}/master-ca.crt"
    chmod 0644 /etc/hyperrelay/master-ca.crt "${DOWNLOAD_DIR}/master-ca.crt"
else
    rm -f "${DOWNLOAD_DIR}/master-ca.crt"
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
    SHOW_PROTO="http"
    SHOW_HOST="${DETECTED_IP:-<your-host>}"
    if [ -n "$ACTIVE_TLS_CERT" ]; then
        SHOW_PROTO="https"
    fi
    echo "============================================================"
    echo "  HyperRelay Master Initialized (Docker)"
    echo "  Console URL : ${SHOW_PROTO}://${SHOW_HOST}:18888/console/"
    echo "  Admin User  : ${INIT_ADMIN}"
    if [ "$GENERATED" = "1" ]; then
        echo "  Admin Pass  : ${INIT_PASS}  (auto-generated, please save!)"
    else
        echo "  Admin Pass  : <from ADMIN_PASS env>"
    fi
    if [ -n "$ACTIVE_TLS_CERT" ]; then
        echo "  HTTPS Mode  : self-signed (open panel & copy 1-click node command; CA pin auto-embedded)"
    else
        echo "  HTTPS Mode  : http (put HTTPS reverse proxy in front for public nodes)"
    fi
    echo "  Signing Pub : ${PUB_FILE}"
    echo "============================================================"
fi

exec /app/master -config "$CONFIG_FILE" "$@"
