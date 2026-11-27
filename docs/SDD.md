# Atelier — 软件设计文档（SDD v1.0 定稿）

> **项目名称**：**Atelier**（法语：私人工坊）  
> **定位**：面向个人高安全自用的远程多智能体协作与受控双向文件桥平台。部署于海外 1 核 2G VPS，支持中国大陆直连控制，在海外原生编排官方 CLI 智能体接力协作，并安全打通与本地 Windows 电脑的双向文件流转。  
> **目标受众**：本规范直接用于 Spec-Driven Development（SDD），可直接交由 Codex / 工程师按 Phase 1 → Phase 2 → Phase 3 逐阶段编码与验收。

---

## 1. 背景、目标与硬性约束

### 1.1 核心目标
1. **稳定利用海外网络与官方订阅**：在海外 VPS 上原生运行官方 CLI 智能体（首批支持 **Codex CLI、Gemini CLI、DeepSeek Harness (`dsh`)、OpenCode**，预留 Claude Code 等扩展位），通过统一 Web 面板完成官方原生登录授权、健康探测与调度。
2. **中国大陆直连远程控制**：手机与电脑通过 443 端口 HTTPS / WSS 直连，以移动端优先的响应式 Web（PWA）实现发任务、看流式进度、高危审批、审阅 Diff 与管理文件；配套国内高频多选通知推送形成异步闭环。
3. **异构多智能体分工接力（模式 C）**：结合 2025~2026 年异构编排与产物驱动实践，同时支持 **动态主控调度（Orchestrator-Worker）** 与 **可复用 SOP 模板（Workflow）**，让不同 CLI 发挥各自长处并通过共享工作区文件交接。
4. **安全可控的双向文件桥（Windows 优先）**：打通本地 Windows 电脑、手机与海外 VPS 之间的文件双向流转——支持本地增量推送、手机远程浏览本地白名单“隔空取物”、审阅 Diff 后带强制备份安全回写，以及电脑关机时的离线暂存队列。

### 1.2 明确的非目标（Non-Goals）
* **不从零重写底层代码智能体循环**：直接编排官方维护的成熟 CLI Harness。
* **严禁实现订阅转 API 违约转发（如 `sub2api` 类代理）**：绝不提取、改写、池化或转发个人包月订阅的 OAuth Token，避免触发上游风控导致账号永封。
* **不做全盘实时双向网盘**：不复刻 Syncthing 式的全目录无差别实时镜像同步，避免 1C2G 负载过载与静默覆盖冲突。
* **不做多租户 SaaS**：首版专注个人单用户极简高安全自用，不引入外部 PostgreSQL / Redis / RabbitMQ / Docker Swarm 等重型依赖。

### 1.3 运行环境与资源约束

| 维度 | 约束条件 | 架构硬策略 |
| :--- | :--- | :--- |
| **VPS 规格** | 海外 1 vCPU / 2 GB RAM（Linux） | Go 单二进制（`atelier-hub`）+ SQLite（WAL），控制面常驻内存 < 60 MB；CLI 按需冷启，**默认并发槽位 = 1（面板可手动调至 2）**，配 2~4 GB SSD Swap 兜底 |
| **本地客户端** | Windows（首版聚焦 Windows 10/11） | Go 单二进制（`atelier-agent.exe`），严格实现 Windows 盘符/UNC/大小写/软链接白名单防穿越校验，支持控制台或后台自启运行 |
| **网络环境** | 中国大陆直连海外 VPS | 全链路统一走 443 端口 HTTPS（TLS 1.3）+ WSS；文件传输强制分块、SHA-256 去重与断点续传；架构透明兼容前置反代/优选线路 |
| **前端形态** | 手机浏览器（PWA）+ 电脑浏览器 | React + TypeScript + Tailwind 构建产物经 `//go:embed` 打入 `atelier-hub` 单二进制；Phase 3 桌面端可用 Wails、移动端可用 Capacitor 无缝封装 |
| **安全等级** | 公网可达 + 控制本地 Windows 文件 | Passkey（WebAuthn）主鉴权 + 密码配 TOTP 兜底、Ed25519 设备独立密钥可一键吊销、本地硬白名单、防删除与写前强制备份、VPS 非 `root` 隔离 |

---

## 2. 总体系统架构

### 2.1 系统拓扑图

```mermaid
flowchart TB
    subgraph ClientSide["用户端 - 中国大陆直连"]
        Phone["手机浏览器 / PWA\n审批 / 发任务 / 预览 / 远程取物"]
        DesktopWeb["电脑浏览器\n登录面板 / Diff 审阅 / 工作流管理"]
        LocalAgent["atelier-agent.exe - Windows 轻量客户端\n白名单路径校验 / 增量分块传输 / 写前备份回写"]
        LocalFS["本地 Windows 白名单目录\nAtelierBox 与已注册项目目录"]
        LocalAgent <--> LocalFS
    end

    subgraph VPS["海外 1C2G VPS - 非 root 专用用户 atelier 运行"]
        Caddy["Caddy 反向代理\nHTTPS TLS 1.3 / WSS 443"]

        subgraph GoHub["atelier-hub - Go 单二进制含内嵌 Web"]
            API["Auth / REST / WSS Gateway\nPasskey + TOTP + Ed25519 设备鉴权"]
            Orch["模式 C 多智能体编排引擎\n动态主控 + YAML SOP + 审批门禁"]
            SlotMgr["1C2G 槽位与内存管理器\n默认并发 = 1 / 可配 = 2 / 进程组回收"]
            FileBridge["受控双向文件桥\nCAS 分块缓存 / 离线队列 / Diff 生成"]
            Notifier["多选通知分发器\n飞书 / 企业微信 / Bark"]
            Adapter["统一 Harness 适配层\nACP JSON-RPC 优先 / Stream-JSON / PTY 兜底"]
        end

        DB[("SQLite WAL\n任务 / 会话 / 同步队列 / 审计日志")]
        Workspaces["VPS 共享任务工作区\nworkspaces/task_id/input & work & output"]

        subgraph CLIs["按需冷启的官方 CLI 子进程"]
            Codex["Codex CLI\nRust / exec & app-server & ACP"]
            Gemini["Gemini CLI\nstream-json & ACP"]
            DSH["DeepSeek Harness\ndsh --profile acp"]
            OpenCode["OpenCode\nopencode acp"]
        end
    end

    subgraph External["外部服务"]
        Vendors["官方模型服务\nOpenAI / Google / DeepSeek 等"]
        IM["通知渠道\n飞书 / 企业微信 / Bark"]
    end

    Phone <-->|"HTTPS / WSS 443"| Caddy
    DesktopWeb <-->|"HTTPS / WSS 443"| Caddy
    LocalAgent <-->|"主动出站 WSS 加密隧道"| Caddy
    Caddy <--> API
    API <--> Orch
    API <--> FileBridge
    Orch <--> SlotMgr
    Orch <--> Notifier
    SlotMgr <--> Adapter
    Adapter <--> CLIs
    CLIs <--> Workspaces
    FileBridge <--> Workspaces
    GoHub <--> DB
    CLIs <-->|"原生官方登录态直连"| Vendors
    Notifier -->|"Webhook / Push"| IM
```

### 2.2 1C2G VPS 内存预算规划

| 组件 | 预计常驻 / 峰值内存 | 管控策略 |
| :--- | :--- | :--- |
| Linux 系统 + `sshd` + `Caddy` | ~200 - 250 MB | 关闭无用系统服务，不安装重型中间件 |
| `atelier-hub`（Go + SQLite） | ~35 - 60 MB | 文件分块流式读写磁盘，禁止将大文件全量读入内存 |
| 活跃 CLI 子进程（默认槽位 = 1，可配 = 2） | ~150 - 700 MB | 逻辑多角色、物理按需冷启；单轮结束持久化 Session ID 并退出释放内存 |
| 智能体调用的构建 / 测试子进程 | ~200 - 500 MB | `systemd` 配置 `MemoryHigh=1600M`、`MemoryMax=1850M`，超时强杀整个进程组（PGID） |
| SSD Swap 缓冲 | 2 - 4 GB | 仅作瞬时峰值防 OOM 兜底，设置 `vm.swappiness=20` |

---

## 3. 多 Harness 接入与统一登录调度面板

### 3.1 首批支持 Harness 适配矩阵

| Harness | 阶段 | 推荐接入协议 | 官方认证机制 | 会话恢复能力 | 异构分工推荐定位 |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **Codex CLI** | Phase 1（P0） | `codex exec --json` / `app-server` / ACP | 官方 ChatGPT 订阅 OAuth 或 API Key | 支持 Thread / Session 恢复 | 代码实现、重构、精准修 Bug（Rust 编写，1C2G 下内存表现极佳） |
| **Gemini CLI** | Phase 1（P0） | `-p --output-format stream-json` / ACP | 官方 Google 账号 OAuth 或 API Key | 支持 Session 恢复 | 长上下文资料调研、方案规划、多文件汇总与文档撰写 |
| **DeepSeek Harness (`dsh`)** | Phase 2（P1） | `dsh --profile acp` / `dsh headless` | 官方配置 / API 凭据（`$DSH_HOME`） | 原生支持持久化会话 | 推理审查、中文技术文档、低成本日常任务 |
| **OpenCode** | Phase 2（P1 备选） | `opencode acp` / Headless JSON | 多模型 Provider / API Key 凭据 | 支持会话恢复 | `dsh` 不可用或接入其他开源/聚合模型时的通用底座 |
| **Claude Code** | Phase 3（预留） | `claude -p --output-format stream-json` / ACP | 官方 Claude 订阅 OAuth 或 API Key | 支持 `--resume` 恢复 | 后续补充订阅后即插即用 |

### 3.2 统一 `HarnessAdapter` Go 接口契约

```go
package harness

import "context"

type EventType string

const (
	EventInit               EventType = "init"
	EventThoughtChunk       EventType = "thought_chunk"
	EventMessageChunk       EventType = "message_chunk"
	EventToolCall           EventType = "tool_call"
	EventToolResult         EventType = "tool_result"
	EventPermissionRequest  EventType = "permission_request"
	EventError              EventType = "error"
	EventCompleted          EventType = "completed"
)

type AgentEvent struct {
	RunID     string         `json:"run_id"`
	Type      EventType      `json:"type"`
	Text      string         `json:"text,omitempty"`
	SessionID string         `json:"session_id,omitempty"`
	ToolName  string         `json:"tool_name,omitempty"`
	Payload   map[string]any `json:"payload,omitempty"`
	Timestamp int64          `json:"timestamp"`
}

type HarnessStatus struct {
	ID         string `json:"id"`
	Installed  bool   `json:"installed"`
	Version    string `json:"version"`
	AuthState  string `json:"auth_state"` // "authenticated" | "unauthenticated" | "expired" | "unknown"
	BinaryPath string `json:"binary_path"`
	Detail     string `json:"detail,omitempty"`
}

type AuthChallenge struct {
	AuthSessionID string `json:"auth_session_id"`
	Mode          string `json:"mode"` // "device_code" | "loopback_callback" | "api_key"
	URL           string `json:"url,omitempty"`
	UserCode      string `json:"user_code,omitempty"`
	CallbackPort  int    `json:"callback_port,omitempty"` // 仅 loopback_callback 模式内部校验与提示用
	Instructions  string `json:"instructions"`
	NeedsInput    bool   `json:"needs_input"`
	ExpiresAt     int64  `json:"expires_at"`
}

type AuthSessionStatus struct {
	AuthSessionID string `json:"auth_session_id"`
	State         string `json:"state"` // "pending" | "succeeded" | "failed" | "expired"
	Message       string `json:"message,omitempty"`
}

type TurnRequest struct {
	RunID            string
	WorkDir          string
	Prompt           string
	SystemPrompt     string
	ResumeSessionID  string
	Model            string
	PermissionPolicy string // "strict" | "workspace_write" | "read_only"
	TimeoutSec       int
	EnvOverlay       map[string]string
}

type PermissionDecision struct {
	Approved bool   `json:"approved"`
	Reason   string `json:"reason,omitempty"`
}

type HarnessAdapter interface {
	ID() string
	Probe(ctx context.Context) (HarnessStatus, error)
	StartAuth(ctx context.Context) (AuthChallenge, error)
	SubmitAuthInput(ctx context.Context, authSessionID string, input string) error
	PollAuthStatus(ctx context.Context, authSessionID string) (AuthSessionStatus, error)
	CancelAuth(ctx context.Context, authSessionID string) error
	RunTurn(ctx context.Context, req TurnRequest) (<-chan AgentEvent, error)
	RespondPermission(ctx context.Context, reqID string, decision PermissionDecision) error
	Cancel(ctx context.Context, runID string) error
}
```

### 3.3 无头海外 VPS 统一官方登录机制与并发槽位管理

为解决海外无桌面环境（Headless Linux VPS）下各类官方 CLI 的登录痛点，同时 **100% 合规不碰 Token、不依赖手动 SSH 端口转发**，登录面板按以下三种模式统一驱动：

1. **模式 A：Device Code 原生无头认证（Codex CLI 主方案）**
   * `atelier-hub` 在受控子进程中执行 `codex login --device-auth`。
   * 正则提取终端输出的官方验证地址（如 `https://auth.openai.com/codex/device`）与一次性短码（User Code）展示在 Web 面板，用户无需回填输入（`NeedsInput=false`）。
   * 用户在浏览器打开官方网址输入短码并确认授权后，VPS 侧 `codex` 自动完成轮询并将官方凭据落盘于 `~/.codex/auth.json`（强制 `0600` 权限）；前端通过 `PollAuthStatus` 自动感知成功。
   * *注*：若账号未开启 Device Code 登录，允许用户在面板切换为模式 B（标准 `codex login` 兜底）。

2. **模式 B：浏览器 URL 捕获 + 本机 Loopback Callback 回放（Gemini CLI 主方案 & 标准 OAuth 兜底）**
   * **URL 捕获**：启动需要浏览器回调的 CLI 登录流程（如 `gemini` `/auth` 或标准 `codex login`）时，`atelier-hub` 为子进程注入自定义 `BROWSER` 捕获脚本（将 CLI 试图拉起浏览器打开的 URL 写入临时 FIFO/管道而非真正启动浏览器）。
   * **解析回调端口**：从捕获的官方 OAuth URL 的 `redirect_uri` 查询参数中解析并锁定本次临时回调端口（例如 Gemini 的动态端口或 Codex 的 `1455`），绑定至内存中的 `auth_session_id`（TTL 默认 5 分钟，超时强杀子进程组）。
   * **用户完成官方授权并回填**：用户在自己浏览器打开该官方授权 URL 完成登录；浏览器跳转至 `http://localhost:<port>/...` 显示“无法连接”（属预期行为）后，用户复制浏览器地址栏完整回调 URL 粘贴到 Atelier 面板提交（`SubmitAuthInput`）。
   * **严格防 SSRF 的本机回放（Loopback Replay）**：
     * 后端解析用户提交的 URL，执行以下硬校验（任一失败直接拒绝）：
       1. `Scheme` 必须严格为 `http`；
       2. `Hostname()` 必须严格为 `localhost` 或 `127.0.0.1`；
       3. `Port()` 必须**严格等于**该 `auth_session_id` 创建时捕获并记录的 `CallbackPort`；
       4. 发起本机请求时显式绑定目标为 `127.0.0.1:<CallbackPort>` 并**禁用 HTTP 重定向跟随（`CheckRedirect` 直接阻断）**，超时 10 秒。
     * 校验通过后，由 VPS 本机向 CLI 的临时监听端口发一次 GET 请求（若对应 CLI 版本原生支持在终端直接粘贴授权码/回调 URL，则直接写入 PTY stdin）。
     * 等待中的官方 CLI 收到本机回调后，自行向官方服务器换取 Token 并原样落盘（如 `~/.gemini/oauth_creds.json`，权限 `0600`）。Atelier 全程不解析、不存储、不代理转发任何官方 OAuth Token。

3. **模式 C：API Key 加密保险箱（`dsh` / `opencode` / 按量模式）**
   * 面板录入 API Key 或 Provider 配置，经 **AES-256-GCM** 加密存入 SQLite（主密钥放 VPS 独立 `0600` 文件），仅在拉起对应子进程时按最小集注入环境变量。

4. **网络边界与过期自动提醒**
   * 日常任务调度、审批与文件传输均由中国大陆直连海外 VPS 完成，无需客户端代理；仅在首次登录或 OAuth 过期重登的数十秒内，执行官方网页授权的浏览器需能访问 `auth.openai.com` / `accounts.google.com`。
   * 后台定时运行轻量 `Probe` 探活；一旦检测到某 Harness 登录失效（`expired`），立即经通知中心推送 `harness_auth_expired` 提醒。

5. **1C2G 并发槽位管理（Slot Limiter）**
   * 全局维护带权信号量 `max_slots`（默认值 `1`，管理员可在 Web 设置页手动调整为 `1` 或 `2`）。
   * 当可用物理内存低于阈值（如 `< 250 MB`）时，自动拒绝新槽位进入并排队等待，同时在面板标黄告警。
   * 子进程统一使用独立进程组（Unix `Setpgid: true`），取消或超时时向 `-pgid` 发送 `SIGTERM` → 等待 5 秒 → `SIGKILL`，彻底防止孤儿进程驻留内存。

---

## 4. 多智能体协作编排引擎（模式 C）

### 4.1 协作核心原则
1. **共享工作区产物驱动（Artifact-Driven）**：角色之间不互相灌输整段聊天记录，而是约定在 `workspaces/<task_id>/work/.atelier/` 下读写标准交接文件（如 `plan.md`、`handoff_<step>.md`、`review.json`），大幅压低 Token 消耗与幻觉漂移。
2. **上下文隔离与按需接力**：每个角色独立会话（通过 `task_runs.cli_session_id` 持久化），完成本步后即释放进程，下一轮需要返工时再通过 Resume 唤醒。
3. **强制客观校验（防回音室效应）**：写码或生成类流程末尾优先引入异构 CLI 交叉审查（如 Codex 写码 + Gemini/`dsh` 审查）或真实命令执行反馈（测试脚本/编译结果）。

### 4.2 双模式融合规范
* **模式 C-1：动态主控调度（Orchestrator-Worker）**
  * 用户提交自由需求 → 编排器唤醒“总管角色（默认绑定 Gemini CLI 或用户自选 Harness）”，要求其基于工作区现状输出符合 Schema 的 `plan.json`（包含子步骤列表、目标角色、输入输出文件清单、预期验收标准）。
  * 编排器按 `plan.json` 依次申请槽位唤醒对应角色执行，并将每步压缩摘要与产物路径回传总管，由总管决定继续、返工或完结。
* **模式 C-2：可复用 SOP 模板（YAML Workflow）**
  * 支持将预设流程或跑顺的动态计划保存为 YAML 模板，格式示例：

```yaml
id: hetero-dev-loop
name: 异构研发接力流水线
description: Gemini 规划 -> Codex 实现 -> 异构审查与回退
max_total_turns: 8
steps:
  - id: plan
    role: architect          # 绑定 gemini
    prompt_template: |
      阅读工作区 input/ 与当前代码，输出架构与修改计划到 .atelier/plan.md。
      用户需求：{{.TaskGoal}}
    outputs: [".atelier/plan.md"]

  - id: implement
    role: coder              # 绑定 codex
    prompt_template: |
      严格按 .atelier/plan.md 实现修改并运行必要验证，将变更说明写入 .atelier/impl_summary.md。
      {{if .Feedback}}上一轮审查意见：{{.Feedback}}{{end}}
    inputs: [".atelier/plan.md"]
    outputs: [".atelier/impl_summary.md"]

  - id: review
    role: reviewer           # 绑定 dsh 或 gemini
    prompt_template: |
      对照原始需求与 git/文件 diff 审查实现质量，输出 JSON 结论到 .atelier/review.json（包含 passed: bool 与 issues: []string）。
    inputs: [".atelier/plan.md", ".atelier/impl_summary.md"]
    outputs: [".atelier/review.json"]
    on_reject:
      goto: implement
      max_retries: 2

  - id: deliver_gate
    type: human_approval
    message: "审查已通过，请审阅文件变更清单并确认是否回传到本地 Windows 目录。"
```

### 4.3 任务生命周期状态机

```mermaid
stateDiagram-v2
    [*] --> QUEUED: 创建任务与工作区
    QUEUED --> SYNCING_IN: 需从本地拉取输入文件
    QUEUED --> RUNNING: 输入已就绪
    SYNCING_IN --> RUNNING: 输入校验完成
    RUNNING --> WAITING_APPROVAL: 命中高危操作或人工审批节点
    WAITING_APPROVAL --> RUNNING: 用户在手机或电脑端批准
    WAITING_APPROVAL --> CANCELLED: 用户拒绝并终止
    RUNNING --> VERIFYING: 进入独立审查或测试校验
    VERIFYING --> RUNNING: 审查未通过且未达最大重试
    VERIFYING --> READY_TO_DELIVER: 校验通过并生成交付 Diff 清单
    READY_TO_DELIVER --> DELIVERING: 确认回传或命中自动回传策略
    DELIVERING --> COMPLETED: 本地 Windows 落盘校验成功
    RUNNING --> FAILED: 超时或不可恢复异常
    FAILED --> QUEUED: 人工修复后重试
    COMPLETED --> [*]
    CANCELLED --> [*]
```

---

## 5. 受控双向文件桥（Windows 优先）

### 5.1 工作区目录约定（VPS 侧）
每个任务拥有严格隔离的三段式目录：
* `workspaces/<task_id>/input/`：原始输入素材或初始项目快照（只读基线）
* `workspaces/<task_id>/work/`：CLI 实际工作的目录（对比基线快照计算精准 Diff）
* `workspaces/<task_id>/output/`：最终交付产物、压缩包及结构化变更清单 `manifest.json`

### 5.2 三种上行与两种下行模式
* **上行（本地 → VPS）**：
  1. **Web / 手机直传**：浏览器分块上传单文件/多文件到 `input/`。
  2. **Windows 客户端增量推送**：`atelier-agent.exe push <本地路径> --task <id>`（或在 Web 端发起），自动遵循 `.gitignore` 与默认忽略规则（`node_modules/`、`.venv/`、`target/`、`dist/`、`.git/`、`*.exe` 等大构建物，可配置覆盖），基于 SHA-256 清单跳过未变更文件，仅传增量块。
  3. **手机端“隔空取物”**：手机 Web 页面实时浏览 Windows `atelier-agent.exe` 声明的白名单目录树，勾选文件/目录点击“拉取到 VPS”，由 Hub 经 WSS 下发拉取指令驱动 Windows 客户端加密分块上传。
* **下行（VPS → 本地 Windows / 手机）**：
  1. **手机端随时在线预览与下载**：在线渲染 Markdown、代码 Diff、图片与 PDF，支持单文件或打包 ZIP 下载。
  2. **本地落盘模式 A — 交付物收件箱（默认）**：拉取至 `<deliverables_root>\<task_slug>\`，适合新文档、报告、PPT 或新生成代码，绝不覆盖已有项目。
  3. **本地落盘模式 B — 项目增量回写（带强制备份）**：仅下载变更文件，在覆盖本地任意既有文件前强制复制到 `<project>\.atelier-backup\<YYYYMMDD-HHMMSS>\`；对远端删除的文件禁止真删除，改为移动至 `<project>\.atelier-trash\<YYYYMMDD-HHMMSS>\`。对于 Git 项目额外提供导出 `.patch` 选项。
* **离线暂存队列**：若电脑关机，已批准回传的任务记录保留在 SQLite `file_transfers`（状态 `PENDING_DEVICE`）；Windows 下次开机连上 WSS 后，`atelier-agent.exe` 自动按序断点续传落盘并回报结果。

### 5.3 Windows 本地客户端专属规范（`atelier-agent.exe`）
1. **本地配置文件示例（`agent.yaml`，远端只读不可改写）**：
```yaml
hub_url: "wss://atelier.example.com/ws/agent"
device_name: "my-windows-pc"
key_file: "C:\\Users\\<user>\\.atelier\\device_ed25519.key"
deliverables_root: "D:\\AtelierBox\\deliverables"
allowed_roots:
  - "D:\\AtelierBox"
  - "C:\\Users\\<user>\\Projects"
default_ignores:
  - "node_modules/**"
  - ".venv/**"
  - "target/**"
  - "dist/**"
  - ".atelier-backup/**"
  - ".atelier-trash/**"
max_file_size_mb: 200
```
2. **Windows 路径安全与零 RCE 硬规则（必须全部配备单元测试）**：
   * **零远程执行命令（No-RCE）红线**：`atelier-agent.exe` 在 Phase 1~2 **绝对不提供任何远程执行 Shell/脚本/可执行文件的接口**，仅暴露受限的文件列表、读取分块、写入校验与备份落盘能力，彻底阻断“VPS 沦陷或提示词注入波及本地电脑”的链路。
   * **启动时危险白名单自检拦截**：`atelier-agent.exe` 读取 `agent.yaml` 时自动校验并拒绝危险根路径（禁止配置盘符根目录如 `C:\` / `D:\`、`C:\Windows`、`C:\Program Files*`、`%USERPROFILE%` 用户主目录根路径、桌面目录、Startup 开机启动目录及 `.ssh` 目录）。
   * 拒绝一切 UNC 路径（`\\server\share`）、设备路径（`\\?\`、`\\.\`）及 Windows 保留设备名（`CON`、`PRN`、`AUX`、`NUL`、`COM1-9`、`LPT1-9`）。
   * 所有传输协议内部统一使用正斜杠 `/` 相对路径；在 Windows 落盘或读取前，先拒绝 `..` 段与绝对盘符，再拼接入目标根目录并调用 `filepath.Clean` 与 `filepath.EvalSymlinks`（对尚未创建的目标文件逐级检查最近已存在父目录的 `EvalSymlinks`）。
   * 比较路径前缀时考虑 Windows **大小写不敏感**与卷标一致性（统一规范盘符大小写，校验 `filepath.Rel(root, target)` 不以 `..` 开头且不跨卷），彻底杜绝软链接/目录联接（Junction）逃逸。
   * 写文件时先写同目录临时文件 `*.atelier.part` → 整文件 SHA-256 校验通过 → 备份原文件 → 原子替换落盘（处理 Windows 替换目标存在时的重试/重命名策略）。
3. **后台运行与自启**：提供命令行子命令 `atelier-agent.exe run` 与注册开机后台启动脚本（Windows 任务计划程序 Scheduled Task，无需管理员权限即可随当前用户登录静默拉起）。

### 5.4 跨境分块断点续传协议要点
* 默认分块大小 `2 MiB`（弱网自动降级至 `512 KiB`），文本/代码分块启用 `zstd` 压缩。
* 每个传输任务分配唯一 `transfer_id` 与分块位图（`chunk_bitmap`）；单块携带 `chunk_index`、`sha256`、`compressed` 标志，支持乱序/并发（上限 2 路）与断线后精确续传。

### 5.5 端到端交互时序图

```mermaid
sequenceDiagram
    actor User as 用户 - 手机 PWA
    participant Hub as 海外 VPS atelier-hub
    participant CLI as 官方 CLI - Codex / Gemini
    participant Agent as 本地 Windows atelier-agent

    User->>Hub: 1. 浏览 Windows 白名单目录并选定文件
    Hub->>Agent: 2. 下发 file.list / file.pull_request - WSS
    Agent->>Hub: 3. 过滤忽略规则 + 2MB 分块校验断点上传
    Hub->>CLI: 4. 申请并发槽位并拉起官方 CLI 执行
    CLI-->>Hub: 5. 流式推送 ACP / Stream-JSON 事件
    CLI->>Hub: 6. 请求执行高危操作 - 暂停挂起
    Hub-->>User: 7. 推送飞书 / 企微 / Bark 审批卡片
    User->>Hub: 8. 手机端确认批准
    Hub->>CLI: 9. 放行执行，完成后保存 Session 并释放进程
    Hub->>Hub: 10. 对比基线生成 Diff 清单 manifest.json
    Hub-->>User: 11. 推送完成通知，手机预览产物并点回传
    alt Windows 在线
        Hub->>Agent: 12a. 下发增量回传指令
        Agent->>Agent: 13a. 路径安全校验 -> 备份旧文件 -> SHA-256 落盘
        Agent-->>Hub: 14a. 返回同步完成回执
    else Windows 关机离线
        Hub->>Hub: 12b. 持久化写入离线队列 PENDING_DEVICE
        Note over Hub,Agent: Windows 下次开机连上 WSS 后自动断点续传落盘
    end
```

---

## 6. 多选通知推送中心

后端抽象统一 `Notifier` 接口，Web 设置页提供 **3 个内置渠道多选开关**（支持同时勾选、测试推送、按事件类型过滤）：

| 渠道 ID | 名称 | 核心特性 |
| :--- | :--- | :--- |
| `feishu` | **飞书机器人（Feishu Webhook）** | 交互式富文本卡片，展示任务名、当前角色、审批摘要，内置直达手机审批页的按钮链接（可选签名密钥校验） |
| `wecom` | **企业微信机器人（WeCom Webhook）** | Markdown 消息推送，经微信内置企业微信插件直达手机弹窗 |
| `bark` | **Bark（iOS 推送）/ 通用 Webhook** | 原生 APNs 极速强提醒，支持自定义分组与铃声；附带通用 JSON Webhook 模板模式以兼容钉钉 / Server 酱 |

**支持按事件精细勾选**：`approval_required`（高危审批，默认必开）、`task_completed`（任务完成待验收）、`task_failed`（失败/超时熔断）、`harness_auth_expired`（官方 CLI 登录过期）。

---

## 7. 纵深安全架构（P0 必选红线）

1. **公网入口隐身、HTTP 边缘防护与强鉴权（综合 HAPI 首启机制与 sub2api 边缘防护）**
   * **禁止直接 IP 访问**：`deploy/Caddyfile` 强制仅响应绑定域名（推荐使用高随机性子域名），未匹配域名的直接 IP 扫描一律丢弃连接；全站强制 HTTPS（TLS 1.3），VPS 防火墙仅开放 443 及密钥登录 SSH（禁密码 + `fail2ban`）。
   * **Go HTTP 边缘抗 DoS 与 1C2G 内存防线**：显式配置 `ReadHeaderTimeout: 10s`、`IdleTimeout: 60s`、`MaxHeaderBytes: 64 KiB` 防 Slowloris 慢速攻击；严格限制请求体大小（普通 JSON API 上限 `1 MiB`，文件分块接口上限 `4 MiB`），并配置全局并发上传内存预算上限（如 `32 MiB`）防大包打爆 1C2G 内存。
   * **防跨站劫持（CORS / CSRF / CSWSH）**：因前后端同源嵌入，严禁配置 `Access-Control-Allow-Origin: *`；`/ws/ui` 升级握手及所有写操作接口必须严格校验 `Origin` 与部署域名一致（彻底防 Cross-Site WebSocket Hijacking）。
   * **首次启动 256-bit 一次性引导令牌（Bootstrap Token）**：杜绝默认弱密码；首次启动在终端打印一次性 256-bit 随机引导令牌（及配对链接/二维码），完成初始化并绑定 **Passkey（WebAuthn）** 与兜底 **强密码（Argon2id）+ TOTP 动态口令** 后立即销毁引导令牌。
   * 登录与配对接口实施 IP + 账号双维速率限制与失败锁定（如 5 次失败锁定 15 分钟）；Web 会话使用 `HttpOnly + Secure + SameSite=Strict` Cookie，服务端数据库仅存会话令牌的 SHA-256 哈希值（不存明文 Session Token）。
2. **Windows 本地代理零信任边界（借鉴 Paseo 认证约束 + 防提示词注入隔离）**
   * **10 秒严格认证窗口**：`/ws/agent` 与 `/ws/ui` 建连后未在 10 秒内通过鉴权或 Ed25519 挑战-响应验签的，服务端立即断开连接，鉴权完成前丢弃一切业务帧。
   * **独立设备密钥与一键吊销**：首次配对生成独立 **Ed25519 密钥对**（私钥仅存本地 Windows，VPS 仅存公钥与一次性配对令牌哈希）；Web 端可一键吊销设备并即时踢断活跃连接。
   * **零 RCE + 危险白名单拦截**：严格执行第 5.3 节无远程命令执行接口、禁止配置系统盘根/用户主目录根、防路径穿越/软链接逃逸、禁永久删除与写前强制备份。
   * **跨境中转可选端到端加密**：直连场景依赖 TLS 1.3；若未来经第三方反代/CDN 中转，`/ws/agent` 预留应用层 **X25519 + ChaCha20-Poly1305** 载荷加密开关，确保中转节点零知识。
3. **VPS 执行最小权限与防越权隔离**
   * 创建无 sudo 权限的普通系统用户 `atelier` 运行 `atelier-hub` 与所有 CLI 子进程，**严禁 `root` 运行**。
   * 子进程环境变量按白名单最小化构造，严禁交叉泄漏不同 Harness 的密钥或 Hub 主密钥。
   * Loopback Callback 登录回放强制执行第 3.3 节 SSRF 白名单校验（仅限 `127.0.0.1` + 当次捕获端口 + 禁用重定向）。
   * **通知 Webhook 出站防 SSRF（含防 DNS Rebinding）**：所有通知渠道（飞书 / 企业微信 / Bark / 通用 Webhook）强制仅允许 `https://`；飞书与企业微信默认锁定官方域名白名单；Go `http.Transport` 必须在 `DialContext` / `Control` 阶段校验实际解析出的目标 IP，硬拒绝回环地址、私有内网段（`10.0.0.0/8`、`172.16.0.0/12`、`192.168.0.0/16`、`fc00::/7`）与云厂商元数据地址（`169.254.169.254`）。
   * 高危操作（工作区外路径访问、危险 Shell 命令、外发敏感请求、覆盖回写本地）强制触发人工审批门禁。
4. **静态加密与全链路审计**
   * SQLite 内存储的 API Key、Webhook URL、TOTP 密钥一律使用 **AES-256-GCM** 加密存储，主密钥独立存放且权限为 `0600`。
   * 所有登录、设备上下线与吊销、CLI 执行、审批结果、文件上下行记录不可篡改写入 `audit_logs`。

---

## 8. API 契约、数据模型与仓库结构

### 8.1 核心 REST 与 WebSocket 接口概览
* **认证与设备**：
  * `POST /api/v1/auth/passkey/{begin,finish}`、`POST /api/v1/auth/login`（密码+TOTP）、`POST /api/v1/auth/logout`
  * `GET /api/v1/devices`、`POST /api/v1/devices/pairing-token`、`POST /api/v1/devices/{id}/revoke`
* **Harness 与登录面板**：
  * `GET /api/v1/harnesses`、`POST /api/v1/harnesses/{id}/probe`
  * `POST /api/v1/harnesses/{id}/auth/start`、`GET /api/v1/harnesses/{id}/auth/{auth_session_id}`、`POST /api/v1/harnesses/{id}/auth/submit`、`DELETE /api/v1/harnesses/{id}/auth/{auth_session_id}`、`PUT /api/v1/harnesses/{id}/secret`
  * `GET /api/v1/system/metrics`、`PUT /api/v1/system/slots`（配置并发槽位 `1` 或 `2`）
* **角色、模板、任务与审批**：
  * `GET/POST/PUT/DELETE /api/v1/roles`、`GET/POST/PUT/DELETE /api/v1/workflows`
  * `GET/POST /api/v1/tasks`、`GET /api/v1/tasks/{id}`、`POST /api/v1/tasks/{id}/{start,cancel,save-as-workflow}`
  * `GET /api/v1/approvals`、`POST /api/v1/approvals/{id}/decide`
* **文件桥与通知审计**：
  * `GET /api/v1/devices/{id}/browse?path=...`（手机隔空浏览 Windows 白名单）
  * `POST /api/v1/tasks/{id}/files/pull-from-device`、`POST /api/v1/tasks/{id}/files/upload`
  * `GET /api/v1/tasks/{id}/files/diff`、`GET /api/v1/tasks/{id}/files/download`、`POST /api/v1/tasks/{id}/files/deliver`
  * `GET/PUT /api/v1/notifications`、`POST /api/v1/notifications/{id}/test`、`GET /api/v1/audit`
* **WebSocket 通道**：
  * `GET /ws/ui`：前端实时订阅任务事件流、审批推送、设备在线状态与系统内存水位。
  * `GET /ws/agent`：`atelier-agent.exe` 专用双向加密控制与分块信令通道（Ed25519 挑战认证 + 30s 心跳保活）。

### 8.2 SQLite 核心表结构（WAL 模式）

| 表名 | 核心字段 |
| :--- | :--- |
| `users` | `id`, `username`, `password_hash`, `totp_secret_enc`, `created_at` |
| `passkeys` | `id`, `user_id`, `credential_id`, `public_key`, `sign_count`, `name`, `created_at` |
| `devices` | `id`, `name`, `os`, `ed25519_pub_key`, `status`, `last_seen_at`, `revoked_at`, `created_at` |
| `harnesses` | `id`, `display_name`, `binary_path`, `protocol`, `auth_state`, `encrypted_secrets`, `enabled`, `updated_at` |
| `agent_roles` | `id`, `name`, `harness_id`, `model`, `system_prompt`, `permission_policy`, `timeout_sec`, `updated_at` |
| `workflows` | `id`, `name`, `description`, `dag_yaml`, `source_task_id`, `created_at`, `updated_at` |
| `tasks` | `id`, `title`, `goal`, `mode`, `workflow_id`, `status`, `workspace_dir`, `source_device_id`, `source_local_path`, `created_at`, `updated_at` |
| `task_runs` | `id`, `task_id`, `step_id`, `role_id`, `harness_id`, `cli_session_id`, `status`, `summary`, `exit_code`, `started_at`, `ended_at` |
| `approvals` | `id`, `task_id`, `run_id`, `action_type`, `summary`, `payload_json`, `status`, `decision_note`, `created_at`, `decided_at` |
| `file_transfers` | `id`, `task_id`, `device_id`, `direction`, `delivery_mode`, `target_path`, `manifest_json`, `chunk_bitmap`, `status`, `error_msg`, `created_at`, `updated_at` |
| `notification_channels` | `id`, `type`, `name`, `enabled`, `encrypted_config`, `events_json`, `updated_at` |
| `audit_logs` | `id`, `actor`, `event_type`, `target`, `detail_json`, `ip`, `created_at` |

### 8.3 Go Monorepo 仓库结构

```text
atelier/
├── AGENTS.md                   # Codex / AI 编码约束与验收指南
├── docs/
│   └── SDD.md                  # 本软件设计文档（v1.0）
├── go.mod
├── cmd/
│   ├── atelier-hub/            # 海外 VPS 服务端单二进制（//go:embed web/dist）
│   └── atelier-agent/          # Windows 本地同步客户端单二进制
├── internal/
│   ├── auth/                   # Passkey (WebAuthn)、Argon2id + TOTP、Cookie 会话、限流
│   ├── crypto/                 # AES-256-GCM 凭据加密、Ed25519 设备挑战签名
│   ├── store/                  # SQLite (WAL) 初始化、Migration、DAO
│   ├── harness/                # HarnessAdapter 接口与注册表
│   │   ├── acp/                # 通用 ACP JSON-RPC 2.0 over stdio 客户端
│   │   ├── codex/              # Codex CLI 适配器
│   │   ├── gemini/             # Gemini CLI 适配器
│   │   ├── dsh/                # DeepSeek Harness (dsh) 适配器
│   │   └── opencode/           # OpenCode 适配器
│   ├── scheduler/              # 1C2G 并发槽位信号量（默认 1，可配 2）、内存守护、PGID 清理
│   ├── orchestrator/           # 模式 C 编排引擎（动态主控 + YAML SOP 执行器 + 审批挂起）
│   ├── filebridge/             # 分块断点续传、SHA-256 去重、Diff 生成、离线队列
│   ├── winfs/                  # Windows 路径白名单、防穿越/软链接、写前备份、软删除实现
│   ├── device/                 # WSS 隧道管理、心跳与设备一键吊销
│   ├── notify/                 # 飞书 / 企业微信 / Bark 多选通知器
│   ├── server/                 # HTTP REST API、/ws/ui、/ws/agent 与嵌入静态资源路由
│   └── audit/                  # 全链路审计日志记录器
├── web/                        # React + TypeScript + Tailwind 响应式 PWA 前端
└── deploy/
    ├── Caddyfile               # 自动 TLS 1.3 + WSS 443 反向代理配置
    ├── atelier-hub.service     # Linux systemd 非 root + MemoryHigh/MemoryMax 服务单元
    └── install-windows-task.ps1 # Windows 本地开机静默自启安装脚本
```

---

## 9. 分阶段实施路线图与验收标准

### Phase 1：安全底座 + 主力 CLI 远程控制闭环（MVP）
* **范围**：
  1. 初始化 Go + SQLite（WAL）+ React/TS/Tailwind 嵌入式单二进制构建流。
  2. 实现单用户强鉴权（初始引导向导 + Passkey + 密码/TOTP 兜底 + 速率限制）与审计日志。
  3. 实现并发槽位管理器（默认 `1`，面板可调至 `2`）+ 内存水位监控 + 进程组回收。
  4. 实现统一 `HarnessAdapter`、通用 ACP/JSON-Stream 解析器及 **Codex CLI + Gemini CLI** 适配器（含 Web 统一官方登录引导与健康探活）。
  5. 实现移动端优先 Web/PWA：登录面板、单任务流式执行监控、高危操作审批弹窗、工作区文件树浏览与基础直传/下载。
  6. 实现 3 选多渠道通知中心（飞书 / 企业微信 / Bark）与测试推送。
* **Phase 1 验收标准**：
  * `atelier-hub` 在 1C2G Linux VPS 空载内存 < 60 MB，经 Caddy TLS 1.3 可从国内手机浏览器流畅直连。
  * 手机端可分别完成 Codex CLI 与 Gemini CLI 探活/登录，下发任务实时查看流式进度并收到手机通知。
  * 所有核心安全、槽位限流与数据库迁移均有自动化单元测试覆盖（`go test ./...` 全绿）。

### Phase 2：Windows 受控双向文件桥 + 模式 C 多智能体协作
* **范围**：
  1. 实现 `atelier-agent.exe`（Windows）：Ed25519 设备配对与断线重连 WSS、Windows 路径白名单防穿越模块（`internal/winfs` 完整单元测试）、`.gitignore` 过滤增量分块断点续传、写前 `.atelier-backup` 备份与 `.atelier-trash` 软删除、离线队列自动补拉。
  2. Web 端上线手机“隔空浏览 Windows 白名单取物”、任务产物 Diff 审阅视图、一键回写到本地及一键吊销设备。
  3. 接入 **DeepSeek Harness (`dsh --profile acp`)** 与 **OpenCode (`opencode acp`)** 适配器。
  4. 上线模式 C 多智能体编排引擎：动态总管调度 + YAML SOP 模板解析/执行 + 异构交叉审查回退 + 跑顺轨迹一键保存为模板。
* **Phase 2 验收标准**：
  * Windows 路径逃逸（`../`、UNC、软链接、大小写混淆、保留文件名）单元测试 100% 拦截。
  * 模拟网络中断后，大文件分块传输可精确断点续传且整文件 SHA-256 校验一致；模拟 Windows 关机后重新启动，离线队列产物自动落盘且旧文件完整备份。
  * 成功跑通“Gemini 规划 → Codex 编码 → `dsh`/Gemini 审查 → 手机审批 → 增量回写 Windows 本地项目”端到端闭环，1C2G VPS 全程无 OOM。

### Phase 3：体验增强与多端封装
* 跨任务持久化记忆与可复用 Skills 库沉淀；
* Git Worktree 并行隔离与 `.patch` 导出模式；
* 预留 **Claude Code** 适配器；
* 按需用 **Wails** 封装 Windows 原生托盘桌面端、用 **Capacitor** 封装移动 App，并视需要扩展 `atelier-agent.exe` 为本地高性能算力节点。
