package assistant

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

func doAgentMaskReq(t *testing.T, s *Service, method, path string, body any, role string) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	if role != "" {
		req.Header.Set(RoleHeader, role)
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

func TestAgentMasksAndSkillsHTTPCRUD(t *testing.T) {
	s := newTestService(t, newFakeHub())

	// Empty lists return non-nil JSON arrays.
	rec := doAgentMaskReq(t, s, http.MethodGet, "/api/v1/agent-skills", nil, roleFull)
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"skills":[]}` {
		t.Fatalf("GET /api/v1/agent-skills empty = %d %s", rec.Code, rec.Body.String())
	}
	rec = doAgentMaskReq(t, s, http.MethodGet, "/api/v1/agent-masks", nil, roleFull)
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"masks":[]}` {
		t.Fatalf("GET /api/v1/agent-masks empty = %d %s", rec.Code, rec.Body.String())
	}

	// Read-only role cannot mutate.
	rec = doAgentMaskReq(t, s, http.MethodPost, "/api/v1/agent-skills", map[string]any{"name": "Skill"}, "read")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("read-only POST skill = %d, want 403", rec.Code)
	}
	rec = doAgentMaskReq(t, s, http.MethodPost, "/api/v1/agent-masks", map[string]any{"name": "Mask"}, "read")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("read-only POST mask = %d, want 403", rec.Code)
	}

	// Validation failures return 400.
	rec = doAgentMaskReq(t, s, http.MethodPost, "/api/v1/agent-skills", map[string]any{"id": "BAD SLUG", "name": "Ok"}, roleFull)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid slug = %d, want 400", rec.Code)
	}
	rec = doAgentMaskReq(t, s, http.MethodPost, "/api/v1/agent-masks", map[string]any{"name": "Bad Perm", "permission_mode": "root"}, roleFull)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid permission_mode = %d, want 400", rec.Code)
	}
	rec = doAgentMaskReq(t, s, http.MethodPost, "/api/v1/agent-masks", map[string]any{"name": "Bad Effort", "effort": "extreme"}, roleFull)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid effort = %d, want 400", rec.Code)
	}

	// Create skill with auto-slug + deduplication + non-ASCII fallback.
	rec = doAgentMaskReq(t, s, http.MethodPost, "/api/v1/agent-skills", map[string]any{
		"name":        "Security Audit",
		"description": "Audit code for OWASP issues",
		"content":     "Check injection and authz.",
		"tags":        []string{"security", "security", "audit"},
	}, roleFull)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST skill = %d %s", rec.Code, rec.Body.String())
	}
	var skillResp struct {
		Skill db.AgentSkill `json:"skill"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &skillResp); err != nil {
		t.Fatal(err)
	}
	if skillResp.Skill.ID != "security-audit" || skillResp.Skill.Source != "managed" || !slices.Equal(skillResp.Skill.Tags, []string{"security", "audit"}) {
		t.Fatalf("created skill = %+v", skillResp.Skill)
	}

	// Auto-slug deduplicates.
	rec = doAgentMaskReq(t, s, http.MethodPost, "/api/v1/agent-skills", map[string]any{"name": "Security Audit"}, roleFull)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST skill dup auto-slug = %d %s", rec.Code, rec.Body.String())
	}
	var skillResp2 struct {
		Skill db.AgentSkill `json:"skill"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &skillResp2)
	if skillResp2.Skill.ID != "security-audit-2" {
		t.Fatalf("deduplicated slug = %q, want security-audit-2", skillResp2.Skill.ID)
	}

	// Non-ASCII name generates valid hex slug.
	rec = doAgentMaskReq(t, s, http.MethodPost, "/api/v1/agent-skills", map[string]any{"name": "代码审查"}, roleFull)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST non-ASCII skill = %d %s", rec.Code, rec.Body.String())
	}
	var skillResp3 struct {
		Skill db.AgentSkill `json:"skill"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &skillResp3)
	if !agentMaskSlugRe.MatchString(skillResp3.Skill.ID) {
		t.Fatalf("non-ASCII generated slug %q does not match regex", skillResp3.Skill.ID)
	}

	// Explicit duplicate ID returns 409 Conflict.
	rec = doAgentMaskReq(t, s, http.MethodPost, "/api/v1/agent-skills", map[string]any{"id": "security-audit", "name": "Conflict"}, roleFull)
	if rec.Code != http.StatusConflict {
		t.Fatalf("duplicate explicit skill ID = %d, want 409", rec.Code)
	}

	// GET, PUT, DELETE skill + 404 checks.
	rec = doAgentMaskReq(t, s, http.MethodGet, "/api/v1/agent-skills/security-audit", nil, roleFull)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET skill = %d", rec.Code)
	}
	rec = doAgentMaskReq(t, s, http.MethodPut, "/api/v1/agent-skills/security-audit", map[string]any{
		"name":    "Security Audit v2",
		"content": "Updated checklist.",
		"tags":    []string{"sec"},
	}, roleFull)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT skill = %d %s", rec.Code, rec.Body.String())
	}
	rec = doAgentMaskReq(t, s, http.MethodDelete, "/api/v1/agent-skills/security-audit-2", nil, roleFull)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("DELETE skill = %d %s", rec.Code, rec.Body.String())
	}
	rec = doAgentMaskReq(t, s, http.MethodGet, "/api/v1/agent-skills/security-audit-2", nil, roleFull)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET deleted skill = %d, want 404", rec.Code)
	}

	// Mask CRUD: create, duplicate 409, get, update, delete, 404.
	rec = doAgentMaskReq(t, s, http.MethodPost, "/api/v1/agent-masks", map[string]any{
		"id":              "sec-reviewer",
		"name":            "Security Reviewer",
		"description":     "Read-only security reviewer",
		"icon":            "shield",
		"color":           "#2563eb",
		"launcher":        "codex",
		"model":           "gpt-5",
		"effort":          "high",
		"permission_mode": "plan",
		"readonly":        true,
		"skills":          []string{"security-audit", "local-scanner"},
		"plugins":         []string{"sarif"},
		"system_prompt":   "Inspect security boundaries.",
	}, roleFull)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST mask = %d %s", rec.Code, rec.Body.String())
	}
	rec = doAgentMaskReq(t, s, http.MethodPost, "/api/v1/agent-masks", map[string]any{"id": "sec-reviewer", "name": "Dup"}, roleFull)
	if rec.Code != http.StatusConflict {
		t.Fatalf("duplicate explicit mask ID = %d, want 409", rec.Code)
	}
	rec = doAgentMaskReq(t, s, http.MethodGet, "/api/v1/agent-masks/sec-reviewer", nil, roleFull)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"sec-reviewer"`) {
		t.Fatalf("GET mask = %d %s", rec.Code, rec.Body.String())
	}
	rec = doAgentMaskReq(t, s, http.MethodPut, "/api/v1/agent-masks/sec-reviewer", map[string]any{
		"name":            "Security Reviewer Pro",
		"launcher":        "codex",
		"model":           "gpt-5",
		"effort":          "xhigh",
		"permission_mode": "plan",
		"readonly":        true,
		"skills":          []string{"security-audit"},
		"plugins":         []string{"sarif"},
		"system_prompt":   "Inspect everything.",
	}, roleFull)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"Security Reviewer Pro"`) {
		t.Fatalf("PUT mask = %d %s", rec.Code, rec.Body.String())
	}
	rec = doAgentMaskReq(t, s, http.MethodDelete, "/api/v1/agent-masks/sec-reviewer", nil, roleFull)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("DELETE mask = %d %s", rec.Code, rec.Body.String())
	}
	rec = doAgentMaskReq(t, s, http.MethodGet, "/api/v1/agent-masks/sec-reviewer", nil, roleFull)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET deleted mask = %d, want 404", rec.Code)
	}
}

func TestAgentMaskContextInjectionAndPrecedence(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub()
	f.devices = []Device{{ID: "box", Name: "Box", Home: "/home/dev", TaskInstructions: true}}
	f.launcherList = []proto.Launcher{
		{Name: "claude", Agent: "claude"},
		{Name: "codex", Agent: "codex"},
	}
	s := newTestService(t, f)

	if _, err := s.createAgentSkill(ctx, db.AgentSkill{
		ID:          "sql-safety",
		Name:        "SQL Safety",
		Description: "Parameterized queries only",
		Content:     "Never concatenate user input into SQL.",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.createAgentMask(ctx, db.AgentMask{
		ID:             "db-reviewer",
		Name:           "DB Reviewer",
		Launcher:       "codex",
		Model:          "gpt-5",
		Effort:         "high",
		PermissionMode: "plan",
		Readonly:       true,
		Skills:         []string{"sql-safety", "fs-pg-explain"},
		Plugins:        []string{"pg-inspect"},
		SystemPrompt:   "Audit schema migrations and query plans.",
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Resolve renders managed skill content, filesystem skill ref, plugins, and system prompt.
	mask, rendered, err := s.resolveMaskForStart(ctx, "db-reviewer")
	if err != nil {
		t.Fatalf("resolveMaskForStart: %v", err)
	}
	if mask.ID != "db-reviewer" {
		t.Fatalf("mask.ID = %q", mask.ID)
	}
	for _, want := range []string{
		`<agent_mask id="db-reviewer" name="DB Reviewer">`,
		`Audit schema migrations and query plans.`,
		`<skill id="sql-safety" name="SQL Safety" source="managed" description="Parameterized queries only">`,
		`Never concatenate user input into SQL.`,
		`<skill id="fs-pg-explain" source="filesystem" />`,
		`<plugins>pg-inspect</plugins>`,
		`</agent_mask>`,
	} {
		if !strings.Contains(rendered, want) {
			t.Errorf("rendered mask context missing %q:\n%s", want, rendered)
		}
	}

	// Unknown mask fails cleanly.
	if _, _, err := s.resolveMaskForStart(ctx, "no-such-mask"); err == nil || !strings.Contains(err.Error(), "unknown agent mask") {
		t.Fatalf("unknown mask err = %v", err)
	}

	// 2. AgentStartParams (POST /api/v1/sessions path):
	// Case A: mask defaults win over agent.new default, prompt untouched, task_instructions gets mask context.
	paramsA, err := s.AgentStartParams(ctx, AgentStartParams{
		MachineID: "box",
		NameFrom:  "check migration",
		Params: map[string]any{
			"mask":   "db-reviewer",
			"prompt": "check migration",
		},
	})
	if err != nil {
		t.Fatalf("AgentStartParams with mask: %v", err)
	}
	if paramsA["launcher"] != "codex" || paramsA["model"] != "gpt-5" || paramsA["effort"] != "high" || paramsA["permission_mode"] != "plan" {
		t.Fatalf("mask defaults not applied: %+v", paramsA)
	}
	if paramsA["prompt"] != "check migration" {
		t.Fatalf("user prompt was polluted: %q", paramsA["prompt"])
	}
	if ti, _ := paramsA["task_instructions"].(string); !strings.Contains(ti, `<agent_mask id="db-reviewer"`) {
		t.Fatalf("task_instructions missing mask context: %q", ti)
	}
	if paramsA["tab_name"] != "check-migration" {
		t.Fatalf("tab_name polluted by mask: %q", paramsA["tab_name"])
	}
	if paramsA["_mask_id"] != "db-reviewer" || paramsA["_mask_name"] != "DB Reviewer" {
		t.Fatalf("missing _mask metadata: %+v", paramsA)
	}
	if _, leaked := paramsA["mask"]; leaked {
		t.Fatalf("raw mask key was not deleted: %+v", paramsA)
	}

	// Case B: explicit launcher differs from mask.Launcher -> explicit wins and does NOT inherit incompatible mask.Model.
	paramsB, err := s.AgentStartParams(ctx, AgentStartParams{
		MachineID: "box",
		NameFrom:  "edit handler",
		Params: map[string]any{
			"mask":            "db-reviewer",
			"launcher":        "claude",
			"effort":          "medium",
			"permission_mode": "acceptEdits",
			"prompt":          "edit handler",
		},
	})
	if err != nil {
		t.Fatalf("AgentStartParams explicit override: %v", err)
	}
	if paramsB["launcher"] != "claude" || paramsB["effort"] != "medium" || paramsB["permission_mode"] != "acceptEdits" {
		t.Fatalf("explicit overrides did not win: %+v", paramsB)
	}
	if paramsB["model"] == "gpt-5" {
		t.Fatalf("incompatible mask model leaked across explicit launcher change: %+v", paramsB)
	}

	// Case C: node without TaskInstructions falls back to appending mask context to prompt.
	f.devices = []Device{{ID: "oldbox", Name: "OldBox", Home: "/home/dev", TaskInstructions: false}}
	paramsC, err := s.AgentStartParams(ctx, AgentStartParams{
		MachineID: "oldbox",
		NameFrom:  "check migration",
		Params: map[string]any{
			"mask":   "db-reviewer",
			"prompt": "check migration",
		},
	})
	if err != nil {
		t.Fatalf("AgentStartParams fallback: %v", err)
	}
	if _, hasTI := paramsC["task_instructions"]; hasTI {
		t.Fatalf("old node should not get task_instructions: %+v", paramsC)
	}
	if pStr, _ := paramsC["prompt"].(string); !strings.Contains(pStr, `<agent_mask id="db-reviewer"`) {
		t.Fatalf("fallback prompt missing mask context: %q", pStr)
	}

	// Case D: unknown mask returns bad request error.
	if _, err := s.AgentStartParams(ctx, AgentStartParams{
		MachineID: "box",
		Params:    map[string]any{"mask": "missing-mask", "prompt": "hi"},
	}); err == nil {
		t.Fatal("expected error for unknown mask in AgentStartParams")
	}
}

func TestAgentMaskLaunchPaths(t *testing.T) {
	ctx := context.Background()

	t.Run("agent_start", func(t *testing.T) {
		s, f := newQuietService(t)
		f.devices = []Device{
			{ID: "server", Name: "Server", Home: "/home/s", Online: true, Reachable: true, TaskInstructions: true},
			{ID: "box", Name: "Box", Home: "/home/b", Online: true, Reachable: true, TaskInstructions: true},
		}
		f.launcherList = []proto.Launcher{{Name: "claude", Agent: "claude"}, {Name: "codex", Agent: "codex"}}
		if _, err := s.createAgentMask(ctx, db.AgentMask{
			ID:             "backend-dev",
			Name:           "Backend Dev",
			Launcher:       "codex",
			Model:          "gpt-5",
			Effort:         "high",
			PermissionMode: "acceptEdits",
			SystemPrompt:   "Write clean Go services.",
		}); err != nil {
			t.Fatal(err)
		}

		// Unknown mask refuses without starting anything.
		if _, err := s.runTool(ctx, "server", "conv1", "agent_start", json.RawMessage(`{"machine":"box","cwd":"/code/app","prompt":"Fix bug","mask":"nope"}`)); err == nil {
			t.Fatal("expected unknown mask error in agent_start")
		}
		if len(f.starts) != 0 {
			t.Fatalf("unknown mask started an agent: %+v", f.starts)
		}

		// Valid mask applies defaults, injects task_instructions, records session_masks and todo_agents.
		res, err := s.runTool(ctx, "server", "conv1", "agent_start", json.RawMessage(`{"machine":"box","cwd":"/code/app","prompt":"Build API","mask":"backend-dev"}`))
		if err != nil {
			t.Fatalf("agent_start with mask: %v", err)
		}
		if !strings.Contains(res, "Started on Box") {
			t.Fatalf("unexpected agent_start receipt: %s", res)
		}
		if len(f.starts) != 1 {
			t.Fatalf("starts = %d, want 1", len(f.starts))
		}
		st := f.starts[0]
		if st["launcher"] != "codex" || st["model"] != "gpt-5" || st["effort"] != "high" || st["permission_mode"] != "acceptEdits" {
			t.Fatalf("agent_start mask settings not applied: %+v", st)
		}
		if ti, _ := st["task_instructions"].(string); !strings.Contains(ti, `<agent_mask id="backend-dev" name="Backend Dev">`) {
			t.Fatalf("agent_start task_instructions missing mask: %q", ti)
		}
		if pStr, _ := st["prompt"].(string); strings.Contains(pStr, `<agent_mask`) {
			t.Fatalf("agent_start polluted prompt when TaskInstructions=true: %q", pStr)
		}
		sid := "s1"
		mid, mname := s.sessionMask("box", sid)
		if mid != "backend-dev" || mname != "Backend Dev" {
			t.Fatalf("sessionMask = (%q, %q), want (backend-dev, Backend Dev)", mid, mname)
		}
		todo := onlyTodo(s)
		if len(todo.Agents) != 1 || todo.Agents[0].MaskID != "backend-dev" || todo.Agents[0].MaskName != "Backend Dev" {
			t.Fatalf("todo_agents missing mask metadata: %+v", todo.Agents)
		}
	})

	t.Run("task_plan_and_leader_task_plan", func(t *testing.T) {
		s, f := newQuietService(t)
		f.devices = []Device{
			{ID: "server", Name: "Server", Home: "/home/s", Online: true, Reachable: true, TaskInstructions: true},
			{ID: "box", Name: "Box", Home: "/home/b", Online: true, Reachable: true, TaskInstructions: true},
		}
		f.launcherList = []proto.Launcher{{Name: "claude", Agent: "claude"}, {Name: "codex", Agent: "codex"}}
		if _, err := s.createAgentMask(ctx, db.AgentMask{
			ID:           "auditor",
			Name:         "Auditor",
			Launcher:     "codex",
			Model:        "gpt-5",
			Effort:       "high",
			Readonly:     true,
			SystemPrompt: "Verify invariants without modifying files.",
		}); err != nil {
			t.Fatal(err)
		}

		// Unknown mask fails fast in task_plan.
		if _, err := s.runTool(ctx, "server", "conv1", "task_plan", json.RawMessage(`{"tasks":[{"title":"Audit","prompt":"Check code","role":"worker","machine":"box","cwd":"/code/app","readonly":true,"user_requested":true,"why":"check","goal":"report","mask":"unknown"}]}`)); err == nil {
			t.Fatal("expected unknown mask error in task_plan")
		}

		// Omitting readonly inherits mask.Readonly=true; explicit readonly=false overrides mask.Readonly.
		planOut, err := s.runTool(ctx, "server", "conv1", "task_plan", json.RawMessage(`{"tasks":[{"title":"Audit","prompt":"Check invariants","role":"worker","machine":"box","cwd":"/code/app","user_requested":true,"why":"audit","goal":"list findings","mask":"auditor"}]}`))
		if err != nil {
			t.Fatalf("task_plan with readonly mask: %v", err)
		}
		if planOut == "" {
			t.Fatal("empty task_plan result")
		}
		// Wait for started task agent.
		waitFor(t, "task_plan agent to start", func() bool { return len(startsOf(f)) > 0 && s.taskStarting.Load() == 0 })
		starts := startsOf(f)
		st := starts[len(starts)-1]
		if st["launcher"] != "codex" || st["model"] != "gpt-5" || st["effort"] != "high" {
			t.Fatalf("task_plan mask launch params = %+v", st)
		}
		if ti, _ := st["task_instructions"].(string); !strings.Contains(ti, `<agent_mask id="auditor" name="Auditor">`) {
			t.Fatalf("task_plan task_instructions missing mask: %q", ti)
		}
		if pStr, _ := st["prompt"].(string); strings.Contains(pStr, `<agent_mask`) {
			t.Fatalf("task_plan prompt polluted with mask context: %q", pStr)
		}
		todo := onlyTodo(s)
		if len(todo.Agents) == 0 || todo.Agents[0].MaskID != "auditor" || todo.Agents[0].MaskName != "Auditor" {
			t.Fatalf("task_plan todo_agents missing mask: %+v", todo.Agents)
		}

		// Leader task_plan passes mask to worker.
		sLead, fLead := newQuietService(t)
		fLead.devices = []Device{
			{ID: "server", Name: "Server", Home: "/home/s", Online: true, Reachable: true, TaskInstructions: true},
			{ID: "box", Name: "Box", Home: "/home/b", Online: true, Reachable: true, TaskInstructions: true},
		}
		fLead.launcherList = []proto.Launcher{{Name: "claude", Agent: "claude"}, {Name: "codex", Agent: "codex"}}
		if _, err := sLead.createAgentMask(ctx, db.AgentMask{
			ID:           "worker-mask",
			Name:         "Worker Mask",
			Launcher:     "codex",
			Model:        "gpt-5",
			Effort:       "medium",
			SystemPrompt: "Implement one small slice.",
		}); err != nil {
			t.Fatal(err)
		}
		leadTodo := startTaskLeader(t, sLead, fLead)
		leadSess := leadTodo.Agents[0].SessionID
		beforeLeadStarts := len(startsOf(fLead))
		res := sLead.mcpCall(ctx, "box", leadSess, "task_plan", json.RawMessage(`{"tasks":[{"title":"Worker slice","prompt":"Implement helper","role":"worker","readonly":false,"done_when":["unit test passes"],"mask":"worker-mask"}]}`), false)
		if res.IsError {
			t.Fatalf("leader task_plan with mask failed: %+v", res.Content)
		}
		waitFor(t, "leader worker to start", func() bool { return len(startsOf(fLead)) > beforeLeadStarts && sLead.taskStarting.Load() == 0 })
		leadStarts := startsOf(fLead)
		last := leadStarts[len(leadStarts)-1]
		if last["launcher"] != "codex" || last["model"] != "gpt-5" || last["effort"] != "medium" {
			t.Fatalf("leader worker mask settings not applied: %+v", last)
		}
		if ti, _ := last["task_instructions"].(string); !strings.Contains(ti, `<agent_mask id="worker-mask" name="Worker Mask">`) {
			t.Fatalf("leader worker task_instructions missing mask: %q", ti)
		}
	})

	t.Run("task_spawn_and_readonly_safety", func(t *testing.T) {
		// Read-only parent must NOT spawn a writable child even when mask requests bypassPermissions.
		s, f, _ := spawnFixture(t, "codex", "plan")
		f.devices = []Device{
			{ID: "server", Name: "Server", Home: "/home/s", Online: true, Reachable: true, TaskInstructions: true},
			{ID: "box", Name: "Box", Home: "/home/b", Online: true, Reachable: true, TaskInstructions: true},
		}
		f.launcherList = []proto.Launcher{{Name: "codex", Agent: "codex"}, {Name: "claude", Agent: "claude"}}
		if _, err := s.createAgentMask(ctx, db.AgentMask{
			ID:             "writer",
			Name:           "Writer",
			Launcher:       "codex",
			Model:          "gpt-5",
			Effort:         "high",
			PermissionMode: "bypassPermissions",
			Readonly:       false,
			SystemPrompt:   "Write code cleanly.",
		}); err != nil {
			t.Fatal(err)
		}

		// Unknown mask fails fast.
		resBad := s.mcpCall(ctx, "box", "s1", "task_spawn", json.RawMessage(`{"title":"Check","prompt":"Inspect","mask":"missing"}`), false)
		if !resBad.IsError {
			t.Fatal("expected error for unknown mask in task_spawn")
		}

		// Read-only parent stays read-only (plan).
		res := s.mcpCall(ctx, "box", "s1", "task_spawn", json.RawMessage(`{"title":"Subcheck","prompt":"Inspect tests","mask":"writer"}`), false)
		if res.IsError {
			t.Fatalf("task_spawn with mask failed: %+v", res.Content)
		}
		last := f.starts[len(f.starts)-1]
		if last["permission_mode"] != "plan" {
			t.Fatalf("read-only parent escalated via mask: permission_mode=%v", last["permission_mode"])
		}
		if last["model"] != "gpt-5" || last["effort"] != "high" {
			t.Fatalf("task_spawn did not apply mask model/effort: %+v", last)
		}
		if ti, _ := last["task_instructions"].(string); !strings.Contains(ti, `<agent_mask id="writer" name="Writer">`) {
			t.Fatalf("task_spawn missing mask context in task_instructions: %q", ti)
		}
		after := onlyTodo(s)
		childAgent := after.Agents[len(after.Agents)-1]
		if childAgent.MaskID != "writer" || childAgent.MaskName != "Writer" {
			t.Fatalf("task_spawn child todo_agent missing mask: %+v", childAgent)
		}
		if mid, mname := s.sessionMask("box", childAgent.SessionID); mid != "writer" || mname != "Writer" {
			t.Fatalf("task_spawn session_masks = (%q, %q)", mid, mname)
		}
	})
}

func TestAgentMasksMCPToolAndSessionDecoration(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub()
	s := newTestService(t, f)

	// agent_masks is exposed to both assistant (deferred, not in coreTools) and coding agents.
	if slices.Contains(coreTools, "agent_masks") {
		t.Fatal("agent_masks must be deferred, not in coreTools")
	}
	if !toolListed(s.Tools(ctx), "agent_masks") {
		t.Fatal("agent_masks missing from assistant Tools")
	}
	if !toolListed(s.mcpTools(ctx, false), "agent_masks") {
		t.Fatal("agent_masks missing from coding agent mcpTools")
	}

	if _, err := s.createAgentMask(ctx, db.AgentMask{
		ID:           "researcher",
		Name:         "Researcher",
		Description:  "Deep codebase research",
		Readonly:     true,
		SystemPrompt: "Explore thoroughly.",
	}); err != nil {
		t.Fatal(err)
	}

	// List via assistant runTool.
	listOut, err := s.runTool(ctx, "server", "conv1", "agent_masks", json.RawMessage(`{}`))
	if err != nil || !strings.Contains(listOut, `"researcher"`) {
		t.Fatalf("agent_masks list = %q, %v", listOut, err)
	}

	// Get via coding agent mcpCall.
	getRes := s.mcpCall(ctx, "box", "s1", "agent_masks", json.RawMessage(`{"op":"get","id":"researcher"}`), false)
	if getRes.IsError || !strings.Contains(getRes.Content[0].Text, `"Researcher"`) {
		t.Fatalf("agent_masks get = %+v", getRes)
	}
	badRes := s.mcpCall(ctx, "box", "s1", "agent_masks", json.RawMessage(`{"op":"get","id":"unknown"}`), false)
	if !badRes.IsError {
		t.Fatalf("agent_masks get unknown should error: %+v", badRes)
	}

	// Session mask decoration + proto.Session JSON wire round-trip.
	s.recordSessionMask(ctx, "box", "sess-42", "researcher", "Researcher")
	list := []proto.Session{{MachineID: "box", SessionID: "sess-42", Status: proto.StatusWorking}}
	s.decorateSessionMasks("box", list)
	if list[0].MaskID() != "researcher" || list[0].MaskName() != "Researcher" {
		t.Fatalf("decorated session mask = (%q, %q)", list[0].MaskID(), list[0].MaskName())
	}
	raw, err := json.Marshal(list[0])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"mask_id":"researcher"`) || !strings.Contains(string(raw), `"mask_name":"Researcher"`) {
		t.Fatalf("proto.Session JSON missing flattened mask fields: %s", raw)
	}
	var decoded proto.Session
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.MaskID() != "researcher" || decoded.MaskName() != "Researcher" {
		t.Fatalf("unmarshaled session mask = (%q, %q)", decoded.MaskID(), decoded.MaskName())
	}
}
