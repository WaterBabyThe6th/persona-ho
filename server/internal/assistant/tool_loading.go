package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/proto"
)

// Which Persona tools an assistant conversation loads up front (#7317). Claude Code sends a tool personad mcp marks
// alwaysLoad in full with every request; any other it lists by name only, and the model loads it with ToolSearch when
// it needs it (the assistant's --tools has ToolSearch, node/assistant.go). Every Persona tool used to be marked, about
// 22K tokens a request for tools most conversations never call; now only coreTools and a leader's
// leaderCoreTools are, unless assistant.load_all_tools is on. Changing it wakes every running personad mcp's tool watch (mcp_tools_changes.go), so a
// running conversation is sent its new list at once; one whose personad mcp is older than tool refresh lists its tools
// only when its process starts, and keeps them until it restarts.

// coreTools 收口为主会话最小核心交互 MCP 工具（仅保留三端 transcript 强耦合与长阻塞保活的 3 项，其余工具全部收敛进统一 `persona` CLI）。
var coreTools = []string{
	"ask_user", "notify_user", "supervision_finish",
}

// leaderCoreTools 在统一 CLI 收口后不再向主/主管会话每轮预加载额外 MCP schema。
var leaderCoreTools = []string{}

// minimalAssistantMCPTools 是新能力节点（cli_unified_v1 + session_pid_attest_v1）在默认 auto / minimal 模式下，
// 主会话/助手保留的最小 MCP 暴露面；Coding Agent 在同条件下暴露 0 个 Persona MCP 工具。
var minimalAssistantMCPTools = []string{"ask_user", "notify_user", "supervision_finish"}

const (
	mcpSurfaceModeAuto    = "auto"
	mcpSurfaceModeMinimal = "minimal"
	mcpSurfaceModeLegacy  = "legacy"
)

var mcpSurfaceModes = []string{mcpSurfaceModeAuto, mcpSurfaceModeMinimal, mcpSurfaceModeLegacy}

// The operations taught by persona-work. Match built-in names exactly: an
// extension sharing a prefix must keep its own loading policy.
var workGuideTools = []string{
	"machines_list", "agents_list", "agent_read", "agent_send", "agent_start", "agent_interrupt", "agent_modes",
	"agent_switch", "agents_switch", "agent_archive", "agent_unarchive", "agent_autoname", "agent_autoname_receipt",
	"agent_supervise", "agent_transfer", "task_plan", "task_plan_withdraw", "task_scope", "task_retry",
	"task_start_screen", "task_start_keys", "task_review", "task_decided", "leader_progress", "direction_name",
	"todo_list", "todo_get", "todo_create", "todo_update", "todo_complete", "todo_reopen", "todo_delete", "concern_report",
	"personal_todo_list", "personal_todo_create", "personal_todo_update", "personal_todo_complete", "personal_todo_delegate",
	"conversations_list", "conversations_switch", "conversation_read", "conversation_rename", "conversation_tags_set", "conversation_new",
	"conversation_send", "conversation_archive", "conversation_unarchive", "repositories_list", "repository_get",
	"repository_add", "todo_repositories_get", "todo_repositories_set", "todo_repository_links_add", "todo_repository_links_set",
	// Agent-to-Agent: a conversation in a space hands work to its own Agents with a2a_sessions (presets) and a2a_send
	// (persona-work's delegate.md); listed only where the session gets them (sessionMCPToolsVisible).
	"a2a_sessions", "a2a_send", "a2a_get", "a2a_cancel", "a2a_read", "a2a_report",
}

// withToolLoading is a conversation's tools with DeferLoading set by the manager alone, whatever the list came with (a
// connector program's tools are decoded as it sent them): when deferring (an assistant conversation that has ToolSearch)
// all but coreTools (plus leaderCoreTools for leaders) are deferred, unless assistant.load_all_tools is on; otherwise (a guest, an agent) none is. A copy:
// the list it is given may be shared.
func (s *Service) withToolLoading(ctx context.Context, self string, tools []proto.Tool, deferring bool) []proto.Tool {
	settings := s.settings(ctx)
	taskKernel := settings.tasksKernelOn()
	guide := deferring && settings.workGuideOn() && toolSetOf(ctx) == ""
	cleanRound := guide && s.cleanRoundSession(self)
	deferring = deferring && !(settings.LoadAllTools != nil && *settings.LoadAllTools)
	leader := deferring && s.isLeader(ctx, self)
	pageRoutine := deferring && s.isPageRoutineSession(ctx, self)
	out := slices.Clone(tools)
	for i := range out {
		name := out[i].Name
		// Keep planning and its allowed preflight reads directly available in a granted round.
		// Discovery would add a separate tool call to the grant's transcript check.
		out[i].WorkGuideTool = guide && (slices.Contains(workGuideTools, name) || (taskKernel && slices.Contains(taskKernelToolNames, name))) &&
			!(cleanRound && (name == "task_plan" || grantSafeTools[name]))
		eager := slices.Contains(coreTools, name) || (leader && slices.Contains(leaderCoreTools, name)) ||
			(pageRoutine && name == pageToolName)
		if deferring && taskKernel {
			// Load the small, frequent task operations up front. The rest stay discoverable.
			switch name {
			case "task_list", "task_get", "task_create", "task_update":
				eager = true
			case "agent_archive", "agent_supervise", "agent_transfer", "direction_name",
				"task_scope", "todo_get", "todo_list", "todo_update", "todo_create":
				eager = false
			}
		}
		out[i].DeferLoading = deferring && !eager
	}
	return out
}

// loadAllTools: every Persona tool loads up front (assistant.load_all_tools, off by default).
func (s *Service) loadAllTools(ctx context.Context) bool {
	v := s.settings(ctx).LoadAllTools
	return v != nil && *v
}

func (s *Service) setLoadAllTools(ctx context.Context, v json.RawMessage) (*ownChange, error) {
	change, err := s.setBoolSetting(ctx, v, s.loadAllTools, "assistant.load_all_tools is unchanged", func(l i18n.Lang, before, after string) string {
		return i18n.T(l, "assistant-settings_tool.change_load_all_tools", i18n.Args{"before": before, "after": after})
	}, func(v *Settings) **bool { return &v.LoadAllTools },
		"assistant.load_all_tools is %v: running conversations are sent their new tool list now, and new ones start with it "+
			"(a conversation on a computer whose Persona is older than tool refresh keeps its tools until its process restarts).")
	if err != nil || change.apply == nil {
		return change, err
	}
	apply := change.apply
	change.apply = func(ctx context.Context) (string, error) {
		out, err := apply(ctx)
		if err == nil {
			// Saved first, so every watch this wakes lists its tools with the new setting.
			s.mcpChanges.notify()
		}
		return out, err
	}
	return change, nil
}

// mcpSurfaceMode 返回当前生效的 MCP 工具暴露面模式（默认 "auto"）。
func (s *Service) mcpSurfaceMode(ctx context.Context) string {
	switch strings.ToLower(strings.TrimSpace(s.settings(ctx).MCPSurfaceMode)) {
	case mcpSurfaceModeMinimal:
		return mcpSurfaceModeMinimal
	case mcpSurfaceModeLegacy:
		return mcpSurfaceModeLegacy
	default:
		return mcpSurfaceModeAuto
	}
}

// nodeSupportsUnifiedCLI 检查目标机器节点是否同时声明了 cli_unified_v1 与 session_pid_attest_v1 能力。
// 未声明能力的旧节点或测试桩返回 false，平滑回退旧 MCP 工具面。
func (s *Service) nodeSupportsUnifiedCLI(machine string) bool {
	if machine == "" {
		return false
	}
	nodes, ok := s.physicalDevices().(nodeAnnouncer)
	if !ok {
		return false
	}
	return nodes.NodeAnnounced(machine, nodeproto.UnifiedCLI) &&
		nodes.NodeAnnounced(machine, nodeproto.SessionPIDAttest)
}

// shouldUseMinimalMCPSurface 裁决本次 MCP tools/list 请求是否应收口到最小 MCP 暴露面：
// - channel == "cli"（cli.catalog）：始终返回 false（暴露该身份完整授权目录）；
// - channel == "remote_mcp"（无本地 Shell 的远程助手运行时）：返回 false（保留 MCP 通道）；
// - Guest 会话（禁用内置 Shell 工具）：返回 false（保留白名单 MCP）；
// - Codex --sandbox read-only（OS 只读沙箱阻断 UDS）：返回 false（保留最小 MCP 兜底）；
// - assistant.mcp_surface_mode == "legacy"：返回 false；"minimal"：返回 true；
// - 默认 "auto"：目标节点声明 cli_unified_v1 + session_pid_attest_v1 时返回 true。
func (s *Service) shouldUseMinimalMCPSurface(ctx context.Context, machine, _ string, _, guest bool) bool {
	if ch := toolChannelOf(ctx); ch == "cli" || ch == "remote_mcp" {
		return false
	}
	if guest || isSandboxReadonly(ctx) {
		return false
	}
	switch s.mcpSurfaceMode(ctx) {
	case mcpSurfaceModeLegacy:
		return false
	case mcpSurfaceModeMinimal:
		return true
	default:
		return s.nodeSupportsUnifiedCLI(machine)
	}
}

func (s *Service) setMCPSurfaceMode(ctx context.Context, v json.RawMessage) (*ownChange, error) {
	var mode string
	if err := json.Unmarshal(v, &mode); err != nil || !slices.Contains(mcpSurfaceModes, strings.ToLower(strings.TrimSpace(mode))) {
		return nil, errors.New("value must be auto, minimal or legacy")
	}
	mode = strings.ToLower(strings.TrimSpace(mode))
	before := s.mcpSurfaceMode(ctx)
	if mode == before {
		return &ownChange{summary: "assistant.mcp_surface_mode is unchanged"}, nil
	}
	if s.store() == nil {
		return nil, errors.New("no database on this hub")
	}
	return &ownChange{
		cardText: func(l i18n.Lang) string {
			return i18n.T(l, "assistant-settings_tool.change_mcp_surface_mode", i18n.Args{"before": before, "after": mode})
		},
		apply: func(ctx context.Context) (string, error) {
			if _, err := s.updateSettings(ctx, func(v *Settings) error {
				v.MCPSurfaceMode = mode
				return nil
			}); err != nil {
				return "", err
			}
			s.mcpChanges.notify()
			return fmt.Sprintf("assistant.mcp_surface_mode is %s: running conversations are sent their updated tool list now.", mode), nil
		},
	}, nil
}
