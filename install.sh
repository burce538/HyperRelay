#!/bin/bash
set -euo pipefail

REPO="burce538/HyperRelay"
APP_DIR="/opt/hyperrelay"
SECRETS_DIR="/root/hyperrelay-secrets"
BACKUP_DIR="/root/hyperrelay-backups"
PUB_DIR="/etc/hyperrelay"
SERVICE_NAME="hyperrelay-master"

VERSION="${HYPERRELAY_VERSION:-}"
PORT="${HYPERRELAY_PORT:-}"
DOMAIN="${HYPERRELAY_DOMAIN:-}"
TLS_MODE="${HYPERRELAY_TLS_MODE:-}"
TLS_IP="${HYPERRELAY_TLS_IP:-}"
ADMIN_USER="${HYPERRELAY_ADMIN:-admin}"
ADMIN_PASS="${HYPERRELAY_ADMIN_PASS:-}"
LOCAL_TARBALL="${HYPERRELAY_TARBALL:-}"
GH_PROXY="${GH_PROXY:-}"
NON_INTERACTIVE=0
WORK_DIR=""

RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
CYAN='\033[0;36m'
NC='\033[0m'

log_info()  { echo -e "${CYAN}[HyperRelay]${NC} $*"; }
log_ok()    { echo -e "${GREEN}[OK]${NC} $*"; }
log_warn()  { echo -e "${YELLOW}[WARN]${NC} $*"; }
log_error() { echo -e "${RED}[ERROR]${NC} $*" >&2; }

usage() {
    cat << 'EOF'
HyperRelay Master 一键安装 / 升级脚本

用法:
  bash <(curl -Ls https://raw.githubusercontent.com/burce538/HyperRelay/main/install.sh) [选项]

选项:
  --version <tag>       指定安装版本（如 v1.0.0，默认拉取 GitHub 最新 Release）
  --port <port>         指定主控监听端口（默认 18888）
  --domain <domain>     绑定域名并自动配置 Caddy HTTPS 反向代理（等价 --tls-mode domain）
  --tls-mode <mode>     HTTPS 模式: domain | ip-acme | self-signed | http
  --tls-ip <ip>         配合 ip-acme / self-signed 指定主控 IP（默认自动探测）
  --admin <username>    首次安装管理员用户名（默认 admin）
  --admin-pass <pass>   首次安装管理员密码（默认自动生成 18 位随机强密码）
  --tarball <path>      从本地发布压缩包安装/升级（适合离线环境或预发验证）
  -y, --yes             非交互模式，直接采用参数或默认值
  -h, --help            显示帮助信息

环境变量:
  GH_PROXY              可选 GitHub 加速代理前缀（如 https://gh-proxy.com）
EOF
}

while [ $# -gt 0 ]; do
    case "$1" in
        --version) VERSION="${2:-}"; shift 2 ;;
        --port) PORT="${2:-}"; shift 2 ;;
        --domain) DOMAIN="${2:-}"; TLS_MODE="domain"; shift 2 ;;
        --tls-mode) TLS_MODE="${2:-}"; shift 2 ;;
        --tls-ip) TLS_IP="${2:-}"; shift 2 ;;
        --admin) ADMIN_USER="${2:-}"; shift 2 ;;
        --admin-pass) ADMIN_PASS="${2:-}"; shift 2 ;;
        --tarball) LOCAL_TARBALL="${2:-}"; shift 2 ;;
        -y|--yes) NON_INTERACTIVE=1; shift ;;
        -h|--help) usage; exit 0 ;;
        *) log_error "未知参数: $1"; usage; exit 1 ;;
    esac
done

if [ "$(id -u)" != "0" ]; then
    log_error "请使用 root 权限执行（例如 sudo bash ...）。"
    exit 1
fi

if ! command -v systemctl >/dev/null 2>&1; then
    log_error "当前系统不支持 systemd，请改用 Docker Compose 部署。"
    exit 1
fi

proxy_url() {
    local url="$1"
    if [ -n "$GH_PROXY" ]; then
        echo "${GH_PROXY%/}/${url}"
    else
        echo "$url"
    fi
}

detect_arch() {
    case "$(uname -m)" in
        x86_64|amd64) echo "amd64" ;;
        aarch64|arm64) echo "arm64" ;;
        *) log_error "不支持的 CPU 架构: $(uname -m)（仅支持 linux/amd64 与 linux/arm64）"; exit 1 ;;
    esac
}

ensure_deps() {
    local missing=()
    for cmd in curl tar openssl sha256sum; do
        if ! command -v "$cmd" >/dev/null 2>&1; then
            missing+=("$cmd")
        fi
    done
    if [ ${#missing[@]} -eq 0 ]; then
        return 0
    fi
    log_info "正在安装基础依赖: ${missing[*]}..."
    if command -v apt-get >/dev/null 2>&1; then
        DEBIAN_FRONTEND=noninteractive apt-get update -qq
        DEBIAN_FRONTEND=noninteractive apt-get install -y -qq curl tar openssl ca-certificates coreutils
    elif command -v dnf >/dev/null 2>&1; then
        dnf install -y -q curl tar openssl ca-certificates coreutils
    elif command -v yum >/dev/null 2>&1; then
        yum install -y -q curl tar openssl ca-certificates coreutils
    else
        log_error "无法自动安装依赖 (${missing[*]})，请手动安装后重试。"
        exit 1
    fi
}

resolve_latest_version() {
    if [ -n "$VERSION" ]; then
        echo "$VERSION"
        return 0
    fi
    local api_url tag
    api_url=$(proxy_url "https://api.github.com/repos/${REPO}/releases/latest")
    tag=$(curl -fsSL --max-time 15 "$api_url" 2>/dev/null | sed -n 's/.*"tag_name":[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1 || true)
    if [ -z "$tag" ]; then
        # Fallback via HTTP redirect on releases/latest (avoids GitHub API rate limit)
        local redir
        redir=$(curl -fsSLI -o /dev/null -w '%{url_effective}' --max-time 15 "$(proxy_url "https://github.com/${REPO}/releases/latest")" 2>/dev/null || true)
        tag="${redir##*/}"
    fi
    if [ -z "$tag" ] || [ "$tag" = "latest" ] || [ "$tag" = "releases" ]; then
        log_error "无法获取 GitHub 最新发布版本号，请检查网络或使用 --version 指定版本（国内服务器可设置 GH_PROXY）。"
        exit 1
    fi
    echo "$tag"
}

backup_db() {
    local db="${APP_DIR}/data/data.db"
    if [ ! -f "$db" ]; then
        return 0
    fi
    install -d -m 0700 "$BACKUP_DIR"
    local out="${BACKUP_DIR}/data.db.$(date +%Y%m%d-%H%M%S)"
    if command -v python3 >/dev/null 2>&1; then
        python3 - "$db" "$out" <<'PY'
import sqlite3, sys
src = sqlite3.connect(sys.argv[1])
dst = sqlite3.connect(sys.argv[2])
src.backup(dst)
dst.close()
src.close()
PY
    elif command -v sqlite3 >/dev/null 2>&1; then
        sqlite3 "$db" ".backup '${out}'"
    else
        cp -a "$db" "$out"
    fi
    chmod 0600 "$out"
    log_ok "已备份现有数据库至: ${out}"
}

install_caddy_https() {
    local domain="$1"
    local port="$2"
    if ! command -v caddy >/dev/null 2>&1; then
        log_info "正在安装 Caddy 用于自动申请与续签 HTTPS 证书..."
        if command -v apt-get >/dev/null 2>&1; then
            DEBIAN_FRONTEND=noninteractive apt-get update -qq
            DEBIAN_FRONTEND=noninteractive apt-get install -y -qq caddy
        elif command -v dnf >/dev/null 2>&1; then
            dnf install -y -q 'dnf-command(copr)' || true
            dnf copr enable -y @caddy/caddy || true
            dnf install -y -q caddy
        else
            log_warn "当前发行版未自动安装 Caddy，请手动配置反向代理到 127.0.0.1:${port}。"
            return 0
        fi
    fi
    install -d -m 0755 /etc/caddy
    cat << EOF > /etc/caddy/Caddyfile
${domain} {
    @root path /
    redir @root /console/ 302
    reverse_proxy 127.0.0.1:${port}
}
EOF
    systemctl enable caddy >/dev/null 2>&1 || true
    systemctl reload-or-restart caddy
    log_ok "Caddy HTTPS 反向代理已配置: https://${domain} -> 127.0.0.1:${port}"
}

detect_public_ip() {
    local ip=""
    ip=$(curl -fsSL --max-time 4 https://api.ipify.org 2>/dev/null || curl -fsSL --max-time 4 https://ifconfig.me 2>/dev/null || true)
    if [ -z "$ip" ]; then
        ip=$(hostname -I 2>/dev/null | awk '{print $1}' || echo "127.0.0.1")
    fi
    echo "$ip"
}

main() {
    echo -e "${CYAN}================================================${NC}"
    echo -e "${CYAN}     HyperRelay Master 一键安装 / 升级脚本      ${NC}"
    echo -e "${CYAN}================================================${NC}"

    ensure_deps
    local arch is_upgrade=0
    arch=$(detect_arch)

    if [ -f "${APP_DIR}/data/data.db" ]; then
        is_upgrade=1
        log_info "检测到已安装的 HyperRelay 实例，将执行安全原地升级（保留数据库、配置与节点签名私钥）。"
    fi

    # Interactive prompts only on fresh install when running in a TTY
    if [ "$is_upgrade" = "0" ] && [ "$NON_INTERACTIVE" = "0" ] && [ -c /dev/tty ] && [ -t 1 ]; then
        if [ -z "$PORT" ]; then
            read -r -p "1) 主控监听端口 [默认 18888]: " input_port < /dev/tty || true
            PORT="${input_port:-18888}"
        fi
        if [ -z "$TLS_MODE" ]; then
            echo ""
            echo "2) 请选择主控 HTTPS / 证书模式:"
            echo "   1. 绑定域名（Caddy 自动申请与续签 Let's Encrypt 证书，推荐）"
            echo "   2. 公网 IP / 内网 IP 启用 HTTPS（支持 Let's Encrypt 正式 IP 证书或带 IP SAN 自签证书）"
            echo "   3. 仅 HTTP 监听（已有 Nginx/Cloudflare/1Panel 前置反代，或纯内网测试）"
            read -r -p "   请输入选项 [1-3, 默认 1]: " tls_choice < /dev/tty || true
            case "${tls_choice:-1}" in
                1)
                    read -r -p "   请输入已解析到本机的域名（如 panel.example.com，留空将切到选项 2）: " input_domain < /dev/tty || true
                    if [ -n "${input_domain:-}" ]; then
                        DOMAIN="$input_domain"
                        TLS_MODE="domain"
                    else
                        tls_choice="2"
                    fi
                    ;;
            esac
            if [ "${tls_choice:-1}" = "2" ] && [ -z "$TLS_MODE" ]; then
                local detected_ip
                detected_ip=$(detect_public_ip)
                echo "   请选择 IP 证书方式:"
                echo "     a. 自动申请 Let's Encrypt 正式公网 IP 证书（浏览器/节点原生零警告信任，需 80 端口公网可达，每 12h 自动巡检续签）"
                echo "     b. 生成带 IP SAN 的自签证书（无需 80 端口，适合内网或受限网络，安装后提供节点一键信任命令）"
                read -r -p "   请输入 [a/b, 默认 a]: " ip_sub < /dev/tty || true
                read -r -p "   请输入主控 IP [默认 ${detected_ip}]: " input_ip < /dev/tty || true
                TLS_IP="${input_ip:-$detected_ip}"
                if [ "${ip_sub:-a}" = "b" ] || [ "${ip_sub:-a}" = "B" ]; then
                    TLS_MODE="self-signed"
                else
                    TLS_MODE="ip-acme"
                fi
            elif [ "${tls_choice:-1}" = "3" ] && [ -z "$TLS_MODE" ]; then
                TLS_MODE="http"
            fi
        fi
        if [ -z "$ADMIN_PASS" ]; then
            read -r -p "3) 管理员初始密码（留空则自动生成 18 位强随机密码）: " input_pass < /dev/tty || true
            ADMIN_PASS="${input_pass:-}"
        fi
    fi

    if [ -z "$TLS_MODE" ]; then
        if [ -n "$DOMAIN" ]; then
            TLS_MODE="domain"
        else
            TLS_MODE="http"
        fi
    fi
    case "$TLS_MODE" in
        domain|ip-acme|self-signed|http) ;;
        *) log_error "无效的 --tls-mode: ${TLS_MODE}（仅支持 domain | ip-acme | self-signed | http）"; exit 1 ;;
    esac

    PORT="${PORT:-18888}"
    if [[ ! "$PORT" =~ ^[0-9]+$ ]] || [ "$PORT" -lt 1 ] || [ "$PORT" -gt 65535 ]; then
        log_error "端口号无效: ${PORT}"
        exit 1
    fi

    local tarball_path
    WORK_DIR=$(mktemp -d /tmp/hyperrelay-install.XXXXXXXX)
    trap 'rm -rf "${WORK_DIR:-}"' EXIT

    if [ -n "$LOCAL_TARBALL" ]; then
        if [ ! -f "$LOCAL_TARBALL" ]; then
            log_error "找不到本地压缩包: ${LOCAL_TARBALL}"
            exit 1
        fi
        tarball_path="$LOCAL_TARBALL"
        log_info "使用本地发布包: ${tarball_path}"
    else
        VERSION=$(resolve_latest_version)
        local asset="hyperrelay-linux-${arch}.tar.gz"
        local base_dl="https://github.com/${REPO}/releases/download/${VERSION}"
        tarball_path="${WORK_DIR}/${asset}"
        log_info "正在下载 HyperRelay ${VERSION} (${asset})..."
        curl -fL --progress-bar --retry 3 "$(proxy_url "${base_dl}/${asset}")" -o "$tarball_path"
        curl -fsSL --retry 3 "$(proxy_url "${base_dl}/SHA256SUMS.txt")" -o "${WORK_DIR}/SHA256SUMS.txt"
        log_info "正在校验 SHA-256 完整性..."
        local expected actual
        expected=$(awk -v f="$asset" '$2 == f || $2 == ("*" f) {print $1; exit}' "${WORK_DIR}/SHA256SUMS.txt")
        actual=$(sha256sum "$tarball_path" | awk '{print $1}')
        if [ -z "$expected" ] || [ "$expected" != "$actual" ]; then
            log_error "SHA-256 校验失败! 期望=${expected:-missing} 实际=${actual}"
            exit 1
        fi
        log_ok "SHA-256 校验通过 (${actual:0:16}...)"
    fi

    local stage="${WORK_DIR}/extract"
    mkdir -p "$stage"
    tar -xzf "$tarball_path" -C "$stage"

    if [ ! -f "${stage}/master" ] || [ ! -d "${stage}/public" ]; then
        log_error "发布包结构无效，缺少 master 或 public 目录。"
        exit 1
    fi

    if [ "$is_upgrade" = "1" ]; then
        backup_db
    fi

    install -d -m 0755 "$APP_DIR" "${APP_DIR}/data" "${APP_DIR}/public" "${APP_DIR}/public/download" "$PUB_DIR"
    install -d -m 0700 "$SECRETS_DIR"

    # 1. Atomically install master binary & version marker
    install -m 0755 "${stage}/master" "${APP_DIR}/master.new"
    mv -f "${APP_DIR}/master.new" "${APP_DIR}/master"
    if [ -f "${stage}/VERSION" ]; then
        install -m 0644 "${stage}/VERSION" "${APP_DIR}/VERSION"
    elif [ -n "$VERSION" ]; then
        printf '%s\n' "$VERSION" > "${APP_DIR}/VERSION"
    fi

    # 2. Sync public assets, console, docs, and download scripts/binaries
    for f in favicon.ico index.html terminal.html tz.html tz2.html; do
        if [ -f "${stage}/public/${f}" ]; then
            install -m 0644 "${stage}/public/${f}" "${APP_DIR}/public/${f}"
        fi
    done
    for dir in assets console docs; do
        if [ -d "${stage}/public/${dir}" ]; then
            rm -rf "${APP_DIR}/public/${dir}.new" "${APP_DIR}/public/${dir}.old"
            cp -a "${stage}/public/${dir}" "${APP_DIR}/public/${dir}.new"
            if [ -d "${APP_DIR}/public/${dir}" ]; then
                mv "${APP_DIR}/public/${dir}" "${APP_DIR}/public/${dir}.old"
            fi
            mv "${APP_DIR}/public/${dir}.new" "${APP_DIR}/public/${dir}"
            rm -rf "${APP_DIR}/public/${dir}.old"
        fi
    done
    for f in hyperrelay-install.sh nyanpass-install.sh hyperrelay_config.json hyperrelay_update.json nyanpass_config.json nyanpass_update.json; do
        if [ -f "${stage}/public/download/${f}" ]; then
            install -m 0644 "${stage}/public/download/${f}" "${APP_DIR}/public/download/${f}"
        fi
    done
    chmod 0755 "${APP_DIR}/public/download/hyperrelay-install.sh" 2>/dev/null || true
    chmod 0755 "${APP_DIR}/public/download/nyanpass-install.sh" 2>/dev/null || true

    for narch in amd64 arm64; do
        if [ -f "${stage}/public/download/node_linux_${narch}" ]; then
            install -m 0755 "${stage}/public/download/node_linux_${narch}" "${APP_DIR}/public/download/node_linux_${narch}.new"
            mv -f "${APP_DIR}/public/download/node_linux_${narch}.new" "${APP_DIR}/public/download/node_linux_${narch}"
        fi
    done

    # 3. Generate (on fresh install) or reuse (on upgrade) RSA-4096 signing key & sign node packages
    local key_file="${SECRETS_DIR}/release-signing.key"
    local pub_file="${PUB_DIR}/release-signing.pub"
    if [ ! -f "$key_file" ]; then
        log_info "首次安装：正在本地生成专属 RSA-4096 节点签名私钥..."
        openssl genpkey -algorithm RSA -pkeyopt rsa_keygen_bits:4096 -out "$key_file" >/dev/null 2>&1
        chmod 0600 "$key_file"
    else
        log_info "复用现有 RSA-4096 节点签名私钥，重新签发新版节点包（兼容已上线节点 OTA 升级）..."
    fi
    openssl rsa -pubout -in "$key_file" -out "$pub_file" >/dev/null 2>&1
    chmod 0644 "$pub_file"
    cp -f "$pub_file" "${APP_DIR}/public/download/release-signing.pub"

    local pkg_tmp="${WORK_DIR}/offline_pkg"
    mkdir -p "$pkg_tmp"
    install -m 0755 "${stage}/offline.sh" "${pkg_tmp}/offline.sh"
    for narch in amd64 arm64; do
        local bin="${APP_DIR}/public/download/node_linux_${narch}"
        if [ -f "$bin" ]; then
            local sig="${bin}.sig"
            openssl dgst -sha256 -sign "$key_file" -out "${sig}.new" "$bin"
            openssl dgst -sha256 -verify "$pub_file" -signature "${sig}.new" "$bin" >/dev/null
            mv -f "${sig}.new" "$sig"
            cp "$bin" "${pkg_tmp}/rel_nodeclient"
            cp "$sig" "${pkg_tmp}/rel_nodeclient.sig"
            tar -C "$pkg_tmp" -czf "${APP_DIR}/public/download/hyperrelay-offline-linux-${narch}.tar.gz.new" offline.sh rel_nodeclient rel_nodeclient.sig
            mv -f "${APP_DIR}/public/download/hyperrelay-offline-linux-${narch}.tar.gz.new" "${APP_DIR}/public/download/hyperrelay-offline-linux-${narch}.tar.gz"
        fi
    done
    log_ok "amd64 / arm64 节点程序签名与离线包构建完成。"

    # 4. Install management CLI (/usr/local/bin/hyperrelay) & cert helper
    if [ -f "${stage}/hyperrelay.sh" ]; then
        install -m 0755 "${stage}/hyperrelay.sh" /usr/local/bin/hyperrelay
    fi
    if [ -f "${stage}/cert.sh" ]; then
        install -m 0755 "${stage}/cert.sh" "${APP_DIR}/cert.sh"
    fi

    # 5. Fresh install config & DB initialization (preserve existing config/DB on upgrade)
    local generated_pass=0
    if [ "$is_upgrade" = "0" ]; then
        local listen_host="0.0.0.0"
        if [ -n "$DOMAIN" ]; then
            listen_host="127.0.0.1"
        fi
        cat << EOF > "${APP_DIR}/config.yml"
database-path: "sqlite3://${APP_DIR}/data/data.db"
listen: "${listen_host}:${PORT}"
listen-network: "tcp"
html-path: "${APP_DIR}/public"
debug: false
default-rate-limit: 120
user-rate-limit: 60
allow-origins: ""
trusted-proxies:
  - "127.0.0.1"
tls-cert: ""
tls-key: ""
EOF
        chmod 0600 "${APP_DIR}/config.yml"

        if [ -z "$ADMIN_PASS" ]; then
            ADMIN_PASS=$(openssl rand -base64 24 | tr -dc 'A-Za-z0-9' | head -c 18)
            generated_pass=1
        fi
        MIGRATE=1 ADMIN="$ADMIN_USER" ADMIN_PASS="$ADMIN_PASS" "${APP_DIR}/master" -config "${APP_DIR}/config.yml"
        chmod 0600 "${APP_DIR}/data/data.db"
    fi

    # 6. Write / update systemd unit and restart service
    cat << EOF > "/etc/systemd/system/${SERVICE_NAME}.service"
[Unit]
Description=HyperRelay Master Panel
After=network.target

[Service]
Type=simple
WorkingDirectory=${APP_DIR}
LimitNOFILE=1048576
ExecStart=${APP_DIR}/master -config ${APP_DIR}/config.yml
Restart=always
RestartSec=5
StandardOutput=append:${APP_DIR}/master.log
StandardError=append:${APP_DIR}/master.log

[Install]
WantedBy=multi-user.target
EOF

    systemctl daemon-reload
    systemctl enable "$SERVICE_NAME" >/dev/null 2>&1
    systemctl restart "$SERVICE_NAME"

    local effective_tls="$TLS_MODE"
    if [ "$is_upgrade" = "0" ] && [ -x "${APP_DIR}/cert.sh" ]; then
        case "$TLS_MODE" in
            domain)
                "${APP_DIR}/cert.sh" domain "$DOMAIN" "$PORT"
                ;;
            ip-acme)
                if ! "${APP_DIR}/cert.sh" ip-acme "${TLS_IP:-$(detect_public_ip)}" "$PORT"; then
                    log_warn "公网 IP 正式证书申请失败，自动降级为带 IP SAN 的自签 HTTPS 证书以保证加密通信可用..."
                    "${APP_DIR}/cert.sh" self-signed "${TLS_IP:-$(detect_public_ip)}" "$PORT"
                    effective_tls="self-signed"
                fi
                ;;
            self-signed)
                "${APP_DIR}/cert.sh" self-signed "${TLS_IP:-$(detect_public_ip)}" "$PORT"
                ;;
            http)
                ;;
        esac
    fi

    # 7. Verify service startup & health
    local active_port="$PORT"
    if [ -f "${APP_DIR}/config.yml" ]; then
        local cfg_listen
        cfg_listen=$(awk -F'"' '/^listen:/ {print $2; exit}' "${APP_DIR}/config.yml")
        if [ -n "$cfg_listen" ]; then
            active_port="${cfg_listen##*:}"
        fi
    fi

    local ok=0
    local proto="http"
    if [ -f "${APP_DIR}/config.yml" ] && grep -Eq '^tls-cert:[[:space:]]*"[^"]+' "${APP_DIR}/config.yml"; then
        proto="https"
    fi
    for _ in $(seq 1 20); do
        if systemctl is-active --quiet "$SERVICE_NAME" && curl -kfsS --max-time 2 "${proto}://127.0.0.1:${active_port}/api/v1/system/info" >/dev/null 2>&1; then
            ok=1
            break
        fi
        sleep 0.5
    done
    if [ "$ok" != "1" ]; then
        log_error "服务启动异常，最近日志如下："
        tail -n 25 "${APP_DIR}/master.log" || true
        exit 1
    fi

    local installed_ver
    installed_ver=$(tr -d ' \r\n' < "${APP_DIR}/VERSION" 2>/dev/null || echo "${VERSION:-local}")

    echo ""
    echo -e "${GREEN}============================================================${NC}"
    if [ "$is_upgrade" = "1" ]; then
        echo -e "${GREEN}  HyperRelay 主控已平滑升级完成！ (${installed_ver})${NC}"
        echo -e "  已有数据库、配置与节点签名私钥均已完整保留。"
    else
        local access_url show_ip
        show_ip="${TLS_IP:-$(detect_public_ip)}"
        case "$effective_tls" in
            domain)
                access_url="https://${DOMAIN}/console/"
                ;;
            ip-acme|self-signed)
                access_url="https://${show_ip}:${active_port}/console/"
                ;;
            *)
                access_url="http://${show_ip}:${active_port}/console/"
                ;;
        esac
        echo -e "${GREEN}  HyperRelay 主控安装成功！ (${installed_ver})${NC}"
        echo -e "  控制台地址  : ${CYAN}${access_url}${NC}"
        echo -e "  在线手册    : ${CYAN}${access_url%/console/}/docs/${NC}"
        echo -e "  HTTPS 模式  : ${effective_tls}"
        echo -e "  管理员账号  : ${YELLOW}${ADMIN_USER}${NC}"
        echo -e "  管理员密码  : ${YELLOW}${ADMIN_PASS}${NC}$([ "$generated_pass" = "1" ] && echo " (自动生成，请妥善保存)")"
        if [ "$effective_tls" = "http" ]; then
            echo -e "  ${YELLOW}提示: 当前为纯 HTTP，接入节点若未前置 HTTPS 反代需加 --trust-private-network；随时可运行 hyperrelay cert 启用 HTTPS。${NC}"
        elif [ "$effective_tls" = "self-signed" ]; then
            echo -e "  ${YELLOW}提示: 自签根证书位于 ${PUB_DIR}/master-ca.crt，节点安装请附带 --ca-cert /etc/hyperrelay/master-ca.crt。${NC}"
        fi
    fi
    echo -e "  节点签名公钥: ${PUB_DIR}/release-signing.pub"
    echo -e "  证书管理命令: ${CYAN}hyperrelay cert${NC}（切换域名/IP证书/自签/续签/查看到期时间）"
    echo -e "  快捷管理菜单: 输入 ${CYAN}hyperrelay${NC} 即可管理启停、日志、改密、备份与升级"
    echo -e "${GREEN}============================================================${NC}"
}

main "$@"
