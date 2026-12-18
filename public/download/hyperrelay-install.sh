#!/bin/bash
set -e

echo "==============================================="
echo "   HyperRelay Node Agent 官方/自主一键部署脚本   "
echo "==============================================="

if [ "$(id -u)" != "0" ]; then
    echo "错误: 本脚本需要 root 权限执行，请使用 sudo 或切换到 root 账户。"
    exit 1
fi

IS_OUTBOUND=""
TOKEN=""
URL=""
TRUST_PRIVATE=""
ALLOW_TARGETS="${HYPERRELAY_ALLOW_TARGETS:-}"
PUBLIC_KEY="${HYPERRELAY_RELEASE_PUBLIC_KEY:-/etc/hyperrelay/release-signing.pub}"
CA_CERT="${HYPERRELAY_CA_CERT:-}"
NET_MODE="${NET_MODE:-}"

for ((i=1; i<=$#; i++)); do
    arg="${!i}"
    next_index=$((i+1))
    next_val="${!next_index:-}"
    
    if [ "$arg" = "--trust-private-network" ]; then
        TRUST_PRIVATE="-trust-private-network"
    elif [ "$arg" = "--allow-targets" ] || [ "$arg" = "-allow-targets" ]; then
        ALLOW_TARGETS="$next_val"
    elif [ "$arg" = "--ca-cert" ] || [ "$arg" = "-ca-cert" ] || [ "$arg" = "--cacert" ]; then
        CA_CERT="$next_val"
    elif [ "$arg" = "-o" ]; then
        IS_OUTBOUND="-o"
    elif [ "$arg" = "-t" ]; then
        TOKEN="$next_val"
    elif [ "$arg" = "-u" ]; then
        URL="$next_val"
    elif [ "$arg" = "-m" ] || [ "$arg" = "--mode" ]; then
        NET_MODE="$next_val"
    fi
done

if [ -z "$CA_CERT" ] && [ -r /etc/hyperrelay/master-ca.crt ]; then
    CA_CERT="/etc/hyperrelay/master-ca.crt"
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
    echo "用法: $0 [-o] -t TOKEN -u MASTER_URL [--trust-private-network]" >&2
    exit 1
fi

if [[ "$URL" != https://* && -z "$TRUST_PRIVATE" ]]; then
    echo "HTTP 仅允许显式授权的私网测试，请使用 HTTPS 或添加 --trust-private-network。" >&2
    exit 1
fi
if [ ! -r "$PUBLIC_KEY" ]; then
    echo "请先从可信发布渠道安装独立取得的节点签名公钥。" >&2
    exit 1
fi
URL="${URL%/}"

CURL_CA_ARGS=()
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
    CURL_CA_ARGS=(--cacert "$CA_CERT")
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
    echo ">> 已导入主控自签 CA 根证书并启用严格 TLS 校验 (${CA_CERT})"
fi

echo "[1/5] 正在检测系统架构..."
ARCH=$(uname -m)
if [ "$ARCH" = "x86_64" ]; then
    BIN_NAME="node_linux_amd64"
elif [ "$ARCH" = "aarch64" ] || [ "$ARCH" = "arm64" ]; then
    BIN_NAME="node_linux_arm64"
else
    echo "不支持的架构: $ARCH" >&2
    exit 1
fi

echo "[2/5] 正在从 $URL 下载专属节点程序 ($BIN_NAME)..."
mkdir -p /opt/hyperrelay
stage=$(mktemp -d /opt/hyperrelay/.install.XXXXXXXX)
trap 'rm -f "$stage/node" "$stage/node.sig"; rmdir "$stage"' EXIT
download_protocol="=https"
if [[ "$URL" == http://* ]]; then
    download_protocol="=http"
fi
curl "${CURL_CA_ARGS[@]}" --proto "$download_protocol" --fail --silent --show-error "$URL/download/$BIN_NAME" -o "$stage/node"
curl "${CURL_CA_ARGS[@]}" --proto "$download_protocol" --fail --silent --show-error "$URL/download/$BIN_NAME.sig" -o "$stage/node.sig"
openssl dgst -sha256 -verify "$PUBLIC_KEY" -signature "$stage/node.sig" "$stage/node"
chmod 0755 "$stage/node"
mv -f "$stage/node" /opt/hyperrelay/node

echo "[3/5] 正在配置系统内核网络栈与拥塞控制算法..."

# 检查是否已指定模式，未指定且在交互终端中则提示用户选择
if [ -z "$NET_MODE" ]; then
    if [ -c /dev/tty ] && [ -t 1 ]; then
        echo "---------------------------------------------------------"
        echo "请选择网络拥塞控制调优模式:"
        echo "  1. 局域网/同机房高速模式 [Cubic + fq_codel] (默认推荐，适合超低延迟极速压测)"
        echo "  2. 跨境/公网弱网模式 [BBR + fq] (适合高延迟、有弱丢包的长肥管道)"
        echo "---------------------------------------------------------"
        read -r -p "请输入选项 [1-2, 默认 1]: " USER_CHOICE < /dev/tty || true
        if [ "$USER_CHOICE" = "2" ]; then
            NET_MODE="2"
        else
            NET_MODE="1"
        fi
    else
        NET_MODE="1"
    fi
fi

if [ "$NET_MODE" = "2" ]; then
    echo ">> 已选择: [2] 跨境/公网弱网模式 (启用 Google BBR + fq 队列调度)..."
    modprobe tcp_bbr 2>/dev/null || true
    TCP_CC="bbr"
    QDISC="fq"
else
    echo ">> 已选择: [1] 局域网/同机房高速模式 (启用 Cubic + fq_codel 极速调度)..."
    TCP_CC="cubic"
    QDISC="fq_codel"
fi

# 调大系统文件句柄
ulimit -n 1048576 2>/dev/null || true
if ! grep -q "1048576" /etc/security/limits.conf 2>/dev/null; then
cat << 'EOF' >> /etc/security/limits.conf
* soft nofile 1048576
* hard nofile 1048576
root soft nofile 1048576
root hard nofile 1048576
EOF
fi

# 写入高性能网络栈参数 (即时生效 + 持久化写入 /etc/sysctl.d/99-hyperrelay.conf)
cat << EOF > /etc/sysctl.d/99-hyperrelay.conf
fs.file-max = 2097152
net.core.default_qdisc = $QDISC
net.ipv4.tcp_congestion_control = $TCP_CC
net.core.somaxconn = 65535
net.ipv4.tcp_max_syn_backlog = 65535
net.ipv4.ip_local_port_range = 1024 65535
net.ipv4.tcp_tw_reuse = 1
net.core.netdev_max_backlog = 250000
net.core.rmem_max = 67108864
net.core.wmem_max = 67108864
net.ipv4.tcp_rmem = 4096 87380 67108864
net.ipv4.tcp_wmem = 4096 65536 67108864
EOF
sysctl -p /etc/sysctl.d/99-hyperrelay.conf >/dev/null 2>&1 || true

# 直接调用 sysctl -w 保底即时生效
sysctl -w net.core.default_qdisc=$QDISC >/dev/null 2>&1 || true
sysctl -w net.ipv4.tcp_congestion_control=$TCP_CC >/dev/null 2>&1 || true
sysctl -w net.core.somaxconn=65535 >/dev/null 2>&1 || true
sysctl -w net.ipv4.tcp_max_syn_backlog=65535 >/dev/null 2>&1 || true
sysctl -w net.ipv4.ip_local_port_range="1024 65535" >/dev/null 2>&1 || true
sysctl -w net.ipv4.tcp_tw_reuse=1 >/dev/null 2>&1 || true

echo "[4/5] 正在安装与配置 systemd 服务 (hyperrelay-node.service)..."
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

echo "[5/5] 正在验证节点启动状态与系统参数..."
sleep 2
if systemctl is-active --quiet hyperrelay-node; then
    echo "==============================================="
    echo "  恭喜！HyperRelay 节点客户端已成功安装并运行！ "
    echo "  主控地址: $URL"
    echo "  节点模式: $([ -n "$IS_OUTBOUND" ] && echo "出口/单端落地端 (-o)" || echo "入口/中转端")"
    echo "  文件句柄上限 (nofile): $(ulimit -n)"
    echo "  连接队列 (somaxconn): $(sysctl -n net.core.somaxconn)"
    echo "  本地端口范围: $(sysctl -n net.ipv4.ip_local_port_range)"
    echo "==============================================="
else
    echo "警告: 服务启动异常，请查看日志: /opt/hyperrelay/node.log"
    systemctl status hyperrelay-node --no-pager
    exit 1
fi
