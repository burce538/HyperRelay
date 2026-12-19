#!/bin/bash
set -euo pipefail

APP_DIR="/opt/hyperrelay"
CONFIG_FILE="${APP_DIR}/config.yml"
SERVICE_NAME="hyperrelay-master"
TLS_DIR="/etc/hyperrelay"
TLS_CERT="${TLS_DIR}/tls.crt"
TLS_KEY="${TLS_DIR}/tls.key"
MASTER_CA="${TLS_DIR}/master-ca.crt"
META_FILE="${TLS_DIR}/cert-mode.env"
ACME_HOME="/root/.acme.sh"
ACME_BIN="${ACME_HOME}/acme.sh"
RENEW_TIMER="hyperrelay-cert-renew.timer"
RENEW_SERVICE="hyperrelay-cert-renew.service"

RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
CYAN='\033[0;36m'
NC='\033[0m'

log_info()  { echo -e "${CYAN}[HyperRelay Cert]${NC} $*"; }
log_ok()    { echo -e "${GREEN}[OK]${NC} $*"; }
log_warn()  { echo -e "${YELLOW}[WARN]${NC} $*"; }
log_error() { echo -e "${RED}[ERROR]${NC} $*" >&2; }

require_root() {
    if [ "$(id -u)" != "0" ]; then
        log_error "请使用 root 权限执行证书管理命令。"
        exit 1
    fi
}

get_current_port() {
    local listen=""
    if [ -f "$CONFIG_FILE" ]; then
        listen=$(awk -F'"' '/^listen:/ {print $2; exit}' "$CONFIG_FILE")
    fi
    if [ -n "$listen" ]; then
        echo "${listen##*:}"
    else
        echo "18888"
    fi
}

detect_public_ip() {
    local ip=""
    ip=$(curl -fsSL --max-time 4 https://api.ipify.org 2>/dev/null || curl -fsSL --max-time 4 https://ifconfig.me 2>/dev/null || true)
    if [ -z "$ip" ]; then
        ip=$(hostname -I 2>/dev/null | awk '{print $1}' || echo "127.0.0.1")
    fi
    echo "$ip"
}

is_valid_ip() {
    local ip="$1"
    if [[ "$ip" =~ ^([0-9]{1,3}\.){3}[0-9]{1,3}$ ]]; then
        return 0
    fi
    if [[ "$ip" == *:* && "$ip" =~ ^[0-9a-fA-F:]+$ ]]; then
        return 0
    fi
    return 1
}

is_private_ipv4() {
    local ip="$1"
    [[ "$ip" =~ ^(10\.|127\.|169\.254\.|192\.168\.|172\.(1[6-9]|2[0-9]|3[0-1])\.) ]]
}

update_config_tls() {
    local new_listen="$1"
    local new_cert="$2"
    local new_key="$3"
    if [ ! -f "$CONFIG_FILE" ]; then
        log_error "找不到主控配置文件: ${CONFIG_FILE}"
        exit 1
    fi
    local tmp
    tmp=$(mktemp "${APP_DIR}/.config.yml.XXXXXXXX")
    awk -v l="$new_listen" -v c="$new_cert" -v k="$new_key" '
        BEGIN { seen_l=0; seen_c=0; seen_k=0 }
        /^listen:/   { print "listen: \"" l "\""; seen_l=1; next }
        /^tls-cert:/ { print "tls-cert: \"" c "\""; seen_c=1; next }
        /^tls-key:/  { print "tls-key: \"" k "\""; seen_k=1; next }
        { print }
        END {
            if (!seen_l) print "listen: \"" l "\""
            if (!seen_c) print "tls-cert: \"" c "\""
            if (!seen_k) print "tls-key: \"" k "\""
        }
    ' "$CONFIG_FILE" > "$tmp"
    chmod 0600 "$tmp"
    mv -f "$tmp" "$CONFIG_FILE"
}

write_meta() {
    local mode="$1"
    local target="$2"
    install -d -m 0755 "$TLS_DIR"
    cat << EOF > "$META_FILE"
CERT_MODE="${mode}"
CERT_TARGET="${target}"
UPDATED_AT="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
EOF
    chmod 0644 "$META_FILE"
}

disable_acme_timer() {
    systemctl stop "$RENEW_TIMER" 2>/dev/null || true
    systemctl disable "$RENEW_TIMER" 2>/dev/null || true
}

install_acme_timer() {
    cat << EOF > "/etc/systemd/system/${RENEW_SERVICE}"
[Unit]
Description=HyperRelay ACME Certificate Renewal
After=network-online.target

[Service]
Type=oneshot
ExecStart=${ACME_BIN} --cron --home ${ACME_HOME}
EOF

    cat << EOF > "/etc/systemd/system/${RENEW_TIMER}"
[Unit]
Description=Run HyperRelay ACME Certificate Renewal every 12 hours

[Timer]
OnBootSec=10min
OnUnitActiveSec=12h
RandomizedDelaySec=30min
Persistent=true

[Install]
WantedBy=timers.target
EOF

    systemctl daemon-reload
    systemctl enable --now "$RENEW_TIMER" >/dev/null 2>&1
    log_ok "已启用自动续签定时器: ${RENEW_TIMER}（每 12 小时巡检续签）"
}

verify_master_health() {
    local port="$1"
    local proto="$2"
    local cacert="${3:-}"
    local curl_args=("-fsS" "--max-time" "2")
    if [ -n "$cacert" ]; then
        curl_args+=("--cacert" "$cacert")
    elif [ "$proto" = "https" ]; then
        curl_args+=("-k")
    fi
    for _ in $(seq 1 20); do
        if systemctl is-active --quiet "$SERVICE_NAME" && curl "${curl_args[@]}" "${proto}://127.0.0.1:${port}/api/v1/system/info" >/dev/null 2>&1; then
            return 0
        fi
        sleep 0.5
    done
    log_error "主控重启后健康探测失败，最近日志："
    tail -n 20 "${APP_DIR}/master.log" || true
    return 1
}

print_cert_info() {
    local cert_path="$1"
    if [ ! -f "$cert_path" ]; then
        echo -e "  证书文件   : ${YELLOW}不存在 (${cert_path})${NC}"
        return 0
    fi
    local subject issuer enddate sans end_epoch now_epoch days_left
    subject=$(openssl x509 -in "$cert_path" -noout -subject 2>/dev/null | sed 's/^subject=//')
    issuer=$(openssl x509 -in "$cert_path" -noout -issuer 2>/dev/null | sed 's/^issuer=//')
    enddate=$(openssl x509 -in "$cert_path" -noout -enddate 2>/dev/null | sed 's/^notAfter=//')
    sans=$(openssl x509 -in "$cert_path" -noout -ext subjectAltName 2>/dev/null | tail -n +2 | sed 's/^[[:space:]]*//' | paste -sd ', ' - || true)
    end_epoch=$(date -d "$enddate" +%s 2>/dev/null || echo 0)
    now_epoch=$(date +%s)
    days_left="?"
    if [ "$end_epoch" -gt 0 ]; then
        days_left=$(( (end_epoch - now_epoch) / 86400 ))
    fi
    echo -e "  证书路径   : ${cert_path}"
    echo -e "  主体 (CN)  : ${subject}"
    echo -e "  签发者     : ${issuer}"
    echo -e "  SAN 列表   : ${sans:-无}"
    echo -e "  到期时间   : ${enddate}（剩余约 ${GREEN}${days_left} 天${NC}）"
}

cmd_status() {
    local mode="http" target="" listen="" cfg_cert=""
    if [ -f "$META_FILE" ]; then
        # shellcheck disable=SC1090
        source "$META_FILE" || true
        mode="${CERT_MODE:-http}"
        target="${CERT_TARGET:-}"
    fi
    if [ -f "$CONFIG_FILE" ]; then
        listen=$(awk -F'"' '/^listen:/ {print $2; exit}' "$CONFIG_FILE")
        cfg_cert=$(awk -F'"' '/^tls-cert:/ {print $2; exit}' "$CONFIG_FILE")
    fi
    if [ -z "$cfg_cert" ] && [ "$mode" = "http" ] && systemctl is-active --quiet caddy 2>/dev/null && [ -f /etc/caddy/Caddyfile ]; then
        mode="domain"
        target=$(awk 'NF && $1 !~ /^#/ && $1 !~ /^\{/ {print $1; exit}' /etc/caddy/Caddyfile)
    elif [ -n "$cfg_cert" ] && [ "$mode" = "http" ]; then
        mode="direct-tls"
    fi

    echo -e "${CYAN}=== HyperRelay TLS / 证书状态 ===${NC}"
    echo -e "  当前模式   : ${GREEN}${mode}${NC}$([ -n "$target" ] && echo " (${target})")"
    echo -e "  主控监听   : ${listen:-unknown}"
    case "$mode" in
        domain)
            echo -e "  Caddy 状态 : $(systemctl is-active caddy 2>/dev/null || echo inactive)"
            echo -e "  自动续签   : Caddy 内置 ACME 自动申请与续签"
            if [ -n "$target" ]; then
                local caddy_cert
                caddy_cert=$(find /var/lib/caddy/.local/share/caddy/certificates -name "${target}.crt" 2>/dev/null | head -n 1 || true)
                if [ -n "$caddy_cert" ]; then
                    print_cert_info "$caddy_cert"
                else
                    echo -e "  证书状态   : ${YELLOW}Caddy 托管中（可通过 curl -vI https://${target} 查看实时证书）${NC}"
                fi
            fi
            ;;
        ip-acme|self-signed|direct-tls)
            print_cert_info "${cfg_cert:-$TLS_CERT}"
            if [ "$mode" = "ip-acme" ]; then
                echo -e "  自动续签   : $(systemctl is-active "$RENEW_TIMER" 2>/dev/null || echo inactive) (${RENEW_TIMER})"
            elif [ "$mode" = "self-signed" ]; then
                echo -e "  节点 CA 根 : ${MASTER_CA}（下载路径 /download/master-ca.crt）"
            fi
            ;;
        *)
            echo -e "  证书状态   : ${YELLOW}未启用 HTTPS（纯 HTTP 监听；公网节点必须通过前置 HTTPS 反代或执行 hyperrelay cert 启用 HTTPS，--trust-private-network 仅限内网 IP）${NC}"
            ;;
    esac
}

detect_arch() {
    case "$(uname -m)" in
        x86_64|amd64) echo "amd64" ;;
        aarch64|arm64) echo "arm64" ;;
        *) log_error "不支持的架构: $(uname -m)"; exit 1 ;;
    esac
}

install_caddy() {
    if command -v caddy >/dev/null 2>&1; then
        return 0
    fi
    log_info "正在安装 Caddy（用于自动申请与续签 Let's Encrypt / ZeroSSL 域名证书）..."
    if command -v apt-get >/dev/null 2>&1; then
        DEBIAN_FRONTEND=noninteractive apt-get update -qq || true
        if DEBIAN_FRONTEND=noninteractive apt-get install -y -qq caddy 2>/dev/null; then
            return 0
        fi
        # Fallback for Debian 10/11 & Ubuntu 20.04/22.04: add Caddy official Cloudsmith repo
        log_info "系统默认源未包含 caddy，正在添加 Caddy 官方软件源..."
        DEBIAN_FRONTEND=noninteractive apt-get install -y -qq debian-keyring debian-archive-keyring apt-transport-https curl gnupg 2>/dev/null || true
        if curl -fsSL 'https://dl.cloudsmith.io/public/caddy/stable/gpg.key' | gpg --dearmor -o /usr/share/keyrings/caddy-stable-archive-keyring.gpg 2>/dev/null \
            && curl -fsSL 'https://dl.cloudsmith.io/public/caddy/stable/debian.deb.txt' -o /etc/apt/sources.list.d/caddy-stable.list 2>/dev/null; then
            DEBIAN_FRONTEND=noninteractive apt-get update -qq || true
            if DEBIAN_FRONTEND=noninteractive apt-get install -y -qq caddy 2>/dev/null; then
                return 0
            fi
        fi
    elif command -v dnf >/dev/null 2>&1; then
        dnf install -y -q 'dnf-command(copr)' >/dev/null 2>&1 || true
        dnf copr enable -y @caddy/caddy >/dev/null 2>&1 || true
        if dnf install -y -q caddy >/dev/null 2>&1; then
            return 0
        fi
    elif command -v pacman >/dev/null 2>&1; then
        if pacman -Sy --noconfirm --needed caddy >/dev/null 2>&1; then
            return 0
        fi
    elif command -v zypper >/dev/null 2>&1; then
        if zypper --non-interactive install -y caddy >/dev/null 2>&1; then
            return 0
        fi
    fi

    # Universal static binary fallback (works on CentOS 7, minimal Debian/Ubuntu, Rocky/Alma, openSUSE, Arch)
    local carch
    carch=$(detect_arch)
    log_info "正在从官方渠道下载 Caddy 静态二进制 (linux/${carch})..."
    local ctmp
    ctmp=$(mktemp /tmp/caddy.bin.XXXXXXXX)
    if ! curl -fsSL --retry 3 "https://caddyserver.com/api/download?os=linux&arch=${carch}" -o "$ctmp"; then
        rm -f "$ctmp"
        log_error "Caddy 自动安装失败，请检查网络或手动配置 Nginx/Caddy 反代到 127.0.0.1。"
        exit 1
    fi
    install -m 0755 "$ctmp" /usr/local/bin/caddy
    rm -f "$ctmp"
    install -d -m 0755 /etc/caddy /var/lib/caddy
    if [ ! -f /etc/systemd/system/caddy.service ] && [ ! -f /lib/systemd/system/caddy.service ]; then
        cat << 'EOF' > /etc/systemd/system/caddy.service
[Unit]
Description=Caddy
After=network.target network-online.target
Requires=network-online.target

[Service]
Type=notify
ExecStart=/usr/local/bin/caddy run --environ --config /etc/caddy/Caddyfile
ExecReload=/usr/local/bin/caddy reload --config /etc/caddy/Caddyfile --force
TimeoutStopSec=5s
LimitNOFILE=1048576
AmbientCapabilities=CAP_NET_BIND_SERVICE
Environment=XDG_DATA_HOME=/var/lib/caddy/.local/share
Environment=XDG_CONFIG_HOME=/var/lib/caddy/.config
Restart=on-abnormal

[Install]
WantedBy=multi-user.target
EOF
        systemctl daemon-reload
    fi
    log_ok "已通过官方静态二进制安装 Caddy (/usr/local/bin/caddy)"
}

cmd_domain() {
    require_root
    local domain="${1:-}"
    local port="${2:-$(get_current_port)}"
    if [ -z "$domain" ]; then
        read -r -p "请输入已解析到本机的域名（如 panel.example.com）: " domain < /dev/tty || true
    fi
    if [ -z "$domain" ] || [[ ! "$domain" =~ ^[A-Za-z0-9.-]+$ ]] || [[ "$domain" != *.* ]]; then
        log_error "域名格式无效: ${domain}"
        exit 1
    fi

    install_caddy

    disable_acme_timer
    rm -f "$MASTER_CA" "${APP_DIR}/public/download/master-ca.crt"
    update_config_tls "127.0.0.1:${port}" "" ""
    write_meta "domain" "$domain"

    install -d -m 0755 /etc/caddy
    if [ -f /etc/caddy/Caddyfile ] && ! grep -q "reverse_proxy 127.0.0.1:" /etc/caddy/Caddyfile 2>/dev/null; then
        cp -a /etc/caddy/Caddyfile "/etc/caddy/Caddyfile.bak.$(date +%Y%m%d-%H%M%S)"
        log_warn "已备份原有 /etc/caddy/Caddyfile"
    fi
    cat << EOF > /etc/caddy/Caddyfile
${domain} {
    @root path /
    redir @root /console/ 302
    reverse_proxy 127.0.0.1:${port}
}
EOF

    systemctl reset-failed "$SERVICE_NAME" 2>/dev/null || true
    systemctl restart "$SERVICE_NAME"
    verify_master_health "$port" "http"
    systemctl enable caddy >/dev/null 2>&1 || true
    systemctl reload-or-restart caddy
    log_ok "已切换为域名自动 HTTPS: https://${domain}/console/（Caddy 自动申请并续签证书）"
}

ensure_acme_sh() {
    if ! command -v socat >/dev/null 2>&1; then
        log_info "正在安装 socat（ACME HTTP-01 独立验证所需）..."
        if command -v apt-get >/dev/null 2>&1; then
            DEBIAN_FRONTEND=noninteractive apt-get update -qq
            DEBIAN_FRONTEND=noninteractive apt-get install -y -qq socat
        elif command -v dnf >/dev/null 2>&1; then
            dnf install -y -q socat
        elif command -v yum >/dev/null 2>&1; then
            yum install -y -q socat
        elif command -v pacman >/dev/null 2>&1; then
            pacman -Sy --noconfirm --needed socat
        elif command -v zypper >/dev/null 2>&1; then
            zypper --non-interactive install -y socat
        fi
    fi
    if [ ! -x "$ACME_BIN" ]; then
        log_info "正在安装 acme.sh 客户端至 ${ACME_HOME}..."
        curl -fsSL https://get.acme.sh | sh -s nocron >/dev/null
    fi
}

cmd_ip_acme() {
    require_root
    local ip="${1:-}"
    local port="${2:-$(get_current_port)}"
    if [ -z "$ip" ]; then
        ip=$(detect_public_ip)
    fi
    if ! is_valid_ip "$ip"; then
        log_error "IP 地址格式无效: ${ip}"
        exit 1
    fi
    if is_private_ipv4 "$ip"; then
        log_error "检测到内网 IP (${ip})，Let's Encrypt 仅支持公网 IP 证书；内网环境请改用: hyperrelay cert self-signed ${ip}"
        exit 1
    fi

    log_info "准备为公网 IP [${ip}] 申请 Let's Encrypt 正式 IP 证书（shortlived profile，需公网 80 端口可达）..."
    ensure_acme_sh

    # Free port 80 if Caddy was previously active
    local caddy_was_active=0
    if systemctl is-active --quiet caddy 2>/dev/null; then
        caddy_was_active=1
        systemctl stop caddy || true
        systemctl disable caddy >/dev/null 2>&1 || true
    fi

    install -d -m 0755 "$TLS_DIR"
    if ! "$ACME_BIN" --issue \
        --server letsencrypt \
        --cert-profile shortlived \
        --days 3 \
        -d "$ip" \
        --standalone \
        --keylength ec-256 \
        --force; then
        if [ "$caddy_was_active" = "1" ]; then
            systemctl start caddy >/dev/null 2>&1 || true
        fi
        log_error "公网 IP 正式证书申请失败（常见原因：80 端口被防火墙拦截/占用，或当前 IP 非公网直达）。"
        log_warn "如 80 端口不可用，可改用带 IP SAN 自签证书: hyperrelay cert self-signed ${ip}"
        exit 1
    fi

    "$ACME_BIN" --install-cert -d "$ip" --ecc \
        --fullchain-file "$TLS_CERT" \
        --key-file "$TLS_KEY" \
        --reloadcmd "systemctl restart ${SERVICE_NAME}"
    chmod 0644 "$TLS_CERT"
    chmod 0600 "$TLS_KEY"

    rm -f "$MASTER_CA" "${APP_DIR}/public/download/master-ca.crt"
    update_config_tls "0.0.0.0:${port}" "$TLS_CERT" "$TLS_KEY"
    write_meta "ip-acme" "$ip"
    install_acme_timer

    systemctl reset-failed "$SERVICE_NAME" 2>/dev/null || true
    systemctl restart "$SERVICE_NAME"
    verify_master_health "$port" "https"
    log_ok "公网 IP 正式 HTTPS 证书已启用: https://${ip}:${port}/console/"
    print_cert_info "$TLS_CERT"
}

cmd_self_signed() {
    require_root
    local ip="${1:-}"
    local port="${2:-$(get_current_port)}"
    local days="${3:-3650}"
    if [ -z "$ip" ]; then
        ip=$(detect_public_ip)
    fi
    if ! is_valid_ip "$ip"; then
        log_error "IP 地址格式无效: ${ip}"
        exit 1
    fi

    local san_items=("IP:${ip}")
    local extra_ip
    for extra_ip in $(hostname -I 2>/dev/null || true) "127.0.0.1"; do
        if [[ "$extra_ip" =~ ^([0-9]{1,3}\.){3}[0-9]{1,3}$ ]]; then
            local already=0 item
            for item in "${san_items[@]}"; do
                if [ "$item" = "IP:${extra_ip}" ]; then
                    already=1
                    break
                fi
            done
            if [ "$already" = "0" ]; then
                san_items+=("IP:${extra_ip}")
            fi
        fi
    done
    local san_line
    san_line=$(IFS=','; echo "${san_items[*]}")
    log_info "正在生成带 IP SAN (${san_line}) 的自签 HTTPS 证书（有效期 ${days} 天）..."
    install -d -m 0755 "$TLS_DIR" "${APP_DIR}/public/download"

    local ext_cfg
    ext_cfg=$(mktemp /tmp/hr-ssl-ext.XXXXXXXX)
    trap 'rm -f "${ext_cfg:-}"' RETURN
    cat << EOF > "$ext_cfg"
[req]
distinguished_name = dn
x509_extensions = v3_ca
prompt = no

[dn]
CN = HyperRelay Master (${ip})
O = HyperRelay Self-Signed CA

[v3_ca]
basicConstraints = critical, CA:TRUE, pathlen:0
keyUsage = critical, digitalSignature, keyEncipherment, keyCertSign
extendedKeyUsage = serverAuth
subjectKeyIdentifier = hash
authorityKeyIdentifier = keyid:always,issuer
subjectAltName = ${san_line}
EOF

    openssl req -x509 -newkey rsa:2048 -sha256 -nodes \
        -days "$days" \
        -keyout "${TLS_KEY}.new" \
        -out "${TLS_CERT}.new" \
        -config "$ext_cfg" >/dev/null 2>&1

    chmod 0600 "${TLS_KEY}.new"
    chmod 0644 "${TLS_CERT}.new"
    mv -f "${TLS_KEY}.new" "$TLS_KEY"
    mv -f "${TLS_CERT}.new" "$TLS_CERT"
    cp -f "$TLS_CERT" "$MASTER_CA"
    chmod 0644 "$MASTER_CA"
    cp -f "$TLS_CERT" "${APP_DIR}/public/download/master-ca.crt"
    chmod 0644 "${APP_DIR}/public/download/master-ca.crt"

    disable_acme_timer
    if systemctl is-active --quiet caddy 2>/dev/null && grep -q "127.0.0.1:${port}" /etc/caddy/Caddyfile 2>/dev/null; then
        systemctl stop caddy || true
    fi

    update_config_tls "0.0.0.0:${port}" "$TLS_CERT" "$TLS_KEY"
    write_meta "self-signed" "$ip"

    systemctl reset-failed "$SERVICE_NAME" 2>/dev/null || true
    systemctl restart "$SERVICE_NAME"
    verify_master_health "$port" "https" "$MASTER_CA"

    log_ok "IP 自签 HTTPS 证书已生效: https://${ip}:${port}/console/"
    print_cert_info "$TLS_CERT"
    echo ""
    echo -e "${GREEN}>>> 节点接入说明（免手动传文件）：${NC}"
    echo "  直接用浏览器打开 https://${ip}:${port}/console/（首次点击“继续访问”），"
    echo "  在「设备组 → 节点部署」复制一键安装命令粘贴到节点机执行即可；"
    echo "  命令已自动内嵌主控自签 CA 指纹与签名公钥指纹，节点会自动完成严格 TLS 校验并上线。"
}

cmd_ip_auto() {
    require_root
    local ip="${1:-}"
    local port="${2:-$(get_current_port)}"
    if [ -z "$ip" ]; then
        ip=$(detect_public_ip)
    fi
    if ! is_valid_ip "$ip"; then
        log_error "IP 地址格式无效: ${ip}"
        exit 1
    fi
    if is_private_ipv4 "$ip"; then
        log_info "检测到内网 IP (${ip})，自动生成带 IP SAN 的自签 HTTPS 证书..."
        cmd_self_signed "$ip" "$port"
        return 0
    fi
    log_info "正在为公网 IP (${ip}) 自动配置 HTTPS：优先尝试 Let's Encrypt 正式 IP 证书，失败将自动降级为 IP 自签证书..."
    if ! ( cmd_ip_acme "$ip" "$port" ); then
        log_warn "公网 IP 正式证书未能申请（常见原因：80 端口未开放或被占用），正在自动切换为 IP 自签 HTTPS 证书..."
        cmd_self_signed "$ip" "$port"
    fi
}

cmd_renew() {
    require_root
    local mode="http"
    if [ -f "$META_FILE" ]; then
        # shellcheck disable=SC1090
        source "$META_FILE" || true
        mode="${CERT_MODE:-http}"
    fi
    case "$mode" in
        ip-acme)
            if [ ! -x "$ACME_BIN" ]; then
                log_error "未找到 acme.sh，无法续签。"
                exit 1
            fi
            log_info "正在执行 acme.sh 强制续签检查..."
            "$ACME_BIN" --cron --home "$ACME_HOME" --force
            cmd_status
            ;;
        domain)
            log_info "Caddy 自动管理域名证书续签，正在重载 Caddy 并检查状态..."
            systemctl reload-or-restart caddy
            cmd_status
            ;;
        self-signed)
            log_warn "当前为 10 年期自签证书；如需重新签发，请运行: hyperrelay cert self-signed"
            cmd_status
            ;;
        *)
            log_warn "当前未启用 HTTPS 证书，无需续签。"
            ;;
    esac
}

cmd_http() {
    require_root
    local port="${1:-$(get_current_port)}"
    disable_acme_timer
    if systemctl is-active --quiet caddy 2>/dev/null && grep -q "127.0.0.1:${port}" /etc/caddy/Caddyfile 2>/dev/null; then
        systemctl stop caddy || true
    fi
    rm -f "$MASTER_CA" "${APP_DIR}/public/download/master-ca.crt"
    update_config_tls "0.0.0.0:${port}" "" ""
    write_meta "http" "0.0.0.0:${port}"
    systemctl reset-failed "$SERVICE_NAME" 2>/dev/null || true
    systemctl restart "$SERVICE_NAME"
    verify_master_health "$port" "http"
    log_ok "已切换为纯 HTTP 监听: http://0.0.0.0:${port}/console/"
}

show_menu() {
    echo -e "${CYAN}================================================${NC}"
    echo -e "${CYAN}         HyperRelay HTTPS / 证书管理菜单         ${NC}"
    echo -e "${CYAN}================================================${NC}"
    echo -e "  ${GREEN}1.${NC} 查看当前证书状态与到期时间 (status)"
    echo -e "  ${GREEN}2.${NC} 绑定/切换域名 HTTPS（Caddy 自动申请与续签）"
    echo -e "  ${GREEN}3.${NC} 无域名一键 IP HTTPS（优先 Let's Encrypt 正式证书，失败自动降级自签）"
    echo -e "  ${GREEN}4.${NC} 强制申请公网 IP 正式证书（Let's Encrypt，需 80 端口）"
    echo -e "  ${GREEN}5.${NC} 强制生成 IP 自签证书（无需 80 端口/内网，面板自动指纹一键接入）"
    echo -e "  ${GREEN}6.${NC} 立即执行证书续签检查 (renew)"
    echo -e "  ${YELLOW}7.${NC} 切回纯 HTTP 监听（仅用于前置 Nginx/1Panel/Cloudflare HTTPS 反代或纯内网）"
    echo -e "  ${YELLOW}0.${NC} 退出"
    echo -e "${CYAN}================================================${NC}"
    read -r -p "请输入选项 [0-7]: " ch < /dev/tty || exit 0
    case "$ch" in
        1) cmd_status ;;
        2)
            read -r -p "请输入域名（如 panel.example.com）: " dom < /dev/tty || exit 0
            cmd_domain "$dom"
            ;;
        3)
            local def_ip
            def_ip=$(detect_public_ip)
            read -r -p "请输入主控 IP [默认 ${def_ip}]: " ip_in < /dev/tty || true
            cmd_ip_auto "${ip_in:-$def_ip}"
            ;;
        4)
            local def_ip
            def_ip=$(detect_public_ip)
            read -r -p "请输入公网 IP [默认 ${def_ip}]: " ip_in < /dev/tty || true
            cmd_ip_acme "${ip_in:-$def_ip}"
            ;;
        5)
            local def_ip
            def_ip=$(detect_public_ip)
            read -r -p "请输入主控 IP [默认 ${def_ip}]: " ip_in < /dev/tty || true
            cmd_self_signed "${ip_in:-$def_ip}"
            ;;
        6) cmd_renew ;;
        7) cmd_http ;;
        0) exit 0 ;;
        *) log_error "无效选项: ${ch}"; exit 1 ;;
    esac
}

case "${1:-menu}" in
    menu|"") show_menu ;;
    status) cmd_status ;;
    domain) cmd_domain "${2:-}" "${3:-}" ;;
    ip-auto|auto) cmd_ip_auto "${2:-}" "${3:-}" ;;
    ip-acme|ip) cmd_ip_acme "${2:-}" "${3:-}" ;;
    self-signed|selfsigned) cmd_self_signed "${2:-}" "${3:-}" "${4:-3650}" ;;
    renew) cmd_renew ;;
    http) cmd_http "${2:-}" ;;
    *)
        echo "用法: hyperrelay cert [status|domain <域名>|ip-auto [IP]|ip-acme [IP]|self-signed [IP]|renew|http]"
        exit 1
        ;;
esac
