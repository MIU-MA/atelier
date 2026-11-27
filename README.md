# Atelier · 像素风远程多智能体工坊

> 把 **Codex CLI、Gemini CLI、DeepSeek Harness (`dsh`)、OpenCode** 放进一台海外 1 核 2G VPS 里，手机打开像素风网页随时派活、看接力、点审批，再把成品安全同步回本地 Windows 电脑。

---

## 核心特性

* **超轻 1C2G 架构**：Go 单二进制 `atelier-hub`（空载约 **12 MiB**）内嵌 SQLite WAL 与像素风 PWA，零 Redis / PostgreSQL / Docker 依赖；默认 1 并发槽位（可调至 2），低内存自动排队防 OOM。
* **四大官方 CLI 统一接入**：走原生登录流程（不搞违约 `sub2api` 转发），支持 Codex 设备码、Gemini 授权码、浏览器回调回放（防 SSRF）与 AES-256-GCM 密钥保险箱。
* **多智能体分工接力（模式 C）**：同时支持 **C-1 动态总管调度**（自动拆解 `.atelier/plan.json` 接力执行，跑顺一键存模板）与 **C-2 YAML SOP 流水线**（规划 → 实现 → 交叉审查打回 → 人工交付门禁）。
* **Windows 受控双向文件桥**：本地轻量 `atelier-agent.exe`（零远程命令执行接口、DPAPI 密钥保护、硬白名单防穿越），支持增量推送、手机隔空浏览本地取物、Diff 审阅后写前自动备份回写（`.atelier-backup/` + `.atelier-trash/`）及离线队列自动补拉。
* **国内手机实时提醒**：内置 **飞书 / 企业微信 / Bark（含通用 Webhook）** 多选推送。

---

## 极简上手（2 分钟装完）

### 第 1 步：海外 Linux VPS 一行命令安装（Ubuntu / Debian）

先将你的域名 A 记录指向 VPS 公网 IP，并在安全组放行 **TCP 443**，然后直接在 VPS 上执行：

```bash
curl -fsSL https://raw.githubusercontent.com/MIU-MA/atelier/main/deploy/install-vps.sh | sudo bash -s -- atelier.你的域名.com
```

> **离线包部署同样支持**：如果不想在 VPS 上直连 GitHub，也可以上传 `atelier-vps-bundle.tar.gz` 后执行 `tar -xzf atelier-vps-bundle.tar.gz && cd vps-bundle && sudo bash install-vps.sh atelier.你的域名.com`。

脚本会自动装好 **Caddy（自动 TLS 1.3）+ Bubblewrap + 2 GB Swap（按需）+ 非 `root` `atelier` 用户 + systemd 服务**，并在首次运行时打印**一次性随机密码**与 **TOTP 动态口令 URI**。用浏览器打开 `https://atelier.你的域名.com` 登录后，建议立刻绑定手机 **Passkey**。

---

### 第 2 步：在网页接入官方 CLI 与手机通知

1. 在 VPS 上安装你常用的官方 CLI（Codex / Gemini / `dsh` / OpenCode）到 `/usr/local/bin`；
2. 打开网页 **「连接 → 官方 CLI 工匠」**，点击「探活」并完成官方登录或录入 API Key；
3. 打开 **「系统 → 槽位与通知」**，勾选飞书 / 企业微信 / Bark 填好 Webhook 并点「测试」。

---

### 第 3 步：Windows 电脑 30 秒交互式接入（免手写 YAML）

在网页 **「连接 → Windows 电脑」** 点「生成配对码」，然后在本机 PowerShell 运行向导脚本（只需按提示填域名、工作目录与配对码）：

```powershell
.\deploy\setup-windows.ps1
```

向导会自动创建本地白名单目录与 `agent.yaml`、完成 Ed25519 + DPAPI 配对、可选注册 Windows 开机静默自启，并立即上线。

---

## 日常怎么用？

* **发任务**：在 **「工作台」** 点「+ 新建」，可选「单 CLI」「C-1 动态调度」或「C-2 YAML 模板」。
* **传本地文件上去**：电脑端跑 `atelier-agent.exe push D:\项目目录 --task <TASK_ID>`，或者出门在外直接用手机进 **「连接 → Windows 电脑 → 浏览白名单」** 隔空拉取。
* **拿回成品**：任务完成后，在工作台点 **「审阅并回传 Windows」**，选「独立收件箱」或「项目增量回写」（覆盖必备份、删除进软删箱；电脑关机先排队，开机自动落盘）。

---

## 常见问题

* **香港 VPS 能用吗？**
  Hub 本体、国内超低延迟直连、Windows 文件桥、通知推送和 **DeepSeek (`dsh`)** 均可直接使用；但 **OpenAI（Codex CLI）** 与 **Google AI Studio 直连 API** 对香港机房 IP 常有地区封锁（消费端 Gemini 网页虽已在香港开放，机房段仍可能受限），部署后在网页点一次「探活」即可实测确认。主力跑 Codex / Gemini 建议选新加坡、日本或美国 VPS。
* **安全性怎么保障？**
  Caddy 拒 IP 直连并强制 TLS 1.3；登录支持 Passkey + Argon2id / 防重放 TOTP + 同源校验防 CSWSH；Windows 代理严禁远程命令执行（No-RCE）且支持手机一键吊销；全链路写入防篡改哈希审计链（`atelier-hub audit-verify -state /var/lib/atelier`）。

---

## 从源码自行构建

环境要求：Go 1.25+、Node.js 22+。

```bash
npm --prefix web ci && npm --prefix web run build
go test ./... && go vet ./...
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o bin/atelier-hub ./cmd/atelier-hub
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -o bin/atelier-agent.exe ./cmd/atelier-agent
```

完整架构与协议契约见 [`docs/SDD.md`](docs/SDD.md)。
