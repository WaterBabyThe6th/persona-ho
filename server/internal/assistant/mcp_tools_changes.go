package assistant

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// A cursor is process-local: rebuilding it after a manager restart invalidates old
// watches. Take it before listing tools so a concurrent link cannot be missed.
type mcpToolChanges struct {
	mu      sync.Mutex
	cursor  string
	changed chan struct{}
}

func (c *mcpToolChanges) snapshot() (string, <-chan struct{}) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.changed == nil {
		c.cursor, c.changed = randomHex(16), make(chan struct{})
	}
	return c.cursor, c.changed
}

func (c *mcpToolChanges) notify() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.changed != nil {
		close(c.changed)
	}
	c.cursor, c.changed = randomHex(16), make(chan struct{})
}

// mcpToolsHeartbeat 用于发现机制心跳，不再依赖已移除的旧启动等待逻辑。
var mcpToolsHeartbeat = 30 * time.Second

// mcpToolsWatchEvent is a test-only observation hook. Production leaves it nil.
var mcpToolsWatchEvent func(string)

func noteMCPWatchEvent(event string) {
	if mcpToolsWatchEvent != nil {
		mcpToolsWatchEvent(event)
	}
}

type revisionDiscoveryKey struct{}

func (s *Service) sessionMCPToolsSince(ctx context.Context, machine, session string, assistant, guest bool, since string) map[string]any {
	if since != "" {
		ctx = context.WithValue(ctx, revisionDiscoveryKey{}, true)
	}
	ctx = s.mcpDiscoveryContext(ctx, machine, session, assistant)
	base, changed := s.mcpChanges.snapshot()
	decision := s.toolVisibilityDecision(ctx, machine, session, true)
	if decision.Mode == assistantwire.ToolVisibilityFailClosed {
		return s.mcpVisibilityDiscoveryFailure(ctx, decision)
	}
	cursor := s.mcpVisibilityCursor(ctx, machine, session, assistant, base, decision)
	if since == cursor {
		noteMCPWatchEvent("wait")
		timer := time.NewTimer(mcpToolsHeartbeat)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return mcpDiscoveryUnchanged(cursor, decision, session)
		case <-timer.C:
			noteMCPWatchEvent("heartbeat")
			// A heartbeat also rechecks filter state: expiry and read recovery do not call notify themselves.
			base, _ = s.mcpChanges.snapshot()
			ctx = s.mcpDiscoveryContext(ctx, machine, session, assistant)
			decision = s.toolVisibilityDecision(ctx, machine, session, true)
			if decision.Mode == assistantwire.ToolVisibilityFailClosed {
				return s.mcpVisibilityDiscoveryFailure(ctx, decision)
			}
			next := s.mcpVisibilityCursor(ctx, machine, session, assistant, base, decision)
			if next == cursor {
				return mcpDiscoveryUnchanged(cursor, decision, session)
			}
		case <-changed:
			base, _ = s.mcpChanges.snapshot()
		}
	}
	// Filter with a fresh capture and return its decision as the revision too. An admission read and a list read may
	// disagree transiently, but the list and revision a client caches always come from the same effective decision.
	ctx = s.mcpDiscoveryContext(ctx, machine, session, assistant)
	decision = s.toolVisibilityDecision(ctx, machine, session, true)
	if decision.Mode == assistantwire.ToolVisibilityFailClosed {
		return s.mcpVisibilityDiscoveryFailure(ctx, decision)
	}
	tools, err := s.sessionMCPToolsVisible(ctx, machine, session, assistant, guest, decision)
	if err != nil {
		return map[string]any{"error": err.Error()}
	}
	if tools == nil {
		tools = []proto.Tool{}
	}
	out := map[string]any{"tools": tools, "revision": s.mcpVisibilityCursor(ctx, machine, session, assistant, base, decision)}
	if session != "" || decision.Mode != assistantwire.ToolVisibilityOpen {
		out["tool_visibility"] = decision
	}
	return out
}

func (s *Service) mcpVisibilityDiscoveryFailure(ctx context.Context, decision assistantwire.ToolVisibilityDecision) map[string]any {
	return map[string]any{
		"error":           i18n.T(s.lang(ctx), "assistant-tool_visibility.unavailable"),
		"tool_visibility": decision,
	}
}

func mcpDiscoveryUnchanged(cursor string, decision assistantwire.ToolVisibilityDecision, session string) map[string]any {
	out := map[string]any{"revision": cursor, "unchanged": true}
	if session != "" || decision.Mode != assistantwire.ToolVisibilityOpen {
		out["tool_visibility"] = decision
	}
	return out
}

func (s *Service) mcpVisibilityCursor(ctx context.Context, machine, session string, assistant bool, base string, decision assistantwire.ToolVisibilityDecision) string {
	base = s.guardDiscoveryCursor(ctx, machine, session, assistant, base)
	// 将会话的平等插件装配摘要纳入 cursor，确保增删面具、切换面具或修改 plugins 后节点缓存即时失效。
	if s.extOwner != nil {
		_, allowAll, allowed, ok := s.sessionExtensionAssemblyFor(ctx, machine, session, assistant)
		switch {
		case !ok:
			base += ":plugins=err"
		case allowAll:
			base += ":plugins=all"
		case len(allowed) == 0:
			base += ":plugins=none"
		default:
			encoded, _ := json.Marshal(allowed)
			digest := sha256.Sum256(encoded)
			base += ":plugins=" + hex.EncodeToString(digest[:8])
		}
	}
	if ch := toolChannelOf(ctx); ch != "" {
		base += ":ch=" + ch
	}
	if isOperatorCaller(ctx) {
		base += ":op=1"
	}
	if s.shouldUseMinimalMCPSurface(ctx, machine, session, assistant, false) {
		base += ":surface=minimal"
	} else {
		base += ":surface=" + s.mcpSurfaceMode(ctx)
	}
	if decision.Mode == assistantwire.ToolVisibilityOpen {
		return base
	}
	encoded, _ := json.Marshal(decision)
	digest := sha256.Sum256(encoded)
	return base + ":visibility=" + hex.EncodeToString(digest[:16])
}

func (s *Service) mcpDiscoveryContext(ctx context.Context, machine, session string, assistant bool) context.Context {
	if assistant && machine != "" && session != "" {
		row, known := s.session(ctx, machine, session)
		ctx = context.WithValue(ctx, callerSpaceSnapshotKey{}, callerSpaceSnapshot{machine, session, row, known})
	}
	return context.WithValue(ctx, guardDecisionKey{}, &guardDecisionCapture{})
}
