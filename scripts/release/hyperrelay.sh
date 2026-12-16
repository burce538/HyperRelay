#!/bin/bash
set -euo pipefail

APP_DIR="/opt/hyperrelay"
SERVICE_NAME="hyperrelay-master"
CONFIG_FILE="${APP_DIR}/config.yml"
DB_FILE="${APP_DIR}/data/data.db"
LOG_FILE="${APP_DIR}/master.log"
PUB_KEY="/etc/hyperrelay/release-signing.pub"
BACKUP_DIR="/root/hyperrelay-backups"
REPO="burce538/HyperRelay"
INSTALL_URL="https://raw.githubusercontent.com/${REPO}/main/install.sh"

RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
CYAN='\033[0;36m'
NC='\033[0m'

require_root() {
    if [ "$(id -u)" != "0" ]; then
        echo -e "${RED}错误: 请使用 root 权限运行 hyperrelay 命令（例如 sudo hyperrelay）。${NC}" >&2
        exit 1
    fi
}

get_version() {
    if [ -f "${APP_DIR}/VERSION" ]; then
        tr -d ' \r\n' < "${APP_DIR}/VERSION"
    else
        echo "unknown"
    fi
}

get_listen_addr() {
    if [ -f "$CONFIG_FILE" ]; then
        awk -F'"' '/^listen:/ {print $2; exit}' "$CONFIG_FILE"
    fi
}

cmd_status() {
    local ver listen master_state node_state caddy_state
    ver=$(get_version)
    listen=$(get_listen_addr)
    master_state=$(systemctl is-active "$SERVICE_NAME" 2>/dev/null || echo "inactive")
    echo -e "${CYAN}=== HyperRelay 运行状态 ===${NC}"
    echo -e "  版本       : ${GREEN}${ver}${NC}"
    echo -e "  主控服务   : ${master_state}"
    echo -e "  监听地址   : ${listen:-unknown}"
    if systemctl list-unit-files 2>/dev/null | grep -q '^hyperrelay-node\.service'; then
        node_state=$(systemctl is-active hyperrelay-node 2>/dev/null || echo "inactive")
        echo -e "  本机节点   : ${node_state}"
    fi
    if systemctl list-unit-files 2>/dev/null | grep -q '^caddy\.service'; then
        caddy_state=$(systemctl is-active caddy 2>/dev/null || echo "inactive")
        echo -e "  Caddy 反代 : ${caddy_state}"
    fi
    if [ -n "$listen" ]; then
        local port="${listen##*:}"
        local proto="http"
        if grep -Eq '^tls-cert:[[:space:]]*"[^"]+' "$CONFIG_FILE" 2>/dev/null; then
            proto="https"
        fi
        if curl -kfsS --max-time 3 "${proto}://127.0.0.1:${port}/api/v1/system/info" >/dev/null 2>&1; then
            echo -e "  API 健康   : ${GREEN}OK (${proto}://127.0.0.1:${port})${NC}"
        else
            echo -e "  API 健康   : ${YELLOW}本地 ${proto}://127.0.0.1:${port} 未响应${NC}"
        fi
    fi
}

cmd_backup() {
    require_root
    if [ ! -f "$DB_FILE" ]; then
        echo -e "${YELLOW}未找到数据库文件: ${DB_FILE}${NC}"
        return 1
    fi
    install -d -m 0700 "$BACKUP_DIR"
    local ts out
    ts=$(date +%Y%m%d-%H%M%S)
    out="${BACKUP_DIR}/data.db.${ts}"
    if command -v python3 >/dev/null 2>&1; then
        python3 - "$DB_FILE" "$out" <<'PY'
import sqlite3, sys
src = sqlite3.connect(sys.argv[1])
dst = sqlite3.connect(sys.argv[2])
src.backup(dst)
dst.close()
src.close()
PY
    elif command -v sqlite3 >/dev/null 2>&1; then
        sqlite3 "$DB_FILE" ".backup '${out}'"
    else
        cp -a "$DB_FILE" "$out"
    fi
    chmod 0600 "$out"
    echo -e "${GREEN}数据库已安全备份至: ${out}${NC}"
    local keep="${HYPERRELAY_BACKUP_KEEP:-}"
    if [[ "$keep" =~ ^[0-9]+$ ]] && [ "$keep" -ge 1 ]; then
        ls -1t "${BACKUP_DIR}"/data.db.* 2>/dev/null | tail -n +"$((keep + 1))" | xargs -r rm -f --
    fi
}

cmd_backup_cron() {
    require_root
    local sub="${1:-status}"
    local cron_file="/etc/cron.d/hyperrelay-backup"
    case "$sub" in
        enable)
            local hour="${2:-3}"
            local keep="${3:-7}"
            if ! [[ "$hour" =~ ^[0-9]+$ ]] || [ "$hour" -lt 0 ] || [ "$hour" -gt 23 ]; then
                echo -e "${RED}错误: 小时参数必须为 0-23${NC}" >&2; exit 1
            fi
            if ! [[ "$keep" =~ ^[0-9]+$ ]] || [ "$keep" -lt 1 ] || [ "$keep" -gt 365 ]; then
                echo -e "${RED}错误: 保留份数必须为 1-365${NC}" >&2; exit 1
            fi
            cat > "$cron_file" <<EOF
SHELL=/bin/bash
PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
0 ${hour} * * * root HYPERRELAY_BACKUP_KEEP=${keep} /usr/local/bin/hyperrelay backup >/dev/null 2>&1
EOF
            chmod 0644 "$cron_file"
            echo -e "${GREEN}已开启每日 ${hour}:00 自动备份，保留最近 ${keep} 份 (${cron_file})${NC}"
            ;;
        disable)
            rm -f "$cron_file"
            echo -e "${GREEN}已关闭系统定时备份任务。${NC}"
            ;;
        status|*)
            if [ -f "$cron_file" ]; then
                echo -e "${CYAN}=== 定时备份任务已启用 (${cron_file}) ===${NC}"
                cat "$cron_file"
            else
                echo -e "${YELLOW}定时备份任务未启用。启用示例: hyperrelay backup-cron enable 3 7${NC}"
            fi
            ;;
    esac
}

cmd_reset_pass() {
    require_root
    local new_pass="${1:-}"
    if [ -z "$new_pass" ]; then
        if [ -t 0 ]; then
            read -r -p "请输入新的管理员密码（直接回车则自动生成 18 位随机强密码）: " new_pass || true
        fi
    fi
    if [ -z "$new_pass" ]; then
        new_pass=$(openssl rand -base64 24 | tr -dc 'A-Za-z0-9' | head -c 18)
    fi
    MIGRATE=1 "${APP_DIR}/master" -config "$CONFIG_FILE" -admin-pass "$new_pass"
    systemctl restart "$SERVICE_NAME"
    echo -e "${GREEN}管理员密码已重置并重启生效！新密码: ${new_pass}${NC}"
}

cmd_update() {
    require_root
    local ver="${1:-}"
    local proxy="${GH_PROXY:-}"
    local url="${INSTALL_URL}"
    if [ -n "$proxy" ]; then
        url="${proxy%/}/${url}"
    fi
    local args=("--yes")
    if [ -n "$ver" ]; then
        args+=("--version" "$ver")
    fi
    echo -e "${CYAN}正在拉取最新安装脚本执行原地升级...${NC}"
    bash <(curl -fsSL "$url") "${args[@]}"
}

cmd_pubkey() {
    if [ ! -f "$PUB_KEY" ]; then
        echo -e "${RED}未找到节点签名公钥: ${PUB_KEY}${NC}" >&2
        exit 1
    fi
    echo -e "${CYAN}=== 节点签名公钥 (${PUB_KEY}) ===${NC}"
    cat "$PUB_KEY"
    echo -e "${CYAN}---------------------------------${NC}"
    echo "在需要接入的节点服务器上将该公钥保存至 /etc/hyperrelay/release-signing.pub 即可。"
}

cmd_log() {
    local lines="${1:-80}"
    if [ -f "$LOG_FILE" ]; then
        tail -n "$lines" -f "$LOG_FILE"
    else
        journalctl -u "$SERVICE_NAME" -n "$lines" -f --no-pager
    fi
}

cmd_uninstall() {
    require_root
    local force="${1:-}"
    if [ "$force" != "--yes" ] && [ "$force" != "-y" ]; then
        echo -e "${RED}警告: 即将卸载 HyperRelay 主控服务与 /opt/hyperrelay 目录！${NC}"
        read -r -p "是否先备份数据库并确认卸载？输入 yes 继续: " confirm || true
        if [ "$confirm" != "yes" ]; then
            echo "已取消卸载。"
            return 0
        fi
    fi
    if [ -f "$DB_FILE" ]; then
        cmd_backup || true
    fi
    systemctl stop "$SERVICE_NAME" 2>/dev/null || true
    systemctl disable "$SERVICE_NAME" 2>/dev/null || true
    rm -f "/etc/systemd/system/${SERVICE_NAME}.service"
    systemctl daemon-reload
    rm -rf "$APP_DIR"
    rm -f /usr/local/bin/hyperrelay
    echo -e "${GREEN}HyperRelay 主控已卸载完成。${NC}"
    echo -e "${YELLOW}注: 备份与签名密钥已保留在 ${BACKUP_DIR} 和 /root/hyperrelay-secrets（如需彻底清理请手动删除）。${NC}"
}

show_menu() {
    clear 2>/dev/null || true
    echo -e "${CYAN}================================================${NC}"
    echo -e "${CYAN}        HyperRelay 主控管理菜单 ($(get_version))${NC}"
    echo -e "${CYAN}================================================${NC}"
    echo -e "  ${GREEN}1.${NC} 查看运行状态 (status)"
    echo -e "  ${GREEN}2.${NC} 启动主控服务 (start)"
    echo -e "  ${GREEN}3.${NC} 停止主控服务 (stop)"
    echo -e "  ${GREEN}4.${NC} 重启主控服务 (restart)"
    echo -e "  ${GREEN}5.${NC} 查看实时日志 (log)"
    echo -e "  ${GREEN}6.${NC} 一键在线升级 (update)"
    echo -e "  ${GREEN}7.${NC} 重置管理员密码 (reset-pass)"
    echo -e "  ${GREEN}8.${NC} 备份 SQLite 数据库 (backup)"
    echo -e "  ${GREEN}9.${NC} 查看节点签名公钥 (pubkey)"
    echo -e "  ${GREEN}10.${NC} HTTPS 证书管理 (cert: 域名/公网IP/自签/续签)"
    echo -e "  ${RED}11.${NC} 卸载 HyperRelay 主控 (uninstall)"
    echo -e "  ${YELLOW}0.${NC} 退出菜单"
    echo -e "${CYAN}================================================${NC}"
    read -r -p "请输入选项 [0-11]: " choice || exit 0
    case "$choice" in
        1) cmd_status ;;
        2) require_root; systemctl start "$SERVICE_NAME"; cmd_status ;;
        3) require_root; systemctl stop "$SERVICE_NAME"; cmd_status ;;
        4) require_root; systemctl restart "$SERVICE_NAME"; cmd_status ;;
        5) cmd_log 80 ;;
        6) cmd_update ;;
        7) cmd_reset_pass ;;
        8) cmd_backup ;;
        9) cmd_pubkey ;;
        10) "${APP_DIR}/cert.sh" menu ;;
        11) cmd_uninstall ;;
        0) exit 0 ;;
        *) echo -e "${RED}无效选项: ${choice}${NC}"; exit 1 ;;
    esac
}

case "${1:-menu}" in
    menu|"") show_menu ;;
    status) cmd_status ;;
    start) require_root; systemctl start "$SERVICE_NAME"; cmd_status ;;
    stop) require_root; systemctl stop "$SERVICE_NAME"; cmd_status ;;
    restart) require_root; systemctl restart "$SERVICE_NAME"; cmd_status ;;
    log|logs) cmd_log "${2:-80}" ;;
    update|upgrade) cmd_update "${2:-}" ;;
    reset-pass|passwd) cmd_reset_pass "${2:-}" ;;
    backup) cmd_backup ;;
    backup-cron) shift; cmd_backup_cron "$@" ;;
    pubkey) cmd_pubkey ;;
    cert) shift; "${APP_DIR}/cert.sh" "$@" ;;
    uninstall) cmd_uninstall "${2:-}" ;;
    version|-v|--version) get_version ;;
    *)
        echo "用法: hyperrelay [status|start|stop|restart|log|update|reset-pass|backup|backup-cron|pubkey|cert|uninstall|version]"
        exit 1
        ;;
esac
