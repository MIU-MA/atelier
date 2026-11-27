# AGENTS.md — Atelier 开发规范与工程红线

本项目为 **Atelier**（海外 1C2G VPS 远程多智能体协作与 Windows 受控双向文件桥平台）。
在编写任何代码前，请务必先完整阅读 [`docs/SDD.md`](docs/SDD.md)。

---

## 1. 技术栈与架构约束（严格遵守）

* **后端与本地客户端**：Go（推荐 Go 1.23+），纯 Go 或 CGO-free SQLite 驱动（推荐 `modernc.org/sqlite`，确保在 Linux VPS 与 Windows 间零依赖交叉编译）。
* **数据库**：仅使用内置 SQLite（强制开启 `PRAGMA journal_mode=WAL;` 与 `PRAGMA foreign_keys=ON;`）。**严禁引入 PostgreSQL、Redis、RabbitMQ 或 Docker 强依赖。**
* **前端**：React + TypeScript + Tailwind CSS（置于 `web/`），构建产物通过 `//go:embed` 内嵌至 `atelier-hub` 单二进制中，移动端优先（PWA 友好）。
* **双二进制输出**：
  * `cmd/atelier-hub`：运行于海外 Linux 1C2G VPS。
  * `cmd/atelier-agent`：运行于本地 Windows 10/11（优先保证 Windows 体验与安全边界）。

---

## 2. 不可妥协的安全与合规红线

1. **严禁做订阅转 API 违约转发 & 无头登录安全红线**：
   * 绝不允许提取、改写、池化或代理转发任何官方订阅（ChatGPT / Google / Claude 等）的 OAuth Token。
   * 所有官方 CLI 必须走原生登录流程，由 CLI 自身落盘凭据（`0700 / 0600`）：
     * Codex CLI 优先使用 `codex login --device-auth`，兼容标准登录兜底；
     * Gemini CLI 等浏览器回调型 OAuth 采用自定义 `BROWSER` 捕获脚本 + **Loopback Callback 回放**；
     * **Loopback Replay 强制防 SSRF**：提交的回调 URL 必须严格校验 `scheme == http`、`host` 仅限 `localhost`/`127.0.0.1`、`port` 严格等于当前 `auth_session_id` 捕获的监听端口，且向 `127.0.0.1:<port>` 回放时禁用 HTTP 重定向跟随，登录会话超时（5 分钟）强制回收子进程组。
2. **Windows 本地代理零 RCE 与路径安全硬边界（`internal/winfs`）**：
   * **零 RCE 红线**：`atelier-agent.exe` 在 Phase 1~2 严禁暴露任何远程执行命令/脚本接口，仅做受控文件操作。
   * 白名单根目录仅能从本地 `agent.yaml` 读取，**绝不允许任何远端 API 或 WSS 消息修改白名单**；启动时自动拒绝危险根目录（盘符根如 `C:\` / `D:\`、`C:\Windows`、`Program Files*`、`%USERPROFILE%` 主目录根、桌面、Startup 及 `.ssh`）。
   * 必须硬拒绝 UNC 路径（`\\server\share`）、设备前缀（`\\?\`、`\\.\`）、Windows 保留文件名（`CON`/`NUL`/`PRN`/`AUX`/`COM1-9`/`LPT1-9`）、含 `..` 路径段与跨盘符路径。
   * 所有读写前必须经过 `filepath.Clean` + `filepath.EvalSymlinks`（或逐级解析最近已存在父目录）并按 Windows 大小写不敏感规则校验仍处于 `allowed_roots` 之内。
   * 严禁远端永久删除本地文件（一律移入 `.atelier-trash/<timestamp>/`）；覆盖任何本地既有文件前必须先备份至 `.atelier-backup/<timestamp>/`。
3. **VPS 最小权限与凭据隔离**：
   * 部署脚本与服务单元严禁使用 `root` 运行；`deploy/Caddyfile` 必须配置拒绝直接 IP 访问，仅放行绑定域名。
   * 拉起某 Harness 子进程时，只注入最小必需环境变量，禁止将其他 Harness 的密钥或 Hub 主密钥泄漏到子进程环境。
   * 存入 SQLite 的 API Key、Webhook URL、TOTP 密钥必须经 AES-256-GCM 加密；会话令牌与配对令牌在数据库中仅存哈希值。
4. **公网鉴权、HTTP 边缘防护与设备零信任**：
   * 首次启动必须生成一次性 **256-bit 随机引导 Token**（用完即焚，禁止预设默认弱密码），引导绑定 Passkey（WebAuthn）与强密码（Argon2id）+ TOTP 兜底，且必须具备登录速率限制。
   * HTTP 服务端必须显式设置 `ReadHeaderTimeout`（10s）、`MaxHeaderBytes`（64 KiB）以及严格的请求体大小上限（普通 JSON API 1 MiB、分块接口 4 MiB），防止 Slowloris 与大包打爆 1C2G 内存。
   * 严禁配置 `Access-Control-Allow-Origin: *`；`/ws/ui` 握手与写接口必须严格校验 `Origin` 同源（防 CSWSH / CSRF）。
   * 所有出站通知 Webhook 强制 `https://` 并在建连前校验解析后 IP 拒绝内网/回环/云元数据地址（`169.254.169.254` 等，防 SSRF 与 DNS Rebinding）。
   * `/ws/agent` 与 `/ws/ui` 建连后必须在 **10 秒内**完成鉴权 / Ed25519 挑战-响应验签，超时即断联且鉴权前丢弃所有业务帧；支持 Web 端一键吊销设备并立即断联。

---

## 3. 1C2G 内存与跨境网络铁律

* **并发槽位控制**：默认最大活跃 CLI 子进程数为 `1`，允许在 Web 设置页配置上限为 `2`。禁止让多个 CLI 进程无限常驻；每个步骤结束后持久化 `cli_session_id` 并释放进程。
* **进程组清理**：在 Linux 上必须以独立进程组（`Setpgid: true`）拉起 CLI，超时或取消时终止整个进程组（`SIGTERM` → `SIGKILL`），防止僵尸/孤儿进程吃光 2G 内存。
* **流式分块传输**：所有文件上传、下载与分块校验必须流式落盘（默认 2 MiB 分块 + SHA-256 + 临时文件 `*.atelier.part` 校验后原子替换），严禁将整个文件一次性读入内存。

---

## 4. 开发与验收工作流

请严格按照 `docs/SDD.md` 第 9 节分阶段推进，不要一次性跨阶段堆砌半成品：

1. **优先完成 Phase 1（MVP 闭环）**：
   * `atelier-hub` 骨架 + SQLite 迁移 + 安全鉴权（Passkey / 密码+TOTP）+ 审计日志
   * 槽位调度器 + 通用 ACP/Stream-JSON 引擎 + `Codex CLI` & `Gemini CLI` 适配器与统一登录面板
   * 移动端优先 Web/PWA + 基础文件直传下载 + 飞书 / 企业微信 / Bark 多选通知中心
2. **随后推进 Phase 2（双向文件桥 + 模式 C 多智能体协作）**：
   * `atelier-agent.exe`（Windows 白名单安全模块、Ed25519 配对、分块断点续传、隔空取物、Diff 审阅后带备份回写、离线队列）
   * 补齐 `DeepSeek Harness (dsh)` 与 `OpenCode` 适配器
   * 模式 C 编排引擎（动态主控 + YAML SOP 模板 + 异构审查回退 + 审批门禁）
3. **测试要求**：
   * 每完成一个子模块，必须编写并运行对应单元测试（尤其覆盖：`internal/winfs` 路径穿越与软链接攻击、`internal/harness` Loopback Replay SSRF 防护、`internal/filebridge` 分块断点续传与哈希校验、`internal/scheduler` 槽位限流与超时强杀、`internal/orchestrator` 状态机流转与回退次数熔断、`internal/crypto` 加密与 Ed25519 验签）。
   * 提交或交付里程碑前，确保 `go test ./...` 与前端 `npm run build` 全部通过，并验证交叉编译命令可用：
     * Linux VPS Hub：`GOOS=linux GOARCH=amd64 go build ./cmd/atelier-hub`
     * Windows Agent：`GOOS=windows GOARCH=amd64 go build ./cmd/atelier-agent`
