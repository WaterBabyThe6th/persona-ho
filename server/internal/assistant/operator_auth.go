package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

type operatorCallerKey struct{}
type toolChannelKey struct{}
type sandboxReadonlyKey struct{}

func withOperatorCaller(ctx context.Context, on bool) context.Context {
	if !on {
		return ctx
	}
	return context.WithValue(ctx, operatorCallerKey{}, true)
}

func isOperatorCaller(ctx context.Context) bool {
	v, _ := ctx.Value(operatorCallerKey{}).(bool)
	return v
}

func withToolChannel(ctx context.Context, ch string) context.Context {
	ch = strings.TrimSpace(ch)
	if ch == "" {
		return ctx
	}
	return context.WithValue(ctx, toolChannelKey{}, ch)
}

func toolChannelOf(ctx context.Context) string {
	v, _ := ctx.Value(toolChannelKey{}).(string)
	return v
}

func withSandboxReadonly(ctx context.Context, on bool) context.Context {
	if !on {
		return ctx
	}
	return context.WithValue(ctx, sandboxReadonlyKey{}, true)
}

func isSandboxReadonly(ctx context.Context) bool {
	v, _ := ctx.Value(sandboxReadonlyKey{}).(bool)
	return v
}

// handleOperatorAuthorize 处理节点发来的 `operator.authorize` RPC：
// 为宿主机人类终端 `persona auth login` 推送不可逆 + 私有 + 禁用 Always 的 Owner 确认卡，
// 仅在 Owner 亲自点选单次批准后返回 allowed=true（节点据此在纯内存签发绑定 TTY/SID 的短时 Lease）。
func (s *Service) handleOperatorAuthorize(ctx context.Context, machine string, params json.RawMessage) (any, error) {
	var p struct {
		Hostname   string `json:"hostname"`
		TTY        string `json:"tty"`
		PID        int    `json:"pid"`
		SID        int    `json:"sid"`
		TTLSeconds int    `json:"ttl_seconds"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, err
	}
	p.Hostname = strings.TrimSpace(p.Hostname)
	p.TTY = strings.TrimSpace(p.TTY)
	if p.Hostname == "" {
		p.Hostname = s.machineName(machine)
	}
	if p.TTY == "" {
		p.TTY = "unknown"
	}
	ttlMinutes := p.TTLSeconds / 60
	if ttlMinutes <= 0 {
		ttlMinutes = 30
	}
	l := s.lang(ctx)
	summary := i18n.T(l, "assistant-tools.operator_auth_card", i18n.Args{
		"host": p.Hostname,
		"tty":  p.TTY,
		"pid":  fmt.Sprint(p.PID),
		"ttl":  fmt.Sprintf("%dm", ttlMinutes),
	})
	inputJSON, _ := json.Marshal(map[string]any{
		"hostname":    p.Hostname,
		"tty":         p.TTY,
		"pid":         p.PID,
		"sid":         p.SID,
		"ttl_seconds": p.TTLSeconds,
	})
	no := false
	now := time.Now().UTC()
	ix := proto.Interaction{
		ID:            "ix_" + randomHex(6),
		MachineID:     machine,
		Kind:          proto.IxPermission,
		ToolName:      "persona_operator_auth",
		Summary:       summary,
		ToolInput:     inputJSON,
		SessionTitle:  "Persona",
		DecisionClass: proto.DecisionIrreversible,
		Private:       true,
		AlwaysHonored: &no,
		CreatedAt:     now,
		ExpiresAt:     now.Add(15 * time.Minute),
	}
	r, err := s.ask(ctx, ix)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return map[string]any{"allowed": false, "kind": "interrupted", "error": "cancelled"}, nil
		}
		return map[string]any{"allowed": false, "kind": proto.ToolErrorUnavailable, "error": err.Error()}, nil
	}
	if r.Remembered || r.Always {
		return map[string]any{
			"allowed": false,
			"kind":    proto.ToolErrorDeclined,
			"error":   "operator login requires a fresh one-time Owner confirmation (Always/remembered grants are forbidden)",
		}, nil
	}
	if !r.UserAllowed() {
		kind := proto.ToolErrorDeclined
		if r.Outcome() == "expired" || r.Outcome() == "dismissed" || r.Outcome() == "cancelled" {
			kind = proto.ToolErrorUnanswered
		}
		return map[string]any{
			"allowed": false,
			"kind":    kind,
			"error":   "owner declined terminal operator authorization",
		}, nil
	}
	s.logf("operator auth: owner approved terminal lease on %s (host=%s tty=%s pid=%d sid=%d ttl=%dm)",
		machine, p.Hostname, p.TTY, p.PID, p.SID, ttlMinutes)
	return map[string]any{"allowed": true}, nil
}
