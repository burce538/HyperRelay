#!/bin/bash
set -euo pipefail

DIR="$(cd "$(dirname "$0")" && pwd)"

IS_OUTBOUND=""
TOKEN=""
URL=""
TRUST_PRIVATE=""
ALLOW_TARGETS="${HYPERRELAY_ALLOW_TARGETS:-}"
WS_PORT="${HYPERRELAY_WS_PORT:-}"
PUBLIC_ADDR="${HYPERRELAY_PUBLIC_ADDR:-}"
PUBLIC_KEY="${HYPERRELAY_RELEASE_PUBLIC_KEY:-/etc/hyperrelay/release-signing.pub}"
PUB_SHA256="${HYPERRELAY_RELEASE_PUB_SHA256:-}"
CA_CERT="${HYPERRELAY_CA_CERT:-}"

extract_url_host() {
    local rest="${1#*://}"
    rest="${rest%%/*}"
    if [[ "$rest" == \[*\]* ]]; then
        rest="${rest#\[}"
        echo "${rest%%\]*}"
    else
        echo "${rest%%:*}"
    fi
}

is_private_or_loopback_ip() {
    local h
    h=$(printf '%s' "$1" | tr '[:upper:]' '[:lower:]')
    if [[ "$h" =~ ^([0-9]{1,3})\.([0-9]{1,3})\.([0-9]{1,3})\.([0-9]{1,3})$ ]]; then
        local a=$((10#${BASH_REMATCH[1]})) b=$((10#${BASH_REMATCH[2]})) c=$((10#${BASH_REMATCH[3]})) d=$((10#${BASH_REMATCH[4]}))
        if [ "$a" -gt 255 ] || [ "$b" -gt 255 ] || [ "$c" -gt 255 ] || [ "$d" -gt 255 ]; then
            return 1
        fi
        if [ "$a" -eq 10 ] || [ "$a" -eq 127 ] || { [ "$a" -eq 192 ] && [ "$b" -eq 168 ]; } || { [ "$a" -eq 172 ] && [ "$b" -ge 16 ] && [ "$b" -le 31 ]; }; then
            return 0
        fi
        return 1
    fi
    if [ "$h" = "::1" ] || [[ "$h" =~ ^f[cd][0-9a-f]{0,2}: ]]; then
        return 0
    fi
    return 1
}

for ((i=1; i<=$#; i++)); do
    arg="${!i}"
    next_index=$((i+1))
    next_val="${!next_index:-}"
    if [ "$arg" = "-o" ]; then
        IS_OUTBOUND="-o"
    elif [ "$arg" = "-t" ]; then
        TOKEN="$next_val"
    elif [ "$arg" = "-u" ]; then
        URL="$next_val"
    elif [ "$arg" = "--trust-private-network" ]; then
        TRUST_PRIVATE="-trust-private-network"
    elif [ "$arg" = "--allow-targets" ] || [ "$arg" = "-allow-targets" ]; then
        ALLOW_TARGETS="$next_val"
    elif [ "$arg" = "--ws-port" ] || [ "$arg" = "-ws-port" ]; then
        WS_PORT="$next_val"
    elif [ "$arg" = "--public-addr" ] || [ "$arg" = "-public-addr" ]; then
        PUBLIC_ADDR="$next_val"
    elif [ "$arg" = "--ca-cert" ] || [ "$arg" = "-ca-cert" ] || [ "$arg" = "--cacert" ]; then
        CA_CERT="$next_val"
    elif [ "$arg" = "--pub-sha256" ] || [ "$arg" = "-pub-sha256" ] || [ "$arg" = "--pub-pin" ]; then
        PUB_SHA256="$next_val"
    fi
done

if [ "$(id -u)" != "0" ]; then
    echo "错误: 需要 root 权限执行，请使用 sudo 或切换 root。" >&2
    exit 1
fi

ALLOW_TARGETS_FLAG=""
if [ -n "$ALLOW_TARGETS" ]; then
    if [[ ! "$ALLOW_TARGETS" =~ ^[0-9a-fA-F.:/@,]+$ ]]; then
        echo "错误: --allow-targets 格式无效: $ALLOW_TARGETS" >&2
        exit 1
    fi
    ALLOW_TARGETS_FLAG="-allow-targets $ALLOW_TARGETS"
fi

WS_PORT_FLAG=""
if [ -n "$WS_PORT" ]; then
    if [[ ! "$WS_PORT" =~ ^[0-9]+$ ]] || [ "$WS_PORT" -lt 1 ] || [ "$WS_PORT" -gt 65535 ]; then
        echo "错误: --ws-port 端口号无效: $WS_PORT" >&2
        exit 1
    fi
    WS_PORT_FLAG="-ws-port $WS_PORT"
fi

PUBLIC_ADDR_FLAG=""
if [ -n "$PUBLIC_ADDR" ]; then
    if [[ ! "$PUBLIC_ADDR" =~ ^[][0-9a-zA-Z._:-]+:[0-9]{1,5}$ ]] && [[ ! "$PUBLIC_ADDR" =~ ^:[0-9]{1,5}$ ]]; then
        echo "错误: --public-addr 格式无效（应为 host:port 或 :port）: $PUBLIC_ADDR" >&2
        exit 1
    fi
    PUBLIC_ADDR_FLAG="-public-addr $PUBLIC_ADDR"
fi

if [[ ! "$TOKEN" =~ ^[a-zA-Z0-9_-]+$ || ! "$URL" =~ ^https?://[][a-zA-Z0-9._:/-]+$ ]]; then
    echo "用法: bash offline.sh [-o] -t TOKEN -u MASTER_URL [--ca-cert FILE] [--pub-sha256 SHA256] [--trust-private-network] [--allow-targets CIDRS]" >&2
    exit 1
fi

URL="${URL%/}"
if [[ "$URL" == http://* ]]; then
    URL_HOST=$(extract_url_host "$URL")
    if ! is_private_or_loopback_ip "$URL_HOST"; then
        echo "错误: 公网地址 ($URL) 禁止使用明文 HTTP 接入节点（--trust-private-network 仅限内网 IP）。请先在主控运行 hyperrelay cert 开启 HTTPS 或配置外置 HTTPS 反代。" >&2
        exit 1
    fi
    if [ -z "$TRUST_PRIVATE" ]; then
        echo "错误: 检测到内网 HTTP 地址 ($URL)，请改用 HTTPS 或显式添加 --trust-private-network。" >&2
        exit 1
    fi
fi

if [ -n "$PUB_SHA256" ]; then
    PUB_SHA256=$(printf '%s' "$PUB_SHA256" | tr '[:upper:]' '[:lower:]')
    if [[ ! "$PUB_SHA256" =~ ^[0-9a-f]{64}$ ]]; then
        echo "错误: --pub-sha256 格式无效: $PUB_SHA256" >&2
        exit 1
    fi
fi

if [ ! -r "$PUBLIC_KEY" ] && [ -r "$DIR/release-signing.pub" ] && [ -n "$PUB_SHA256" ]; then
    GOT_PUB_SHA=$(sha256sum "$DIR/release-signing.pub" | awk '{print tolower($1)}')
    if [ "$GOT_PUB_SHA" != "$PUB_SHA256" ]; then
        echo "安全错误: 离线包内的签名公钥 SHA-256 不匹配！期望=${PUB_SHA256} 实际=${GOT_PUB_SHA}" >&2
        exit 1
    fi
    install -d -m 0755 "$(dirname "$PUBLIC_KEY")"
    install -m 0644 "$DIR/release-signing.pub" "$PUBLIC_KEY"
fi

if [ ! -r "$PUBLIC_KEY" ]; then
    echo "错误: 找不到签名公钥 $PUBLIC_KEY，请先从主控获取并放到该路径。" >&2
    exit 1
fi

if [ -n "$PUB_SHA256" ]; then
    CUR_PUB_SHA=$(sha256sum "$PUBLIC_KEY" | awk '{print tolower($1)}')
    if [ "$CUR_PUB_SHA" != "$PUB_SHA256" ]; then
        echo "安全错误: 本地签名公钥 ($PUBLIC_KEY) 的 SHA-256 与指定指纹不匹配！期望=${PUB_SHA256} 实际=${CUR_PUB_SHA}" >&2
        exit 1
    fi
fi

openssl dgst -sha256 -verify "$PUBLIC_KEY" -signature "$DIR/rel_nodeclient.sig" "$DIR/rel_nodeclient"

SYSTEMD_TLS_ENV=""
if [ -n "$CA_CERT" ]; then
    if [ ! -r "$CA_CERT" ] || ! openssl x509 -in "$CA_CERT" -noout >/dev/null 2>&1; then
        echo "错误: --ca-cert 指定的文件不存在或不是有效 X.509 证书: $CA_CERT" >&2
        exit 1
    fi
    install -d -m 0755 /etc/hyperrelay
    if [ "$(readlink -f "$CA_CERT" 2>/dev/null || echo "$CA_CERT")" != "/etc/hyperrelay/master-ca.crt" ]; then
        install -m 0644 "$CA_CERT" /etc/hyperrelay/master-ca.crt
    fi
    CA_CERT="/etc/hyperrelay/master-ca.crt"
    if command -v update-ca-certificates >/dev/null 2>&1 && [ -d /usr/local/share/ca-certificates ]; then
        install -m 0644 "$CA_CERT" /usr/local/share/ca-certificates/hyperrelay-master.crt
        update-ca-certificates >/dev/null 2>&1 || true
    elif command -v update-ca-certificates >/dev/null 2>&1 && [ -d /etc/pki/trust/anchors ]; then
        install -m 0644 "$CA_CERT" /etc/pki/trust/anchors/hyperrelay-master.crt
        update-ca-certificates >/dev/null 2>&1 || true
    elif command -v update-ca-trust >/dev/null 2>&1 && [ -d /etc/pki/ca-trust/source/anchors ]; then
        install -m 0644 "$CA_CERT" /etc/pki/ca-trust/source/anchors/hyperrelay-master.crt
        update-ca-trust extract >/dev/null 2>&1 || true
    elif command -v trust >/dev/null 2>&1 && [ -d /etc/ca-certificates/trust-source/anchors ]; then
        install -m 0644 "$CA_CERT" /etc/ca-certificates/trust-source/anchors/hyperrelay-master.crt
        trust extract-compat >/dev/null 2>&1 || true
    else
        for sys_bundle in /etc/ssl/certs/ca-certificates.crt /etc/pki/tls/certs/ca-bundle.crt; do
            if [ -r "$sys_bundle" ]; then
                cat "$sys_bundle" "$CA_CERT" > /etc/hyperrelay/ca-bundle.crt
                chmod 0644 /etc/hyperrelay/ca-bundle.crt
                SYSTEMD_TLS_ENV="Environment=SSL_CERT_FILE=/etc/hyperrelay/ca-bundle.crt"
                break
            fi
        done
        if [ -z "$SYSTEMD_TLS_ENV" ]; then
            SYSTEMD_TLS_ENV="Environment=SSL_CERT_FILE=${CA_CERT}"
        fi
    fi
fi

install -d -m 0755 /opt/hyperrelay
stage=$(mktemp /opt/hyperrelay/.node.XXXXXXXX)
trap 'rm -f "$stage"' EXIT
install -m 0755 "$DIR/rel_nodeclient" "$stage"
mv -f "$stage" /opt/hyperrelay/node

REMOTE_UPDATE_ENV="Environment=HYPERRELAY_REMOTE_UPDATE=${HYPERRELAY_REMOTE_UPDATE:-1}"
REMOTE_TERMINAL_ENV=""
if [ "${HYPERRELAY_REMOTE_TERMINAL:-0}" = "1" ]; then
    REMOTE_TERMINAL_ENV="Environment=HYPERRELAY_REMOTE_TERMINAL=1"
fi
cat << EOF > /etc/systemd/system/hyperrelay-node.service
[Unit]
Description=HyperRelay Node Agent
After=network.target

[Service]
Type=simple
LimitNOFILE=1048576
LimitNPROC=512000
${REMOTE_UPDATE_ENV}
${REMOTE_TERMINAL_ENV}
${SYSTEMD_TLS_ENV}
ExecStart=/opt/hyperrelay/node $IS_OUTBOUND -t $TOKEN -u $URL $WS_PORT_FLAG $PUBLIC_ADDR_FLAG $TRUST_PRIVATE $ALLOW_TARGETS_FLAG
Restart=always
RestartSec=5
StandardOutput=append:/opt/hyperrelay/node.log
StandardError=append:/opt/hyperrelay/node.log

[Install]
WantedBy=multi-user.target
EOF

systemctl daemon-reload
systemctl enable hyperrelay-node
systemctl restart hyperrelay-node
sleep 2
systemctl status hyperrelay-node --no-pager
