package node

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/osproc"
	"github.com/nwverse/persona/server/internal/proto"
)

const (
	operatorLeaseDefaultTTL = 30 * time.Minute
	operatorLeaseMinTTL     = 1 * time.Minute
	operatorLeaseMaxTTL     = 4 * time.Hour
	operatorLeaseMaxEntries = 64
)

// operatorLease 是绑定宿主机人类终端会话（OS SID + SO_PEERCRED）的纯内存短时授权租约。
// 零数据库表、零磁盘持久化、节点重启自动失效。
type operatorLease struct {
	ID        string
	SID       int
	TTY       string
	Hostname  string
	CreatedAt time.Time
	ExpiresAt time.Time
}

type operatorLeaseStore struct {
	mu    sync.Mutex
	bySID map[int]operatorLease
}

func (s *operatorLeaseStore) get(sid int, now time.Time) (operatorLease, bool) {
	if sid <= 0 {
		return operatorLease{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.bySID == nil {
		return operatorLease{}, false
	}
	lease, ok := s.bySID[sid]
	if !ok {
		return operatorLease{}, false
	}
	if !now.Before(lease.ExpiresAt) {
		delete(s.bySID, sid)
		return operatorLease{}, false
	}
	return lease, true
}

func (s *operatorLeaseStore) put(lease operatorLease, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.bySID == nil {
		s.bySID = map[int]operatorLease{}
	}
	for sid, l := range s.bySID {
		if !now.Before(l.ExpiresAt) {
			delete(s.bySID, sid)
		}
	}
	if len(s.bySID) >= operatorLeaseMaxEntries {
		var oldestSID int
		var oldestAt time.Time
		for sid, l := range s.bySID {
			if oldestSID == 0 || l.CreatedAt.Before(oldestAt) {
				oldestSID, oldestAt = sid, l.CreatedAt
			}
		}
		if oldestSID != 0 {
			delete(s.bySID, oldestSID)
		}
	}
	s.bySID[lease.SID] = lease
}

func (s *operatorLeaseStore) revoke(sid int) bool {
	if sid <= 0 {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.bySID == nil {
		return false
	}
	if _, ok := s.bySID[sid]; ok {
		delete(s.bySID, sid)
		return true
	}
	return false
}

// matchOperatorLease 检查 pid 所属的 POSIX 会话 ID 是否持有有效的纯内存 Operator Lease。
func (n *Node) matchOperatorLease(pid int) (operatorLease, bool) {
	sid, err := osproc.SessionID(pid)
	if err != nil || sid <= 0 {
		return operatorLease{}, false
	}
	return n.operatorLeases.get(sid, time.Now())
}

// grantOperatorLeaseForTest 仅供同包单测直接写入测试租约。
func (n *Node) grantOperatorLease(sid int, tty string, ttl time.Duration) operatorLease {
	now := time.Now()
	if ttl <= 0 {
		ttl = operatorLeaseDefaultTTL
	}
	raw := make([]byte, 12)
	_, _ = rand.Read(raw)
	host, _ := os.Hostname()
	lease := operatorLease{
		ID:        "opl_" + hex.EncodeToString(raw),
		SID:       sid,
		TTY:       tty,
		Hostname:  host,
		CreatedAt: now,
		ExpiresAt: now.Add(ttl),
	}
	n.operatorLeases.put(lease, now)
	return lease
}

func clampOperatorTTL(seconds int) time.Duration {
	if seconds <= 0 {
		return operatorLeaseDefaultTTL
	}
	d := time.Duration(seconds) * time.Second
	if d < operatorLeaseMinTTL {
		return operatorLeaseMinTTL
	}
	if d > operatorLeaseMaxTTL {
		return operatorLeaseMaxTTL
	}
	return d
}

// handleOperatorAuthLogin 处理 `persona auth login`：
// 1. 硬拒绝任何来自 Agent/Assistant/Runtime 进程树的调用；
// 2. 通过现有 Node→Manager RPC（operator.authorize）向 Owner 手机推送 DecisionIrreversible + Private 确认卡；
// 3. 获批后在纯内存签发绑定当前 TTY/SID 的短时 Operator Lease。
func (n *Node) handleOperatorAuthLogin(ctx context.Context, c net.Conn, req sockRequest) map[string]any {
	pid, err := peerPID(c)
	if err != nil || pid <= 0 {
		return map[string]any{
			"ok":    false,
			"kind":  proto.ToolErrorUnavailable,
			"error": "cannot verify peer process for operator login",
		}
	}
	if n.inManagedSessionTree(ctx, pid, parentPID, req) {
		n.logf("security: operator.auth.login denied: pid=%d belongs to a managed Persona session tree", pid)
		return map[string]any{
			"ok":    false,
			"kind":  proto.ToolErrorDeclined,
			"error": "operator login is only allowed from an interactive human terminal, not inside an Agent or Assistant session",
		}
	}
	sid, err := osproc.SessionID(pid)
	if err != nil || sid <= 0 {
		return map[string]any{
			"ok":    false,
			"kind":  proto.ToolErrorUnavailable,
			"error": "cannot determine terminal session id (SID) for operator lease",
		}
	}
	if n.peer == nil {
		return map[string]any{
			"ok":    false,
			"kind":  proto.ToolErrorUnavailable,
			"error": "Persona hub error: not connected",
		}
	}
	ttl := clampOperatorTTL(req.TTLSeconds)
	tty := osproc.ProcessTTY(pid)
	if tty == "" {
		tty = strings.TrimSpace(req.TTY)
	}
	if tty == "" {
		tty = "unknown"
	}
	hostname, _ := os.Hostname()
	var reply struct {
		Allowed bool   `json:"allowed"`
		Kind    string `json:"kind,omitempty"`
		Error   string `json:"error,omitempty"`
	}
	err = n.peer.Call(ctx, "operator.authorize", map[string]any{
		"hostname":    hostname,
		"tty":         tty,
		"pid":         pid,
		"sid":         sid,
		"ttl_seconds": int(ttl.Seconds()),
	}, &reply)
	if err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return map[string]any{"ok": false, "kind": "interrupted", "error": "cancelled"}
		}
		return map[string]any{
			"ok":    false,
			"kind":  proto.ToolErrorUnavailable,
			"error": "Persona hub error: " + err.Error(),
		}
	}
	if !reply.Allowed {
		kind := reply.Kind
		if kind == "" {
			kind = proto.ToolErrorDeclined
		}
		msg := reply.Error
		if msg == "" {
			msg = "owner declined terminal operator authorization"
		}
		return map[string]any{"ok": false, "kind": kind, "error": msg}
	}
	lease := n.grantOperatorLease(sid, tty, ttl)
	n.logf("operator auth: granted memory lease %s for sid=%d tty=%s pid=%d ttl=%s", lease.ID, sid, tty, pid, ttl)
	return map[string]any{
		"ok":          true,
		"lease_id":    lease.ID,
		"sid":         lease.SID,
		"tty":         lease.TTY,
		"hostname":    lease.Hostname,
		"expires_at":  lease.ExpiresAt.UTC().Format(time.RFC3339),
		"ttl_seconds": int(ttl.Seconds()),
	}
}

func (n *Node) handleOperatorAuthStatus(c net.Conn) map[string]any {
	pid, err := peerPID(c)
	if err != nil || pid <= 0 {
		return map[string]any{"authenticated": false, "error": "cannot verify peer process"}
	}
	sid, err := osproc.SessionID(pid)
	if err != nil || sid <= 0 {
		return map[string]any{"authenticated": false, "error": "cannot determine terminal session id"}
	}
	now := time.Now()
	lease, ok := n.operatorLeases.get(sid, now)
	if !ok {
		return map[string]any{"authenticated": false, "sid": sid}
	}
	rem := int(lease.ExpiresAt.Sub(now).Seconds())
	if rem < 0 {
		rem = 0
	}
	return map[string]any{
		"authenticated":     true,
		"lease_id":          lease.ID,
		"sid":               lease.SID,
		"tty":               lease.TTY,
		"hostname":          lease.Hostname,
		"expires_at":        lease.ExpiresAt.UTC().Format(time.RFC3339),
		"remaining_seconds": rem,
	}
}

func (n *Node) handleOperatorAuthLogout(c net.Conn) map[string]any {
	pid, err := peerPID(c)
	if err != nil || pid <= 0 {
		return map[string]any{"ok": false, "error": "cannot verify peer process"}
	}
	sid, err := osproc.SessionID(pid)
	if err != nil || sid <= 0 {
		return map[string]any{"ok": false, "error": "cannot determine terminal session id"}
	}
	revoked := n.operatorLeases.revoke(sid)
	if revoked {
		n.logf("operator auth: revoked memory lease for sid=%d pid=%d", sid, pid)
	}
	return map[string]any{"ok": true, "revoked": revoked, "sid": sid}
}

// encodeOperatorError 将 map 回复标准化为 json.RawMessage（保留给单测辅助）。
var _ = json.Marshal
