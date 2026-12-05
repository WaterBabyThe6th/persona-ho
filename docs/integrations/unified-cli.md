# 统一 CLI（`persona`）与 MCP 暴露面收敛

Persona 通过统一的 `persona` 命令行工具（与 `personad cli`、`personad tool` 共用同一引擎 `server/internal/toolcli`）向主会话、Coding Agent 与宿主机人类终端提供同构的工具调用体验，并将冗余 MCP 工具面默认收敛至最小安全边界。

## 架构概览

- **唯一服务端执行事实源**：所有 CLI 调用经本地 `node.sock` 进入节点 `Node.resolveCaller` 内核态鉴权，再经现有 RPC 调用 Manager 的 `mcp.call` / `mcp.tools`（`server/internal/assistant/fleet_tools.go`），零重复业务逻辑，`server/internal/hub` 零业务侵入，`persona-node` 保持零反向依赖。
- **Schema-Driven 动态路由与自发现**：`persona help` / `persona <group> --help` / `persona <group> <action> --help` 通过 `cli.catalog` 拉取当前调用身份有权访问的工具目录与本地化 `InputSchema`，自动分组并渲染参数表；任意 `<plugin>_<action>`（各类内置扩展与第三方连接器平等接入）无需客户端硬编码即可自动接入。
- **自动软链进 `PATH`**：`personad` 与 `persona-node` 根据 `os.Args[0]` 自动识别 `persona` 入口；节点在启动与准备助手目录时自动维护 `persona -> personad` 软链。

## 四层不可伪造安全鉴权

1. **内核 `SO_PEERCRED` + 1:1 独立会话 Worker PID 锚定**：
   - `Node.resolveCaller`（`server/internal/node/caller_auth.go`）统一裁决 `cli.catalog`、`cli.call`、`mcp.tools`、`mcp.call` 四条入口，彻底忽略请求体与环境变量中伪造的 `session_id`、`assistant`、`guest`、`pane`、`CODEX_THREAD_ID`。
   - Antigravity (`agy`) 为每条托管 Coding Agent 与助手会话分配 1:1 独立 `agy acp` worker 并经 `runtime.session_pids` 上报，具备会话关闭与空闲超时回收机制，且在 `caps.session_pid_attest` 启用后关闭 `runtimeMayName` 与共享环境变量回退。
   - Codex 托管启动默认启用 `--no-daemon`，将 Codex 会话 1:1 绑定在所属终端 Pane 进程树内。
2. **纯内存临时票据与防转储**：
   - 废弃基于静态文件 `launch.key` 的 `PERSONA_A2A_TOKEN` HMAC 计算，改为节点纯内存 256-bit CSPRNG 随机票据并校验对端进程树；Linux 平台对托管 MCP 与鉴权 CLI 进程启用 `PR_SET_DUMPABLE=0`。
3. **未归属进程 Fail-Closed 与人类终端 Operator Lease**：
   - 任何脱离会话进程树（含 `setsid` 双重 fork）的未认证进程一律判为 `CallerUnattributed` 并硬拒绝。
   - 宿主机人类终端可通过 `persona auth login [--ttl 30m]` 经 Node→Manager `operator.authorize` 向 Owner 手机推送 `DecisionIrreversible` + `Private: true` + `AlwaysHonored: false` 确认卡；批准后节点在纯内存签发绑定当前 OS SID 的短时 Operator Lease（重启即失效，零 DB 表）。`persona auth status` / `persona auth logout` 查看或吊销租约。高危写操作（如 `release_merge_dev` / `release_deploy` / `release_rollback`、`persona_settings`）仍强制弹出独立 Owner 确认卡。
4. **Manager 侧 `assistant` 交叉校验与统一面具插件装配**：
   - `effectiveSessionMaskCheckedFor` 交叉校验 `assistant` 标志，普通 Agent 即使伪造主会话或助手会话 ID 也无法越权获取目标面具装配的任何插件。
   - 所有插件平等遵循 `ToolOwner` 装配规则：佩戴面具的会话仅可见且可调用 `mask.Plugins` 中显式装配的已启用插件；实例已配置面具（`len(masks) > 0`）时，未绑面具会话默认不装配任何插件（与 `skills` 完全对称）；零面具实例平滑降级。

## MCP 能力协商与平滑回退

- 节点默认上报 `cli_unified_v1` 与 `session_pid_attest_v1`（`server/internal/nodeproto/cli_unified.go`）。
- 设置项 `assistant.mcp_surface_mode` 默认为 `"auto"`（支持 `"auto"` / `"minimal"` / `"legacy"`）：
  - 新能力节点下，普通 Coding Agent 的 Persona MCP 工具收敛为 **0**，主会话仅保留 `ask_user`、`notify_user`、`supervision_finish` **3 项**；
  - Guest 会话（禁用 Shell）、Codex `--sandbox read-only`、无本地 Shell 远程运行时以及未声明能力的旧节点自动平滑回退对应 MCP 子集。
- `readonly` / `plan` 模式 Agent 可通过 `readonlyTaskSafeBash`（`server/internal/assistant/readonly_bash.go`）无卡执行只读查询与自身上报类 `persona` 命令，写命令与越权参数仍受严格拦截。
