package assistant

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

func getAgentTreeHTTP(t *testing.T, s *Service, query string) (assistantwire.AgentTreeResponse, []byte) {
	t.Helper()
	path := "/api/v1/agents/tree"
	if query != "" {
		path += "?" + query
	}
	req := httptest.NewRequest(http.MethodGet, path, nil)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d %s", path, rec.Code, rec.Body.String())
	}
	raw := rec.Body.Bytes()
	var resp assistantwire.AgentTreeResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatalf("unmarshal GET %s: %v\nbody=%s", path, err, string(raw))
	}
	return resp, raw
}

func findTreeNode(node assistantwire.AgentTreeNode, id assistantwire.AgentTreeNodeID) (assistantwire.AgentTreeNode, bool) {
	if node.ID == id {
		return node, true
	}
	for _, c := range node.Children {
		if found, ok := findTreeNode(c, id); ok {
			return found, true
		}
	}
	return assistantwire.AgentTreeNode{}, false
}

func assertNoNilChildren(t *testing.T, node assistantwire.AgentTreeNode) {
	t.Helper()
	if node.Children == nil {
		t.Fatalf("node %s has nil Children slice", node.ID)
	}
	for _, c := range node.Children {
		assertNoNilChildren(t, c)
	}
}

func TestAgentTreeMultiLevelHierarchy(t *testing.T) {
	f := newFakeHub().withMachine()
	f.devices = []Device{
		{ID: "m1", Name: "Machine 1", Online: true},
		{ID: "m2", Name: "Machine 2", Online: true},
	}

	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)

	foldedChild := proto.Session{
		MachineID: "m1",
		SessionID: "folded-1",
		Title:     "Folded Helper",
		Status:    proto.StatusIdle,
		State:     proto.StateIdle,
		UpdatedAt: now.Add(-4 * time.Minute),
	}
	foldedChild.SetFold("worker-1", "subagent", "", nil)

	crossMachineChild := proto.Session{
		MachineID:       "m2",
		SessionID:       "worker-m2",
		Title:           "Cross-Machine Worker",
		Status:          proto.StatusWorking,
		State:           proto.StateWorking,
		ParentSessionID: "leader-1",
		UpdatedAt:       now.Add(-1 * time.Minute),
	}
	crossMachineChild.SetParentMachineID("m1")

	f.sessions["m1"] = []proto.Session{
		{
			MachineID: "m1",
			SessionID: "main-conv",
			Assistant: true,
			Title:     "Persona Main",
			Status:    proto.StatusIdle,
			State:     proto.StateIdle,
			UpdatedAt: now.Add(-10 * time.Minute),
		},
		{
			MachineID: "m1",
			SessionID: "side-conv",
			Assistant: true,
			Title:     "Research Chat",
			Status:    proto.StatusIdle,
			State:     proto.StateIdle,
			UpdatedAt: now.Add(-2 * time.Minute),
		},
		{
			MachineID: "m1",
			SessionID: "leader-1",
			Title:     "Task Leader",
			Cwd:       "/repo/app",
			Launcher:  "agy",
			Model:     "gemini-4-neon-high",
			Effort:    "high",
			Status:    proto.StatusWorking,
			State:     proto.StateWorking,
			UpdatedAt: now.Add(-3 * time.Minute),
		},
		{
			MachineID: "m1",
			SessionID: "worker-1",
			Title:     "Backend Worker",
			Status:    proto.StatusWorking,
			State:     proto.StateWorking,
			UpdatedAt: now.Add(-2 * time.Minute),
		},
		{
			MachineID:       "m1",
			SessionID:       "sub-1",
			Title:           "Sub Worker",
			ParentSessionID: "worker-1",
			Status:          proto.StatusBlocked,
			State:           proto.StateNeedsYou,
			UpdatedAt:       now.Add(-30 * time.Second),
		},
		{
			MachineID: "m1",
			SessionID: "origin-agent",
			Title:     "Origin Mounted Agent",
			Status:    proto.StatusIdle,
			State:     proto.StateIdle,
			UpdatedAt: now.Add(-5 * time.Minute),
		},
		foldedChild,
	}
	f.sessions["m2"] = []proto.Session{crossMachineChild}

	st := &memStore{}
	if err := st.PutSetting(t.Context(), settingsKey, Settings{Main: "main-conv", MachineID: "m1"}); err != nil {
		t.Fatal(err)
	}
	s := newServiceOn(t, f, st)

	// Wire todo supervision hierarchy:
	// main-conv (conversation) -> leader-1 (todo_leader) -> worker-1 (todo_worker)
	// side-conv (conversation) -> origin-agent (todo_origin via Origin)
	s.todos.mu.Lock()
	s.todos.loaded = true
	s.todos.todos = map[string]*Todo{
		"todo_leader": {
			ID:        "todo_leader",
			Title:     "Deliver Round 3",
			Origin:    "main-conv",
			UpdatedAt: now.Add(-3 * time.Minute),
			Supervision: &Supervision{
				Supervisor: "main-conv",
			},
			Agents: []TodoAgent{
				{MachineID: "m1", SessionID: "leader-1", LinkedAt: now.Add(-5 * time.Minute)},
			},
		},
		"todo_worker": {
			ID:        "todo_worker",
			Title:     "Implement Backend API",
			UpdatedAt: now.Add(-2 * time.Minute),
			Supervision: &Supervision{
				Supervisor: "m1/leader-1",
			},
			Agents: []TodoAgent{
				{MachineID: "m1", SessionID: "worker-1", Via: "todo_leader", LinkedAt: now.Add(-4 * time.Minute)},
			},
		},
		"todo_origin": {
			ID:        "todo_origin",
			Title:     "Explore Ideas",
			Origin:    "side-conv",
			UpdatedAt: now.Add(-5 * time.Minute),
			Agents: []TodoAgent{
				{MachineID: "m1", SessionID: "origin-agent", LinkedAt: now.Add(-5 * time.Minute)},
			},
		},
	}
	s.todos.mu.Unlock()

	resp, raw := getAgentTreeHTTP(t, s, "")
	assertNoNilChildren(t, resp.Root)
	if strings.Contains(string(raw), `"children":null`) {
		t.Fatalf("JSON serialized null children: %s", string(raw))
	}

	if resp.Root.ID != "root" || resp.Root.Kind != assistantwire.AgentTreeKindRoot || resp.Root.Depth != 0 {
		t.Fatalf("unexpected root = %+v", resp.Root)
	}
	if resp.Root.Status != assistantwire.AgentTreeStatusNeedsUser {
		t.Fatalf("root status = %q, want needs_user", resp.Root.Status)
	}
	if resp.Summary.Total != 8 || resp.Summary.Total != resp.Root.DescendantCount {
		t.Fatalf("summary.total=%d root.descendant_count=%d, want 8", resp.Summary.Total, resp.Root.DescendantCount)
	}
	if resp.Summary.NeedsUser != 1 || resp.Summary.Working != 3 || resp.Summary.Idle != 4 {
		t.Fatalf("unexpected summary = %+v", resp.Summary)
	}

	// Main conversation must sort first among root children.
	if len(resp.Root.Children) != 2 || resp.Root.Children[0].ID != "m1/main-conv" || resp.Root.Children[1].ID != "m1/side-conv" {
		t.Fatalf("root children order = %+v", resp.Root.Children)
	}

	// Verify exact depths and parent IDs across all 4 levels.
	wantHierarchy := map[assistantwire.AgentTreeNodeID]struct {
		parent assistantwire.AgentTreeNodeID
		depth  int
		kind   assistantwire.AgentTreeNodeKind
	}{
		"m1/main-conv":    {"root", 1, assistantwire.AgentTreeKindConversation},
		"m1/side-conv":    {"root", 1, assistantwire.AgentTreeKindConversation},
		"m1/leader-1":     {"m1/main-conv", 2, assistantwire.AgentTreeKindAgent},
		"m1/worker-1":     {"m1/leader-1", 3, assistantwire.AgentTreeKindAgent},
		"m2/worker-m2":    {"m1/leader-1", 3, assistantwire.AgentTreeKindAgent},
		"m1/sub-1":        {"m1/worker-1", 4, assistantwire.AgentTreeKindAgent},
		"m1/folded-1":     {"m1/worker-1", 4, assistantwire.AgentTreeKindAgent},
		"m1/origin-agent": {"m1/side-conv", 2, assistantwire.AgentTreeKindAgent},
	}
	for id, want := range wantHierarchy {
		n, ok := findTreeNode(resp.Root, id)
		if !ok {
			t.Fatalf("missing node %s", id)
		}
		if n.ParentID != want.parent || n.Depth != want.depth || n.Kind != want.kind {
			t.Fatalf("node %s = (parent=%s depth=%d kind=%s), want (parent=%s depth=%d kind=%s)",
				id, n.ParentID, n.Depth, n.Kind, want.parent, want.depth, want.kind)
		}
	}

	// Verify bottom-up subtree counts.
	mainConv, _ := findTreeNode(resp.Root, "m1/main-conv")
	if mainConv.ChildCount != 1 || mainConv.ActiveChildCount != 1 || mainConv.DescendantCount != 5 || mainConv.ActiveDescendantCount != 4 {
		t.Fatalf("main-conv counts = (child=%d activeChild=%d desc=%d activeDesc=%d), want (1,1,5,4)",
			mainConv.ChildCount, mainConv.ActiveChildCount, mainConv.DescendantCount, mainConv.ActiveDescendantCount)
	}
	leader, _ := findTreeNode(resp.Root, "m1/leader-1")
	if leader.ChildCount != 2 || leader.ActiveChildCount != 2 || leader.DescendantCount != 4 || leader.ActiveDescendantCount != 3 {
		t.Fatalf("leader-1 counts = (child=%d activeChild=%d desc=%d activeDesc=%d), want (2,2,4,3)",
			leader.ChildCount, leader.ActiveChildCount, leader.DescendantCount, leader.ActiveDescendantCount)
	}
	if leader.Launcher != "agy" || leader.Model != "gemini-4-neon-high" || leader.Effort != "high" || leader.TodoID != "todo_leader" || leader.TodoTitle != "Deliver Round 3" {
		t.Fatalf("leader-1 metadata = %+v", leader)
	}
	worker, _ := findTreeNode(resp.Root, "m1/worker-1")
	if worker.ChildCount != 2 || worker.ActiveChildCount != 1 || worker.DescendantCount != 2 || worker.ActiveDescendantCount != 1 {
		t.Fatalf("worker-1 counts = (child=%d activeChild=%d desc=%d activeDesc=%d), want (2,1,2,1)",
			worker.ChildCount, worker.ActiveChildCount, worker.DescendantCount, worker.ActiveDescendantCount)
	}
	// Under worker-1, sub-1 (needs_user) must sort before folded-1 (idle).
	if worker.Children[0].ID != "m1/sub-1" || worker.Children[1].ID != "m1/folded-1" {
		t.Fatalf("worker-1 children order = [%s, %s], want [m1/sub-1, m1/folded-1]", worker.Children[0].ID, worker.Children[1].ID)
	}
}

func TestAgentTreeCycleDetection(t *testing.T) {
	f := newFakeHub().withMachine()
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)

	f.sessions["m1"] = []proto.Session{
		// 2-node cycle: cyc-a <-> cyc-b, plus leaf -> cyc-a
		{MachineID: "m1", SessionID: "cyc-a", Title: "Cycle A", ParentSessionID: "cyc-b", Status: proto.StatusWorking, State: proto.StateWorking, UpdatedAt: now},
		{MachineID: "m1", SessionID: "cyc-b", Title: "Cycle B", ParentSessionID: "cyc-a", Status: proto.StatusIdle, State: proto.StateIdle, UpdatedAt: now},
		{MachineID: "m1", SessionID: "cyc-leaf", Title: "Cycle Leaf", ParentSessionID: "cyc-a", Status: proto.StatusWorking, State: proto.StateWorking, UpdatedAt: now},
		// 3-node cycle: tri-1 -> tri-2 -> tri-3 -> tri-1
		{MachineID: "m1", SessionID: "tri-1", Title: "Tri 1", ParentSessionID: "tri-2", Status: proto.StatusIdle, State: proto.StateIdle, UpdatedAt: now},
		{MachineID: "m1", SessionID: "tri-2", Title: "Tri 2", ParentSessionID: "tri-3", Status: proto.StatusIdle, State: proto.StateIdle, UpdatedAt: now},
		{MachineID: "m1", SessionID: "tri-3", Title: "Tri 3", ParentSessionID: "tri-1", Status: proto.StatusIdle, State: proto.StateIdle, UpdatedAt: now},
	}

	s := newTestService(t, f)
	resp, _ := getAgentTreeHTTP(t, s, "")
	assertNoNilChildren(t, resp.Root)

	// Zero nodes lost despite cycles.
	if resp.Summary.Total != 6 || resp.Root.DescendantCount != 6 {
		t.Fatalf("expected all 6 nodes preserved after breaking cycles, got total=%d desc=%d", resp.Summary.Total, resp.Root.DescendantCount)
	}
	for _, id := range []assistantwire.AgentTreeNodeID{"m1/cyc-a", "m1/cyc-b", "m1/cyc-leaf", "m1/tri-1", "m1/tri-2", "m1/tri-3"} {
		n, ok := findTreeNode(resp.Root, id)
		if !ok {
			t.Fatalf("node %s lost during cycle breaking", id)
		}
		if n.Depth < 1 {
			t.Fatalf("node %s has invalid depth %d", id, n.Depth)
		}
	}
	// Deterministic entry points (sorted alphabetically) break onto root.
	cycA, _ := findTreeNode(resp.Root, "m1/cyc-a")
	if cycA.ParentID != "root" || cycA.Depth != 1 {
		t.Fatalf("cyc-a = (parent=%s depth=%d), want (root, 1)", cycA.ParentID, cycA.Depth)
	}
	cycB, _ := findTreeNode(resp.Root, "m1/cyc-b")
	if cycB.ParentID != "m1/cyc-a" || cycB.Depth != 2 {
		t.Fatalf("cyc-b = (parent=%s depth=%d), want (m1/cyc-a, 2)", cycB.ParentID, cycB.Depth)
	}
	tri1, _ := findTreeNode(resp.Root, "m1/tri-1")
	if tri1.ParentID != "root" || tri1.Depth != 1 {
		t.Fatalf("tri-1 = (parent=%s depth=%d), want (root, 1)", tri1.ParentID, tri1.Depth)
	}
}

func TestAgentTreeOrphanFallback(t *testing.T) {
	f := newFakeHub().withMachine()
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)

	f.sessions["m1"] = []proto.Session{
		{
			MachineID:       "m1",
			SessionID:       "orphan-direct",
			Title:           "Orphan Direct",
			ParentSessionID: "ghost-parent",
			Status:          proto.StatusWorking,
			State:           proto.StateWorking,
			UpdatedAt:       now,
		},
		{
			MachineID: "m1",
			SessionID: "orphan-sup",
			Title:     "Orphan Supervised",
			Status:    proto.StatusIdle,
			State:     proto.StateIdle,
			UpdatedAt: now.Add(-time.Minute),
		},
	}

	s := newTestService(t, f)
	s.todos.mu.Lock()
	s.todos.loaded = true
	s.todos.todos = map[string]*Todo{
		"todo_orphan": {
			ID:        "todo_orphan",
			Title:     "Orphan Task",
			UpdatedAt: now,
			Supervision: &Supervision{
				Supervisor: "m1/deleted-leader",
			},
			Agents: []TodoAgent{
				{MachineID: "m1", SessionID: "orphan-sup", LinkedAt: now},
			},
		},
	}
	s.todos.mu.Unlock()

	resp, _ := getAgentTreeHTTP(t, s, "")
	if resp.Summary.Total != 2 {
		t.Fatalf("total = %d, want 2", resp.Summary.Total)
	}
	for _, id := range []assistantwire.AgentTreeNodeID{"m1/orphan-direct", "m1/orphan-sup"} {
		n, ok := findTreeNode(resp.Root, id)
		if !ok {
			t.Fatalf("orphan %s lost", id)
		}
		if n.ParentID != "root" || n.Depth != 1 {
			t.Fatalf("orphan %s attached to parent=%s depth=%d, want root/1", id, n.ParentID, n.Depth)
		}
	}
}

func TestAgentTreeIncludeDonePruningAndAncestorPreservation(t *testing.T) {
	f := newFakeHub().withMachine()
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	doneAt := now.Add(-15 * time.Minute)

	deleted := proto.Session{
		MachineID: "m1",
		SessionID: "deleted-1",
		Title:     "Deleted Agent",
		Status:    proto.StatusWorking,
		State:     proto.StateWorking,
		UpdatedAt: now,
	}
	deleted.SetDeleted(true)

	f.sessions["m1"] = []proto.Session{
		{
			MachineID: "m1",
			SessionID: "done-leaf",
			Title:     "Done Leaf",
			Archived:  true,
			Status:    proto.StatusDone,
			State:     proto.StateIdle,
			UpdatedAt: doneAt,
		},
		{
			MachineID: "m1",
			SessionID: "done-parent",
			Title:     "Done Parent With Active Child",
			Archived:  true,
			Status:    proto.StatusDone,
			State:     proto.StateIdle,
			UpdatedAt: doneAt,
		},
		{
			MachineID:       "m1",
			SessionID:       "done-sibling",
			Title:           "Done Sibling Under Done Parent",
			ParentSessionID: "done-parent",
			Archived:        true,
			Status:          proto.StatusDone,
			State:           proto.StateIdle,
			UpdatedAt:       doneAt,
		},
		{
			MachineID:       "m1",
			SessionID:       "active-child",
			Title:           "Still Running Child",
			ParentSessionID: "done-parent",
			Status:          proto.StatusWorking,
			State:           proto.StateWorking,
			UpdatedAt:       now,
		},
		{
			MachineID: "m1",
			SessionID: "done-branch",
			Title:     "Done Branch",
			Archived:  true,
			Status:    proto.StatusDone,
			State:     proto.StateIdle,
			UpdatedAt: doneAt,
		},
		{
			MachineID:       "m1",
			SessionID:       "done-subleaf",
			Title:           "Done Subleaf",
			ParentSessionID: "done-branch",
			Archived:        true,
			Status:          proto.StatusDone,
			State:           proto.StateIdle,
			UpdatedAt:       doneAt,
		},
		{
			MachineID: "m1",
			SessionID: "archived-conv",
			Assistant: true,
			Title:     "Archived Conversation",
			Archived:  true,
			Status:    proto.StatusIdle,
			State:     proto.StateIdle,
			UpdatedAt: doneAt,
		},
		deleted,
	}

	s := newTestService(t, f)
	s.todos.mu.Lock()
	s.todos.loaded = true
	s.todos.todos = map[string]*Todo{
		"todo_offline": {
			ID:        "todo_offline",
			Title:     "Offline Task",
			UpdatedAt: now.Add(-5 * time.Minute),
			Agents: []TodoAgent{
				{MachineID: "m1", SessionID: "offline-agent", Title: "Offline Worker", Cwd: "/tmp/off", LinkedAt: now.Add(-5 * time.Minute)},
			},
		},
		"todo_hist_done": {
			ID:         "todo_hist_done",
			Title:      "Completed Historical Task",
			DoneAt:     &doneAt,
			DoneReason: "Merged PR and verified tests.",
			UpdatedAt:  doneAt,
			Agents: []TodoAgent{
				{MachineID: "m1", SessionID: "hist-done-agent", Title: "Historical Worker", LinkedAt: doneAt},
			},
		},
	}
	s.todos.mu.Unlock()

	// Default (include_done=false):
	// - done-leaf, done-sibling, done-branch, done-subleaf, and hist-done-agent are pruned (5 hidden_done)
	// - archived-conv is pruned (archived idle conversation, NOT counted in hidden_done)
	// - done-parent is KEPT because active-child is non-done (counted in summary.Done=1, NOT double-counted in hidden_done)
	// - offline-agent is KEPT (status offline)
	// - deleted-1 is NEVER included
	resp, raw := getAgentTreeHTTP(t, s, "")
	if _, ok := findTreeNode(resp.Root, "m1/deleted-1"); ok {
		t.Fatalf("deleted session must never appear in tree")
	}
	for _, prunedID := range []assistantwire.AgentTreeNodeID{
		"m1/done-leaf",
		"m1/done-sibling",
		"m1/done-branch",
		"m1/done-subleaf",
		"m1/hist-done-agent",
		"m1/archived-conv",
	} {
		if _, ok := findTreeNode(resp.Root, prunedID); ok {
			t.Fatalf("%s should be pruned when include_done=false", prunedID)
		}
	}
	doneParent, ok := findTreeNode(resp.Root, "m1/done-parent")
	if !ok || doneParent.Status != assistantwire.AgentTreeStatusDone || len(doneParent.Children) != 1 || doneParent.Children[0].ID != "m1/active-child" {
		t.Fatalf("done-parent should be preserved as ancestor of active-child: ok=%v node=%+v", ok, doneParent)
	}
	offlineNode, ok := findTreeNode(resp.Root, "m1/offline-agent")
	if !ok || offlineNode.Status != assistantwire.AgentTreeStatusOffline || offlineNode.TodoID != "todo_offline" {
		t.Fatalf("offline-agent should be synthesized as offline: ok=%v node=%+v", ok, offlineNode)
	}
	if resp.Summary.Total != 3 || resp.Summary.Working != 1 || resp.Summary.Done != 1 || resp.Summary.HiddenDone != 5 || resp.Summary.Offline != 1 {
		t.Fatalf("unexpected summary (include_done=false) = %+v, want total=3 working=1 done=1 hidden_done=5 offline=1", resp.Summary)
	}
	if !strings.Contains(string(raw), `"hidden_done":5`) {
		t.Fatalf("expected hidden_done:5 in JSON when include_done=false, got: %s", string(raw))
	}

	// With include_done=true (and test "1" / "yes"):
	for _, q := range []string{"include_done=true", "include_done=1", "include_done=YES"} {
		full, fullRaw := getAgentTreeHTTP(t, s, q)
		if _, ok := findTreeNode(full.Root, "m1/deleted-1"); ok {
			t.Fatalf("%s: deleted session must never appear", q)
		}
		if _, ok := findTreeNode(full.Root, "m1/done-leaf"); !ok {
			t.Fatalf("%s: missing done-leaf", q)
		}
		if _, ok := findTreeNode(full.Root, "m1/done-subleaf"); !ok {
			t.Fatalf("%s: missing done-subleaf", q)
		}
		hist, ok := findTreeNode(full.Root, "m1/hist-done-agent")
		if !ok || hist.Status != assistantwire.AgentTreeStatusDone || hist.OutputPreview != "Merged PR and verified tests." {
			t.Fatalf("%s: unexpected hist-done-agent: ok=%v node=%+v", q, ok, hist)
		}
		if full.Summary.Total != 9 || full.Summary.Done != 6 || full.Summary.HiddenDone != 0 {
			t.Fatalf("%s: unexpected summary = %+v, want total=9 done=6 hidden_done=0", q, full.Summary)
		}
		if resp.Summary.Done+resp.Summary.HiddenDone != full.Summary.Done {
			t.Fatalf("%s: done+hidden_done (%d+%d) != full.done (%d)", q, resp.Summary.Done, resp.Summary.HiddenDone, full.Summary.Done)
		}
		if strings.Contains(string(fullRaw), `"hidden_done"`) {
			t.Fatalf("%s: hidden_done must be omitted from JSON when include_done=true: %s", q, string(fullRaw))
		}
	}
}

func TestAgentTreeStatusClassificationAndSorting(t *testing.T) {
	f := newFakeHub().withMachine()
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

	f.sessions["m1"] = []proto.Session{
		{MachineID: "m1", SessionID: "s-idle", Title: "Idle", Status: proto.StatusIdle, State: proto.StateIdle, UpdatedAt: now},
		{MachineID: "m1", SessionID: "s-offline", Title: "Offline", Status: proto.StatusOffline, State: proto.StateOffline, UpdatedAt: now},
		{MachineID: "m1", SessionID: "s-error", Title: "Error", Status: proto.StatusIdle, State: proto.StateIdle, TurnError: "rate limited", UpdatedAt: now},
		{MachineID: "m1", SessionID: "s-waiting", Title: "Waiting BG", Status: proto.StatusWorking, State: proto.StateWorking, BackgroundWaiting: true, UpdatedAt: now},
		{MachineID: "m1", SessionID: "s-working", Title: "Working", Status: proto.StatusWorking, State: proto.StateWorking, UpdatedAt: now},
		{MachineID: "m1", SessionID: "s-needs", Title: "Needs User", Status: proto.StatusIdle, State: proto.StateIdle, PendingInteractions: 1, UpdatedAt: now},
		{MachineID: "m1", SessionID: "s-done", Title: "Done Work", Status: proto.StatusDone, State: proto.StateIdle, Work: &proto.WorkState{Phase: proto.WorkDone, Line: "All checks green"}, UpdatedAt: now},
		{MachineID: "m1", SessionID: "conv-active-sub", Assistant: true, Title: "Conv With Active Child", Status: proto.StatusIdle, State: proto.StateIdle, UpdatedAt: now.Add(-time.Hour)},
		{MachineID: "m1", SessionID: "conv-child-work", Title: "Child Working", Status: proto.StatusWorking, State: proto.StateWorking, UpdatedAt: now},
		{MachineID: "m1", SessionID: "conv-main", Assistant: true, Title: "Main Chat", Status: proto.StatusIdle, State: proto.StateIdle, UpdatedAt: now.Add(-2 * time.Hour)},
	}

	st := &memStore{}
	if err := st.PutSetting(t.Context(), settingsKey, Settings{Main: "conv-main", MachineID: "m1"}); err != nil {
		t.Fatal(err)
	}
	s := newServiceOn(t, f, st)
	s.todos.mu.Lock()
	s.todos.loaded = true
	s.todos.todos = map[string]*Todo{
		"todo_conv_child": {
			ID:          "todo_conv_child",
			Title:       "Work Under Conv",
			Supervision: &Supervision{Supervisor: "conv-active-sub"},
			Agents:      []TodoAgent{{MachineID: "m1", SessionID: "conv-child-work", LinkedAt: now}},
		},
	}
	s.todos.mu.Unlock()

	resp, _ := getAgentTreeHTTP(t, s, "include_done=true")

	// Root child order:
	// 1. conv-main (main conversation first)
	// 2. conv-active-sub (ActiveDescendantCount > 0)
	// 3. s-needs (needs_user)
	// 4. s-working (working)
	// 5. s-waiting (waiting)
	// 6. s-error (error)
	// 7. s-idle (idle)
	// 8. s-offline (offline)
	// 9. s-done (done)
	wantOrder := []assistantwire.AgentTreeNodeID{
		"m1/conv-main",
		"m1/conv-active-sub",
		"m1/s-needs",
		"m1/s-working",
		"m1/s-waiting",
		"m1/s-error",
		"m1/s-idle",
		"m1/s-offline",
		"m1/s-done",
	}
	if len(resp.Root.Children) != len(wantOrder) {
		t.Fatalf("root children count = %d, want %d", len(resp.Root.Children), len(wantOrder))
	}
	for i, wantID := range wantOrder {
		if resp.Root.Children[i].ID != wantID {
			got := make([]assistantwire.AgentTreeNodeID, len(resp.Root.Children))
			for j, c := range resp.Root.Children {
				got[j] = c.ID
			}
			t.Fatalf("root children order = %v, want %v", got, wantOrder)
		}
	}

	wantStatuses := map[assistantwire.AgentTreeNodeID]assistantwire.AgentTreeNodeStatus{
		"m1/s-needs":   assistantwire.AgentTreeStatusNeedsUser,
		"m1/s-working": assistantwire.AgentTreeStatusWorking,
		"m1/s-waiting": assistantwire.AgentTreeStatusWaiting,
		"m1/s-error":   assistantwire.AgentTreeStatusError,
		"m1/s-idle":    assistantwire.AgentTreeStatusIdle,
		"m1/s-offline": assistantwire.AgentTreeStatusOffline,
		"m1/s-done":    assistantwire.AgentTreeStatusDone,
	}
	for id, wantSt := range wantStatuses {
		n, _ := findTreeNode(resp.Root, id)
		if n.Status != wantSt {
			t.Errorf("node %s status = %q, want %q", id, n.Status, wantSt)
		}
	}
	if resp.Summary.NeedsUser != 1 || resp.Summary.Working != 2 || resp.Summary.Waiting != 1 ||
		resp.Summary.Error != 1 || resp.Summary.Idle != 3 || resp.Summary.Offline != 1 || resp.Summary.Done != 1 {
		t.Fatalf("unexpected summary = %+v", resp.Summary)
	}
}

func TestAgentTreeMaskActivityAndOutputPreviewCleaning(t *testing.T) {
	f := newFakeHub().withMachine()
	now := time.Date(2026, 12, 5, 11, 0, 0, 0, time.UTC)

	longCJK := strings.Repeat("实现后端目录树接口并验证清洗截断逻辑", 20)
	noisyText := `<agent_mask id="backend-go" name="Go Dev">Secret prompt <skill id="s1">Hidden skill body</skill> trailing mask text</agent_mask>` +
		"\n<persona-context>internal metadata</persona-context>\n" +
		"<system-reminder>do not leak</system-reminder>\n" +
		"## **Summary**\n```go\nfmt.Println(\"ok\")\n```\n" +
		"Implemented [Agent Tree API](https://example.com/tree) with <b>clean</b>   output.\n" +
		"<system-reminder>unclosed trailing reminder"

	f.sessions["m1"] = []proto.Session{
		{
			MachineID: "m1",
			SessionID: "agent-masked",
			Title:     "Backend Engineer",
			Status:    proto.StatusWorking,
			State:     proto.StateWorking,
			Activity:  "Running **go test** on `agent_tree_test.go`\nwith tags",
			LastText:  noisyText,
			UpdatedAt: now,
		},
		{
			MachineID: "m1",
			SessionID: "agent-long",
			Title:     "Long Output Agent",
			Status:    proto.StatusIdle,
			State:     proto.StateIdle,
			Plan:      &proto.PlanInfo{Current: "Verify Unicode truncation"},
			LastText:  longCJK,
			UpdatedAt: now.Add(-time.Minute),
		},
		{
			MachineID: "m1",
			SessionID: "agent-wait-todo",
			Title:     "Waiting Task Agent",
			Status:    proto.StatusIdle,
			State:     proto.StateIdle,
			UpdatedAt: now.Add(-2 * time.Minute),
		},
	}

	s := newTestService(t, f)
	_, err := s.createAgentMask(t.Context(), db.AgentMask{
		ID:    "backend-go",
		Name:  "Go Backend",
		Icon:  "terminal",
		Color: "#3b82f6",
	})
	if err != nil {
		t.Fatalf("createAgentMask: %v", err)
	}
	// Record only maskID on session cache to verify fallback mask_name + icon + color from catalog.
	s.recordSessionMask(t.Context(), "m1", "agent-masked", "backend-go", "")

	s.todos.mu.Lock()
	s.todos.loaded = true
	s.todos.todos = map[string]*Todo{
		"todo_wait": {
			ID:        "todo_wait",
			Title:     "Await CI",
			Phase:     assistantwire.TaskPhaseWaiting,
			WaitState: &assistantwire.TaskWaitState{WaitingOn: assistantwire.WaitExternal, Reason: "Waiting for CI pipeline"},
			Supervision: &Supervision{
				Progress: &TaskProgress{Text: "Submitted build and waiting for green checks."},
			},
			Agents: []TodoAgent{
				{MachineID: "m1", SessionID: "agent-wait-todo", MaskID: "backend-go", LinkedAt: now},
			},
		},
	}
	s.todos.mu.Unlock()

	resp, _ := getAgentTreeHTTP(t, s, "")

	masked, ok := findTreeNode(resp.Root, "m1/agent-masked")
	if !ok {
		t.Fatalf("missing m1/agent-masked")
	}
	if masked.MaskID != "backend-go" || masked.MaskName != "Go Backend" || masked.MaskIcon != "terminal" || masked.MaskColor != "#3b82f6" {
		t.Fatalf("unexpected mask fields = (%q, %q, %q, %q)", masked.MaskID, masked.MaskName, masked.MaskIcon, masked.MaskColor)
	}
	if masked.CurrentActivity != "Running go test on agent_tree_test.go with tags" {
		t.Fatalf("current_activity = %q", masked.CurrentActivity)
	}
	for _, forbidden := range []string{"agent_mask", "Secret prompt", "Hidden skill", "trailing mask", "persona-context", "internal metadata", "do not leak", "unclosed", "```", "**", "<b>"} {
		if strings.Contains(masked.OutputPreview, forbidden) {
			t.Fatalf("output_preview leaked %q: %q", forbidden, masked.OutputPreview)
		}
	}
	if !strings.Contains(masked.OutputPreview, "Implemented Agent Tree API with clean output.") {
		t.Fatalf("output_preview lost clean body: %q", masked.OutputPreview)
	}

	longNode, ok := findTreeNode(resp.Root, "m1/agent-long")
	if !ok {
		t.Fatalf("missing m1/agent-long")
	}
	if longNode.CurrentActivity != "Verify Unicode truncation" {
		t.Fatalf("plan fallback current_activity = %q", longNode.CurrentActivity)
	}
	if !utf8.ValidString(longNode.OutputPreview) {
		t.Fatalf("output_preview is invalid UTF-8")
	}
	if n := utf8.RuneCountInString(longNode.OutputPreview); n > agentTreePreviewMax || !strings.HasSuffix(longNode.OutputPreview, "…") {
		t.Fatalf("long output_preview runes=%d suffix_ellipsis=%v preview=%q", n, strings.HasSuffix(longNode.OutputPreview, "…"), longNode.OutputPreview)
	}

	waitNode, ok := findTreeNode(resp.Root, "m1/agent-wait-todo")
	if !ok {
		t.Fatalf("missing m1/agent-wait-todo")
	}
	if waitNode.Status != assistantwire.AgentTreeStatusWaiting {
		t.Fatalf("waitNode status = %q, want waiting", waitNode.Status)
	}
	if waitNode.MaskID != "backend-go" || waitNode.MaskIcon != "terminal" || waitNode.MaskColor != "#3b82f6" {
		t.Fatalf("waitNode mask = (%q, %q, %q, %q)", waitNode.MaskID, waitNode.MaskName, waitNode.MaskIcon, waitNode.MaskColor)
	}
	if waitNode.CurrentActivity != "Waiting for CI pipeline" {
		t.Fatalf("waitNode current_activity = %q", waitNode.CurrentActivity)
	}
	if waitNode.OutputPreview != "Submitted build and waiting for green checks." {
		t.Fatalf("waitNode output_preview = %q", waitNode.OutputPreview)
	}
}

func TestAgentTreeEmptyAndFleetMode(t *testing.T) {
	// 1. Empty service returns valid idle Root with non-nil [] children.
	sEmpty := newTestService(t, newFakeHub())
	emptyResp, raw := getAgentTreeHTTP(t, sEmpty, "")
	if emptyResp.Root.ID != "root" || emptyResp.Root.Status != assistantwire.AgentTreeStatusIdle || emptyResp.Summary.Total != 0 || emptyResp.Summary.HiddenDone != 0 {
		t.Fatalf("unexpected empty tree = %+v", emptyResp)
	}
	if strings.Contains(string(raw), `"hidden_done"`) {
		t.Fatalf("empty tree must omit hidden_done: %s", string(raw))
	}
	if emptyResp.GeneratedAt.IsZero() {
		t.Fatalf("generated_at must be set")
	}
	if !strings.Contains(string(raw), `"children":[]`) {
		t.Fatalf("expected non-null empty children array, got: %s", string(raw))
	}

	// 2. Fleet mode (s.fleetOn() == true) aggregates sessions from fleetMachines + decoratedApart.
	now := time.Date(2026, 12, 5, 13, 0, 0, 0, time.UTC)
	devs := newFleetDevs()
	devs.add("box1", "Box 1")
	fleetRows := []proto.Session{
		{
			MachineID: "box1",
			SessionID: "conv-1",
			Assistant: true,
			Title:     "Main Fleet Chat",
			Status:    proto.StatusIdle,
			UpdatedAt: now.Add(-time.Minute),
		},
		{
			MachineID: "box1",
			SessionID: "worker-live",
			Title:     "Live Fleet Worker",
			Status:    proto.StatusWorking,
			UpdatedAt: now,
		},
		{
			MachineID: "box1",
			SessionID: "worker-archived",
			Title:     "Archived Fleet Worker",
			Archived:  true,
			Status:    proto.StatusDone,
			UpdatedAt: now.Add(-10 * time.Minute),
		},
	}
	devs.setSessions("box1", fleetRows)
	sFleet := withSettings(t, newFakeHub(), New(Options{Hub: newFakeHub(), Devices: devs, Logf: testLogf(t)}))
	sFleet.SessionsChanged(t.Context(), DeviceSessions{MachineID: "box1", Sessions: fleetRows})

	fleetResp, fleetRaw := getAgentTreeHTTP(t, sFleet, "")
	if fleetResp.Summary.Total != 2 || fleetResp.Summary.Working != 1 || fleetResp.Summary.Done != 0 || fleetResp.Summary.HiddenDone != 1 {
		t.Fatalf("fleet summary (include_done=false) = %+v, want total=2 working=1 done=0 hidden_done=1", fleetResp.Summary)
	}
	if !strings.Contains(string(fleetRaw), `"hidden_done":1`) {
		t.Fatalf("fleet include_done=false must serialize hidden_done:1, got: %s", string(fleetRaw))
	}
	if fleetResp.Root.Status != assistantwire.AgentTreeStatusWorking {
		t.Fatalf("fleet root status = %q, want working", fleetResp.Root.Status)
	}
	if _, ok := findTreeNode(fleetResp.Root, "box1/worker-live"); !ok {
		t.Fatalf("missing box1/worker-live in fleet mode")
	}

	fleetWithDone, fleetDoneRaw := getAgentTreeHTTP(t, sFleet, "include_done=true")
	if fleetWithDone.Summary.Total != 3 || fleetWithDone.Summary.Done != 1 || fleetWithDone.Summary.HiddenDone != 0 {
		t.Fatalf("fleet summary (include_done=true) = %+v, want total=3 done=1 hidden_done=0", fleetWithDone.Summary)
	}
	if strings.Contains(string(fleetDoneRaw), `"hidden_done"`) {
		t.Fatalf("fleet include_done=true must omit hidden_done, got: %s", string(fleetDoneRaw))
	}
	if _, ok := findTreeNode(fleetWithDone.Root, "box1/worker-archived"); !ok {
		t.Fatalf("missing box1/worker-archived with include_done=true in fleet mode")
	}
}
