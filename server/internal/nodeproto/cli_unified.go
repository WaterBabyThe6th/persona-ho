package nodeproto

// UnifiedCLI 表示节点支持统一 `persona` CLI（cli.catalog + 全量会话工具 cli.call + PATH 自动软链 persona）。
const UnifiedCLI = "cli_unified_v1"

// SessionPIDAttest 表示节点及其托管运行时支持 1:1 独立会话 worker PID 强锚定（关闭 runtimeMayName 与共享 env 回退）。
const SessionPIDAttest = "session_pid_attest_v1"

func init() {
	Announced = append(Announced, UnifiedCLI, SessionPIDAttest)
}
