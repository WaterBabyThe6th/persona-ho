package node

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

const (
	callerUnattributed uint8 = iota
	callerAssistant
	callerAgent
	callerGuest
	callerOperator
)

func callerKindName(k uint8) string {
	switch k {
	case callerAssistant:
		return "assistant"
	case callerAgent:
		return "agent"
	case callerGuest:
		return "guest"
	case callerOperator:
		return "operator"
	default:
		return "unattributed"
	}
}

// callerIdentity 是 Node.resolveCaller 返回的唯一权威身份结果。
// cli.catalog、cli.call、mcp.tools、mcp.call 四条本地入口全部共用该结构，绝不盲信调用方请求体或环境变量中的身份声明。
type callerIdentity struct {
	Kind            uint8
	SessionID       string
	Origin          string
	ToolSet         string
	GuestTools      []string
	WorkerPID       int
	Runtime         *runtimeConn
	OperatorLeaseID string
	PeerPID         int
}

func (id callerIdentity) IsAssistant() bool { return id.Kind == callerAssistant }
func (id callerIdentity) IsAgent() bool     { return id.Kind == callerAgent }
func (id callerIdentity) IsGuest() bool     { return id.Kind == callerGuest }
func (id callerIdentity) IsOperator() bool  { return id.Kind == callerOperator }

// resolveCaller 基于内核 SO_PEERCRED（peerPID）与进程祖先链解析本地 Unix Socket 连接的唯一权威身份。
func (n *Node) resolveCaller(ctx context.Context, c net.Conn, req sockRequest) callerIdentity {
	if c == nil {
		return callerIdentity{Kind: callerUnattributed}
	}
	pid, err := peerPID(c)
	return n.resolveCallerPID(ctx, pid, err, parentPID, req)
}

// resolveCallerPID 是 resolveCaller 的可测内核实现（允许单测注入虚拟进程父子关系）。
func (n *Node) resolveCallerPID(ctx context.Context, pid int, pidErr error, parent func(int) (int, error), req sockRequest) callerIdentity {
	if pidErr != nil {
		// 不支持 SO_PEERCRED 的平台（errNoPeer）仅保留旧 MCP 兼容回退，CLI 一律 Fail-Closed。
		if errors.Is(pidErr, errNoPeer) && (req.Kind == "mcp.tools" || req.Kind == "mcp.call") && req.Assistant {
			if sid, rt, ok := n.mcpAssistantOf(0, errNoPeer, parent, req.SessionID); ok {
				return n.buildAssistantCaller(sid, 0, 0, rt)
			}
		}
		return callerIdentity{Kind: callerUnattributed}
	}
	if pid <= 0 {
		return callerIdentity{Kind: callerUnattributed}
	}
	line := lineage(pid, parent)

	// 1. 优先匹配节点自管的 Assistant / Guest / Warm Spare 进程（1:1 子进程 + procStartMark 防复用）。
	if id, ok := assistantIn(line, n.localAssistantRoots()); ok {
		return n.buildAssistantCaller(id, pid, 0, nil)
	}

	// 2. 匹配所有已注册且经内核校验的运行时 1:1 会话 worker（覆盖 attestedPIDs、sessionPIDs、assistantPIDs）。
	if w, ok := n.runtimeSessionWorkerInLine(line, parent); ok {
		if w.role == sessionWorkerRoleAgent {
			if !n.isAssistantSession(w.session) && !n.runtimeAssistant(w.session) {
				if req.Assistant || (req.SessionID != "" && req.SessionID != w.session) {
					n.logf("security: %s caller pid=%d worker=%d session=%s attempted spoof (assistant=%v claimed=%q): locked to kernel worker",
						req.Kind, pid, w.pid, short(w.session), req.Assistant, short(req.SessionID))
				}
				return callerIdentity{
					Kind:      callerAgent,
					SessionID: w.session,
					WorkerPID: w.pid,
					Runtime:   w.host,
					PeerPID:   pid,
				}
			}
			return callerIdentity{Kind: callerUnattributed, PeerPID: pid}
		}
		// assistant 或 guest worker
		if req.SessionID != "" && n.canonicalAssistantSession(req.SessionID) != n.canonicalAssistantSession(w.session) {
			n.logf("security: %s assistant worker pid=%d worker=%d session=%s attempted cross-session spoof (%q): locked to kernel worker",
				req.Kind, pid, w.pid, short(w.session), short(req.SessionID))
		}
		return n.buildAssistantCaller(w.session, pid, w.pid, w.host)
	}

	// 3. 位于某本地运行时进程树内（含运行时进程本身，idx >= 0）但未命中任何 1:1 会话 worker。
	if h := n.runtimes.assistantIn(line); h != nil {
		if h.supportsSessionPIDAttest() {
			n.logf("security: %s caller pid=%d inside attested runtime %s matched no 1:1 worker: fail-closed", req.Kind, pid, h.id())
			return callerIdentity{Kind: callerUnattributed, PeerPID: pid}
		}
		if req.Assistant && !(h.isAgyRuntime() && len(n.runtimes.assistantWorkers()) > 0) && n.runtimeMayName(h, req.SessionID) {
			return n.buildAssistantCaller(req.SessionID, pid, 0, h)
		}
		if sid, inRT := n.runtimeAgentCaller(line, req, ""); inRT && sid != "" {
			return n.buildAgentCaller(sid, pid, h)
		}
		return callerIdentity{Kind: callerUnattributed, PeerPID: pid}
	}
	if h, idx := n.runtimeTreeInLine(line); h != nil && idx > 0 {
		// 支持 session_pid_attest 的运行时彻底关闭 runtimeMayName 与共享环境回退（Fail-Closed）。
		if h.supportsSessionPIDAttest() {
			n.logf("security: %s caller pid=%d inside attested runtime %s matched no 1:1 worker: fail-closed", req.Kind, pid, h.id())
			return callerIdentity{Kind: callerUnattributed, PeerPID: pid}
		}
		if sid, inRT := n.runtimeAgentCaller(line, req, ""); inRT && sid != "" {
			return n.buildAgentCaller(sid, pid, h)
		}
		// 严禁运行时树内的进程逃逸到宿主祖先 Pane。
		return callerIdentity{Kind: callerUnattributed, PeerPID: pid}
	}

	// 4. 终端引擎 Pane / Claude / Codex 进程树校验（绝不盲信 req.Pane / req.CodexThreadID）。
	if sid := n.verifiedTerminalAgentCaller(ctx, pid, line, parent, req); sid != "" {
		return n.buildAgentCaller(sid, pid, nil)
	}

	// 5. 非任何会话进程树：检查绑定当前 OS 会话（SID）的纯内存 Phone-Approved Operator Lease。
	if lease, ok := n.matchOperatorLease(pid); ok {
		return callerIdentity{
			Kind:            callerOperator,
			OperatorLeaseID: lease.ID,
			PeerPID:         pid,
		}
	}

	return callerIdentity{Kind: callerUnattributed, PeerPID: pid}
}

func (n *Node) buildAssistantCaller(rawSession string, peerPID, workerPID int, rt *runtimeConn) callerIdentity {
	sid := n.canonicalAssistantSession(rawSession)
	guestTools := n.guestOf(sid)
	origin := n.assistantOrigin(sid)
	var toolSet string
	n.mu.Lock()
	if p := n.procs[sid]; p != nil {
		toolSet = p.toolSet
	} else if p := n.procs[rawSession]; p != nil {
		toolSet = p.toolSet
	}
	n.mu.Unlock()
	kind := callerAssistant
	if guestTools != nil {
		kind = callerGuest
	}
	return callerIdentity{
		Kind:       kind,
		SessionID:  sid,
		Origin:     origin,
		ToolSet:    toolSet,
		GuestTools: guestTools,
		WorkerPID:  workerPID,
		Runtime:    rt,
		PeerPID:    peerPID,
	}
}

func (n *Node) buildAgentCaller(sid string, peerPID int, rt *runtimeConn) callerIdentity {
	guestTools := n.guestOf(sid)
	if guestTools != nil {
		return callerIdentity{
			Kind:       callerGuest,
			SessionID:  sid,
			GuestTools: guestTools,
			Runtime:    rt,
			PeerPID:    peerPID,
		}
	}
	return callerIdentity{
		Kind:      callerAgent,
		SessionID: sid,
		Runtime:   rt,
		PeerPID:   peerPID,
	}
}

// runtimeTreeInLine 检查 line 是否处于任意本地运行时（或桌面宿主）的进程树下。
func (n *Node) runtimeTreeInLine(line []int) (*runtimeConn, int) {
	if n.runtimes == nil || len(line) == 0 {
		return nil, -1
	}
	if h, idx := n.runtimes.localIn(line); h != nil && idx > 0 {
		return h, idx
	}
	if hosts := n.agyDesktopHostPIDs(); len(hosts) > 0 {
		if h, idx := n.runtimes.localAgyDesktopIn(line, hosts); h != nil && idx > 0 {
			return h, idx
		}
	}
	return nil, -1
}

// runtimeSessionWorkerInLine 在 line（最近祖先优先）中查找第一个经内核校验的运行时 1:1 会话 worker。
func (n *Node) runtimeSessionWorkerInLine(line []int, parent func(int) (int, error)) (runtimeSessionWorker, bool) {
	if n.runtimes == nil || len(line) == 0 {
		return runtimeSessionWorker{}, false
	}
	workers := n.runtimes.sessionWorkers()
	if len(workers) == 0 {
		return runtimeSessionWorker{}, false
	}
	byPID := make(map[int]runtimeSessionWorker, len(workers))
	for _, w := range workers {
		if w.pid <= 0 || !strictDescendant(w.pid, w.runtimePID, parent) {
			continue
		}
		if w.role == sessionWorkerRoleAgent {
			if n.isAssistantSession(w.session) || n.runtimeAssistant(w.session) {
				continue
			}
		} else {
			if !n.runtimeAssistantChat(w.host, w.session) && n.guestOf(w.session) == nil {
				continue
			}
		}
		byPID[w.pid] = w
	}
	for _, p := range line {
		if w, ok := byPID[p]; ok {
			return w, true
		}
	}
	return runtimeSessionWorker{}, false
}

// verifiedTerminalAgentCaller 仅凭内核进程树与终端宿主引擎活体进程解析终端 Coding Agent（Claude / Codex / Herdr / Orca）。
// 严禁仅凭调用进程自身环境变量（line[0] 的 HERDR_PANE_ID / ORCA_PANE_ID / CODEX_THREAD_ID）或请求字段授信，
// 防止脱离进程树（setsid 双重 fork）或跨 Pane 进程冒充运行中的 Codex / 终端 Agent 会话。
func (n *Node) verifiedTerminalAgentCaller(ctx context.Context, pid int, line []int, parent func(int) (int, error), req sockRequest) string {
	// 1. 先检查是否为活体 Claude 进程（防止 Claude 进程内通过环境变量伪造 CODEX_THREAD_ID 或他人 HERDR_PANE）。
	for _, ancestor := range line {
		if c, ok := n.liveClaudeForPID(ancestor); ok {
			if n.isAssistantSession(c.SessionID) {
				return ""
			}
			if req.Pane != "" {
				if paneSess := n.paneCaller(req.Pane); paneSess != "" && paneSess != c.SessionID {
					n.logf("security: %s claude pid=%d session=%s spoofed pane=%s: locked to kernel claude session",
						req.Kind, pid, short(c.SessionID), req.Pane)
				}
			}
			return c.SessionID
		}
	}

	// 2. 匹配节点已登记的内核 Pane 活体 PID（ForegroundPID / codexPanePIDs / codices.byPanePID / panePIDs，含 procStartMark 防 PID 复用）。
	//    完全不依赖可由调用进程伪造的 /proc/<pid>/environ。
	for _, ancestor := range line {
		if panes := n.panesForKnownPID(ancestor); len(panes) > 0 {
			if id := n.resolveVerifiedPaneList(pid, panes, req); id != "" {
				return id
			}
		}
	}

	// 3. 兜底：若 Pane 活体 PID 尚未缓存，仅将 req.Pane 与严格祖先（line[1:]，由外向内，排除调用进程自身 line[0]）的环境作为候选提示，
	//    且必须通过终端引擎活体进程列表 paneMatchesHostProcesses(ctx, pane, line) 完成内核进程树交叉验证后才可授信。
	var candidatePanes []string
	addPane := func(p string) {
		if p != "" && !slices.Contains(candidatePanes, p) {
			candidatePanes = append(candidatePanes, p)
		}
	}
	if req.Pane != "" {
		addPane(req.Pane)
	}
	for i := len(line) - 1; i >= 1; i-- {
		for _, p := range n.panesOfPID(line[i]) {
			addPane(p)
		}
	}
	for _, pane := range candidatePanes {
		if !n.paneMatchesHostProcesses(ctx, pane, line) {
			continue
		}
		if id := n.resolveVerifiedPaneList(pid, []string{pane}, req); id != "" {
			return id
		}
	}

	// 未命中任何经内核进程树或宿主引擎核实的会话（即便进程自身伪造了 CODEX_THREAD_ID / HERDR_PANE_ID 也一律 Fail-Closed）。
	if req.Pane != "" || req.CodexThreadID != "" || outermostCodexThread(line) != "" || len(n.panesOfPID(pid)) > 0 {
		n.logf("security: %s pid=%d unverified terminal/codex claim (pane=%q codex=%q): fail-closed",
			req.Kind, pid, req.Pane, short(req.CodexThreadID))
	}
	return ""
}

// resolveVerifiedPaneList 在已通过内核 PID 或宿主终端活体进程列表核实的 Pane 集合中锁定真实会话，
// 拒绝跨 Pane 或跨 Codex 线程的伪造声明。
func (n *Node) resolveVerifiedPaneList(pid int, panes []string, req sockRequest) string {
	ordered := panes
	if req.Pane != "" {
		if slices.Contains(panes, req.Pane) {
			ordered = append([]string{req.Pane}, panes...)
		} else {
			n.logf("security: %s pid=%d spoofed pane=%s outside kernel panes %v: locked to kernel pane",
				req.Kind, pid, req.Pane, panes)
		}
	}
	for _, pane := range ordered {
		id := n.paneCaller(pane)
		if id == "" || n.isAssistantSession(id) {
			continue
		}
		if req.CodexThreadID != "" && !n.codexSessionMatchesThread(id, req.CodexThreadID) {
			n.logf("security: %s pid=%d pane=%s session=%s spoofed codex_thread_id=%s: locked to kernel pane session",
				req.Kind, pid, pane, short(id), short(req.CodexThreadID))
		}
		return id
	}
	return ""
}

// inManagedSessionTree 判断进程 pid 是否处于任何 Persona 托管的会话进程树中（含 Assistant、Guest、Runtime 或 Agent Pane）。
// 用于禁止 Agent 进程树内调用 operator.auth.login 发起人类终端授权。
func (n *Node) inManagedSessionTree(ctx context.Context, pid int, parent func(int) (int, error), req sockRequest) bool {
	if pid <= 0 {
		return false
	}
	line := lineage(pid, parent)
	if _, ok := assistantIn(line, n.localAssistantRoots()); ok {
		return true
	}
	if _, ok := n.runtimeSessionWorkerInLine(line, parent); ok {
		return true
	}
	if h, idx := n.runtimeTreeInLine(line); h != nil && idx > 0 {
		return true
	}
	if n.verifiedTerminalAgentCaller(ctx, pid, line, parent, req) != "" {
		return true
	}
	return false
}

// cliCatalog 处理统一 CLI 的工具目录自发现请求（kind="cli.catalog"）。
// 仅向经内核校验的 Assistant、Agent 或已获批 Operator 返回其有权访问的全部工具元数据；
// CallerUnattributed 与 CallerGuest 一律 Fail-Closed 拒绝。
func (n *Node) cliCatalog(ctx context.Context, c net.Conn, req sockRequest) any {
	id := n.resolveCaller(ctx, c, req)
	if req.Operator && !id.IsOperator() {
		return map[string]any{
			"error": "operator session is not authenticated: run `persona auth login` from your terminal",
			"kind":  proto.ToolErrorUnavailable,
		}
	}
	switch id.Kind {
	case callerUnattributed:
		return map[string]any{
			"error": "unverified caller: run inside a Persona session or authenticate your terminal with `persona auth login`",
			"kind":  proto.ToolErrorUnavailable,
		}
	case callerGuest:
		return map[string]any{
			"error": toolVisibilityDenied().Content[0].Text,
			"kind":  proto.ToolErrorUnavailable,
		}
	}
	if n.peer == nil {
		return map[string]any{"error": "Persona hub error: not connected", "kind": proto.ToolErrorUnavailable}
	}
	assistant := id.IsAssistant() || id.IsOperator()
	params := assistantwire.MCPToolsQuery{
		SessionID:      wireids.SessionID(id.SessionID),
		Assistant:      assistant,
		Guest:          false,
		Operator:       id.IsOperator(),
		Channel:        "cli",
		CallerCwd:      n.mcpCallerCwd(c, id.SessionID),
		ToolSet:        id.ToolSet,
		WithVisibility: true,
	}
	if len(req.Input) > 0 {
		var in struct {
			Revision string `json:"revision"`
		}
		if json.Unmarshal(req.Input, &in) == nil && in.Revision != "" {
			params.Revision = in.Revision
		}
	}
	res, err := n.discoverMCP(ctx, params)
	if err != nil {
		return map[string]any{"tools": []proto.Tool{}, "error": err.Error(), "kind": proto.ToolErrorUnavailable}
	}
	if res.Error != "" {
		return map[string]any{"tools": []proto.Tool{}, "error": string(res.Error), "kind": proto.ToolErrorUnavailable}
	}
	visibility := discoveryVisibility(res)
	if res.Tools != nil && id.Runtime != nil && id.IsAssistant() && id.ToolSet == "" {
		res.Tools = append(res.Tools, visibility.Filter(n.gateTools(), compat.MCPToolIdentity)...)
	}
	res.ToolVisibility = nil
	if res.Tools == nil {
		res.Tools = []proto.Tool{}
	}
	return map[string]any{
		"tools":    res.Tools,
		"revision": res.Revision,
		"caller":   callerKindName(id.Kind),
		"session":  wireids.SessionID(id.SessionID),
	}
}

// isReadonlyCodexSandbox 判断当前请求是否来自 Codex 的 OS 只读沙箱会话（无法连 UDS 需保留最小 MCP 兜底）。
func (n *Node) isReadonlyCodexSandbox(sessionID string) bool {
	if sessionID == "" {
		return false
	}
	if st, ok := n.state.get(sessionID); ok && st.AppMode == "plan" {
		if n.codices != nil {
			if _, ok := n.codexSource(sessionID); ok {
				return true
			}
		}
		if strings.HasPrefix(sessionID, "c0de-") {
			return true
		}
		n.mu.Lock()
		a, ok := n.agents[sessionID]
		n.mu.Unlock()
		if ok && a.Agent == "codex" {
			return true
		}
	}
	return false
}
