<div align="center">
  <img src="web/public/icon-192.png" alt="Atelier Logo" width="84" height="84" />
  <h1>Atelier</h1>
  <p><strong>轻量级自托管远程多智能体协作工坊与受控双向文件桥</strong></p>
  <p>
    <img src="https://img.shields.io/badge/Go-1.25+-00ADD8?style=flat-square&logo=go&logoColor=white" alt="Go 1.25+" />
    <img src="https://img.shields.io/badge/React-19-61DAFB?style=flat-square&logo=react&logoColor=black" alt="React 19" />
    <img src="https://img.shields.io/badge/TypeScript-5-3178C6?style=flat-square&logo=typescript&logoColor=white" alt="TypeScript" />
    <img src="https://img.shields.io/badge/SQLite-WAL-003B57?style=flat-square&logo=sqlite&logoColor=white" alt="SQLite WAL" />
    <img src="https://img.shields.io/badge/Idle%20RAM-~12%20MiB-10B981?style=flat-square" alt="Idle RAM ~12 MiB" />
    <img src="https://img.shields.io/badge/Protocol-ACP%20%2F%20JSONL-6366F1?style=flat-square" alt="ACP" />
  </p>
</div>

---

## 简介

**Atelier** 是一套轻量级自托管远程多智能体控制台，适用于各类 **Linux 服务器 / VPS（空载内存仅约 12 MiB，1 核 2G 起步即可流畅运行）** 与 **本地 Windows 电脑、手机浏览器（PWA）** 的协同工作流：

* 在 VPS 上统一调度 **Codex CLI、Gemini CLI、DeepSeek Harness (`dsh`)、OpenCode** 等官方 CLI；
* 支持 **单 CLI 执行**、**C-1 动态总管调度** 与 **C-2 YAML SOP 接力流水线**；
* 通过轻量本地代理 `atelier-agent.exe` 打通 **VPS ↔ Windows 受控双向文件桥**（白名单隔离、零远程命令执行、写前自动备份、离线队列补拉）；
* 内置 **飞书 / 企业微信 / Bark** 多选通知，配合 Passkey 无密码登录，手机随时随地派活、审批与验收交付。

---

## 界面预览

### 工作台：多智能体接力时间线与工作区文件
| 接力时间线与任务主工作区 | 工作区文件与 Windows 交付入口 |
| :---: | :---: |
| ![工作台接力时间线](docs/screenshots/workspace-timeline.png) | ![工作区文件与交付](docs/screenshots/workspace-files.png) |

### 连接中心与工坊编排
| 四大官方 CLI 统一登录面板 | 工坊角色与 YAML 模板编排 |
| :---: | :---: |
| ![官方 CLI 登录面板](docs/screenshots/cli-hub.png) | ![角色与工作流编排](docs/screenshots/role-editor.png) |

---

## 技术栈

| 层级 | 技术选型 | 说明 |
| :--- | :--- | :--- |
| **服务端 (`atelier-hub`)** | Go 1.25+、单二进制 `//go:embed` | 零外部中间件依赖，Linux 非 `root` 空载内存约 **12 MiB** |
| **存储与加密** | SQLite（`modernc.org/sqlite`，WAL 模式）、AES-256-GCM、HMAC 哈希链 | 凭据静态加密落盘，审计日志支持防篡改校验（`audit-verify`） |
| **身份认证与边缘安全** | WebAuthn Passkey（`go-webauthn`）、Argon2id + 防重放 TOTP、Caddy TLS 1.3 | 拒绝 IP 直连、强制同源防 CSWSH、HTTP 慢连接与请求体内存限流 |
| **CLI 协议与隔离** | ACP（JSON-RPC 2.0 over stdio）、Stream-JSON、Bubblewrap 沙箱、Linux PGID | 统一原生驱动 Codex / Gemini / `dsh` / OpenCode，按需冷启 + 并发槽位与内存水位保护 |
| **Windows 客户端 (`atelier-agent`)** | Go、Ed25519 设备挑战认证、Windows DPAPI、Zstandard 分块传输 | 零 RCE 红线、防路径穿越与 Junction 逃逸、2 MiB / 512 KiB 断点续传、离线队列 |
| **前端控制台 (`web/`)** | React 19、TypeScript、Tailwind CSS v4、Vite 7、PWA | 移动端优先 4 主区架构，自动跟随系统深浅色（支持手动切换暗夜 / 羊皮纸） |
| **通知中心** | 飞书卡片 Webhook、企业微信 Markdown Webhook、Bark / 通用 Webhook | 支持多选并存与出站防 DNS Rebinding SSRF 校验 |

---

## 系统架构

```text
手机 / 电脑浏览器 (PWA)  ──HTTPS/WSS 443──▶  Caddy (TLS 1.3)
                                                │
                                       Linux 服务器 / VPS
                                   atelier-hub (Go + SQLite)
                                  ├─ 并发槽位调度 (可配并发与内存保护)
                                  ├─ 官方 CLI (Codex / Gemini / dsh / OpenCode)
                                  ├─ 通知中心 (飞书 / 企微 / Bark)
                                  └─ 受控文件桥 (/ws/agent)
                                                ▲
                                    主动出站 WSS + Ed25519
                                                │
                                   本地 Windows 电脑
                                   atelier-agent.exe
                                   (白名单 / 写前备份 / 软删 / 离线补拉)
```

---

## 快速部署

### 1. Linux VPS 一行命令安装（Ubuntu / Debian）

将域名 A 记录解析至 VPS 公网 IP 并放行 **TCP 443**，在 VPS 上执行：

```bash
curl -fsSL https://raw.githubusercontent.com/MIU-MA/atelier/main/deploy/install-vps.sh | sudo bash -s -- atelier.example.com
```

> 也支持从 [GitHub Releases](https://github.com/MIU-MA/atelier/releases) 下载 `atelier-vps-bundle-amd64.tar.gz` 离线包，解压后运行 `sudo bash install-vps.sh atelier.example.com`。

安装脚本会自动完成：安装 Caddy 与 Bubblewrap → 不足 1 GB 自动补齐 2 GB Swap → 创建无 `sudo` 用户 `atelier` → 写入 `Caddyfile` 与 `systemd` 内存上限配置 → 首次执行 `atelier-hub init` 打印一次性随机密码与 TOTP URI → 启动服务。

### 2. 接入官方 CLI 与手机通知

1. 在 VPS 上安装需要使用的官方 CLI（Codex / Gemini / `dsh` / OpenCode）至 `/usr/local/bin`；
2. 打开 `https://atelier.example.com`，首次使用密码 + 动态口令登录后绑定 **Passkey**；
3. 在 **「连接 → 官方 CLI 工匠」** 完成探活与原生登录（设备码 / 授权码 / 浏览器回调回放 / API Key）；
4. 在 **「系统 → 槽位与通知」** 按需启用飞书 / 企业微信 / Bark 推送。

### 3. Windows 本地代理 30 秒交互式配置

从 [GitHub Releases](https://github.com/MIU-MA/atelier/releases) 下载 `atelier-agent-windows-amd64.exe`（重命名为 `atelier-agent.exe` 放入 `bin/`），在网页 **「连接 → Windows 电脑」** 生成配对码后，运行交互向导：

```powershell
.\deploy\setup-windows.ps1
```

向导自动创建白名单目录与 `%USERPROFILE%\.atelier\agent.yaml`、完成 Ed25519 + DPAPI 配对，并支持一键注册 Windows 开机静默自启。

---

## 日常使用

* **创建与编排任务**：在 **「工作台」** 点击「+ 新建」，支持单 CLI、**C-1 动态总管调度**（自动生成 `.atelier/plan.json` 并支持固化为模板）与 **C-2 YAML 工作流**。
* **双向文件传输**：
  * **推送至 VPS**：在 Windows 执行 `atelier-agent.exe -config $env:USERPROFILE\.atelier\agent.yaml push D:\项目目录 --task <TASK_ID>`，或直接在手机端 **「连接 → Windows 电脑 → 浏览白名单」** 隔空拉取；
  * **安全回传本地**：任务完成后点击 **「审阅并回传 Windows」**，支持落盘至**独立收件箱**或**项目增量回写**（覆盖前自动备份到 `.atelier-backup/`，移除文件进 `.atelier-trash/`，电脑关机时自动暂存队列、上线补拉）。

---

## 从源码构建

环境要求：Go 1.25+、Node.js 22+。

```bash
npm --prefix web ci && npm --prefix web run build
go test ./... && go vet ./...
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o bin/atelier-hub ./cmd/atelier-hub
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -o bin/atelier-agent.exe ./cmd/atelier-agent
```

详细架构、安全边界与接口契约请参阅 [`docs/SDD.md`](docs/SDD.md)。
