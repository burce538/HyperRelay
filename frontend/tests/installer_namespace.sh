#!/usr/bin/env bash
set -euo pipefail

root=$(realpath -- "$1")
public_key=$(realpath -- "$2")
port=$3
[[ $(uname -s) == Linux && "$root" == */hyperrelay-coverage-*/coverage-run-*/installer-* && "$port" =~ ^[0-9]+$ ]]
[[ $(readlink /proc/self/ns/mnt) != $(readlink /proc/1/ns/mnt) ]]

mkdir -p "$root"/{bin,opt,units,sysctl,security,tmp}
cp -- /opt/hyperrelay/security-p0/tls.crt "$root/ca.crt"
cp -- "$public_key" "$root/sign.pub"
view=$(mktemp -d /tmp/hyperrelay-coverage-install.XXXXXXXX)
trap 'cd /; umount --lazy "$view"; rmdir "$view"' EXIT
mount --bind "$root" "$view"
root=$view
mount --bind "$root/opt" /opt/hyperrelay
mount --bind "$root/units" /etc/systemd/system
mount --bind "$root/sysctl" /etc/sysctl.d
mount --bind "$root/security" /etc/security

export PATH="$root/bin:$PATH" QA_INSTALL_ROOT="$root" QA_NODE_PORT="$port"
export SSL_CERT_FILE="$root/ca.crt" CURL_CA_BUNDLE="$root/ca.crt"
export HYPERRELAY_RELEASE_PUBLIC_KEY="$root/sign.pub" TMPDIR="$root/tmp"

# Run the generated unit's command in this namespace without changing the lab's services or kernel.
cat > "$root/bin/systemctl" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
case "$1" in
  daemon-reload|enable) ;;
  restart)
    exec_start=$(sed -n 's/^ExecStart=//p' /etc/systemd/system/hyperrelay-node.service)
    read -r -a args <<< "$exec_start"
    [[ ${args[0]} == /opt/hyperrelay/node ]]
    "${args[@]}" -ws-port "$QA_NODE_PORT" -state-dir "$QA_INSTALL_ROOT/state" > "$QA_INSTALL_ROOT/agent.log" 2>&1 &
    echo "$!" > "$QA_INSTALL_ROOT/agent.pid"
    ;;
  is-active|status) kill -0 "$(cat "$QA_INSTALL_ROOT/agent.pid")" ;;
  *) exit 2 ;;
esac
EOF
cat > "$root/bin/sysctl" <<'EOF'
#!/usr/bin/env bash
[[ ${1:-} != -n ]] || /usr/sbin/sysctl "$@"
EOF
chmod 700 "$root/bin/systemctl" "$root/bin/sysctl"
cd "$root"
bash "$root/command"
touch "$root/complete"
while kill -0 "$(cat "$root/agent.pid")"; do sleep 1; done
