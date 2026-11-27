#!/usr/bin/env bash
set -euo pipefail

# Atelier 一键部署脚本（Ubuntu / Debian Linux，轻量单二进制，低至 1C2G 即可稳定运行）
# 远程一行安装：
#   curl -fsSL https://raw.githubusercontent.com/MIU-MA/atelier/main/deploy/install-vps.sh | sudo bash -s -- atelier.example.com
# 本地压缩包安装：
#   sudo bash install-vps.sh atelier.example.com

REPO="${ATELIER_REPO:-MIU-MA/atelier}"
DOMAIN="${1:-}"

if [[ "${EUID}" -ne 0 ]]; then
  echo "请使用 sudo 或 root 运行此脚本（服务本体会以无 sudo 普通用户 atelier 运行）。" >&2
  exit 1
fi

if [[ -z "$DOMAIN" ]]; then
  if [[ -r /dev/tty ]]; then
    read -r -p "请输入绑定给 Atelier 的公网域名（例如 atelier.example.com）: " DOMAIN </dev/tty
  fi
fi
DOMAIN="$(echo "$DOMAIN" | tr -d '[:space:]' | sed 's#^https\?://##; s#/.*$##')"
if [[ -z "$DOMAIN" ]]; then
  echo "用法: sudo bash $0 <你的公网域名，例如 atelier.example.com>" >&2
  exit 1
fi

ARCH="$(uname -m)"
case "$ARCH" in
  x86_64|amd64) GOARCH="amd64" ;;
  aarch64|arm64) GOARCH="arm64" ;;
  *) echo "暂不支持的架构: $ARCH" >&2; exit 1 ;;
esac

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]:-$0}")" 2>/dev/null && pwd || pwd)"
TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT

echo "==> [1/6] 安装基础依赖（Caddy、Bubblewrap、curl）..."
export DEBIAN_FRONTEND=noninteractive
apt-get update -qq
apt-get install -y -qq curl ca-certificates gnupg debian-keyring debian-archive-keyring apt-transport-https bubblewrap

if ! command -v caddy >/dev/null 2>&1; then
  curl -1sLf 'https://dl.cloudsmith.io/public/caddy/stable/gpg.key' | gpg --dearmor -o /usr/share/keyrings/caddy-stable-archive-keyring.gpg
  curl -1sLf 'https://dl.cloudsmith.io/public/caddy/stable/debian.deb.txt' > /etc/apt/sources.list.d/caddy-stable.list
  apt-get update -qq
  apt-get install -y -qq caddy
fi

echo "==> [2/6] 检查 Swap 缓冲（不足 1 GB 时自动补齐 2 GB Swap 防峰值 OOM）..."
SWAP_KB="$(awk '/SwapTotal/ {print $2}' /proc/meminfo || echo 0)"
if [[ "${SWAP_KB}" -lt 1048576 && ! -f /swapfile ]]; then
  fallocate -l 2G /swapfile || dd if=/dev/zero of=/swapfile bs=1M count=2048 status=none
  chmod 600 /swapfile
  mkswap /swapfile >/dev/null
  swapon /swapfile
  grep -q '/swapfile' /etc/fstab || echo '/swapfile none swap sw 0 0' >> /etc/fstab
  sysctl -w vm.swappiness=20 >/dev/null || true
  echo 'vm.swappiness=20' > /etc/sysctl.d/99-atelier-swap.conf
  echo "    已启用 2 GB /swapfile"
fi

echo "==> [3/6] 获取并安装 atelier-hub (linux/${GOARCH})..."
if [[ -f "${SCRIPT_DIR}/atelier-hub" ]]; then
  echo "    使用本地离线二进制: ${SCRIPT_DIR}/atelier-hub"
  cp "${SCRIPT_DIR}/atelier-hub" "${TMP_DIR}/atelier-hub"
else
  URL="https://github.com/${REPO}/releases/latest/download/atelier-hub-linux-${GOARCH}"
  echo "    从 GitHub Release 下载: ${URL}"
  curl -fsSL "$URL" -o "${TMP_DIR}/atelier-hub"
fi

if ! id -u atelier >/dev/null 2>&1; then
  useradd --system --create-home --home-dir /home/atelier --shell /usr/sbin/nologin atelier
fi
install -d -m 0700 -o atelier -g atelier /var/lib/atelier
install -m 0755 "${TMP_DIR}/atelier-hub" /usr/local/bin/atelier-hub

echo "==> [4/6] 写入 Caddyfile 与 systemd 服务（域名: ${DOMAIN}）..."
cat > /etc/caddy/Caddyfile <<EOF
{
	auto_https disable_redirects
}

${DOMAIN} {
	tls {
		protocols tls1.3
		issuer acme {
			disable_http_challenge
		}
	}
	log {
		format filter {
			request>headers delete
			request>uri query {
				delete path
				delete name
			}
		}
	}
	reverse_proxy 127.0.0.1:8787 {
		header_up X-Atelier-Client-IP {remote_host}
	}
}
EOF

cat > /etc/systemd/system/atelier-hub.service <<EOF
[Unit]
Description=Atelier Hub
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=atelier
Group=atelier
UMask=0077
StateDirectory=atelier
StateDirectoryMode=0700
Environment=PATH=/usr/local/bin:/usr/bin:/bin
Environment=GOMEMLIMIT=96MiB
Environment=GOMAXPROCS=1
ExecStart=/usr/local/bin/atelier-hub serve -state /var/lib/atelier -origin https://${DOMAIN}
Restart=on-failure
RestartSec=3
TimeoutStopSec=25
KillMode=control-group
MemoryHigh=1600M
MemoryMax=1850M
TasksMax=128
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes

[Install]
WantedBy=multi-user.target
EOF

caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile
systemctl daemon-reload

echo "==> [5/6] 初始化 Atelier 单用户凭据..."
if [[ ! -f /var/lib/atelier/atelier.db ]]; then
  echo "================================================================"
  echo "请立刻妥善保存以下一次性密码与 TOTP 动态口令 URI："
  su -s /bin/sh atelier -c "/usr/local/bin/atelier-hub init -state /var/lib/atelier -origin https://${DOMAIN}"
  echo "================================================================"
else
  echo "    已检测到现有数据库，跳过 init（保留原有数据与账号）。"
fi

echo "==> [6/6] 启动服务..."
systemctl enable --now atelier-hub
systemctl enable --now caddy
systemctl reload caddy || systemctl restart caddy

echo ""
echo "Atelier 部署成功！"
echo "  访问地址: https://${DOMAIN}"
echo "  服务检查: systemctl status atelier-hub caddy --no-pager"
echo "  提示: 请确认域名 ${DOMAIN} 已解析到本机公网 IP，且云防火墙放行 TCP 443。"
