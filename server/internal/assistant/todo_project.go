package assistant

import (
	"context"
	"fmt"
	"strings"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/kb"
)

// A todo's project (#2581, docs/assistant/todos.md "Project"): the knowledge-base project it belongs to, usually a
// long-term one standing for an area of the user's work. The apps group open todos by it, and a finished task's outcome
// goes to its timeline (outcomeLog). It is kept as the project's slug. A project merged away later still takes the
// outcomes (ownProject follows the merge); the lists and the apps keep showing the old slug until it is set again.

// todoProject is the slug of the live knowledge-base project name names (its slug, name or an alias); "" for "". An
// error when the knowledge base can't be read or has no such project.
func (s *Service) todoProject(ctx context.Context, name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", nil
	}
	e, err := s.kbGet(ctx)
	if err != nil {
		return "", fmt.Errorf("project %q can't be checked: %w", name, err)
	}
	p := e.FindProject(name)
	if p == nil || !p.Live() || p.Status == "ignored" {
		return "", fmt.Errorf("no knowledge-base project %q: give the slug or name of an existing one (kb_list projects)", name)
	}
	return p.Slug, nil
}

// setTodoProject puts project (nil: unchanged; "" clears it) into e as the slug it names.
func (s *Service) setTodoProject(ctx context.Context, project *string, e *db.TodoEdit) error {
	if project == nil {
		return nil
	}
	slug, err := s.todoProject(ctx, *project)
	if err != nil {
		return err
	}
	e.Project = &slug
	return nil
}

// ownProject is the live project todo t was put in, nil when it has none or it is gone.
func ownProject(e *kb.Engine, t Todo) *kb.Project {
	if t.Project == "" {
		return nil
	}
	p := e.FindProject(t.Project)
	if p == nil || !p.Live() || p.Status == "ignored" {
		return nil
	}
	return p
}

// setCreatedDirection resolves creation context once and stores even an unassigned direction.
func (s *Service) setCreatedDirection(ctx context.Context, row *db.TodoRow) {
	row.DirectionID = strings.TrimSpace(row.DirectionID)
	if row.DirectionID == "" && !row.DirectionStored {
		if s.isLeader(ctx, row.Origin) {
			row.DirectionID = row.Origin
		} else if parent, ok := s.todoNow(row.PartOf); ok {
			row.DirectionID = parent.DirectionID
		}
	}
	row.DirectionStored = true
}

// directionForTodo resolves the one current direction above a todo. A worker supervised by a task-leader Agent first
// goes through leaderAbove; a missing leader, a nested leader ref, the main conversation, or an ended/unknown leader is
// not a direction. No title, cwd, or map-order inference participates in this decision.
func (s *Service) directionForTodo(ctx context.Context, t Todo) (string, *direction, bool) {
	if t.Supervision == nil || t.Supervision.Supervisor == "" {
		return "", nil, false
	}
	lead := t.Supervision.Supervisor
	if s.agentSupervised(t) {
		above, _, ok := s.leaderAbove(t)
		if !ok || above.ID == "" {
			return "", nil, false
		}
		lead, ok = s.uniqueLeaderSupervisorAbove(t)
		if !ok {
			return "", nil, false
		}
	}
	cfg := s.settings(ctx)
	if lead == "" || lead == cfg.Main {
		return "", nil, false
	}
	found := false
	for _, id := range cfg.Leaders {
		if id == lead {
			found = true
			break
		}
	}
	if !found {
		return "", nil, false
	}
	d := s.directionOf(lead)
	if d == nil || d.EndedAt != nil {
		return "", nil, false
	}
	return lead, d, true
}

// uniqueLeaderSupervisorAbove validates the ancestor chain above an agent-supervised to-do instead of accepting a
// first map-order match. Walks arbitrary nesting depth with cycle protection across any agent source. Historical and
// current todos may retain the same session; different supervisors at a hop are ambiguous and confer no direction.
func (s *Service) uniqueLeaderSupervisorAbove(t Todo) (string, bool) {
	if t.Supervision == nil {
		return "", false
	}
	s.todos.mu.RLock()
	defer s.todos.mu.RUnlock()
	visited := map[string]bool{}
	if t.ID != "" {
		visited[t.ID] = true
	}
	cur := &t
	for {
		if cur == nil || cur.Supervision == nil {
			return "", false
		}
		machine, session, ok := parseLeaderRef(cur.Supervision.Supervisor)
		if !ok {
			return "", false
		}
		machine = s.canonical(machine)
		var matches []*Todo
		for _, a := range cur.Agents {
			if a.Via != "" && a.Via != cur.ID {
				if pt := s.todos.todos[a.Via]; pt != nil && s.todoHasAgentLocked(pt, machine, session) {
					matches = []*Todo{pt}
					break
				}
			}
		}
		if len(matches) == 0 {
			for _, lead := range s.todos.todos {
				if lead.ID == cur.ID || !s.todoHasAgentLocked(lead, machine, session) {
					continue
				}
				matches = append(matches, lead)
			}
		}
		candidate := ""
		var next *Todo
		for _, lead := range matches {
			if lead.Supervision == nil || lead.Supervision.Supervisor == "" {
				continue
			}
			sup := lead.Supervision.Supervisor
			if candidate != "" && candidate != sup {
				return "", false
			}
			candidate = sup
			if next == nil || lead.ID < next.ID {
				next = lead
			}
		}
		if candidate == "" {
			return "", false
		}
		if _, _, ref := parseLeaderRef(candidate); !ref {
			return candidate, true
		}
		if next == nil || visited[next.ID] {
			return "", false
		}
		visited[next.ID] = true
		cur = next
	}
}

// projectsForTask is the single ownership rule for dispatch context and worker memory: a live todo.Project wins, then
// the live project of its unique direction, and only then the working directory. With none, there is no ownership.
func (s *Service) projectsForTask(ctx context.Context, e *kb.Engine, t Todo, machine, cwd string) []*kb.Project {
	if p := ownProject(e, t); p != nil {
		return []*kb.Project{p}
	}
	if _, d, ok := s.directionForTodo(ctx, t); ok && d.Project != "" {
		if p := ownProject(e, Todo{Project: d.Project}); p != nil {
			return []*kb.Project{p}
		}
	}
	if strings.TrimSpace(cwd) == "" {
		return nil
	}
	return e.ProjectsForWork(machine, cwd)
}
