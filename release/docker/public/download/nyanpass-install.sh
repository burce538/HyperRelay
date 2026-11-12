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

for ((i=1; i<=$#; i++)); do
    arg="${!i}"
    next_index=$((i+1))
    next_val="${!next_index}"
    
    if [ "$arg" = "-o" ]; then
        IS_OUTBOUND="-o"
    elif [ "$arg" = "-t" ]; then
        TOKEN="$next_val"
    elif [ "$arg" = "-u" ]; then
        URL="$next_val"
    fi
done

if [ -z "$TOKEN" ] || [ -z "$URL" ]; then
    echo "用法: $0 rel_nodeclient [-o] -t <TOKEN> -u <MASTER_URL>"
    exit 1
fi

echo "[1/5] 正在检测系统架构..."
ARCH=$(uname -m)
if [ "$ARCH" = "x86_64" ]; then
    BIN_NAME="node_linux_amd64"
elif [ "$ARCH" = "aarch64" ] || [ "$ARCH" = "arm64" ]; then
    BIN_NAME="node_linux_arm64"
else
    echo "未识别的架构: $ARCH，默认使用 x86_64"
    BIN_NAME="node_linux_amd64"
fi

echo "[2/5] 正在从 $URL 下载专属节点程序 ($BIN_NAME)..."
mkdir -p /opt/hyperrelay
curl -fsSL "$URL/download/$BIN_NAME" -o /opt/hyperrelay/node
chmod +x /opt/hyperrelay/node

echo "[3/5] 正在优化系统内核网络栈与文件描述符上限..."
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

# 调大网络连接队列与本地端口范围 (即时生效 + 持久化写入 /etc/sysctl.d/99-hyperrelay.conf)
cat << 'EOF' > /etc/sysctl.d/99-hyperrelay.conf
fs.file-max = 2097152
net.core.somaxconn = 65535
net.ipv4.tcp_max_syn_backlog = 65535
net.ipv4.ip_local_port_range = 1024 65535
net.ipv4.tcp_tw_reuse = 1
net.core.rmem_max = 16777216
net.core.wmem_max = 16777216
net.ipv4.tcp_rmem = 4096 87380 16777216
net.ipv4.tcp_wmem = 4096 65536 16777216
EOF
sysctl -p /etc/sysctl.d/99-hyperrelay.conf >/dev/null 2>&1 || true

# 调大网络连接队列与本地端口范围 (直接调用 sysctl -w 保底)
sysctl -w net.core.somaxconn=65535 >/dev/null 2>&1 || true
sysctl -w net.ipv4.tcp_max_syn_backlog=65535 >/dev/null 2>&1 || true
sysctl -w net.ipv4.ip_local_port_range="1024 65535" >/dev/null 2>&1 || true
sysctl -w net.ipv4.tcp_tw_reuse=1 >/dev/null 2>&1 || true

echo "[4/5] 正在安装与配置 systemd 服务 (hyperrelay-node.service)..."
cat << EOF > /etc/systemd/system/hyperrelay-node.service
[Unit]
Description=HyperRelay Node Agent
After=network.target

[Service]
Type=simple
LimitNOFILE=1048576
LimitNPROC=512000
ExecStart=/opt/hyperrelay/node $IS_OUTBOUND -t $TOKEN -u $URL
Restart=always
RestartSec=5
StandardOutput=append:/opt/hyperrelay/node.log
StandardError=append:/opt/hyperrelay/node.log

[Install]
WantedBy=multi-user.target
EOF

systemctl daemon-reload
systemctl enable --now hyperrelay-node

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
