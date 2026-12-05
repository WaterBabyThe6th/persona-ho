package node

import (
	"maps"
	"strings"

	"github.com/nwverse/persona/server/internal/osproc"
)

// sessionWorkerRole 描述运行时上报的 1:1 独立会话 worker 角色。
const (
	sessionWorkerRoleAssistant = "assistant"
	sessionWorkerRoleAgent     = "agent"
	sessionWorkerRoleGuest     = "guest"
)

// runtimeSessionPIDReport 是 runtime.session_pids 事件中单条会话的 PID 报告。
type runtimeSessionPIDReport struct {
	PID    int    `json:"pid"`
	Role   string `json:"role"`
	Origin string `json:"origin,omitempty"`
}

// sessionWorkerEntry 保存经节点校验并锚定了 OS 进程身份的 1:1 会话 worker。
type sessionWorkerEntry struct {
	pid    int
	role   string
	origin string
	procID osproc.ProcIdentity
}

// runtimeSessionWorker 是运行时所有已校验的 1:1 会话 worker 快照条目。
type runtimeSessionWorker struct {
	host            *runtimeConn
	runtimePID, pid int
	session         string
	role            string
	origin          string
	procID          osproc.ProcIdentity
}

// supportsSessionPIDAttest 判断该运行时是否启用了 1:1 会话 worker PID 强锚定。
// 一旦启用，节点将彻底关闭 runtimeMayName 宽容回退与共享 worker 环境变量回退。
func (h *runtimeConn) supportsSessionPIDAttest() bool {
	if h == nil {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.hello.Caps.SessionPIDAttest || len(h.sessionPIDs) > 0
}

// setSessionPIDs 校验并更新运行时上报的 1:1 会话 worker PID 映射：
// 1. 严格校验每个 workerPID 为 runtimePID 的真子进程（strictDescendant）；
// 2. 严格禁止同一 PID 绑定超过一个会话（counts[pid] == 1），杜绝共享 worker 跨会话伪造；
// 3. 记录 osproc.Identify(pid)（启动时间戳）以防御进程退出后的 OS PID 复用；
// 4. 绝不覆盖或篡改已通过单次令牌同步锚定的 attestedPIDs（Inbox/Guest）。
func (b *runtimeRegistry) setSessionPIDs(
	h *runtimeConn,
	reports map[string]runtimeSessionPIDReport,
	isAssistant func(string) bool,
	isAgent func(string) bool,
) {
	h.mu.Lock()
	pid := h.pid
	ready := h.ready && !h.isDaemonLocked()
	h.mu.Unlock()
	if !ready || pid <= 0 {
		return
	}

	counts := make(map[int]int, len(reports))
	for _, rep := range reports {
		if rep.PID > 0 {
			counts[rep.PID]++
		}
	}

	verified := make(map[string]sessionWorkerEntry, len(reports))
	verifiedAssistant := make(map[string]int)
	for id, rep := range reports {
		if rep.PID <= 0 || counts[rep.PID] != 1 || !runtimeSessionID(id) {
			continue
		}
		if !strictDescendant(rep.PID, pid, parentPID) {
			continue
		}
		role := strings.ToLower(strings.TrimSpace(rep.Role))
		switch role {
		case sessionWorkerRoleAssistant, sessionWorkerRoleGuest:
			if isAssistant == nil || !isAssistant(id) {
				continue
			}
			verifiedAssistant[id] = rep.PID
		case sessionWorkerRoleAgent:
			if isAgent == nil || !isAgent(id) {
				continue
			}
		default:
			continue
		}
		verified[id] = sessionWorkerEntry{
			pid:    rep.PID,
			role:   role,
			origin: strings.TrimSpace(rep.Origin),
			procID: osproc.Identify(rep.PID),
		}
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	if b.conns[h.serial] != h {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.ready || h.pid != pid || h.isDaemonLocked() {
		return
	}

	// 保护已通过 session.attest_origin / session.attest_guest 同步绑定的高敏感 worker。
	attestedByPID := make(map[int]string, len(h.attestedPIDs))
	for id, entry := range h.attestedPIDs {
		alive := strictDescendant(entry.pid, pid, parentPID) && (entry.procID.Start == "" || entry.procID.StillIs(entry.pid))
		rep, listed := reports[id]
		if (!listed || rep.PID != entry.pid) && !alive {
			delete(h.attestedPIDs, id)
			continue
		}
		attestedByPID[entry.pid] = id
	}
	for id, entry := range verified {
		if owner, taken := attestedByPID[entry.pid]; taken && owner != id {
			delete(verified, id)
			delete(verifiedAssistant, id)
		}
	}
	// 同步维护 assistantPIDs 以兼容旧读路径，但绝不擦除未出现在本次快照中的独立 assistantPIDs 若为空？
	// 注意：runtime.session_pids 每次推送完整快照；若同时启用 assistant_pids，以最新完整快照为准。
	h.rawSessionPIDs = maps.Clone(reports)
	h.sessionPIDs = verified
	if h.hello.Caps.Assistant {
		h.assistantPIDs = verifiedAssistant
	}
}

// reconcileRuntimeSessionPIDs 在新助手会话持久化到 n.state 后重算最近一次 runtime.session_pids 快照，
// 消除 session.start 返回前已到达的 runtime.session_pids 被提前过滤的启动竞态。
func (n *Node) reconcileRuntimeSessionPIDs(h *runtimeConn) {
	if n == nil || n.runtimes == nil || h == nil {
		return
	}
	h.mu.Lock()
	raw := maps.Clone(h.rawSessionPIDs)
	h.mu.Unlock()
	if len(raw) == 0 {
		return
	}
	n.runtimes.setSessionPIDs(h, raw,
		func(id string) bool { return n.runtimeAssistantChat(h, id) },
		func(id string) bool { return !n.isAssistantSession(id) && !n.runtimeAssistant(id) },
	)
}

func (h *runtimeConn) isDaemonLocked() bool {
	return h.daemon != ""
}

// sessionWorkers 返回当前所有已连接运行时中经校验且仍存活的 1:1 会话 worker 快照。
func (b *runtimeRegistry) sessionWorkers() []runtimeSessionWorker {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	var workers []runtimeSessionWorker
	for _, h := range b.conns {
		if h.peer != nil {
			select {
			case <-h.peer.Done():
				continue
			default:
			}
		}
		h.mu.Lock()
		if h.ready && h.pid > 0 && !h.isDaemonLocked() {
			seen := make(map[string]struct{}, len(h.attestedPIDs)+len(h.sessionPIDs)+len(h.assistantPIDs))
			usedPIDs := make(map[int]struct{}, len(h.attestedPIDs)+len(h.sessionPIDs)+len(h.assistantPIDs))
			for id, entry := range h.attestedPIDs {
				if entry.pid <= 0 {
					continue
				}
				if entry.procID.Start != "" && !entry.procID.StillIs(entry.pid) {
					continue
				}
				seen[id] = struct{}{}
				usedPIDs[entry.pid] = struct{}{}
				workers = append(workers, runtimeSessionWorker{
					host:       h,
					runtimePID: h.pid,
					pid:        entry.pid,
					session:    id,
					role:       sessionWorkerRoleAssistant,
					procID:     entry.procID,
				})
			}
			for id, entry := range h.sessionPIDs {
				if _, done := seen[id]; done || entry.pid <= 0 {
					continue
				}
				if _, taken := usedPIDs[entry.pid]; taken {
					continue
				}
				if entry.procID.Start != "" && !entry.procID.StillIs(entry.pid) {
					continue
				}
				seen[id] = struct{}{}
				usedPIDs[entry.pid] = struct{}{}
				workers = append(workers, runtimeSessionWorker{
					host:       h,
					runtimePID: h.pid,
					pid:        entry.pid,
					session:    id,
					role:       entry.role,
					origin:     entry.origin,
					procID:     entry.procID,
				})
			}
			if h.hello.Caps.Assistant {
				for id, workerPID := range h.assistantPIDs {
					if _, done := seen[id]; done || workerPID <= 0 {
						continue
					}
					if _, taken := usedPIDs[workerPID]; taken {
						continue
					}
					seen[id] = struct{}{}
					usedPIDs[workerPID] = struct{}{}
					workers = append(workers, runtimeSessionWorker{
						host:       h,
						runtimePID: h.pid,
						pid:        workerPID,
						session:    id,
						role:       sessionWorkerRoleAssistant,
					})
				}
			}
		}
		h.mu.Unlock()
	}
	return workers
}
