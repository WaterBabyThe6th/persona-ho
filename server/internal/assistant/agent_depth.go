package assistant

import (
	"cmp"
	"context"
	"maps"

	"github.com/nwverse/persona/server/internal/proto"
)

// defaultMaxAgentDepth caps agent nesting depth to prevent runaway recursive spawning.
// Depth 0 is a root user/assistant conversation; depth 1 is a top-level coding Agent;
// a child spawned by an Agent at depth d runs at depth d+1.
const defaultMaxAgentDepth = 8

// agentLineage holds the authoritative nesting depth and parent links of a coding Agent.
type agentLineage struct {
	Depth           int
	ParentMachineID string
	ParentSessionID string
	ParentTodoID    string
	OwnTodoID       string
}

func (l agentLineage) parentRef() string {
	if l.ParentMachineID != "" && l.ParentSessionID != "" {
		return leaderRef(l.ParentMachineID, l.ParentSessionID)
	}
	return ""
}

func (s *Service) maxAgentDepth() int {
	if s.maxDepth > 0 {
		return s.maxDepth
	}
	return defaultMaxAgentDepth
}

// snapshotSubagentLinks copies the in-memory subagent parent index without touching s.todos.mu.
func (s *Service) snapshotSubagentLinks() map[[2]string]subagentLink {
	s.fleet.subagentsMu.RLock()
	defer s.fleet.subagentsMu.RUnlock()
	if len(s.fleet.subagents) == 0 {
		return nil
	}
	return maps.Clone(s.fleet.subagents)
}

// isLeaderSessionLocked reports whether (machine, sid) is linked to any to-do or recorded as Supervision.Supervisor.
// Caller must hold s.todos.mu.RLock().
func (s *Service) isLeaderSessionLocked(machine, sid string) bool {
	if sid == "" {
		return false
	}
	machine = s.canonical(machine)
	for _, t := range s.todos.todos {
		if t.Supervision != nil && t.Supervision.Supervisor != "" {
			if sm, ssid, ok := parseLeaderRef(t.Supervision.Supervisor); ok && s.canonical(sm) == machine && ssid == sid {
				return true
			}
		}
		for _, a := range t.Agents {
			if s.canonical(a.MachineID) == machine && a.SessionID == sid {
				return true
			}
		}
	}
	return false
}

// todoOfSessionLocked picks the authoritative to-do for (machine, session): preferring open active links,
// then active links, then newest LinkedAt with lowest ID as tiebreaker.
// Caller must hold s.todos.mu.RLock().
func (s *Service) todoOfSessionLocked(machine, session string) (*Todo, TodoAgent, bool) {
	var bestTodo *Todo
	var bestAgent TodoAgent
	bestRank := -1
	for _, t := range s.todos.todos {
		for _, a := range t.Agents {
			if s.canonical(a.MachineID) != machine || a.SessionID != session {
				continue
			}
			rank := 0
			if a.active() {
				rank += 2
			}
			if t.DoneAt == nil && !t.Cancelled() {
				rank += 4
			}
			better := bestTodo == nil || rank > bestRank ||
				(rank == bestRank && a.LinkedAt.After(bestAgent.LinkedAt)) ||
				(rank == bestRank && a.LinkedAt.Equal(bestAgent.LinkedAt) && t.ID < bestTodo.ID)
			if better {
				bestTodo, bestAgent, bestRank = t, a, rank
			}
		}
	}
	return bestTodo, bestAgent, bestTodo != nil
}

// todoHasAgentLocked reports whether t links (machine, session) in any state.
func (s *Service) todoHasAgentLocked(t *Todo, machine, session string) bool {
	if t == nil {
		return false
	}
	for _, a := range t.Agents {
		if s.canonical(a.MachineID) == machine && a.SessionID == session {
			return true
		}
	}
	return false
}

// agentLineageForSession computes the authoritative depth and parent lineage for a coding Agent session.
func (s *Service) agentLineageForSession(machine, session string) agentLineage {
	if session == "" {
		return agentLineage{}
	}
	machine = s.canonical(machine)
	if s.isAssistantConversation(context.Background(), machine, session) {
		return agentLineage{Depth: 0}
	}
	subagents := s.snapshotSubagentLinks()
	s.todos.mu.RLock()
	defer s.todos.mu.RUnlock()
	return s.lineageForSessionLocked(machine, session, subagents, nil, nil, map[[2]string]bool{}, map[string]bool{})
}

// agentLineageForTodo computes the authoritative depth and parent lineage for a to-do.
func (s *Service) agentLineageForTodo(t Todo) agentLineage {
	subagents := s.snapshotSubagentLinks()
	s.todos.mu.RLock()
	defer s.todos.mu.RUnlock()
	return s.lineageForTodoLocked(&t, subagents, nil, nil, map[[2]string]bool{}, map[string]bool{})
}

// lineageForTodoLocked computes lineage for a to-do with cycle protection.
// Caller must hold s.todos.mu.RLock().
func (s *Service) lineageForTodoLocked(
	t *Todo,
	subagents map[[2]string]subagentLink,
	rowParents map[[2]string][2]string,
	assistantRefs map[[2]string]bool,
	visitedSessions map[[2]string]bool,
	visitedTodos map[string]bool,
) agentLineage {
	if t == nil {
		return agentLineage{Depth: 1}
	}
	if t.ID != "" {
		if visitedTodos[t.ID] {
			return agentLineage{Depth: 1, OwnTodoID: t.ID}
		}
		visitedTodos[t.ID] = true
	}
	if t.Supervision != nil && t.Supervision.Supervisor != "" {
		if pm, ps, ok := parseLeaderRef(t.Supervision.Supervisor); ok && s.isLeaderSessionLocked(pm, ps) {
			pm = s.canonical(pm)
			parentTodoID := ""
			for _, a := range t.Agents {
				if a.Via != "" && a.Via != t.ID {
					if pt := s.todos.todos[a.Via]; pt != nil && s.todoHasAgentLocked(pt, pm, ps) {
						parentTodoID = pt.ID
						break
					}
				}
			}
			pLin := s.lineageForSessionLocked(pm, ps, subagents, rowParents, assistantRefs, visitedSessions, visitedTodos)
			parentTodoID = cmp.Or(parentTodoID, pLin.OwnTodoID)
			return agentLineage{
				Depth:           pLin.Depth + 1,
				ParentMachineID: pm,
				ParentSessionID: ps,
				ParentTodoID:    parentTodoID,
				OwnTodoID:       t.ID,
			}
		}
	}
	return agentLineage{Depth: 1, OwnTodoID: t.ID}
}

// lineageForSessionLocked computes lineage for a coding Agent session with cycle protection.
// Caller must hold s.todos.mu.RLock().
func (s *Service) lineageForSessionLocked(
	machine, session string,
	subagents map[[2]string]subagentLink,
	rowParents map[[2]string][2]string,
	assistantRefs map[[2]string]bool,
	visitedSessions map[[2]string]bool,
	visitedTodos map[string]bool,
) agentLineage {
	if session == "" {
		return agentLineage{}
	}
	machine = s.canonical(machine)
	key := [2]string{machine, session}
	if assistantRefs[key] {
		return agentLineage{Depth: 0}
	}
	if visitedSessions[key] {
		return agentLineage{Depth: 1}
	}
	visitedSessions[key] = true

	ownTodo, ownAgent, hasTodo := s.todoOfSessionLocked(machine, session)
	ownTodoID := ""
	if hasTodo {
		ownTodoID = ownTodo.ID
	}

	// 1. Check same-task spawned helper or subagent link (task_spawn / A2A / dispatch / runtime child).
	var pm, ps, parentTodoID string
	if hasTodo && ownAgent.Source == sourceSpawned {
		if m, sid, ok := parseLeaderRef(ownAgent.Via); ok {
			pm, ps, parentTodoID = s.canonical(m), sid, ownTodo.ID
		}
	}
	if ps == "" {
		if link, ok := subagents[key]; ok && link.ParentSession != "" {
			pm = s.canonical(cmp.Or(link.ParentMachine, machine))
			ps = link.ParentSession
			if hasTodo && link.Origin == proto.SubagentOriginSpawned {
				parentTodoID = ownTodo.ID
			}
		}
	}
	if ps == "" {
		if rp, ok := rowParents[key]; ok && rp[1] != "" {
			pm = s.canonical(cmp.Or(rp[0], machine))
			ps = rp[1]
		}
	}
	if ps != "" && [2]string{pm, ps} != key {
		if assistantRefs[[2]string{pm, ps}] {
			return agentLineage{Depth: 1, OwnTodoID: ownTodoID}
		}
		pLin := s.lineageForSessionLocked(pm, ps, subagents, rowParents, assistantRefs, visitedSessions, visitedTodos)
		parentTodoID = cmp.Or(parentTodoID, pLin.OwnTodoID)
		return agentLineage{
			Depth:           pLin.Depth + 1,
			ParentMachineID: pm,
			ParentSessionID: ps,
			ParentTodoID:    parentTodoID,
			OwnTodoID:       ownTodoID,
		}
	}

	// 2. Check task_plan parent-child supervision chain.
	if hasTodo && ownTodo.Supervision != nil && ownTodo.Supervision.Supervisor != "" {
		if sm, ssid, ok := parseLeaderRef(ownTodo.Supervision.Supervisor); ok && s.isLeaderSessionLocked(sm, ssid) {
			sm = s.canonical(sm)
			if ownTodo.ID != "" {
				if visitedTodos[ownTodo.ID] {
					return agentLineage{Depth: 1, OwnTodoID: ownTodo.ID}
				}
				visitedTodos[ownTodo.ID] = true
			}
			pTodoID := ""
			if ownAgent.Via != "" && ownAgent.Via != ownTodo.ID {
				if pt := s.todos.todos[ownAgent.Via]; pt != nil && s.todoHasAgentLocked(pt, sm, ssid) {
					pTodoID = pt.ID
				}
			}
			pLin := s.lineageForSessionLocked(sm, ssid, subagents, rowParents, assistantRefs, visitedSessions, visitedTodos)
			pTodoID = cmp.Or(pTodoID, pLin.OwnTodoID)
			return agentLineage{
				Depth:           pLin.Depth + 1,
				ParentMachineID: sm,
				ParentSessionID: ssid,
				ParentTodoID:    pTodoID,
				OwnTodoID:       ownTodo.ID,
			}
		}
	}

	return agentLineage{Depth: 1, OwnTodoID: ownTodoID}
}

// planTaskLineage computes the expected depth and parent lineage for a PlanTask before its session starts.
func (s *Service) planTaskLineage(t *PlanTask) agentLineage {
	if t == nil {
		return agentLineage{Depth: 1}
	}
	if t.spawnParentSession != "" {
		pm := s.canonical(t.spawnParentMachine)
		pLin := s.agentLineageForSession(pm, t.spawnParentSession)
		return agentLineage{
			Depth:           pLin.Depth + 1,
			ParentMachineID: pm,
			ParentSessionID: t.spawnParentSession,
			ParentTodoID:    cmp.Or(t.TodoID, pLin.OwnTodoID),
			OwnTodoID:       t.TodoID,
		}
	}
	if pm, ps, ok := parseLeaderRef(t.Supervisor); ok {
		pm = s.canonical(pm)
		pLin := s.agentLineageForSession(pm, ps)
		return agentLineage{
			Depth:           pLin.Depth + 1,
			ParentMachineID: pm,
			ParentSessionID: ps,
			ParentTodoID:    cmp.Or(t.Parent, pLin.OwnTodoID),
			OwnTodoID:       t.TodoID,
		}
	}
	if t.Parent != "" {
		if parentTodo, ok := s.todoNow(t.Parent); ok {
			pLin := s.agentLineageForTodo(parentTodo)
			pm, ps := "", ""
			for _, a := range parentTodo.Agents {
				if a.active() {
					pm, ps = s.canonical(a.MachineID), a.SessionID
					break
				}
			}
			return agentLineage{
				Depth:           pLin.Depth + 1,
				ParentMachineID: pm,
				ParentSessionID: ps,
				ParentTodoID:    t.Parent,
				OwnTodoID:       t.TodoID,
			}
		}
		return agentLineage{Depth: 2, ParentTodoID: t.Parent, OwnTodoID: t.TodoID}
	}
	return agentLineage{Depth: 1, OwnTodoID: t.TodoID}
}

// decorateAgentHierarchy stamps authoritative depth, parent_todo_id, and (for depth>=2 agent-parented tasks)
// parent_session_id / parent_machine_id onto listed sessions without blocking on DB.
// Plain standalone sessions with no to-do, no children, and no parent link are skipped to avoid allocating
// SessionHierarchy on thousands of unrelated rows during fleet snapshots.
func (s *Service) decorateAgentHierarchy(machine string, list []proto.Session) {
	if len(list) == 0 {
		return
	}
	machine = s.canonical(machine)
	subagents := s.snapshotSubagentLinks()

	hasRowParents := false
	for i := range list {
		if !list[i].Assistant && list[i].SessionID != "" && list[i].ParentSessionID != "" {
			hasRowParents = true
			break
		}
	}

	s.todos.mu.RLock()
	defer s.todos.mu.RUnlock()

	if len(s.todos.todos) == 0 && len(subagents) == 0 && !hasRowParents {
		return
	}

	// Build a lightweight set of sessions involved in any todo (as linked agent or supervisor) so we avoid
	// scanning s.todos.todos per row and skip allocating SessionHierarchy on unrelated standalone sessions.
	var relevant map[[2]string]bool
	if len(s.todos.todos) > 0 {
		relevant = make(map[[2]string]bool, len(s.todos.todos)*2)
		for _, t := range s.todos.todos {
			if t.Supervision != nil && t.Supervision.Supervisor != "" {
				if sm, ssid, ok := parseLeaderRef(t.Supervision.Supervisor); ok {
					relevant[[2]string{s.canonical(sm), ssid}] = true
				}
			}
			for _, a := range t.Agents {
				if a.SessionID != "" {
					relevant[[2]string{s.canonical(a.MachineID), a.SessionID}] = true
				}
			}
		}
	}

	var rowParents map[[2]string][2]string
	if hasRowParents {
		rowParents = make(map[[2]string][2]string)
		for i := range list {
			row := &list[i]
			if row.Assistant || row.SessionID == "" || row.ParentSessionID == "" {
				continue
			}
			pm := s.canonical(cmp.Or(row.ParentMachineID(), machine))
			rowParents[[2]string{machine, row.SessionID}] = [2]string{pm, row.ParentSessionID}
		}
	}

	var assistantRefs map[[2]string]bool
	for i := range list {
		if list[i].Assistant && list[i].SessionID != "" {
			if assistantRefs == nil {
				assistantRefs = make(map[[2]string]bool)
			}
			assistantRefs[[2]string{s.canonical(cmp.Or(list[i].MachineID, machine)), list[i].SessionID}] = true
		}
	}

	var visitedSessions map[[2]string]bool
	var visitedTodos map[string]bool
	for i := range list {
		row := &list[i]
		if row.Assistant || row.SessionID == "" {
			continue
		}
		key := [2]string{machine, row.SessionID}
		_, hasSub := subagents[key]
		_, hasRowParent := rowParents[key]
		if !relevant[key] && !hasSub && !hasRowParent {
			continue
		}
		if visitedSessions == nil {
			visitedSessions = make(map[[2]string]bool, 4)
			visitedTodos = make(map[string]bool, 4)
		} else {
			clear(visitedSessions)
			clear(visitedTodos)
		}
		lin := s.lineageForSessionLocked(machine, row.SessionID, subagents, rowParents, assistantRefs, visitedSessions, visitedTodos)
		row.SetDepth(lin.Depth)
		if lin.ParentTodoID != "" {
			row.SetParentTodoID(lin.ParentTodoID)
		}
		// Never stamp ParentSessionID onto depth-1 tasks supervised by assistant conversations;
		// only depth>=2 agent-parented sessions or already-linked subagents carry parent session refs.
		if lin.Depth >= 2 && lin.ParentSessionID != "" {
			if row.ParentSessionID == "" {
				row.ParentSessionID = lin.ParentSessionID
			}
			if lin.ParentMachineID != "" && row.ParentMachineID() == "" {
				row.SetParentMachineID(lin.ParentMachineID)
			}
		}
	}
}
