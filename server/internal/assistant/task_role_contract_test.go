package assistant

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

func roleContractGeneralTask(role string) map[string]any {
	task := map[string]any{
		"title": "Role contract", "prompt": "Exercise the existing task dispatch path", "machine": "box", "cwd": "/code/app",
		"readonly": false, "permission": "bypassPermissions", "done_when": []string{"the existing dispatch path ran"},
		"why": "focused role contract test", "user_requested": false,
	}
	if role != "" {
		task["role"] = role
	}
	return task
}

func roleContractLeaderTask(role string) map[string]any {
	task := map[string]any{
		"title": "Restricted worker", "prompt": "Exercise the existing restricted dispatch path", "readonly": false,
		"permission": "bypassPermissions", "done_when": []string{"the restricted dispatch path ran"},
	}
	if role != "" {
		task["role"] = role
	}
	return task
}

func roleContractGeneralCall(t *testing.T, s *Service, self string, task map[string]any) proto.ToolResult {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"tasks": []any{task}})
	if err != nil {
		t.Fatal(err)
	}
	return s.mcpCall(context.Background(), "server", self, "task_plan", raw, true)
}

func roleContractStoredService(t *testing.T) (*Service, *fakeHub, *profileTaskStore) {
	t.Helper()
	st := &profileTaskStore{memStore: &memStore{}, plans: map[string]db.TaskPlanRow{}}
	s, f := newQuietServiceOn(t, st)
	return s, f, st
}

func roleContractStoredPlanCount(st *profileTaskStore) int {
	st.planMu.Lock()
	defer st.planMu.Unlock()
	return len(st.plans)
}

func roleContractStartGeneral(t *testing.T, s *Service, self, role, model string) (*TaskPlan, Todo) {
	t.Helper()
	task := roleContractGeneralTask(role)
	if model != "" {
		task["model"] = model
	}
	res := roleContractGeneralCall(t, s, self, task)
	if res.IsError {
		t.Fatalf("task_plan with explicit role %q was rejected: %s", role, res.Content[0].Text)
	}
	planID := planIDRe.FindString(res.Content[0].Text)
	if planID == "" {
		t.Fatalf("task_plan with explicit role %q returned no plan id: %+v", role, res)
	}
	w := request(s, http.MethodPost, "/api/v1/task-plans/"+planID+"/start", `{}`)
	if w.Code != http.StatusOK {
		t.Fatalf("starting explicit %s: %d %s", role, w.Code, w.Body.String())
	}
	var body struct {
		Plan *TaskPlan `json:"plan"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body.Plan == nil || len(body.Plan.Tasks) != 1 {
		t.Fatalf("decoding the started %s plan: %+v, %v", role, body.Plan, err)
	}
	todoID := body.Plan.Tasks[0].TodoID
	waitFor(t, "the explicit "+role+" agent link", func() bool { return len(todoNow(s, todoID).Agents) == 1 })
	return body.Plan, todoNow(s, todoID)
}

// 验证 task_plan 与 agent_plan 不再依赖 role 字段：
// 1. 通用 task_plan 忽略已废弃的 role JSON 键（兼容旧调用），且不落库任何 role 字段；
// 2. 子 Agent 级联 task_plan（DisallowUnknownFields）拒绝废弃的 role 字段；
// 3. 历史数据库中带 "role": "leader" 或无 role 的旧计划均可安全读取、启动与重试；
// 4. 所有活跃 MCP schema 均不再包含 role 字段。
func TestTaskPlanRoleContractNoRoleRequired(t *testing.T) {
	s, _, _ := roleContractStoredService(t)
	res := roleContractGeneralCall(t, s, "conv1", roleContractGeneralTask(""))
	if res.IsError {
		t.Fatalf("new general task omitting role was rejected: %+v", res)
	}
}

// 顶层任务与侧边对话派发无需 role 字段，统一按 manual 绑定并保留显式模型。
func TestTaskPlanRoleContractExplicitDispatch(t *testing.T) {
	s, f := newQuietService(t)
	f.known["conv2"] = true
	f.setSessions("server",
		proto.Session{SessionID: "conv1", MachineID: "server", Assistant: true, Status: proto.StatusIdle},
		proto.Session{SessionID: "conv2", MachineID: "server", Assistant: true, Status: proto.StatusIdle})
	const model = "synthetic-model-71c4"
	_, todo := roleContractStartGeneral(t, s, "conv2", "", model)
	if todo.Origin != "conv2" || todo.Supervision == nil || todo.Supervision.Supervisor != "conv2" {
		t.Fatalf("live side conversation does not supervise the task it dispatched: origin %q, supervision %+v", todo.Origin, todo.Supervision)
	}
	if len(todo.Agents) != 1 || todo.Agents[0].Source != "manual" || todo.Agents[0].Via != "" {
		t.Fatalf("unexpected top-level agent link: %+v", todo.Agents)
	}
	starts := f.started()
	if len(starts) != 1 || starts[0]["model"] != model {
		t.Fatalf("the synthetic model was not preserved: %+v", starts)
	}
}

// 子 Agent 级联 task_plan 接受无 role 的正常子任务，拒绝已废弃的 role 字段且不产生任何落库副作用。
func TestTaskLeaderRoleContractRestrictedTaskPlan(t *testing.T) {
	for _, role := range []string{"", "boss", "leader", "worker"} {
		name := role
		if name == "" {
			name = "no_role"
		}
		t.Run(name, func(t *testing.T) {
			s, f := newQuietService(t)
			ctx := context.Background()
			_, leader := roleContractStartGeneral(t, s, "conv1", "", "synthetic-restricted-parent-3e81")
			agent := leader.Agents[0]
			ref := leaderRef(agent.MachineID, agent.SessionID)
			res := s.mcpCall(ctx, agent.MachineID, agent.SessionID, "task_plan", mustJSON(map[string]any{
				"tasks": []any{roleContractLeaderTask(role)},
			}), false)
			if role != "" {
				if !res.IsError || !strings.Contains(res.Content[0].Text, "role") {
					t.Fatalf("restricted task_plan with deprecated role %q was accepted or refused for the wrong reason: %+v", role, res)
				}
				if got := len(todosOpenedBy(s, ref)); got != 0 {
					t.Fatalf("rejected role %q created %d child to-dos", role, got)
				}
				plans, err := s.conversationPlans(ctx, ref)
				if err != nil || len(plans) != 0 {
					t.Fatalf("rejected role %q stored child plans: %+v, %v", role, plans, err)
				}
				if got := len(f.started()); got != 1 {
					t.Fatalf("rejected role %q started a child Agent; total starts = %d", role, got)
				}
				return
			}
			if res.IsError {
				t.Fatalf("agent task_plan without role was rejected: %+v", res)
			}
			var child Todo
			waitFor(t, "the delegated child link", func() bool {
				children := todosOpenedBy(s, ref)
				if len(children) == 1 && len(children[0].Agents) == 1 {
					child = children[0]
					return true
				}
				return false
			})
			if child.Agents[0].Source != sourceWorker || child.Agents[0].Via != leader.ID ||
				child.Supervision == nil || child.Supervision.Supervisor != ref {
				t.Fatalf("delegated child lost parent link: %+v, supervision %+v", child.Agents, child.Supervision)
			}
			plans, err := s.conversationPlans(ctx, ref)
			if err != nil || len(plans) != 1 || len(plans[0].Tasks) != 1 {
				t.Fatalf("delegated child plan: %+v, %v", plans, err)
			}
			if task := plans[0].Tasks[0]; task.Parent != leader.ID || task.TodoID != child.ID {
				t.Fatalf("delegated child was not stored beneath its parent: %+v", task)
			}
		})
	}
}

// 历史数据库中保存的旧计划 JSON（无论是否包含已废弃的 "role": "leader"/"worker" 字段）均须安全反序列化、启动与重试。
func TestTaskPlanRoleContractLegacyStoredPlanStartAndRetry(t *testing.T) {
	ctx := context.Background()
	s, f, st := roleContractStoredService(t)
	now := time.Now().UTC()
	legacyJSON := json.RawMessage(`[{"title":"Legacy worker","prompt":"Start and retry the old stored task","role":"leader","machine":"box","cwd":"/code/app","readonly":false,"permission":"bypassPermissions","done_when":["old plan starts and retries"]}]`)
	if err := st.CreateTaskPlan(ctx, db.TaskPlanRow{
		ID: "plan_legacy_with_role", Conversation: "conv1", Tasks: legacyJSON, State: planOpen, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	loaded, err := s.loadPlan(ctx, "plan_legacy_with_role")
	if err != nil || len(loaded.Tasks) != 1 || loaded.Tasks[0].Title != "Legacy worker" {
		t.Fatalf("legacy stored plan is not readable: %+v, %v", loaded, err)
	}
	if w := request(s, http.MethodGet, "/api/v1/task-plans/plan_legacy_with_role", ""); w.Code != http.StatusOK {
		t.Fatalf("reading legacy stored plan: %d %s", w.Code, w.Body.String())
	}
	w := request(s, http.MethodPost, "/api/v1/task-plans/plan_legacy_with_role/start", `{}`)
	if w.Code != http.StatusOK {
		t.Fatalf("starting legacy stored plan: %d %s", w.Code, w.Body.String())
	}
	var started struct {
		Plan *TaskPlan `json:"plan"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &started); err != nil || started.Plan == nil || len(started.Plan.Tasks) != 1 {
		t.Fatalf("decoding started legacy plan: %+v, %v", started.Plan, err)
	}
	todoID := started.Plan.Tasks[0].TodoID
	waitFor(t, "the legacy ordinary agent link", func() bool { return len(todoNow(s, todoID).Agents) == 1 })
	if agent := todoNow(s, todoID).Agents[0]; agent.Source != "manual" || agent.Via != "" {
		t.Fatalf("legacy start agent link: %+v", agent)
	}
	if err := s.failTodo(ctx, todoID, "synthetic failed start for legacy retry"); err != nil {
		t.Fatal(err)
	}
	if w := request(s, http.MethodPost, "/api/v1/todos/"+todoID+"/retry", `{}`); w.Code != http.StatusOK {
		t.Fatalf("retrying legacy stored plan: %d %s", w.Code, w.Body.String())
	}
	waitFor(t, "the legacy ordinary retry", func() bool {
		return len(f.started()) == 2 && todoNow(s, todoID).DoneAt == nil
	})
	agents := todoNow(s, todoID).Agents
	if len(agents) == 0 {
		t.Fatal("legacy retry has no agent link")
	}
	for _, agent := range agents {
		if agent.Source != "manual" || agent.Via != "" {
			t.Fatalf("legacy retry agent link: %+v", agents)
		}
	}
}

// 清理 PlanTask.Role 后，tier 默认配置解析保持原样不受影响。
func TestTaskPlanRoleContractTierDefaultsUnchanged(t *testing.T) {
	ctx := context.Background()
	s, _, st := newProfileTaskService(t)
	const model = "synthetic-tier-default-6bf2"
	profiles := modelProfiles{Revision: 2, Profiles: []ModelProfile{{
		ID: "economy", Name: "Economy",
		Tiers: map[string]ModelTier{"standard": {Launcher: "claude", Model: model, Effort: "low"}},
	}}}
	if err := st.PutSetting(ctx, modelProfilesKey, profiles); err != nil {
		t.Fatal(err)
	}
	task := PlanTask{Tier: "standard"}
	if err := s.applyTaskTier(ctx, &task); err != nil {
		t.Fatal(err)
	}
	if task.Launcher != "claude" || task.Model != model || task.Effort != "low" || task.Tier != "standard" {
		t.Fatalf("tier defaults changed: %+v", task)
	}
}

// Assert active task_plan MCP schemas no longer require or expose the legacy role property.
func TestTaskPlanRoleContractMCPSchemas(t *testing.T) {
	for _, tt := range []struct {
		name string
		tool proto.Tool
	}{
		{name: "general", tool: toolsNamed([]string{"task_plan"})[0]},
		{name: "leader", tool: leaderPlanTool()},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var schema struct {
				Properties struct {
					Tasks struct {
						Items struct {
							Required   []string       `json:"required"`
							Properties map[string]any `json:"properties"`
						} `json:"items"`
					} `json:"tasks"`
				} `json:"properties"`
			}
			if err := json.Unmarshal(tt.tool.InputSchema, &schema); err != nil {
				t.Fatalf("invalid %s task_plan schema: %v", tt.name, err)
			}
			item := schema.Properties.Tasks.Items
			if slices.Contains(item.Required, "role") {
				t.Errorf("%s task_plan task schema still requires role: required=%v", tt.name, item.Required)
			}
			if _, ok := item.Properties["role"]; ok {
				t.Errorf("%s task_plan task schema still exposes role property: %s", tt.name, tt.tool.InputSchema)
			}
		})
	}
}
