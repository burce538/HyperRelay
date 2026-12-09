#!/bin/bash
set -euo pipefail

DIR="$(cd "$(dirname "$0")" && pwd)"

IS_OUTBOUND=""
TOKEN=""
URL=""
TRUST_PRIVATE=""
ALLOW_TARGETS="${HYPERRELAY_ALLOW_TARGETS:-}"
PUBLIC_KEY="${HYPERRELAY_RELEASE_PUBLIC_KEY:-/etc/hyperrelay/release-signing.pub}"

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

if [[ ! "$TOKEN" =~ ^[a-zA-Z0-9_-]+$ || ! "$URL" =~ ^https?://[][a-zA-Z0-9._:/-]+$ ]]; then
    echo "用法: bash offline.sh [-o] -t TOKEN -u MASTER_URL [--trust-private-network] [--allow-targets CIDRS]" >&2
    exit 1
fi

if [[ "$URL" != https://* && -z "$TRUST_PRIVATE" ]]; then
    echo "HTTP 仅允许显式授权的私网环境，请使用 HTTPS 或添加 --trust-private-network。" >&2
    exit 1
fi

if [ ! -r "$PUBLIC_KEY" ]; then
    echo "错误: 找不到签名公钥 $PUBLIC_KEY，请先从主控获取并放到该路径。" >&2
    exit 1
fi

openssl dgst -sha256 -verify "$PUBLIC_KEY" -signature "$DIR/rel_nodeclient.sig" "$DIR/rel_nodeclient"

install -d -m 0755 /opt/hyperrelay
stage=$(mktemp /opt/hyperrelay/.node.XXXXXXXX)
trap 'rm -f "$stage"' EXIT
install -m 0755 "$DIR/rel_nodeclient" "$stage"
mv -f "$stage" /opt/hyperrelay/node

cat << EOF > /etc/systemd/system/hyperrelay-node.service
[Unit]
Description=HyperRelay Node Agent
After=network.target

[Service]
Type=simple
LimitNOFILE=1048576
LimitNPROC=512000
ExecStart=/opt/hyperrelay/node $IS_OUTBOUND -t $TOKEN -u $URL $TRUST_PRIVATE $ALLOW_TARGETS_FLAG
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
