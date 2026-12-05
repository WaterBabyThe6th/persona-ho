package assistant

import (
	"context"
	"fmt"
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/supervisionrole"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// supervisionStartup marks a manager-authorized start before its conversation id exists.
// It is never read from RPC parameters or inferred from a model purpose supplied by a caller.
type supervisionStartup struct{}

// maskStartupContext 在新助手/主会话启动（尚无 session_id）时传递渲染好的 <agent_mask> 上下文块，
// 仅由服务端内部在安全校验（排除 Guest 与 Inbox）后注入，绝不接受调用方 RPC 伪造。
type maskStartupContext struct{}

func withMaskStartupContext(ctx context.Context, block string) context.Context {
	block = strings.TrimSpace(block)
	if block == "" {
		return ctx
	}
	return context.WithValue(ctx, maskStartupContext{}, block)
}

func appendMaskInstructions(base, maskCtx string) string {
	base = strings.TrimSpace(base)
	maskCtx = strings.TrimSpace(maskCtx)
	switch {
	case base == "":
		return maskCtx
	case maskCtx == "":
		return base
	default:
		return base + "\n\n" + maskCtx
	}
}

// runtimeSessionSupportsSupervisionPolicy reports an explicit capability, never an inference from a launcher name.
func runtimeSessionSupportsSupervisionPolicy(c proto.Session) bool {
	return c.SourceKind == proto.SourceRuntime && c.Capabilities != nil && c.Capabilities.SupervisionPolicy
}

// runtimeSessionLacksSupervisionPolicy reports a session hosted by the runtime protocol whose runtime has not
// advertised supervision_policy support. Absent or unknown capability stays conservatively unsupported (#10338, #11173).
func runtimeSessionLacksSupervisionPolicy(c proto.Session) bool {
	return c.SourceKind == proto.SourceRuntime && !runtimeSessionSupportsSupervisionPolicy(c)
}

// runtimeWithSupervisionPolicy reports a known runtime session with an explicit separate policy channel.
func (s *Service) runtimeWithSupervisionPolicy(ctx context.Context, machine, id string) bool {
	c, ok := s.session(ctx, machine, id)
	return ok && runtimeSessionSupportsSupervisionPolicy(c)
}

// runtimeWithoutSupervisionPolicy reports a known session hosted by a runtime that lacks a separate policy channel.
// Launcher names and agent kinds alone do not identify that execution path.
func (s *Service) runtimeWithoutSupervisionPolicy(ctx context.Context, machine, id string) bool {
	if id == "" {
		return false
	}
	c, ok := s.session(ctx, machine, id)
	return ok && runtimeSessionLacksSupervisionPolicy(c)
}

func (s *Service) supervisionInstructions(ctx context.Context, machine, id string) (string, error) {
	cfg := s.settings(ctx)
	if id == "" {
		return "", nil
	}
	c, known := s.session(ctx, machine, id)
	if known && runtimeSessionLacksSupervisionPolicy(c) {
		return "", nil
	}
	main := id == cfg.Main && machine == cfg.mainRouteMachine()
	sameDefaultMachine := machine == cfg.MachineID
	background := sameDefaultMachine && ((id == cfg.BackgroundSupervisor && cfg.BackgroundSupervisorMachineID == machine) || s.isBackgroundCallerOn(ctx, machine, id))
	leader := sameDefaultMachine && s.isLeader(ctx, id)
	sideSupervisor := false
	if !main && !background && !leader && sameDefaultMachine {
		// Side chats genuinely supervise their own open tasks (#4669). Sharing the
		// directory, a scheduled purpose, or the ability to plan is not a role.
		if !known || (c.Assistant && c.Space == "") {
			if err := s.ensureTodosLoaded(ctx); err != nil {
				return "", err // unknown ownership must not silently demote a side supervisor
			}
			s.todos.mu.RLock()
			for _, todo := range s.todos.todos {
				if todo.DoneAt == nil && todo.Supervision != nil && todo.Supervision.Supervisor == id {
					sideSupervisor = true
					break
				}
			}
			s.todos.mu.RUnlock()
		}
	}
	hasRole := main || background || leader || sideSupervisor
	// 非督办侧边助手对话若佩戴了人格面具，也通过同一套会话隔离通道注入 <agent_mask>；
	// 编码 Agent（!c.Assistant）仍走 session.start 的 task_instructions，绝不混入此处。
	mayCarryMask := main || (known && c.Assistant)
	if !hasRole && !mayCarryMask {
		return "", nil
	}
	// 无督办角色的普通助手对话若本身没有任何面具记录，直接快速返回，避免不必要的 guest/DB 查询。
	if !hasRole {
		s.ensureSessionMasksLoaded(ctx)
		if mid, _ := s.sessionMask(s.canonical(machine), id); mid == "" {
			return "", nil
		}
	}
	// Only a candidate supervisor or masked assistant needs this fail-closed guest check. An unreadable guest
	// registry must not stop ordinary chats that would receive no policy anyway.
	if _, guest, err := s.guestOf(ctx, machine, id); err != nil {
		return "", err
	} else if guest {
		return "", nil
	}
	idle := leadIdle(c, known)
	var policy string
	if hasRole {
		role := supervisionrole.RoleSide()
		switch {
		case main:
			role = supervisionrole.RoleMain()
		case background:
			role = supervisionrole.RoleBackground()
		case leader:
			role = supervisionrole.RoleLeader()
		}
		if idle {
			if err := s.recordSupervisionRole(ctx, machine, id, role); err != nil {
				// Role persistence must not add a new owner-send failure mode. Without a durable baseline, retain the legacy
				// complete policy for this send and retry the compact selection on a later idle send.
				var err2 error
				policy, err2 = s.leaderPolicy(ctx, id, prompts.RenderSupervisionInstructions(), false, role, cfg)
				if err2 != nil {
					return "", err2
				}
				return s.withAssistantMaskInstructions(ctx, machine, id, main, idle, policy), nil
			}
		}
		policyRole := role
		if known && !idle {
			if held, ok := s.workingSupervisionRole(ctx, machine, id); ok {
				policyRole = held
			} else {
				// A pre-role-filtering process has no baseline. Keep its complete legacy policy until an idle send instead of
				// presenting a new fingerprint that the node must refuse as busy.
				var err2 error
				policy, err2 = s.leaderPolicy(ctx, id, prompts.RenderSupervisionInstructions(), false, role, cfg)
				if err2 != nil {
					return "", err2
				}
				return s.withAssistantMaskInstructions(ctx, machine, id, main, idle, policy), nil
			}
		}
		// A leader's own direction notes and leader/side role changes follow its role policy (direction_notes.go): both wait
		// for an idle send and roll back together if that send is refused. Former leaders keep remaining tasks as side supervisors.
		var err error
		policy, err = s.leaderPolicy(ctx, id, cfg.supervisionPolicyFor(policyRole), idle, role, cfg)
		if err != nil {
			return "", err
		}
	}
	return s.withAssistantMaskInstructions(ctx, machine, id, main, idle, policy), nil
}

// withAssistantMaskInstructions 在安全边界（非 Inbox）内将主会话或已佩戴面具助手对话的 <agent_mask> 附加到会话指令。
func (s *Service) withAssistantMaskInstructions(ctx context.Context, machine, id string, isMain, idle bool, base string) string {
	if origin, ok := s.managerOriginDecision(ctx, machine, id, "", false); ok && origin == OriginInbox {
		return base
	}
	maskCtx := s.assistantSessionMaskContext(ctx, machine, id, isMain, idle)
	return appendMaskInstructions(base, maskCtx)
}

func (s *Service) putSupervisionInstructions(ctx context.Context, machine, id string, p map[string]any) error {
	// Always overwrite caller input, including empty roles, so demotion clears the node's
	// process fingerprint instead of retaining an earlier conversation's policy.
	text, err := s.supervisionInstructions(ctx, machine, id)
	if err != nil {
		return err
	}
	if id == "" && p["guest"] == nil {
		if startup := ctx.Value(supervisionStartup{}); startup != nil {
			role, ok := startup.(supervisionrole.Role)
			if !ok {
				return fmt.Errorf("invalid supervision startup role %T", startup)
			}
			text = s.settings(ctx).supervisionPolicyFor(role)
		}
		if maskBlock, ok := ctx.Value(maskStartupContext{}).(string); ok && strings.TrimSpace(maskBlock) != "" {
			text = appendMaskInstructions(text, maskBlock)
		}
	}
	p["supervision_instructions"] = text
	return nil
}
