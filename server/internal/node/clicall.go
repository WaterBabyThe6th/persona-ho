package node

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantskills"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/proto"
)

// A connector's command line (personad tool, internal/toolcli) reaches the hub through the node's socket like the MCP
// server, but the node, not the caller, says whether the assistant is asking. Only an assistant's own process or a
// verified runtime worker, or one of their descendants (its Bash tool), gets the assistant's tools. Any other caller
// (an agent, a program run by hand) is refused; so is a system where the other end of a socket cannot be known.
//
// The MCP server's requests (mcp.tools, mcp.call) have their own process checks (mcpAssistantOf): its PERSONA_ASSISTANT is
// repeated by every process started with the assistant's environment, an agent in an engine started from the
// assistant's Bash tool among them. Such an agent still counts as the assistant while its engine stays a descendant of
// the assistant's process (a server the Bash tool did not detach), as any program run there does.

// ancestorsMost bounds the walk up the process tree.
const ancestorsMost = 64

// errNoPeer: this system does not tell the process at the other end of a socket (peer_other.go).
var errNoPeer = errors.New("the process at the other end of a socket is not known on this system")

// assistantCaller is the assistant conversation whose process is c's peer or an ancestor of it.
func (n *Node) assistantCaller(c net.Conn) (string, bool) {
	pid, err := peerPID(c)
	if err != nil {
		return "", false
	}
	return n.assistantOf(pid, parentPID)
}

// assistantOf is the assistant conversation whose process is pid or an ancestor of it (parent gives a process's).
func (n *Node) assistantOf(pid int, parent func(int) (int, error)) (string, bool) {
	return assistantIn(lineage(pid, parent), n.assistantRoots())
}

// assistantIn is the assistant conversation whose process is one of pids, the first one found.
func assistantIn(pids []int, roots map[int]string) (string, bool) {
	for _, p := range pids {
		if id, ok := roots[p]; ok {
			return id, true
		}
	}
	return "", false
}

func strictDescendant(pid, ancestor int, parent func(int) (int, error)) bool {
	if pid <= 1 || ancestor <= 1 || pid == ancestor {
		return false
	}
	return slices.Contains(lineage(pid, parent)[1:], ancestor)
}

// lineage is pid and its ancestors, nearest first, as far as parent tells: up to ancestorsMost, init not included.
func lineage(pid int, parent func(int) (int, error)) []int {
	var out []int
	for range ancestorsMost {
		out = append(out, pid)
		next, err := parent(pid)
		if err != nil || next <= 1 || next == pid {
			break
		}
		pid = next
	}
	return out
}

// nodeLineage is this node's process and its ancestors (a variable for tests, whose runtimes run in the node's
// process).
var nodeLineage = func() []int { return lineage(os.Getpid(), parentPID) }

func (n *Node) assistantRoots() map[int]string {
	roots := n.localAssistantRoots()
	for _, worker := range n.runtimes.assistantWorkers() {
		if _, exists := roots[worker.pid]; !exists && strictDescendant(worker.pid, worker.runtimePID, parentPID) &&
			n.runtimeAssistantChat(worker.host, worker.session) {
			roots[worker.pid] = worker.session
		}
	}
	return roots
}

// localAssistantRoots are the processes this node runs for the assistant, by pid, each with the session its calls go to
// the hub with: a conversation's, the warm spare's (its MCP server lists the tools as it starts, before a conversation
// adopts it), and a Codex process's key until its thread exists (the key its MCP server says, resolveAssistantKey).
func (n *Node) localAssistantRoots() map[int]string {
	type root struct {
		id, start string
	}
	found := map[int]root{}
	add := func(id string, p *assistantProc) {
		// A process that has exited, or whose Wait has returned, no longer owns its pid: the system may have given it
		// to another process, which must not speak as this conversation.
		if p == nil || p.cmd == nil || p.cmd.Process == nil || !p.attributable() {
			return
		}
		if id == "" && p.cx != nil {
			id = p.cx.key
		}
		if id != "" {
			found[p.cmd.Process.Pid] = root{id, p.pidStart}
		}
	}
	n.mu.Lock()
	for id, p := range n.procs {
		add(id, p)
	}
	for _, p := range n.akeys {
		add(p.id, p)
	}
	if n.spare != nil {
		add(n.spare.id, n.spare)
	}
	n.mu.Unlock()
	roots := make(map[int]string, len(found))
	for pid, r := range found {
		// Read outside n.mu (it reads the system's process table). A pid whose start mark has changed since the
		// process started is another process now; without a mark at start ("" where the system does not tell) the
		// liveness above is all there is.
		if r.start != "" && procStartMarkOf(pid) != r.start {
			continue
		}
		roots[pid] = r.id
	}
	return roots
}

// mcpSession is the session and the assistant's word an MCP server's request (mcp.tools, mcp.call) goes to the hub
// with. The server's word that it is the assistant's is taken only when the node says so too (mcpAssistantOf, for the
// process at the other end of c); a request it refuses goes as an agent's, with the session it names. A request that
// does not say so is not made one. rt is the connected runtime whose assistant conversation it is (Antigravity's, whose
// MCP server is `personad mcp` too), nil for one this node runs itself.
func (n *Node) mcpSession(c net.Conn, req sockRequest) (string, bool, *runtimeConn) {
	if !req.Assistant {
		if bound, ok := n.assistantCaller(c); ok {
			// A process spawned for an assistant conversation (including an attested origin:inbox worker)
			// must never strip its session identity or origin by setting assistant=false. Keep assistant=false
			// (no privilege escalation) while locking session_id to the OS-verified conversation.
			return n.canonicalAssistantSession(bound), false, nil
		}
		return req.SessionID, false, nil
	}
	pid, err := peerPID(c)
	if id, rt, ok := n.mcpAssistantOf(pid, err, parentPID, req.SessionID); ok {
		return id, true, rt
	}
	n.logf("%s: the caller (pid %d) says it is the assistant, but its process is not one Persona runs for the assistant: answered as an agent's", req.Kind, pid)
	return req.SessionID, false, nil
}

// mcpAssistantOf is the session of the assistant conversation whose MCP server is the process pid (err: why it is not
// known; parent gives a process's; session: the one the request names), or false:
//   - pid or an ancestor is a process this node runs for the assistant: that conversation's session, whatever the
//     request names;
//   - pid or an ancestor is a connected runtime that runs assistant conversations (caps.assistant): they run in the
//     runtime's processes, not the node's (assistant_runtime.go), and the runtime names their sessions, so the
//     request's, when it can be one of that runtime's assistant conversations (runtimeMayName);
//   - the system does not tell who is at the other end of a socket (errNoPeer): the request's session, if it is one
//     this node runs for the assistant, or an assistant conversation of a connected runtime that runs them.
//
// Any other caller is not the assistant. The runtime is the one that vouches (nil: a process of this node's).
func (n *Node) mcpAssistantOf(pid int, err error, parent func(int) (int, error), session string) (string, *runtimeConn, bool) {
	if errors.Is(err, errNoPeer) {
		canonical := n.canonicalAssistantSession(session)
		if n.assistantSession(canonical) {
			return canonical, nil, true
		}
		if h, _, _ := n.runtimes.belongs(session); n.runtimeAssistantChat(h, session) {
			return session, h, true
		}
		return "", nil, false
	}
	if err != nil {
		return "", nil, false
	}
	line := lineage(pid, parent)
	if id, ok := assistantIn(line, n.localAssistantRoots()); ok {
		return id, nil, true
	}
	if h := n.runtimes.assistantIn(line); h != nil {
		// 先检查统一 1:1 会话 worker：若命中普通 Agent worker 则硬拒绝，绝不允许借共享 companion 进程树冒充助手。
		if w, ok := n.runtimeSessionWorkerInLine(line, parent); ok && w.host == h {
			if w.role == sessionWorkerRoleAgent {
				return "", nil, false
			}
			return w.session, h, true
		}
		// When the caller descends from a verified runtime assistant worker PID, force-bind to that worker's own
		// session (ignoring any caller-supplied session_id) just like localAssistantRoots(), closing cross-session
		// PERSONA_SESSION_ID spoofing from shells spawned inside an origin:inbox or ordinary assistant worker.
		if workerSession, ok := n.runtimeWorkerInLine(h, line, parent); ok {
			return workerSession, h, true
		}
		// 启用 session_pid_attest 的运行时或已存在独立 assistant worker 的 agy 运行时彻底关闭 runtimeMayName 宽容回退。
		if h.supportsSessionPIDAttest() || (h.isAgyRuntime() && len(n.runtimes.assistantWorkers()) > 0) {
			return "", nil, false
		}
		if n.runtimeMayName(h, session) {
			return session, h, true
		}
	}
	return "", nil, false
}

// runtimeWorkerInLine returns the session of the nearest verified assistant worker of h present in process lineage
// line, ignoring any self-reported session ID.
func (n *Node) runtimeWorkerInLine(h *runtimeConn, line []int, parent func(int) (int, error)) (string, bool) {
	if h == nil || len(line) == 0 {
		return "", false
	}
	roots := map[int]string{}
	for _, w := range n.runtimes.assistantWorkers() {
		if w.host != h {
			continue
		}
		if strictDescendant(w.pid, w.runtimePID, parent) && n.runtimeAssistantChat(h, w.session) {
			roots[w.pid] = w.session
		}
	}
	if len(roots) == 0 {
		return "", false
	}
	return assistantIn(line, roots)
}

// runtimeWorkerCaller: the process at the other end of c is session's own, when runtime rt reported the worker that
// runs it (runtime.assistant_pids, verified): one of the worker's descendants. Another process of rt's (an Agent's
// chat, another assistant conversation) does not get to name it. Without a report for session, or where the system
// does not tell who is at the other end (errNoPeer), the runtime's word stands, as in mcpAssistantOf.
func (n *Node) runtimeWorkerCaller(c net.Conn, rt *runtimeConn, session string) bool {
	for _, w := range n.runtimes.assistantWorkers() {
		if w.host != rt || w.session != session {
			continue
		}
		pid, err := peerPID(c)
		if errors.Is(err, errNoPeer) {
			return true
		}
		return err == nil && slices.Contains(lineage(pid, parentPID), w.pid)
	}
	return true
}

// runtimeCallerImpersonates: the process at the other end of c descends from an assistant worker runtime rt reported
// (runtime.assistant_pids, verified) for a conversation other than session, and from none of session's own: one
// conversation's process naming another's session. Without reported workers, without the caller's pid (errNoPeer) or
// when no reported worker is its ancestor, nothing says it is another conversation's, and the runtime's word stands.
func (n *Node) runtimeCallerImpersonates(c net.Conn, rt *runtimeConn, session string) bool {
	if rt == nil {
		return false
	}
	workers := n.runtimes.assistantWorkers()
	if len(workers) == 0 {
		return false
	}
	pid, err := peerPID(c)
	if err != nil {
		return false
	}
	return otherAssistantWorker(workers, rt, session, lineage(pid, parentPID), func(worker string) bool {
		return worker == session || n.canonicalAssistantSession(worker) == n.canonicalAssistantSession(session)
	})
}

// otherAssistantWorker: line (a caller and its ancestors) holds a worker of rt's, and every such worker runs a
// conversation other than session (same tells a worker's session is session's).
func otherAssistantWorker(workers []runtimeAssistantWorker, rt *runtimeConn, session string, line []int, same func(worker string) bool) bool {
	other := false
	for _, w := range workers {
		if w.host != rt || !slices.Contains(line, w.pid) {
			continue
		}
		if same(w.session) {
			return false
		}
		other = true
	}
	return other
}

// assistantSession: session is the one a process this node runs for the assistant goes to the hub with.
func (n *Node) assistantSession(session string) bool {
	for _, id := range n.localAssistantRoots() {
		if id == session {
			return true
		}
	}
	return false
}

// runtimeMayName: session, named by a process of runtime h (one that runs assistant conversations), can be one of
// them: not one this node runs itself, and, once a runtime lists it, h's assistant conversation (runtimeAssistantChat).
// One no runtime lists yet passes if it is shaped like a runtime's: a runtime's chat lists the tools as it starts,
// before the runtime lists it (integrations/antigravity).
func (n *Node) runtimeMayName(h *runtimeConn, session string) bool {
	if n.assistantSession(session) {
		return false
	}
	if _, _, known := n.runtimes.belongs(session); known {
		return n.runtimeAssistantChat(h, session)
	}
	return runtimeSessionID(session)
}

// runtimeAssistantChat: session is an assistant conversation that runtime h, one that runs them (caps.assistant), has.
func (n *Node) runtimeAssistantChat(h *runtimeConn, session string) bool {
	return h != nil && h.assistant() && n.runtimes.owns(h, session) && n.runtimeAssistant(session)
}

type assistantPrepareState struct {
	connectors        []string
	workGuide         bool
	workGuideFeatures nodeproto.WorkGuideFeatures
	clis              map[string]string // command name → connector id
	// trackKind is the kind of the directory's track as the manager last said it (assistant.prepare track_kind):
	// its processes' PERSONA_TRACK_KIND; "" from a manager that does not say it.
	trackKind string
	// categories is the comma-separated default information categories of the directory's track as the manager last
	// said them (assistant.prepare categories): its processes' PERSONA_CATEGORIES when categoriesKnown is true.
	categories      string
	categoriesKnown bool
}

// assistantPrepareDir gives prepare and running sessions the same key, including symlinked data directories.
func assistantPrepareDir(cwd string) string {
	if cwd == "" {
		return ""
	}
	return realPath(filepath.Clean(cwd))
}

// mayCall says whether this directory's command lines may call tool: one of a connector signed in as of its last
// assistant.prepare ("<id>_…", the connector's own tools and its <id>_cli).
func (n *Node) mayCall(cwd, tool string) bool {
	return slices.ContainsFunc(n.signedInConnectors(cwd), func(id string) bool { return strings.HasPrefix(tool, id+"_") })
}

func verifiedSessionRequiredMsg(name string) string {
	if assistantwire.IsA2ATool(name) {
		return "A2A requires a verified local session"
	}
	return name + " requires a verified local Persona session"
}

// cliCall 统一处理 `persona` / `personad cli` / `personad tool` 的工具调用。
// 100% 依赖内核态 resolveCaller 裁决身份（严禁盲信请求体或环境变量里的 session_id / assistant / pane / codex_thread_id），
// 对 CallerUnattributed 与 CallerGuest 一律 Fail-Closed 拒绝；已验证身份的全部授权工具交由 Manager 侧双闸门裁决执行。
func (n *Node) cliCall(ctx context.Context, c net.Conn, req sockRequest) proto.ToolResult {
	req.Name = compat.MCPToolIdentity(req.Name)
	id := n.resolveCaller(ctx, c, req)
	if req.Operator && !id.IsOperator() {
		return proto.ErrorResult(proto.ToolErrorUnavailable, "operator session is not authenticated: run `persona auth login` from your terminal", 0)
	}
	switch id.Kind {
	case callerUnattributed:
		if req.Name == "task_spawn" {
			return proto.ErrorResult(proto.ToolErrorUnavailable, "task_spawn is not available: no verified local Agent session", 0)
		}
		if strings.HasPrefix(req.Name, "onepassword_") && !isOnePasswordReadTool(req.Name) {
			return proto.ErrorResult(proto.ToolErrorUnavailable, req.Name+" is not an available 1Password tool; use onepassword_vaults, onepassword_search, onepassword_item, or personad tool secret_store --from-file -", 0)
		}
		return proto.ErrorResult(proto.ToolErrorUnavailable, verifiedSessionRequiredMsg(req.Name), 0)
	case callerGuest:
		return toolVisibilityDenied()
	}

	if id.IsAgent() && strings.HasPrefix(req.Name, "onepassword_") && !isOnePasswordReadTool(req.Name) {
		return proto.ErrorResult(proto.ToolErrorUnavailable, req.Name+" is not an available 1Password tool; use onepassword_vaults, onepassword_search, onepassword_item, or personad tool secret_store --from-file -", 0)
	}

	if id.IsAssistant() && (slices.Contains(assistantwire.AgentToolNames, req.Name) || req.Name == "task_spawn") {
		return proto.ErrorResult(proto.ToolErrorUnavailable, req.Name+" is not available: Agent-only tool cannot be called from an assistant session", 0)
	}

	assistant := id.IsAssistant() || id.IsOperator()
	session := id.SessionID

	// 兼容旧版：多 Manager 同机隔离下，已准备目录的助手仅允许调用自身目录已登录连接器的 <id>_cli 规划器（内置与其他授权工具由 Manager 裁决）。
	if id.IsAssistant() && strings.HasSuffix(req.Name, "_cli") {
		cwd := n.assistantSessionCwd(session)
		if !n.mayCall(cwd, req.Name) {
			return proto.ErrorResult(proto.ToolErrorUnavailable, req.Name+" is not available: the command line calls only the tools of the hub's connectors that are signed in", 0)
		}
	}

	if req.Name == toolMailSaveAttachment { // writes on this machine (mailattachment.go)
		return n.saveMailAttachment(ctx, req.Args, session, assistant, false)
	}

	// 运行时助手的本地 command gate 工具（例如 lark-cli / 受控网关）同样通过 CLI 可达。
	if id.Runtime != nil && id.IsAssistant() && id.ToolSet == "" && n.runtimeAssistantChat(id.Runtime, session) {
		if g := n.gateTool(req.Name); g != nil {
			if !n.localToolVisible(ctx, session, req.Name) {
				return toolVisibilityDenied()
			}
			return n.assistantGateTool(ctx, g, session, req.Args)
		}
	}

	if n.peer == nil {
		return proto.ErrorResult(proto.ToolErrorUnavailable, "Persona hub error: not connected", 0)
	}

	var res proto.ToolResult
	params := map[string]any{
		"name":       req.Name,
		"args":       req.Args,
		"session_id": session,
		"assistant":  assistant,
		"guest":      false,
	}
	if id.IsOperator() {
		params["operator"] = true
	}
	n.putMCPCallerCwd(c, params, session)
	n.putSourcePermission(c, params, session, req.Name, req.Args)
	if id.Origin != "" {
		params["origin"] = id.Origin
	}
	if err := n.peer.Call(ctx, "mcp.call", params, &res); err != nil {
		return proto.ErrorResult(proto.ToolErrorUnavailable, "Persona hub error: "+err.Error(), 0)
	}
	n.toolViews.stripResult(session, req.Name, &res)
	return res
}

func (n *Node) assistantSessionCwd(session string) string {
	n.mu.Lock()
	cwd := ""
	p := n.procs[session]
	if p != nil {
		cwd = p.cwd
	}
	n.mu.Unlock()
	if p == nil {
		if st, ok := n.state.get(session); ok && st.Cwd != "" {
			cwd = st.Cwd
		} else if s, _, ok := n.runtimes.rowOf(session); ok && s.Cwd != "" {
			cwd = s.Cwd
		} else if n.runtimeAssistant(session) {
			cwd = identity.AssistantDir(n.home)
		}
	}
	return cwd
}

// a2aCaller binds a shell or MCP process to a local execution session. The
// requested session alone is never sufficient to read another agent's mailbox.
func (n *Node) a2aCaller(ctx context.Context, c net.Conn, req sockRequest, claimed string) (string, bool) {
	if id, ok := n.assistantCaller(c); ok {
		n.mu.Lock()
		p := n.procs[id]
		round := p != nil && p.toolSet == roundToolSet
		n.mu.Unlock()
		if round {
			return "", false
		}
		return id, true
	}
	pid, err := peerPID(c)
	if err != nil {
		return "", false
	}
	return n.a2aAgentCallerCtx(ctx, pid, parentPID, req, claimed), false
}

// a2aAgentCallerOf resolves a non-assistant Agent caller from its peer process lineage and environment.
// It never grants assistant authority and never trusts a caller-supplied session_id on its own.
func (n *Node) a2aAgentCallerOf(pid int, parent func(int) (int, error), req sockRequest, claimed string) string {
	return n.a2aAgentCallerCtx(context.Background(), pid, parent, req, claimed)
}

func (n *Node) a2aAgentCallerCtx(ctx context.Context, pid int, parent func(int) (int, error), req sockRequest, claimed string) string {
	line := lineage(pid, parent)
	// A process inside a connected local runtime's tree (such as Antigravity's companion -> agy acp ->
	// mcp-proxy.mjs / run_command, or Antigravity Desktop's language_server -> run_command / mcp)
	// stays scoped to that runtime so it cannot pivot into another runtime, Codex thread, or ancestor pane.
	if id, inRuntime := n.runtimeAgentCaller(line, req, claimed); inRuntime {
		return id
	}
	envThread := outermostCodexThread(line)
	if req.CodexThreadID != "" || envThread != "" {
		if req.CodexThreadID != "" && envThread != "" && envThread != req.CodexThreadID {
			return ""
		}
		thread := envThread
		if thread == "" {
			// Request named a Codex thread whose env could not be read from the peer/ancestors
			// (for example, a restricted macOS binary). Accept only when a verified pane in the
			// caller's lineage runs this exact Codex thread — never trust the request alone and
			// never fall back to a stale pane belonging to another session.
			return n.verifiedCodexPaneCaller(ctx, line, req.Pane, req.CodexThreadID, claimed)
		}
		if id := n.taskCodexCaller(thread); id != "" {
			if (claimed == "" || claimed == id) && !n.isAssistantSession(id) {
				return id
			}
			return ""
		}
		if id := n.verifiedCodexPaneCaller(ctx, line, req.Pane, thread, claimed); id != "" {
			return id
		}
		if id := n.liveCodexAgentForThread(thread); id != "" && (claimed == "" || claimed == id) && !n.isAssistantSession(id) {
			return id
		}
		return ""
	}
	// Prefer a verified live Claude process in the caller's lineage over a pane
	// binding: a pane can be stale after /clear or host a nested Claude process,
	// and sourcePermission attributes permissions to the nearest live Claude PID.
	for _, ancestor := range line {
		if c, ok := n.liveClaudeForPID(ancestor); ok {
			if (claimed == "" || claimed == c.SessionID) && !n.isAssistantSession(c.SessionID) {
				return c.SessionID
			}
			return ""
		}
	}
	for _, ancestor := range line {
		if id := n.verifiedPaneAncestor(ancestor, req.Pane, claimed); id != "" {
			return id
		}
		if id := readClaudeSessionID(n.claudeSessionFile(ancestor)); id != "" && (claimed == "" || claimed == id) && !n.isAssistantSession(id) {
			return id
		}
	}
	if req.Pane != "" {
		if id := n.paneCaller(req.Pane); id != "" && (claimed == "" || claimed == id) && !n.isAssistantSession(id) && n.paneMatchesHostProcesses(ctx, req.Pane, line) {
			return id
		}
	}
	return ""
}

// outermostCodexThread returns the CODEX_THREAD_ID carried by the ancestor closest to the root
// in line (empty when none carries one). Taking the outermost binding prevents a child command
// inside a Codex shell from overriding CODEX_THREAD_ID to impersonate another thread.
func outermostCodexThread(line []int) string {
	for i := len(line) - 1; i >= 0; i-- {
		if t := paneEnvOfPID(line[i])["CODEX_THREAD_ID"]; t != "" {
			return t
		}
	}
	return ""
}

// codexSessionMatchesThread reports whether public session id represents raw Codex thread.
func (n *Node) codexSessionMatchesThread(id, thread string) bool {
	if id == "" || !validID(thread) {
		return false
	}
	if id == thread {
		return true
	}
	if src, ok := n.codexSource(id); ok && src.thread == thread {
		return true
	}
	if r := n.codices; r != nil && strings.HasPrefix(id, "c0de-") {
		r.mu.Lock()
		legacy := r.config.LegacyHome
		homes := slices.Clone(r.config.Homes)
		for _, h := range r.byPane {
			if h != "" && !slices.Contains(homes, h) {
				homes = append(homes, h)
			}
		}
		r.mu.Unlock()
		for _, home := range homes {
			if codexSourceID(home, thread, legacy) == id {
				return true
			}
		}
	}
	return false
}

// panesForKnownPID returns known panes whose verified live process PID equals pid, without
// reading process environments (for example on macOS where SIP shells or Hardened Runtime
// binaries hide environment blocks from kern.procargs2 / ps -E).
func (n *Node) panesForKnownPID(pid int) []string {
	if pid <= 1 || slices.Contains(nodeLineage(), pid) {
		return nil
	}
	type checkedPane struct {
		pane, start string
	}
	var out []string
	add := func(pane string) {
		if pane != "" && !slices.Contains(out, pane) {
			out = append(out, pane)
		}
	}
	var codexChecks []checkedPane
	var claudePanes []string
	n.mu.Lock()
	for _, a := range n.agents {
		if a.PaneID != "" && a.ForegroundPID == pid {
			add(a.PaneID)
		}
	}
	for pane, cached := range n.codexPanePIDs {
		if cached.pid == pid {
			codexChecks = append(codexChecks, checkedPane{pane: pane, start: cached.start})
		}
	}
	for pane, c := range n.panePIDs {
		if c.pid == pid {
			claudePanes = append(claudePanes, pane)
		}
	}
	n.mu.Unlock()
	if r := n.codices; r != nil {
		r.mu.Lock()
		for pane, rpid := range r.byPanePID {
			if rpid == pid {
				codexChecks = append(codexChecks, checkedPane{pane: pane, start: r.byPanePIDStart[pane]})
			}
		}
		r.mu.Unlock()
	}
	if len(codexChecks) > 0 {
		mark := procStartMarkOf(pid)
		for _, c := range codexChecks {
			if c.start == "" || (mark != "" && mark == c.start) {
				add(c.pane)
			}
		}
	}
	if len(claudePanes) > 0 && readClaudeSessionID(n.claudeSessionFile(pid)) != "" {
		for _, pane := range claudePanes {
			add(pane)
		}
	}
	return out
}

// paneMatchesHostProcesses asks the pane's terminal engine for its live foreground PIDs and checks
// whether at least one belongs to the kernel-verified caller lineage.
func (n *Node) paneMatchesHostProcesses(ctx context.Context, pane string, line []int) bool {
	if pane == "" || len(line) == 0 || n.hosts == nil {
		return false
	}
	if ctx == nil {
		ctx = context.Background()
	}
	lookupCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	pids, err := n.paneProcesses(lookupCtx, pane)
	if err != nil || len(pids) == 0 {
		return false
	}
	nodeAncestors := nodeLineage()
	for _, p := range pids {
		if p > 1 && slices.Contains(line, p) && !slices.Contains(nodeAncestors, p) {
			return true
		}
	}
	return false
}

// verifiedPaneAncestor checks whether ancestor belongs to a known Agent pane (matching reqPane when
// provided, or any verified pane on ancestor when the child's environment stripped the pane variable).
func (n *Node) verifiedPaneAncestor(ancestor int, reqPane, claimed string) string {
	check := func(panes []string) string {
		if len(panes) == 0 {
			return ""
		}
		if reqPane != "" {
			if !slices.Contains(panes, reqPane) {
				return ""
			}
			if id := n.paneCaller(reqPane); id != "" && (claimed == "" || claimed == id) && !n.isAssistantSession(id) {
				return id
			}
			return ""
		}
		for _, pane := range panes {
			if id := n.paneCaller(pane); id != "" && (claimed == "" || claimed == id) && !n.isAssistantSession(id) {
				return id
			}
		}
		return ""
	}
	if id := check(n.panesOfPID(ancestor)); id != "" {
		return id
	}
	return check(n.panesForKnownPID(ancestor))
}

// verifiedCodexPaneCaller checks whether a verified pane in line runs the exact Codex thread.
// Unlike verifiedPaneAncestor, it refuses any pane whose session does not match thread so a
// shared Codex daemon's stale inherited pane can never be attributed to another thread.
func (n *Node) verifiedCodexPaneCaller(ctx context.Context, line []int, reqPane, thread, claimed string) string {
	if !validID(thread) {
		return ""
	}
	matchPane := func(pane string) string {
		if id := n.paneCaller(pane); id != "" && n.codexSessionMatchesThread(id, thread) && (claimed == "" || claimed == id) && !n.isAssistantSession(id) {
			return id
		}
		return ""
	}
	checkPanes := func(panes []string) string {
		if len(panes) == 0 {
			return ""
		}
		if reqPane != "" {
			if !slices.Contains(panes, reqPane) {
				return ""
			}
			return matchPane(reqPane)
		}
		for _, pane := range panes {
			if id := matchPane(pane); id != "" {
				return id
			}
		}
		return ""
	}
	for _, ancestor := range line {
		if id := checkPanes(n.panesOfPID(ancestor)); id != "" {
			return id
		}
	}
	for _, ancestor := range line {
		if id := checkPanes(n.panesForKnownPID(ancestor)); id != "" {
			return id
		}
	}
	if reqPane != "" {
		if id := matchPane(reqPane); id != "" && n.paneMatchesHostProcesses(ctx, reqPane, line) {
			return id
		}
	}
	return ""
}

// liveCodexAgentForThread resolves a live Codex agent entry directly when the Codex rollout index
// has not yet registered thread in n.codices.threads.
func (n *Node) liveCodexAgentForThread(thread string) string {
	if !validID(thread) {
		return ""
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if a, ok := n.agents[thread]; ok && a.Agent == "codex" {
		return thread
	}
	return ""
}

// runtimeAgentCaller binds a connected local runtime's non-assistant Agent process (e.g., Antigravity's
// mcp-proxy.mjs / personad mcp or run_command shell calling personad tool, or Antigravity Desktop's
// language_server -> run_command / direct MCP child) to the session owned by that runtime.
// It walks strictly below the runtime/host process outermost-first so a shell's runtime-injected
// conversation binding cannot be overridden by deeper child processes.
func (n *Node) runtimeAgentCaller(line []int, req sockRequest, claimed string) (string, bool) {
	h, runtimeIdx := n.runtimes.localIn(line)
	if h == nil || runtimeIdx <= 0 {
		if hosts := n.agyDesktopHostPIDs(); len(hosts) > 0 {
			h, runtimeIdx = n.runtimes.localAgyDesktopIn(line, hosts)
		}
	}
	if h == nil || runtimeIdx <= 0 {
		return "", false
	}
	// 优先命中内核校验的 1:1 会话 worker，彻底阻断共享池下的 exec env 覆写攻击。
	if w, ok := n.runtimeSessionWorkerInLine(line, parentPID); ok && w.host == h {
		if w.role != sessionWorkerRoleAgent {
			return "", true
		}
		if n.isAssistantSession(w.session) || n.runtimeAssistant(w.session) {
			return "", true
		}
		if claimed != "" && claimed != w.session {
			return "", true
		}
		return w.session, true
	}
	// 启用 session_pid_attest 的运行时严禁回退读取 /proc/<pid>/environ（彻底根除 exec env 攻击面）。
	if h.supportsSessionPIDAttest() {
		return "", true
	}
	id := ""
	for i := runtimeIdx - 1; i >= 0; i-- {
		env := paneEnvOfPID(line[i])
		if len(env) == 0 {
			continue
		}
		if raw := env[agyConversationEnv]; raw != "" && h.isAgyRuntime() {
			id = n.runtimeAgySession(h, raw)
			break
		}
		if sid := runtimeEnvSessionID(env); sid != "" {
			id = sid
			break
		}
	}
	// A shared MCP stdio server spawned directly by a verified desktop host process (runtimeIdx == 1,
	// no intermediate user shell) may supply a per-call conversation ID from MCP tools/call _meta.
	if req.MCPConversationID != "" {
		if !h.isAgyRuntime() || runtimeIdx != 1 {
			if id == "" {
				return "", true
			}
			if metaID := n.runtimeAgySession(h, req.MCPConversationID); metaID != id {
				return "", true
			}
		} else if id == "" {
			id = n.runtimeAgySession(h, req.MCPConversationID)
		} else if metaID := n.runtimeAgySession(h, req.MCPConversationID); metaID != id {
			return "", true
		}
	}
	if id == "" || !n.runtimes.owns(h, id) {
		return "", true
	}
	if n.isAssistantSession(id) || n.runtimeAssistant(id) {
		return "", true
	}
	if claimed != "" && claimed != id {
		return "", true
	}
	return id, true
}

func (h *runtimeConn) isAgyRuntime() bool {
	if h == nil {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.hello.Runtime == agyRuntimeID || h.hello.Agent == agyAgent ||
		h.hello.Runtime == agyDesktopRuntimeID || h.hello.Agent == agyDesktopRuntimeID
}

func (n *Node) runtimeAgySession(h *runtimeConn, raw string) string {
	if !uuidRe.MatchString(raw) {
		return ""
	}
	standard := agyAgent + "-" + raw
	if n.runtimes.owns(h, standard) {
		return standard
	}
	return n.runtimes.uniqueSessionWithSuffix(h, "-"+raw)
}

// cliAgentCaller is the Agent session a command line's call of an Agent's own tool comes from: the one its Codex
// thread names when it names one, else the one in its pane (paneCaller); "" when none is known. The request's own
// session and assistant fields are never read: the node, not the caller, says whose call it is.
func (n *Node) cliAgentCaller(req sockRequest) string {
	if req.CodexThreadID != "" {
		return n.taskCodexCaller(req.CodexThreadID)
	}
	return n.paneCaller(req.Pane)
}

// Codex's shared daemon can inherit a different pane's environment. A tool's per-turn thread id takes precedence;
// resolve it to exactly one public session, including non-default Codex homes, and never fall back to a stale pane.
func (n *Node) taskCodexCaller(thread string) string {
	if n.codices == nil || !validID(thread) {
		return ""
	}
	n.codices.mu.Lock()
	defer n.codices.mu.Unlock()
	found := ""
	for id, src := range n.codices.threads {
		if src.thread == thread {
			if found != "" {
				return "" // identical raw thread ids in different Codex homes are ambiguous
			}
			found = id
		}
	}
	return found
}

// signedInConnectors are this directory's signed-in connectors as of its last assistant.prepare: whose built-in
// skills the assistant gets (assistantskills.Requires). An unprepared directory gets none.
func (n *Node) signedInConnectors(cwd string) []string {
	return n.skillSelection(cwd).Connectors
}

func (n *Node) skillSelection(cwd string) assistantskills.Selection {
	key := assistantPrepareDir(cwd)
	n.mu.Lock()
	state, prepared := n.assistantPrepared[key]
	n.mu.Unlock()
	if !prepared {
		// A resumed process may precede the first prepare after a node restart.
		// Only Persona's own installation stamp can carry the guide across it.
		state.workGuide = assistantskills.WorkGuideInstalled(filepath.Join(cwd, ".claude", "skills"))
	}
	return assistantskills.Selection{Connectors: slices.Clone(state.connectors), WorkGuide: state.workGuide, WorkGuideFeatures: state.workGuideFeatures}
}

// syncRuntimeSkillDir refreshes one runtime's native skills when an Assistant starts.
func (n *Node) syncRuntimeSkillDir(cwd, dir string) {
	n.assistantSkillsMu.Lock()
	defer n.assistantSkillsMu.Unlock()
	if err := assistantskills.Sync(dir, assistantskills.UserDir(), n.skillSelection(cwd), n.logger.Printf); err != nil {
		n.logger.Printf("assistant: skills: %v", err)
	}
}

// syncAssistantSkills provisions native skills and connector commands during prepare. Both runtimes need the
// always-available views guide before the node selects compact instructions; the optional work guide follows selection.
func (n *Node) syncAssistantSkills(cwd string) error {
	selection := n.skillSelection(cwd)
	dirs := []string{filepath.Join(cwd, ".claude", "skills"), filepath.Join(cwd, ".agents", "skills")}
	var syncErr error
	for _, d := range dirs {
		if err := assistantskills.Sync(d, assistantskills.UserDir(), selection, n.logger.Printf); err != nil {
			syncErr = errors.Join(syncErr, err)
		}
	}
	n.writeCLIs(cwd, n.connectorCLIs(cwd))
	return syncErr
}

// connectorCLIs are this directory's signed-in connectors' command lines as of its last assistant.prepare.
func (n *Node) connectorCLIs(cwd string) map[string]string {
	key := assistantPrepareDir(cwd)
	n.mu.Lock()
	defer n.mu.Unlock()
	return maps.Clone(n.assistantPrepared[key].clis)
}

// assistantBin keeps the default assistant's existing PATH; every other directory gets its own wrappers so preparing
// one manager cannot remove another's commands or change which connector a shared command name calls.
func (n *Node) assistantBin(cwd string) string {
	key := assistantPrepareDir(cwd)
	if key == assistantPrepareDir(n.assistantDirOf(".persona/assistant")) {
		return filepath.Join(n.dir, "assistant-bin")
	}
	return filepath.Join(n.dir, "assistant-bins", fmt.Sprintf("%x", sha256.Sum256([]byte(key))))
}

// cliMark is in every command line the node writes on the assistant's PATH: one it wrote and no longer has a
// connector for goes, other files there (a plugin's gate commands) stay.
const cliMark = "# a connector's command line, on the assistant's PATH while it is signed in (node/clicall.go)"

// writeCLIs puts the signed-in connectors' command lines on the assistant's PATH (personad tool --cli <id>) and takes
// away those whose connector is not, and the built-in Telegram's tg (personad tg) it wrote before Telegram became an
// extension (#1704).
func (n *Node) writeCLIs(cwd string, clis map[string]string) {
	bin := n.assistantBin(cwd)
	want := map[string]string{}
	for name, id := range clis {
		want[name] = "#!/bin/sh\n" + cliMark + "\nexec " + shellQuote(n.bin) + " tool --cli " + shellQuote(id) + " \"$@\"\n"
	}
	entries, _ := os.ReadDir(bin)
	for _, e := range entries {
		if _, keep := want[e.Name()]; keep {
			continue
		}
		p := filepath.Join(bin, e.Name())
		if b, err := os.ReadFile(p); err == nil && (strings.Contains(string(b), cliMark) || strings.Contains(string(b), "Telegram through the hub")) {
			_ = os.Remove(p)
		}
	}
	if len(want) > 0 {
		_ = os.MkdirAll(bin, 0o755)
		for name, wrapper := range want {
			p := filepath.Join(bin, name)
			if cur, err := os.ReadFile(p); err == nil && string(cur) == wrapper {
				continue
			}
			_ = os.WriteFile(p, []byte(wrapper), 0o755)
		}
	}
	n.ensurePersonaCLILink(bin)
}

// ensurePersonaCLILink 在给定目录以及节点自身 bin 目录中自动维护 persona -> personad（或 persona-node）软链，
// 使所有主会话、Agent 与宿主机终端通过 PATH 即可直接执行 `persona ...`。
func (n *Node) ensurePersonaCLILink(dirs ...string) {
	target := strings.TrimSpace(n.bin)
	if target == "" || !filepath.IsAbs(target) {
		return
	}
	if _, err := os.Stat(target); err != nil {
		return
	}
	linkName := "persona"
	if strings.HasSuffix(strings.ToLower(target), ".exe") {
		linkName = "persona.exe"
	}
	seen := map[string]bool{}
	allDirs := append([]string{}, dirs...)
	if n.dir != "" && filepath.IsAbs(n.dir) {
		allDirs = append(allDirs, filepath.Join(n.dir, "bin"))
	}
	if binDir := filepath.Dir(target); binDir != "" && binDir != "." && filepath.IsAbs(binDir) {
		allDirs = append(allDirs, binDir)
	}
	for _, dir := range allDirs {
		if dir == "" || !filepath.IsAbs(dir) || seen[dir] {
			continue
		}
		seen[dir] = true
		if err := os.MkdirAll(dir, 0o755); err != nil {
			continue
		}
		linkPath := filepath.Join(dir, linkName)
		if cur, err := os.Readlink(linkPath); err == nil && cur == target {
			continue
		}
		// 若已存在同名的普通文件（非软链），不覆盖用户自建脚本。
		if fi, err := os.Lstat(linkPath); err == nil {
			if fi.Mode()&os.ModeSymlink == 0 {
				continue
			}
			_ = os.Remove(linkPath)
		}
		_ = os.Symlink(target, linkPath)
	}
}
