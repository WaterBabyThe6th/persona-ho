package assistant

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

func rolelessTaskPlanArgs(title, prompt string, extra map[string]any) json.RawMessage {
	task := map[string]any{
		"title":          title,
		"prompt":         prompt,
		"machine":        "box",
		"cwd":            "/code/app",
		"readonly":       false,
		"permission":     "bypassPermissions",
		"user_requested": true,
		"why":            "generalized agent test",
		"done_when":      []string{"unit tests pass"},
	}
	for k, v := range extra {
		task[k] = v
	}
	raw, _ := json.Marshal(map[string]any{"tasks": []any{task}})
	return raw
}

func rolelessChildPlanArgs(title, prompt string, extra map[string]any) json.RawMessage {
	task := map[string]any{
		"title":      title,
		"prompt":     prompt,
		"readonly":   false,
		"permission": "bypassPermissions",
		"done_when":  []string{"child tests pass"},
	}
	for k, v := range extra {
		task[k] = v
	}
	raw, _ := json.Marshal(map[string]any{"tasks": []any{task}})
	return raw
}

func startRolelessDepthChain(t *testing.T, s *Service, f *fakeHub) (t1, t2, t3 Todo) {
	t.Helper()
	ctx := context.Background()

	// Depth 1: root conversation plans a task WITHOUT role.
	res := s.mcpCall(ctx, "server", "conv1", "task_plan", rolelessTaskPlanArgs("Depth 1", "Do depth 1 work", nil), true)
	if res.IsError {
		t.Fatalf("depth 1 task_plan failed: %+v", res)
	}
	if !strings.Contains(res.Content[0].Text, "depth=1") {
		t.Fatalf("depth 1 task_plan receipt missing depth=1: %s", res.Content[0].Text)
	}
	waitFor(t, "depth 1 link", func() bool {
		all := todosOpenedBy(s, "conv1")
		return len(all) == 1 && len(all[0].Agents) == 1
	})
	t1 = todosOpenedBy(s, "conv1")[0]
	a1 := t1.Agents[0]

	// Depth 2: depth 1 agent (source="manual", no role) delegates WITHOUT role.
	res = s.mcpCall(ctx, a1.MachineID, a1.SessionID, "task_plan", rolelessChildPlanArgs("Depth 2", "Do depth 2 work", nil), false)
	if res.IsError {
		t.Fatalf("depth 2 task_plan failed: %+v", res)
	}
	for _, want := range []string{"depth=2", "parent_machine_id=" + a1.MachineID, "parent_session_id=" + a1.SessionID, "parent_todo_id=" + t1.ID} {
		if !strings.Contains(res.Content[0].Text, want) {
			t.Fatalf("depth 2 receipt lacks %q: %s", want, res.Content[0].Text)
		}
	}
	ref1 := leaderRef(a1.MachineID, a1.SessionID)
	waitFor(t, "depth 2 link", func() bool {
		children := todosOpenedBy(s, ref1)
		return len(children) == 1 && len(children[0].Agents) == 1
	})
	t2 = todosOpenedBy(s, ref1)[0]
	a2 := t2.Agents[0]

	// Depth 3: depth 2 agent (source="worker") delegates WITHOUT role.
	res = s.mcpCall(ctx, a2.MachineID, a2.SessionID, "task_plan", rolelessChildPlanArgs("Depth 3", "Do depth 3 work", nil), false)
	if res.IsError {
		t.Fatalf("depth 3 task_plan failed: %+v", res)
	}
	for _, want := range []string{"depth=3", "parent_machine_id=" + a2.MachineID, "parent_session_id=" + a2.SessionID, "parent_todo_id=" + t2.ID} {
		if !strings.Contains(res.Content[0].Text, want) {
			t.Fatalf("depth 3 receipt lacks %q: %s", want, res.Content[0].Text)
		}
	}
	ref2 := leaderRef(a2.MachineID, a2.SessionID)
	waitFor(t, "depth 3 link", func() bool {
		children := todosOpenedBy(s, ref2)
		return len(children) == 1 && len(children[0].Agents) == 1
	})
	t3 = todosOpenedBy(s, ref2)[0]
	return t1, t2, t3
}

// 1. Role-less multi-level spawning (depth 1 -> depth 2 -> depth 3) + standalone coding session + machine-scoped isLeaderSession.
func TestAgentGeneralizationRolelessMultiLevelSpawning(t *testing.T) {
	s, f := newQuietService(t)
	ctx := context.Background()

	t1, t2, t3 := startRolelessDepthChain(t, s, f)
	a1, a2, a3 := t1.Agents[0], t2.Agents[0], t3.Agents[0]

	if a1.Source != "manual" || a1.Via != "" {
		t.Fatalf("depth 1 link = %+v, want source=manual via=''", a1)
	}
	if a2.Source != sourceWorker || a2.Via != t1.ID || t2.Supervision.Supervisor != leaderRef(a1.MachineID, a1.SessionID) {
		t.Fatalf("depth 2 link/supervision = %+v / %+v", a2, t2.Supervision)
	}
	if a3.Source != sourceWorker || a3.Via != t2.ID || t3.Supervision.Supervisor != leaderRef(a2.MachineID, a2.SessionID) {
		t.Fatalf("depth 3 link/supervision = %+v / %+v", a3, t3.Supervision)
	}

	// Authoritative lineage depths across all three levels.
	if lin1 := s.agentLineageForSession(a1.MachineID, a1.SessionID); lin1.Depth != 1 || lin1.ParentSessionID != "" || lin1.ParentTodoID != "" {
		t.Fatalf("depth 1 lineage = %+v", lin1)
	}
	if lin2 := s.agentLineageForSession(a2.MachineID, a2.SessionID); lin2.Depth != 2 || lin2.ParentSessionID != a1.SessionID || lin2.ParentTodoID != t1.ID {
		t.Fatalf("depth 2 lineage = %+v", lin2)
	}
	if lin3 := s.agentLineageForSession(a3.MachineID, a3.SessionID); lin3.Depth != 3 || lin3.ParentSessionID != a2.SessionID || lin3.ParentTodoID != t2.ID {
		t.Fatalf("depth 3 lineage = %+v", lin3)
	}

	// Machine-scoping of isLeaderSession: exact machine matches; other machine & unlinked return false.
	if !s.isLeaderSession(a1.MachineID, a1.SessionID) || !s.isLeaderSession(a2.MachineID, a2.SessionID) {
		t.Fatalf("linked agents not recognized by isLeaderSession")
	}
	if s.isLeaderSession("other-box", a1.SessionID) {
		t.Fatalf("isLeaderSession leaked across machines")
	}
	if s.isLeaderSession("box", "unlinked-session") {
		t.Fatalf("isLeaderSession returned true for unlinked session")
	}

	// Standalone live non-guest coding session without an open to-do can call task_plan directly.
	f.setSessions("box",
		proto.Session{SessionID: a1.SessionID, MachineID: "box", Cwd: "/code/app", Status: proto.StatusWorking},
		proto.Session{SessionID: a2.SessionID, MachineID: "box", Cwd: "/code/app", Status: proto.StatusWorking},
		proto.Session{SessionID: a3.SessionID, MachineID: "box", Cwd: "/code/app", Status: proto.StatusWorking},
		proto.Session{SessionID: "standalone-1", MachineID: "box", Cwd: "/code/app", Status: proto.StatusWorking},
	)
	res := s.mcpCall(ctx, "box", "standalone-1", "task_plan", rolelessChildPlanArgs("Standalone child", "Run check", nil), false)
	if res.IsError || !strings.Contains(res.Content[0].Text, "depth=2") || !strings.Contains(res.Content[0].Text, "parent_session_id=standalone-1") {
		t.Fatalf("standalone session task_plan failed: %+v", res)
	}
	waitFor(t, "standalone child link", func() bool {
		children := todosOpenedBy(s, "box/standalone-1")
		return len(children) == 1 && len(children[0].Agents) == 1
	})
	if !s.isLeaderSession("box", "standalone-1") {
		t.Fatalf("standalone supervisor not recognized by isLeaderSession")
	}
}

// 2. Arbitrary-depth supervision signal delivery, task_review (rework/accepted/cancelled), and multi-hop needs_user escalation.
func TestAgentGeneralizationMultiLevelSupervisionAndEscalation(t *testing.T) {
	s, f := newQuietService(t)
	ctx := context.Background()

	t1, t2, t3 := startRolelessDepthChain(t, s, f)
	a1, a2, a3 := t1.Agents[0], t2.Agents[0], t3.Agents[0]

	f.setSessions("box",
		proto.Session{SessionID: a1.SessionID, MachineID: "box", Cwd: "/code/app", Status: proto.StatusIdle},
		proto.Session{SessionID: a2.SessionID, MachineID: "box", Cwd: "/code/app", Status: proto.StatusIdle},
		proto.Session{SessionID: a3.SessionID, MachineID: "box", Cwd: "/code/app", Status: proto.StatusIdle},
	)

	// Depth 3 child reports done -> delivered to depth 2 direct parent ONLY (not depth 1 or conv1).
	rep := s.mcpCall(ctx, a3.MachineID, a3.SessionID, "report_to_supervisor",
		mustJSON(map[string]any{"kind": "done", "text": "Depth 3 finished", "evidence": []string{"go test ok"}}), false)
	if rep.IsError {
		t.Fatalf("depth 3 report_to_supervisor failed: %+v", rep)
	}
	s.sendDigest(ctx)
	if msgs := sendsTo(f, "box", a2.SessionID); len(msgs) != 1 || !strings.Contains(msgs[0], "Depth 3 finished") {
		t.Fatalf("depth 2 parent did not receive depth 3 report: %q", msgs)
	}
	if msgs := sendsTo(f, "box", a1.SessionID); len(msgs) != 0 {
		t.Fatalf("depth 1 unexpectedly received depth 3's direct report: %q", msgs)
	}

	// Depth 2 sends rework to depth 3.
	rew := s.mcpCall(ctx, a2.MachineID, a2.SessionID, "task_review", mustJSON(map[string]any{
		"todo_id": t3.ID, "verdict": "rework", "note": "Add edge case test",
	}), false)
	if rew.IsError || !strings.Contains(rew.Content[0].Text, "Rework round 1") {
		t.Fatalf("depth 2 rework failed: %+v", rew)
	}
	if msgs := sendsTo(f, "box", a3.SessionID); len(msgs) != 1 || !strings.Contains(msgs[0], "Add edge case test") {
		t.Fatalf("depth 3 did not receive rework from depth 2: %q", msgs)
	}

	// Depth 2 escalates needs_user on depth 3 -> routes sigDecide to depth 1 parent Agent (NOT directly to conv1).
	esc1 := s.mcpCall(ctx, a2.MachineID, a2.SessionID, "task_review", mustJSON(map[string]any{
		"todo_id": t3.ID, "verdict": "needs_user", "reason": "Choose storage engine", "recommend": "Postgres",
	}), false)
	if esc1.IsError {
		t.Fatalf("depth 2 needs_user failed: %+v", esc1)
	}
	s.sendDigest(ctx)
	if msgs := sendsTo(f, "box", a1.SessionID); len(msgs) != 1 ||
		!strings.Contains(msgs[0], "a child agent escalated a decision to you") ||
		!strings.Contains(msgs[0], "Postgres") || !strings.Contains(msgs[0], "Choose storage engine") {
		t.Fatalf("depth 1 parent did not receive escalated decision for depth 3: %q", msgs)
	}

	// Depth 1 (grandparent) can escalate the same depth-3 descendant further up to root conversation conv1!
	esc2 := s.mcpCall(ctx, a1.MachineID, a1.SessionID, "task_review", mustJSON(map[string]any{
		"todo_id": t3.ID, "verdict": "needs_user", "reason": "Owner sign-off required", "recommend": "Postgres",
	}), false)
	if esc2.IsError {
		t.Fatalf("depth 1 escalating depth 3 needs_user failed: %+v", esc2)
	}
	if !s.mayReviewForLeader(ctx, "conv1", todoNow(s, t3.ID)) {
		t.Fatalf("root conversation conv1 should be able to review depth-3 descendant via supervisorAboveTask")
	}
	if up, _ := s.supervisorAboveTask(ctx, todoNow(s, t3.ID)); up != "conv1" {
		t.Fatalf("supervisorAboveTask(depth 3) = %q, want conv1", up)
	}

	// Depth 1 (grandparent) can also directly accept the escalated depth-3 descendant while in needs_user.
	acc := s.mcpCall(ctx, a1.MachineID, a1.SessionID, "task_review", mustJSON(map[string]any{
		"todo_id": t3.ID, "verdict": "accepted", "note": "Approved at depth 1",
		"checks": completeReviewChecks(todoNow(s, t3.ID)),
	}), false)
	if acc.IsError {
		t.Fatalf("depth 1 accepting escalated depth 3 failed: %+v", acc)
	}
	if cur := todoNow(s, t3.ID); cur.DoneAt == nil || cur.Supervision.State != reviewAccepted {
		t.Fatalf("depth 3 not accepted: %+v", cur)
	}

	// Depth 1 cancels depth 2 directly.
	canc := s.mcpCall(ctx, a1.MachineID, a1.SessionID, "task_review", mustJSON(map[string]any{
		"todo_id": t2.ID, "verdict": "cancelled", "note": "No longer needed",
	}), false)
	if canc.IsError {
		t.Fatalf("depth 1 cancelling depth 2 failed: %+v", canc)
	}
	if cur := todoNow(s, t2.ID); cur.DoneAt == nil || !cur.Cancelled() {
		t.Fatalf("depth 2 not cancelled: %+v", cur)
	}
}

// 3. Recursive rehomeOrphanChildren: depth 2 closes -> depth 3 to depth 1; depth 1+2 closed -> depth 3 to conv1; cycle-safe.
func TestAgentGeneralizationRecursiveRehomeOrphanChildren(t *testing.T) {
	t.Run("depth2_closes_rehomes_depth3_to_depth1", func(t *testing.T) {
		s, f := newQuietService(t)
		ctx := context.Background()
		t1, t2, t3 := startRolelessDepthChain(t, s, f)
		a1 := t1.Agents[0]

		// Mark depth 3 as reviewPending so handover review signal is emitted.
		if _, _, err := s.updateSupervision(ctx, t3.ID, func(v *Supervision) bool {
			v.State = reviewPending
			return true
		}); err != nil {
			t.Fatal(err)
		}
		// Close depth 2 while depth 1 remains open.
		if ok, err := s.autoDoneTodo(ctx, t2.ID, "Finished", time.Now()); err != nil || !ok {
			t.Fatalf("closing depth 2: %v %v", ok, err)
		}

		s.rehomeOrphanChildren(ctx)

		after := todoNow(s, t3.ID)
		wantRef := leaderRef(a1.MachineID, a1.SessionID)
		if after.Supervision == nil || after.Supervision.Supervisor != wantRef || after.Origin != wantRef {
			t.Fatalf("depth 3 not rehomed to depth 1 %q: supervisor=%q origin=%q", wantRef, after.Supervision.Supervisor, after.Origin)
		}
		if len(after.Agents) == 0 || after.Agents[0].Via != t1.ID {
			t.Fatalf("depth 3 Via not updated to depth 1 (%s): %+v", t1.ID, after.Agents)
		}
		// Verify handover review signal delivers to depth 1 agent.
		f.setSessions("box", proto.Session{SessionID: a1.SessionID, MachineID: "box", Cwd: "/code/app", Status: proto.StatusIdle})
		s.sendDigest(ctx)
		if msgs := sendsTo(f, "box", a1.SessionID); len(msgs) == 0 || !strings.Contains(msgs[0], t3.ID) {
			t.Fatalf("depth 1 did not receive handover review for rehomed depth 3: %q", msgs)
		}
	})

	t.Run("depth1_and_depth2_closed_rehomes_depth3_to_root_conversation", func(t *testing.T) {
		s, f := newQuietService(t)
		ctx := context.Background()
		t1, t2, t3 := startRolelessDepthChain(t, s, f)

		if ok, err := s.autoDoneTodo(ctx, t1.ID, "Finished", time.Now()); err != nil || !ok {
			t.Fatalf("closing depth 1: %v %v", ok, err)
		}
		if ok, err := s.autoDoneTodo(ctx, t2.ID, "Finished", time.Now()); err != nil || !ok {
			t.Fatalf("closing depth 2: %v %v", ok, err)
		}

		s.rehomeOrphanChildren(ctx)

		after := todoNow(s, t3.ID)
		if after.Supervision == nil || after.Supervision.Supervisor != "conv1" || after.Origin != "conv1" {
			t.Fatalf("depth 3 not rehomed to root conv1: supervisor=%q origin=%q", after.Supervision.Supervisor, after.Origin)
		}
	})

	t.Run("cycle_safe_rehome_and_depth", func(t *testing.T) {
		s, _ := newQuietService(t)
		ctx := context.Background()

		tA, err := s.createTaskTodo(ctx, "Cycle A", "", "conv1", "", "")
		if err != nil {
			t.Fatal(err)
		}
		tB, err := s.createTaskTodo(ctx, "Cycle B", "", "conv1", "", "")
		if err != nil {
			t.Fatal(err)
		}
		tC, err := s.createTaskTodo(ctx, "Child C", "", "box/sB", "", "")
		if err != nil {
			t.Fatal(err)
		}
		_ = s.linkTodoAgentWithSource(ctx, tA.ID, "box", "sA", "A", "/code/app", "claude", "", "manual", "")
		_ = s.linkTodoAgentWithSource(ctx, tB.ID, "box", "sB", "B", "/code/app", "claude", "", sourceWorker, tA.ID)
		_ = s.linkTodoAgentWithSource(ctx, tC.ID, "box", "sC", "C", "/code/app", "claude", "", sourceWorker, tB.ID)

		// Introduce cycle: A supervised by sB, B supervised by sA, C supervised by sB.
		_, _, _ = s.updateSupervision(ctx, tA.ID, func(v *Supervision) bool { v.Supervisor = "box/sB"; return true })
		_, _, _ = s.updateSupervision(ctx, tB.ID, func(v *Supervision) bool { v.Supervisor = "box/sA"; return true })
		_, _, _ = s.updateSupervision(ctx, tC.ID, func(v *Supervision) bool { v.Supervisor = "box/sB"; return true })

		// Depth calculation and supervisorAboveTask must terminate safely without infinite loops.
		if lin := s.agentLineageForSession("box", "sC"); lin.Depth <= 0 {
			t.Fatalf("cycle depth calculation invalid: %+v", lin)
		}
		if up, _ := s.supervisorAboveTask(ctx, todoNow(s, tC.ID)); up != "conv1" {
			t.Fatalf("cycle supervisorAboveTask = %q, want conv1", up)
		}

		// Close both A and B; rehomeOrphanChildren must terminate and move C to Main ("conv1").
		_, _ = s.autoDoneTodo(ctx, tA.ID, "closed", time.Now())
		_, _ = s.autoDoneTodo(ctx, tB.ID, "closed", time.Now())
		s.rehomeOrphanChildren(ctx)
		if after := todoNow(s, tC.ID); after.Supervision.Supervisor != "conv1" || after.Origin != "conv1" {
			t.Fatalf("cyclic orphan not rehomed to Main: supervisor=%q origin=%q", after.Supervision.Supervisor, after.Origin)
		}
	})
}

// 4. Depth-aware startup context injection (depth 1, 2, >=3 warning, terminal entry) & max_depth circuit breaker on task_plan and task_spawn.
func TestAgentGeneralizationDepthPromptAndMaxDepthCircuitBreaker(t *testing.T) {
	s, f := newQuietService(t)
	ctx := context.Background()

	t1, t2, t3 := startRolelessDepthChain(t, s, f)
	if len(f.starts) < 3 {
		t.Fatalf("expected at least 3 starts, got %d", len(f.starts))
	}

	p1, _ := f.starts[0]["prompt"].(string)
	p2, _ := f.starts[1]["prompt"].(string)
	p3, _ := f.starts[2]["prompt"].(string)

	// Depth 1: root conversation parent, unified tools, soft guidance, no depth>=3 warning.
	for _, want := range []string{"agent hierarchy depth=1/8", "parent=root conversation", "task_plan", "agent_masks", "task_review", "report_to_supervisor", "do well-scoped work directly yourself"} {
		if !strings.Contains(p1, want) {
			t.Errorf("depth 1 prompt missing %q:\n%s", want, p1)
		}
	}
	if strings.Contains(p1, "Warning: you are at depth") {
		t.Errorf("depth 1 prompt should not include depth>=3 warning:\n%s", p1)
	}

	// Depth 2: parent agent + todo, no depth>=3 warning.
	for _, want := range []string{"agent hierarchy depth=2/8", "parent=agent box/" + t1.Agents[0].SessionID + " (todo " + t1.ID + ")"} {
		if !strings.Contains(p2, want) {
			t.Errorf("depth 2 prompt missing %q:\n%s", want, p2)
		}
	}
	if strings.Contains(p2, "Warning: you are at depth") {
		t.Errorf("depth 2 prompt should not include depth>=3 warning:\n%s", p2)
	}

	// Depth 3: stronger warning present!
	for _, want := range []string{"agent hierarchy depth=3/8", "parent=agent box/" + t2.Agents[0].SessionID + " (todo " + t2.ID + ")", "Warning: you are at depth 3 of 8 — strongly prefer completing this work directly"} {
		if !strings.Contains(p3, want) {
			t.Errorf("depth 3 prompt missing %q:\n%s", want, p3)
		}
	}

	// Terminal entry renders tool task_plan / tool task_review WITHOUT legacy role:"worker".
	termPrompt := prompts.RenderAgentHierarchy(prompts.AgentHierarchy{Depth: 3, MaxDepth: 8, ParentSession: "box/s2", ParentTodoID: t2.ID, Terminal: true, HasEntry: true})
	if !strings.Contains(termPrompt, "`tool task_plan`") || !strings.Contains(termPrompt, "`tool task_review`") || strings.Contains(termPrompt, `"role":"worker"`) {
		t.Fatalf("terminal hierarchy prompt unexpected: %s", termPrompt)
	}

	// Circuit breaker: cap maxDepth at 3; depth 3 cannot call task_plan or task_spawn, while depth 2 can task_spawn to depth 3.
	s.maxDepth = 3
	a2, a3 := t2.Agents[0], t3.Agents[0]
	f.setSessions("box",
		proto.Session{SessionID: a2.SessionID, MachineID: "box", Launcher: "claude", Cwd: "/code/app", PermissionMode: "bypassPermissions", Status: proto.StatusWorking},
		proto.Session{SessionID: a3.SessionID, MachineID: "box", Launcher: "claude", Cwd: "/code/app", PermissionMode: "bypassPermissions", Status: proto.StatusWorking},
	)
	todosBefore := todoCount(s)
	startsBefore := len(f.started())

	resPlan := s.mcpCall(ctx, a3.MachineID, a3.SessionID, "task_plan", rolelessChildPlanArgs("Depth 4", "Should fail", nil), false)
	if !resPlan.IsError || !strings.Contains(resPlan.Content[0].Text, "max_depth (3)") {
		t.Fatalf("expected task_plan max_depth refusal at depth 3->4, got: %+v", resPlan)
	}
	resSpawn := s.mcpCall(ctx, a3.MachineID, a3.SessionID, "task_spawn", json.RawMessage(spawnArgs), false)
	if !resSpawn.IsError || !strings.Contains(resSpawn.Content[0].Text, "max_depth (3)") {
		t.Fatalf("expected task_spawn max_depth refusal at depth 3->4, got: %+v", resSpawn)
	}
	if todoCount(s) != todosBefore || len(f.started()) != startsBefore {
		t.Fatalf("refused depth>max_depth had side effects: todos=%d->%d starts=%d->%d", todosBefore, todoCount(s), startsBefore, len(f.started()))
	}

	// Depth 2 -> depth 3 via task_spawn succeeds and returns depth=3 + parent metadata.
	resSpawn2 := s.mcpCall(ctx, a2.MachineID, a2.SessionID, "task_spawn", json.RawMessage(spawnArgs), false)
	if resSpawn2.IsError {
		t.Fatalf("depth 2 task_spawn within max_depth failed: %+v", resSpawn2)
	}
	var spawnOut struct {
		Depth           int    `json:"depth"`
		ParentMachineID string `json:"parent_machine_id"`
		ParentSessionID string `json:"parent_session_id"`
		ParentTodoID    string `json:"parent_todo_id"`
	}
	if err := json.Unmarshal([]byte(resSpawn2.Content[0].Text), &spawnOut); err != nil {
		t.Fatal(err)
	}
	if spawnOut.Depth != 3 || spawnOut.ParentMachineID != "box" || spawnOut.ParentSessionID != a2.SessionID || spawnOut.ParentTodoID != t2.ID {
		t.Fatalf("depth 2 task_spawn receipt = %+v", spawnOut)
	}
}

// 5. 历史数据库中已有的 source="leader"/"worker" 记录保持完全安全读取与多级委派兼容；
// 同时子 Agent 级联 task_plan 拒绝废弃的 role 参数，agent_supervise 统一无 role 收编。
func TestAgentGeneralizationLegacyCompatibility(t *testing.T) {
	s, f := newQuietService(t)
	ctx := context.Background()

	// 模拟历史库中 source="leader" 的旧任务记录，确认读取、监督、深度计算与继续向下委派完全兼容。
	legacyTodo, err := s.createTaskTodo(ctx, "Legacy leader todo", "", "conv1", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.updateSupervision(ctx, legacyTodo.ID, func(v *Supervision) bool {
		v.Supervisor = "conv1"
		v.DoneWhen = []string{"legacy done"}
		return true
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.linkTodoAgentWithSource(ctx, legacyTodo.ID, "box", "legacy-s1", "Legacy Leader", "/code/app", "claude", "", sourceLeader, ""); err != nil {
		t.Fatal(err)
	}
	f.setSessions("box", proto.Session{SessionID: "legacy-s1", MachineID: "box", Cwd: "/code/app", Agent: "claude", Status: proto.StatusIdle})

	if _, a, ok := s.leaderTask(ctx, "box", "legacy-s1"); !ok || a.Source != sourceLeader {
		t.Fatalf("legacy leader row not readable: ok=%v agent=%+v", ok, a)
	}
	// 子 Agent 级联 task_plan 拒绝已废弃的 role 字段。
	badChild := s.mcpCall(ctx, "box", "legacy-s1", "task_plan",
		rolelessChildPlanArgs("Legacy child", "Do work", map[string]any{"role": "leader"}), false)
	if !badChild.IsError || !strings.Contains(badChild.Content[0].Text, "role") {
		t.Fatalf("deprecated role on child task_plan should be refused: %+v", badChild)
	}
	// 去掉 role 后，历史 source="leader" 行的 Agent 仍可平滑委派子任务并保持 Via=legacyTodo.ID。
	res := s.mcpCall(ctx, "box", "legacy-s1", "task_plan",
		rolelessChildPlanArgs("Child under legacy", "Do work", nil), false)
	if res.IsError {
		t.Fatalf("child task_plan under legacy leader failed: %+v", res)
	}
	ref := leaderRef("box", "legacy-s1")
	waitFor(t, "child under legacy leader link", func() bool {
		children := todosOpenedBy(s, ref)
		return len(children) == 1 && len(children[0].Agents) == 1
	})
	child := todosOpenedBy(s, ref)[0]
	if child.Agents[0].Source != sourceWorker || child.Agents[0].Via != legacyTodo.ID {
		t.Fatalf("child under legacy leader lost parent Via: %+v", child.Agents[0])
	}

	// agent_supervise 无需 role 参数，直接以 manual 绑定。
	f.setSessions("box", proto.Session{SessionID: "manual-1", MachineID: "box", Cwd: "/code/app", Status: proto.StatusIdle})
	okAdopt := s.mcpCall(ctx, "server", "conv1", "agent_supervise", mustJSON(map[string]any{
		"machine": "box", "session_id": "manual-1", "title": "Manual check",
	}), true)
	if okAdopt.IsError {
		t.Fatalf("agent_supervise without role should succeed: %+v", okAdopt)
	}
}

// 6. proto.Session wire roundtrip + decorateAgentHierarchy exposing depth, parent_machine_id, parent_session_id, parent_todo_id.
func TestAgentGeneralizationProtoWireAndSessionsHierarchy(t *testing.T) {
	// Proto Session copy-on-write and wire roundtrip.
	var orig proto.Session
	orig.MachineID = "box"
	orig.SessionID = "s3"
	orig.SetDepth(3)
	orig.SetParentTodoID("todo_parent")
	clone := orig
	clone.SetDepth(4)
	if orig.Depth() != 3 || clone.Depth() != 4 {
		t.Fatalf("SetDepth mutated shared hierarchy: orig=%d clone=%d", orig.Depth(), clone.Depth())
	}
	raw, err := json.Marshal(orig)
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]any
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	if wire["depth"] != float64(3) || wire["parent_todo_id"] != "todo_parent" {
		t.Fatalf("wire JSON missing depth/parent_todo_id: %s", raw)
	}
	var back proto.Session
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if back.Depth() != 3 || back.ParentTodoID() != "todo_parent" {
		t.Fatalf("roundtrip mismatch: depth=%d parent_todo_id=%q", back.Depth(), back.ParentTodoID())
	}
	back.SetDepth(0)
	back.SetParentTodoID("")
	if back.Hierarchy != nil {
		t.Fatalf("clearing depth and parent_todo_id left non-nil Hierarchy: %+v", back.Hierarchy)
	}

	// decorateAgentHierarchy via decorateInventory / listedSessions / GET /api/v1/sessions.
	s, f := newQuietService(t)
	ctx := context.Background()
	t1, t2, t3 := startRolelessDepthChain(t, s, f)
	a1, a2, a3 := t1.Agents[0], t2.Agents[0], t3.Agents[0]

	// Also spawn a depth-2 helper on t1 via task_spawn.
	f.setSessions("box",
		proto.Session{SessionID: a1.SessionID, MachineID: "box", Launcher: "claude", Cwd: "/code/app", PermissionMode: "bypassPermissions", Status: proto.StatusWorking},
		proto.Session{SessionID: a2.SessionID, MachineID: "box", Launcher: "claude", Cwd: "/code/app", PermissionMode: "bypassPermissions", Status: proto.StatusWorking},
		proto.Session{SessionID: a3.SessionID, MachineID: "box", Launcher: "claude", Cwd: "/code/app", PermissionMode: "bypassPermissions", Status: proto.StatusWorking},
	)
	sp := s.mcpCall(ctx, "box", a1.SessionID, "task_spawn", json.RawMessage(spawnArgs), false)
	if sp.IsError {
		t.Fatalf("task_spawn failed: %+v", sp)
	}
	var spOut struct {
		SessionID string `json:"session_id"`
	}
	if err := json.Unmarshal([]byte(sp.Content[0].Text), &spOut); err != nil {
		t.Fatal(err)
	}

	// Assistant conversation row on server keeps depth=0 and no parent fields.
	asstRows := []proto.Session{{SessionID: "conv1", MachineID: "server", Assistant: true, Status: proto.StatusIdle}}
	s.decorateAgentHierarchy("server", asstRows)
	if r := asstRows[0]; r.Depth() != 0 || r.ParentSessionID != "" || r.ParentTodoID() != "" {
		t.Fatalf("assistant row got hierarchy: depth=%d parent=%q todo=%q", r.Depth(), r.ParentSessionID, r.ParentTodoID())
	}

	list := []proto.Session{
		{SessionID: a1.SessionID, MachineID: "box", Status: proto.StatusWorking},
		{SessionID: a2.SessionID, MachineID: "box", Status: proto.StatusWorking},
		{SessionID: a3.SessionID, MachineID: "box", Status: proto.StatusWorking},
		{SessionID: spOut.SessionID, MachineID: "box", Status: proto.StatusWorking},
	}
	decorated := s.decorateInventory("box", list, true)
	byID := map[string]proto.Session{}
	for _, r := range decorated {
		byID[r.SessionID] = r
	}
	// Depth 1 supervised by root conversation MUST NOT carry ParentSessionID (stays top-level in Agents list).
	if r := byID[a1.SessionID]; r.Depth() != 1 || r.ParentSessionID != "" || r.ParentMachineID() != "" || r.ParentTodoID() != "" {
		t.Fatalf("depth 1 row unexpected parent fields: depth=%d parent=%q pm=%q ptodo=%q", r.Depth(), r.ParentSessionID, r.ParentMachineID(), r.ParentTodoID())
	}
	if r := byID[a2.SessionID]; r.Depth() != 2 || r.ParentSessionID != a1.SessionID || r.ParentMachineID() != "box" || r.ParentTodoID() != t1.ID {
		t.Fatalf("depth 2 row hierarchy mismatch: depth=%d parent=%q pm=%q ptodo=%q", r.Depth(), r.ParentSessionID, r.ParentMachineID(), r.ParentTodoID())
	}
	if r := byID[a3.SessionID]; r.Depth() != 3 || r.ParentSessionID != a2.SessionID || r.ParentMachineID() != "box" || r.ParentTodoID() != t2.ID {
		t.Fatalf("depth 3 row hierarchy mismatch: depth=%d parent=%q pm=%q ptodo=%q", r.Depth(), r.ParentSessionID, r.ParentMachineID(), r.ParentTodoID())
	}
	if r := byID[spOut.SessionID]; r.Depth() != 2 || r.ParentSessionID != a1.SessionID || r.ParentTodoID() != t1.ID {
		t.Fatalf("spawned helper row hierarchy mismatch: depth=%d parent=%q pm=%q ptodo=%q", r.Depth(), r.ParentSessionID, r.ParentMachineID(), r.ParentTodoID())
	}

	// Verify direction_tree includes all 3 levels cleanly without sourceLeader restriction.
	w := request(s, http.MethodGet, "/api/v1/assistant/directions/tree", "")
	if w.Code != http.StatusOK {
		t.Fatalf("directions tree: %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), a1.SessionID) || !strings.Contains(w.Body.String(), a2.SessionID) || !strings.Contains(w.Body.String(), a3.SessionID) {
		t.Fatalf("direction tree missing multi-level sessions: %s", w.Body.String())
	}
}
