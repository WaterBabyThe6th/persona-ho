package node

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

const (
	a2aMemTokenTTL  = 24 * time.Hour
	a2aMemTokenMax  = 4096
	a2aMemTokenSize = 32 // 256-bit CSPRNG opaque token
)

// a2aMemToken 是纯内存签发的 A2A 窄作用域临时票据（永不落盘，彻底废弃静态 launch.key HMAC）。
type a2aMemToken struct {
	runtimeID string
	sessionID string
	issuedAt  time.Time
	expiresAt time.Time
}

// a2aMCPToken 为本地运行时签发一条绑定 (runtimeID, sessionID) 的纯内存 256-bit 随机 opaque 票据。
// 重启即自动失效，且调用时必须同时匹配内核 peerPID 祖先链（防同 UID 离线伪造或跨树复用）。
func (rh *RuntimeHost) a2aMCPToken(h *runtimeConn, params json.RawMessage) (any, error) {
	var p struct {
		SessionID string `json:"session_id"`
	}
	if h.isDaemon() || h.id() == "" || json.Unmarshal(params, &p) != nil || !runtimeIDRe.MatchString(p.SessionID) {
		return nil, errors.New("A2A MCP requires a local runtime and a session ID")
	}
	raw := make([]byte, a2aMemTokenSize)
	if _, err := rand.Read(raw); err != nil {
		return nil, errors.New("A2A MCP authorization is unavailable")
	}
	tok := hex.EncodeToString(raw)
	now := time.Now()

	rh.memTokensMu.Lock()
	if rh.memTokens == nil {
		rh.memTokens = map[string]a2aMemToken{}
	}
	for k, v := range rh.memTokens {
		if !now.Before(v.expiresAt) {
			delete(rh.memTokens, k)
		}
	}
	if len(rh.memTokens) >= a2aMemTokenMax {
		var oldestKey string
		var oldestAt time.Time
		for k, v := range rh.memTokens {
			if oldestKey == "" || v.issuedAt.Before(oldestAt) {
				oldestKey, oldestAt = k, v.issuedAt
			}
		}
		if oldestKey != "" {
			delete(rh.memTokens, oldestKey)
		}
	}
	rh.memTokens[tok] = a2aMemToken{
		runtimeID: h.id(),
		sessionID: p.SessionID,
		issuedAt:  now,
		expiresAt: now.Add(a2aMemTokenTTL),
	}
	rh.memTokensMu.Unlock()

	return map[string]string{"token": h.id() + ":" + tok}, nil
}

func (rh *RuntimeHost) verifyA2AMemToken(runtimeID, sessionID, token string) bool {
	if rh == nil || runtimeID == "" || sessionID == "" || token == "" {
		return false
	}
	now := time.Now()
	rh.memTokensMu.Lock()
	defer rh.memTokensMu.Unlock()
	entry, ok := rh.memTokens[token]
	if !ok {
		return false
	}
	if !now.Before(entry.expiresAt) {
		delete(rh.memTokens, token)
		return false
	}
	return entry.runtimeID == runtimeID && entry.sessionID == sessionID
}

func (n *Node) scopedA2AMCP(ctx context.Context, req sockRequest) any {
	return n.scopedA2AMCPConn(ctx, nil, req)
}

func (n *Node) scopedA2AMCPConn(ctx context.Context, c net.Conn, req sockRequest) any {
	list := req.Kind == "mcp.tools"
	unavailable := func() any {
		if list {
			return map[string]any{"tools": []proto.Tool{}}
		}
		return proto.TextResult("A2A requires the runtime to own this session", true)
	}
	runtimeID, token, ok := strings.Cut(req.A2AToken, ":")
	if !ok || !runtimeIDRe.MatchString(runtimeID) || !runtimeIDRe.MatchString(req.SessionID) || n.runtimes == nil || n.runtimeHost == nil {
		return unavailable()
	}
	if !n.runtimeHost.verifyA2AMemToken(runtimeID, req.SessionID, token) {
		return unavailable()
	}
	n.runtimes.mu.Lock()
	h := n.runtimes.byRuntime(runtimeID)
	n.runtimes.mu.Unlock()
	owner, _, known := n.runtimes.belongs(req.SessionID)
	if list && (h == nil || n.peer == nil) {
		return map[string]any{"error": "A2A is temporarily unavailable"}
	}
	if h == nil || n.peer == nil || h.isDaemon() || owner != h && (known || !list) {
		return unavailable()
	}
	// 当可通过 SO_PEERCRED 获取对端 PID 且运行时已绑定宿主 PID 时，强校验调用进程位于签发运行时的进程树内。
	if c != nil {
		h.mu.Lock()
		rtPID := h.pid
		h.mu.Unlock()
		if rtPID > 0 {
			pid, err := peerPID(c)
			if err != nil && !errors.Is(err, errNoPeer) {
				return unavailable()
			}
			if err == nil && !slices.Contains(lineage(pid, parentPID), rtPID) {
				n.logf("scopedA2AMCP: peer pid %d is outside runtime %s (pid %d) tree: refused", pid, runtimeID, rtPID)
				return unavailable()
			}
		}
	}
	guest := req.Guest || n.guestOf(req.SessionID) != nil
	if list {
		// During startup, the Manager can list declarations from machine enrollment.
		session := req.SessionID
		if owner == nil {
			session = ""
		}
		res, err := n.discoverMCP(ctx, mcpToolsParams(req.Input, session, false, guest))
		if err != nil || res.Error != "" {
			return map[string]any{"error": "A2A is temporarily unavailable"}
		}
		tools := slices.DeleteFunc(res.Tools, func(t proto.Tool) bool { return !assistantwire.IsA2ATool(t.Name) })
		if tools == nil {
			tools = []proto.Tool{}
		}
		return map[string]any{"tools": tools, "session": session, "revision": res.Revision, "unchanged": res.Unchanged}
	}
	if !assistantwire.IsA2ATool(req.Name) {
		return proto.TextResult("This MCP server exposes only A2A tools", true)
	}
	meta := map[string]any{"session_id": req.SessionID, "guest": guest, "name": req.Name, "args": req.Args}
	var res proto.ToolResult
	if err := n.peer.Call(ctx, "mcp.call", meta, &res); err != nil {
		return proto.TextResult("A2A is temporarily unavailable", true)
	}
	n.toolViews.stripResult(req.SessionID, req.Name, &res)
	return res
}
