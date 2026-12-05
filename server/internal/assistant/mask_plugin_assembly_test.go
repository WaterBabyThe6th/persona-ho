package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extmgr"
	"github.com/nwverse/persona/server/internal/proto"
)

// stubEqualExt 真实模拟 extmgr 行为：区分 ForAgents/agentVisible 与 assistantOnly 扩展（如 github、cua），
// 并严格校验 assistant || agentVisible || extmgr.AssembledPlugin(ctx) == owner。
type stubEqualExt struct {
	mu                  sync.Mutex
	calls               []string
	lastCallerMask      string
	lastAssembledPlugin string
	mailAttachCalls     int
}

var stubEqualCatalog = map[string]struct {
	owner        string
	connector    bool
	agentVisible bool
	readOnly     bool
}{
	"mail_search":          {owner: "mail", connector: true, agentVisible: true, readOnly: true},
	"mail_send":            {owner: "mail", connector: true, agentVisible: true, readOnly: false},
	"mail_save_attachment": {owner: "mail", connector: true, agentVisible: true, readOnly: true},
	"github_issues":        {owner: "github", connector: true, agentVisible: false, readOnly: true},
	"github_comment":       {owner: "github", connector: true, agentVisible: false, readOnly: false},
	"computer_state":       {owner: "cua", connector: false, agentVisible: false, readOnly: false},
	"release_status":       {owner: "release", connector: false, agentVisible: true, readOnly: true},
	"release_deploy":       {owner: "release", connector: false, agentVisible: true, readOnly: false},
}

func (e *stubEqualExt) AgentTools(_ context.Context, assistant bool) (agents, assistantOnly []proto.Tool) {
	agents = []proto.Tool{
		{Name: "mail_search", Description: "搜索邮件"},
		{Name: "mail_send", Description: "发送邮件"},
		{Name: "mail_save_attachment", Description: "保存邮件附件"},
		{Name: "release_status", Description: "查看发布状态"},
		{Name: "release_deploy", Description: "触发受控发布"},
	}
	if assistant {
		assistantOnly = []proto.Tool{
			{Name: "github_issues", Description: "查看 GitHub Issues"},
			{Name: "github_comment", Description: "评论 GitHub Issue"},
			{Name: "computer_state", Description: "查看桌面状态"},
		}
	}
	return agents, assistantOnly
}

func (e *stubEqualExt) CallTool(ctx context.Context, _, _, name string, _ json.RawMessage, assistant bool) (proto.ToolResult, bool) {
	item, ok := stubEqualCatalog[name]
	if !ok {
		return proto.ToolResult{}, false
	}
	assembled := extmgr.AssembledPlugin(ctx)
	if !assistant && !item.agentVisible && assembled != item.owner {
		return proto.ToolResult{}, false
	}
	e.mu.Lock()
	e.calls = append(e.calls, name)
	e.lastCallerMask = extmgr.CallerMaskID(ctx)
	e.lastAssembledPlugin = assembled
	e.mu.Unlock()
	return proto.TextResult("ok:"+name, false), true
}

func (e *stubEqualExt) ToolOwner(name string) (string, bool) {
	item, ok := stubEqualCatalog[name]
	if !ok {
		return "", false
	}
	return item.owner, true
}

func (e *stubEqualExt) ConnectorTool(name string) bool {
	item, ok := stubEqualCatalog[name]
	return ok && item.connector
}

func (e *stubEqualExt) ToolAccess(name string) (bool, bool) {
	item, ok := stubEqualCatalog[name]
	if !ok {
		return false, false
	}
	return true, item.readOnly
}

func (e *stubEqualExt) AssistantSummary(context.Context, string, string) (string, bool) {
	return "", false
}
func (e *stubEqualExt) AssistantLark(context.Context) (proto.AssistantLark, error) {
	return proto.AssistantLark{}, nil
}
func (e *stubEqualExt) AnswerComputerElicit(context.Context, string, json.RawMessage) (map[string]any, error) {
	return nil, nil
}
func (e *stubEqualExt) RecordNodeSent(context.Context, string, json.RawMessage) (any, error) {
	return nil, nil
}
func (e *stubEqualExt) MailAttachment(ctx context.Context, _ proto.MailAttachmentRequest) (proto.MailAttachment, error) {
	e.mu.Lock()
	e.mailAttachCalls++
	e.lastAssembledPlugin = extmgr.AssembledPlugin(ctx)
	e.mu.Unlock()
	return proto.MailAttachment{Filename: "report.pdf", Data: []byte("pdf")}, nil
}

func (e *stubEqualExt) callCount(name string) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	n := 0
	for _, c := range e.calls {
		if c == name {
			n++
		}
	}
	return n
}

func hasTool(tools []proto.Tool, name string) bool {
	return slices.ContainsFunc(tools, func(t proto.Tool) bool { return t.Name == name })
}

func TestEqualMaskPluginAssemblyMatrixAndMainSessionIsomorphism(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub().withMachine()
	f.sessions["server"] = []proto.Session{{SessionID: "main-sess", Assistant: true}}
	s := newTestService(t, f)
	ext := &stubEqualExt{}
	s.SetExtensions(ext)
	setSettings(t, s, func(v *Settings) {
		v.MachineID = "server"
		v.Main = "main-sess"
		v.MainMachineID = "server"
	})

	// 0. 零面具实例（len(masks) == 0）：平滑降级兼容，所有已启用插件照常可见可调用。
	zeroMaskCursor := s.mcpVisibilityCursor(ctx, "server", "main-sess", true, "base", s.toolVisibilityDecision(ctx, "server", "main-sess", true))
	zeroTools := s.sessionMCPTools(ctx, "server", "main-sess", true, false)
	for _, toolName := range []string{"mail_search", "github_issues", "release_status"} {
		if !hasTool(zeroTools, toolName) {
			t.Fatalf("zero-mask instance should smoothly expose %s", toolName)
		}
		if res := s.mcpCall(ctx, "server", "main-sess", toolName, json.RawMessage(`{}`), true); res.IsError {
			t.Fatalf("zero-mask instance call %s failed: %+v", toolName, res)
		}
	}

	// 1. 创建任意面具（只读 QA、空插件普通面具、配 mail、配 github、配 cua、配 release、配 mail+github）。
	masks := []db.AgentMask{
		{ID: "qa-verifier", Name: "只读 QA", Description: "只读审计", PermissionMode: "plan", Plugins: []string{}},
		{ID: "plain-worker", Name: "普通执行者", Description: "无插件", Plugins: []string{}},
		{ID: "mail-worker", Name: "邮件专员", Description: "只配 mail", Plugins: []string{"mail"}},
		{ID: "gh-worker", Name: "GitHub 专员", Description: "只配 github（非 ForAgents 连接器）", Plugins: []string{"github"}},
		{ID: "cua-worker", Name: "桌面专员", Description: "只配 cua（非 agentVisible 内置扩展）", Plugins: []string{"cua"}},
		{ID: "release-manager", Name: "发布负责人", Description: "只配 release", Plugins: []string{"release"}},
		{ID: "daily-assistant", Name: "日常助手", Description: "配 mail 与 github", Plugins: []string{"mail", "github"}},
	}
	for _, m := range masks {
		if _, err := s.createAgentMask(ctx, m); err != nil {
			t.Fatalf("createAgentMask(%s): %v", m.ID, err)
		}
	}

	// 从零面具进入有面具实例：未绑面具主会话的游标立即变化，且默认不装配任何插件（与 skills 100% 对称）。
	withMasksCursor := s.mcpVisibilityCursor(ctx, "server", "main-sess", true, "base", s.toolVisibilityDecision(ctx, "server", "main-sess", true))
	if withMasksCursor == zeroMaskCursor {
		t.Fatalf("mcpVisibilityCursor did not change after first mask created: %q", withMasksCursor)
	}
	for _, tc := range []struct {
		label     string
		machine   string
		session   string
		assistant bool
	}{
		{"unattributed", "server", "", false},
		{"unbound-agent", "server", "agent-unbound", false},
		{"unbound-main", "server", "main-sess", true},
	} {
		tools := s.sessionMCPTools(ctx, tc.machine, tc.session, tc.assistant, false)
		for toolName := range stubEqualCatalog {
			if hasTool(tools, toolName) {
				t.Fatalf("%s: unbound session in mask-enabled instance leaked extension tool %s", tc.label, toolName)
			}
			if res := s.mcpCall(ctx, tc.machine, tc.session, toolName, json.RawMessage(`{}`), tc.assistant); !res.IsError {
				t.Fatalf("%s: expected call refusal for %s, got %+v", tc.label, toolName, res)
			}
		}
	}

	// 2. 核心矩阵检验：任意面具不配插件就拿不到任何插件；配了哪个插件（mail/github/release）就平等装配哪个插件！
	matrix := []struct {
		session string
		maskID  string
		want    []string
		deny    []string
	}{
		{
			session: "sess-qa",
			maskID:  "qa-verifier",
			want:    nil,
			deny:    []string{"mail_search", "mail_send", "github_issues", "github_comment", "release_status", "release_deploy"},
		},
		{
			session: "sess-plain",
			maskID:  "plain-worker",
			want:    nil,
			deny:    []string{"mail_search", "github_issues", "release_status"},
		},
		{
			session: "sess-mail",
			maskID:  "mail-worker",
			want:    []string{"mail_search", "mail_send"},
			deny:    []string{"github_issues", "github_comment", "release_status", "release_deploy"},
		},
		{
			session: "sess-gh",
			maskID:  "gh-worker",
			want:    []string{"github_issues", "github_comment"},
			deny:    []string{"mail_search", "mail_send", "computer_state", "release_status", "release_deploy"},
		},
		{
			session: "sess-cua",
			maskID:  "cua-worker",
			want:    []string{"computer_state"},
			deny:    []string{"mail_search", "github_issues", "release_status"},
		},
		{
			session: "sess-rel",
			maskID:  "release-manager",
			want:    []string{"release_status", "release_deploy"},
			deny:    []string{"mail_search", "mail_send", "github_issues", "github_comment"},
		},
		{
			session: "sess-daily",
			maskID:  "daily-assistant",
			want:    []string{"mail_search", "mail_send", "github_issues", "github_comment"},
			deny:    []string{"release_status", "release_deploy"},
		},
	}

	for _, tc := range matrix {
		s.recordSessionMask(ctx, "server", tc.session, tc.maskID, tc.maskID)
		tools := s.sessionMCPTools(ctx, "server", tc.session, false, false)
		// 平台控制面工具（如 todo_decisions）不受插件装配影响。
		if !hasTool(tools, "todo_decisions") {
			t.Fatalf("mask %s: platform control-plane tool todo_decisions should remain visible", tc.maskID)
		}
		for _, w := range tc.want {
			if !hasTool(tools, w) {
				t.Fatalf("mask %s: expected assembled tool %s in discovery", tc.maskID, w)
			}
			res := s.mcpCall(ctx, "server", tc.session, w, json.RawMessage(`{}`), false)
			if res.IsError || !strings.Contains(toolText(res), "ok:"+w) {
				t.Fatalf("mask %s: expected assembled call %s to succeed, got %+v", tc.maskID, w, res)
			}
			if ext.lastCallerMask != tc.maskID {
				t.Fatalf("mask %s: CallerMaskID = %q, want %q", tc.maskID, ext.lastCallerMask, tc.maskID)
			}
		}
		for _, d := range tc.deny {
			if hasTool(tools, d) {
				t.Fatalf("mask %s: unassembled tool %s leaked in discovery", tc.maskID, d)
			}
			res := s.mcpCall(ctx, "server", tc.session, d, json.RawMessage(`{}`), false)
			if !res.IsError {
				t.Fatalf("mask %s: expected call refusal for unassembled tool %s, got %+v", tc.maskID, d, res)
			}
		}
	}

	// 3. 给 qa-verifier 临时装配 mail 后，只读 QA 面具同样平等拿到 mail，且拿不到 github/release（零面具名特判）。
	if _, err := s.updateAgentMask(ctx, "qa-verifier", db.AgentMask{
		ID: "qa-verifier", Name: "只读 QA", Description: "只读审计", PermissionMode: "plan", Plugins: []string{"mail"},
	}); err != nil {
		t.Fatal(err)
	}
	qaTools := s.sessionMCPTools(ctx, "server", "sess-qa", false, false)
	if !hasTool(qaTools, "mail_search") || hasTool(qaTools, "github_issues") || hasTool(qaTools, "release_status") {
		t.Fatalf("qa-verifier with plugins=[mail] got unexpected tool set")
	}
	if res := s.mcpCall(ctx, "server", "sess-qa", "mail_search", json.RawMessage(`{}`), false); res.IsError {
		t.Fatalf("qa-verifier with plugins=[mail] call mail_search failed: %+v", res)
	}

	// 4. 主会话与普通 Agent 100% 同构：主会话绑定 daily-assistant 后只拿 mail+github，绑定 release-manager 后只拿 release。
	setSettings(t, s, func(v *Settings) { v.MainMask = "daily-assistant" })
	dailyCursor := s.mcpVisibilityCursor(ctx, "server", "main-sess", true, "base", s.toolVisibilityDecision(ctx, "server", "main-sess", true))
	if dailyCursor == withMasksCursor {
		t.Fatalf("mcpVisibilityCursor did not change after binding MainMask=daily-assistant")
	}
	mainDailyTools := s.sessionMCPTools(ctx, "server", "main-sess", true, false)
	if !hasTool(mainDailyTools, "mail_search") || !hasTool(mainDailyTools, "github_issues") || hasTool(mainDailyTools, "release_status") {
		t.Fatalf("main session bound to daily-assistant got unexpected tools")
	}
	setSettings(t, s, func(v *Settings) { v.MainMask = "release-manager" })
	relCursor := s.mcpVisibilityCursor(ctx, "server", "main-sess", true, "base", s.toolVisibilityDecision(ctx, "server", "main-sess", true))
	if relCursor == dailyCursor {
		t.Fatalf("mcpVisibilityCursor did not change after switching MainMask to release-manager")
	}
	mainRelTools := s.sessionMCPTools(ctx, "server", "main-sess", true, false)
	if !hasTool(mainRelTools, "release_status") || hasTool(mainRelTools, "mail_search") || hasTool(mainRelTools, "github_issues") {
		t.Fatalf("main session bound to release-manager got unexpected tools")
	}

	// 5. 动态撤权后游标变化且再次零插件。
	if _, err := s.updateAgentMask(ctx, "release-manager", db.AgentMask{
		ID: "release-manager", Name: "发布负责人", Description: "已撤权", Plugins: []string{},
	}); err != nil {
		t.Fatal(err)
	}
	revokedCursor := s.mcpVisibilityCursor(ctx, "server", "main-sess", true, "base", s.toolVisibilityDecision(ctx, "server", "main-sess", true))
	if revokedCursor == relCursor {
		t.Fatalf("mcpVisibilityCursor did not change after revoking plugin")
	}
	if hasTool(s.sessionMCPTools(ctx, "server", "sess-rel", false, false), "release_status") {
		t.Fatalf("sess-rel still sees release_status after plugin revoked")
	}
	if call := s.mcpCall(ctx, "server", "sess-rel", "release_status", json.RawMessage(`{}`), false); !call.IsError {
		t.Fatalf("sess-rel call succeeded after plugin revoked")
	}
}

func TestExtensionAssemblyOperatorInboxAndSpoofProtection(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub().withMachine()
	f.sessions["server"] = []proto.Session{{SessionID: "main-sess", Assistant: true}}
	s := newTestService(t, f)
	ext := &stubEqualExt{}
	s.SetExtensions(ext)
	setSettings(t, s, func(v *Settings) {
		v.MachineID = "server"
		v.Main = "main-sess"
		v.MainMachineID = "server"
		v.MainMask = "release-manager"
	})

	if _, err := s.createAgentMask(ctx, db.AgentMask{
		ID: "release-manager", Name: "发布负责人", Description: "受控发布", Plugins: []string{"release"},
	}); err != nil {
		t.Fatal(err)
	}

	// 1. 普通 Agent（assistant=false）即使冒充主会话 ID，也必须被交叉校验硬拒绝。
	spoofTools := s.sessionMCPTools(ctx, "server", "main-sess", false, false)
	if hasTool(spoofTools, "release_status") || hasTool(spoofTools, "mail_search") {
		t.Fatalf("non-assistant caller spoofing main-sess leaked extension tools")
	}
	if res := s.mcpCall(ctx, "server", "main-sess", "release_status", json.RawMessage(`{}`), false); !res.IsError {
		t.Fatalf("non-assistant caller spoofing main-sess must be denied release_status")
	}

	// 2. Operator（经手机确认的宿主机所有者终端）可不受面具限制访问所有已启用插件，并透传 CallerMaskID="operator"。
	opCtx := withOperatorCaller(ctx, true)
	opTools := s.sessionMCPTools(opCtx, "server", "", true, false)
	for _, want := range []string{"mail_search", "github_issues", "release_status", "release_deploy"} {
		if !hasTool(opTools, want) {
			t.Fatalf("operator should see enabled extension tool %s", want)
		}
	}
	opRes := s.mcpCall(opCtx, "server", "", "release_deploy", json.RawMessage(`{}`), true)
	if opRes.IsError || ext.lastCallerMask != "operator" {
		t.Fatalf("operator call failed or wrong CallerMaskID=%q: %+v", ext.lastCallerMask, opRes)
	}

	// 3. Inbox origin 即使冒充已授权会话，也严禁调用非连接器插件（如 release_status）或写工具（mail_send）。
	s.recordSessionMask(ctx, "server", "agent-rel", "release-manager", "发布负责人")
	if res := s.mcpCallWithOrigin(ctx, "server", "agent-rel", "release_status", json.RawMessage(`{}`), false, OriginInbox); !res.IsError {
		t.Fatalf("inbox origin must be denied release_status")
	}
	if res := s.mcpCallWithOrigin(ctx, "server", "agent-rel", "mail_send", json.RawMessage(`{}`), false, OriginInbox); !res.IsError {
		t.Fatalf("inbox origin must be denied mail_send")
	}
}

func TestReadonlyTaskSafeBashForDynamicExtensionToolAccess(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub().withMachine()
	s := newTestService(t, f)
	ext := &stubEqualExt{}
	s.SetExtensions(ext)

	if _, err := s.createAgentMask(ctx, db.AgentMask{
		ID: "qa-mail", Name: "QA(mail)", Description: "装配 mail", PermissionMode: "plan", Plugins: []string{"mail"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.createAgentMask(ctx, db.AgentMask{
		ID: "qa-release", Name: "QA(release)", Description: "装配 release", PermissionMode: "plan", Plugins: []string{"release"},
	}); err != nil {
		t.Fatal(err)
	}
	s.recordSessionMask(ctx, "server", "s-mail", "qa-mail", "QA(mail)")
	s.recordSessionMask(ctx, "server", "s-rel", "qa-release", "QA(release)")

	cwd := t.TempDir()
	cmdRaw := func(c string) json.RawMessage {
		b, _ := json.Marshal(map[string]string{"command": c})
		return b
	}

	// 装配 mail 的只读任务：允许只读 mail_search，拒绝写 mail_send，拒绝未装配的 release_status。
	if !s.readonlyTaskSafeBashFor(ctx, "server", "s-mail", cmdRaw("persona mail search --query invoice"), cwd) {
		t.Fatal("expected assembled read-only extension command `persona mail search` to be allowed")
	}
	if !s.readonlyTaskSafeBashFor(ctx, "server", "s-mail", cmdRaw("persona call mail_search --json '{}'"), cwd) {
		t.Fatal("expected assembled read-only extension command `persona call mail_search` to be allowed")
	}
	if s.readonlyTaskSafeBashFor(ctx, "server", "s-mail", cmdRaw("persona mail send --to a@example.com"), cwd) {
		t.Fatal("write extension command `persona mail send` must be blocked")
	}
	if s.readonlyTaskSafeBashFor(ctx, "server", "s-mail", cmdRaw("persona release status"), cwd) {
		t.Fatal("unassembled extension command `persona release status` must be blocked")
	}

	// 装配 release 的只读任务：允许只读 release_status，拒绝写 release_deploy，拒绝未装配的 mail_search。
	if !s.readonlyTaskSafeBashFor(ctx, "server", "s-rel", cmdRaw("persona release status"), cwd) {
		t.Fatal("expected assembled read-only extension command `persona release status` to be allowed")
	}
	if s.readonlyTaskSafeBashFor(ctx, "server", "s-rel", cmdRaw("persona release deploy"), cwd) {
		t.Fatal("write extension command `persona release deploy` must be blocked")
	}
	if s.readonlyTaskSafeBashFor(ctx, "server", "s-rel", cmdRaw("persona mail search"), cwd) {
		t.Fatal("unassembled extension command `persona mail search` must be blocked")
	}
}

// failingMaskStore 模拟 DB 读取故障（实现完整 agentMaskStore 接口），验证插件装配严格 Fail-Closed。
type failingMaskStore struct {
	Store
}

func (f failingMaskStore) ListAgentSkills(context.Context) ([]db.AgentSkill, error) {
	return nil, errors.New("postgres temporarily unavailable")
}
func (f failingMaskStore) GetAgentSkill(context.Context, string) (db.AgentSkill, error) {
	return db.AgentSkill{}, errors.New("postgres temporarily unavailable")
}
func (f failingMaskStore) CreateAgentSkill(context.Context, db.AgentSkill) (db.AgentSkill, error) {
	return db.AgentSkill{}, errors.New("postgres temporarily unavailable")
}
func (f failingMaskStore) UpdateAgentSkill(context.Context, db.AgentSkill) (db.AgentSkill, error) {
	return db.AgentSkill{}, errors.New("postgres temporarily unavailable")
}
func (f failingMaskStore) DeleteAgentSkill(context.Context, string) error {
	return errors.New("postgres temporarily unavailable")
}
func (f failingMaskStore) ListAgentMasks(context.Context) ([]db.AgentMask, error) {
	return nil, errors.New("postgres temporarily unavailable")
}
func (f failingMaskStore) GetAgentMask(context.Context, string) (db.AgentMask, error) {
	return db.AgentMask{}, errors.New("postgres temporarily unavailable")
}
func (f failingMaskStore) CreateAgentMask(context.Context, db.AgentMask) (db.AgentMask, error) {
	return db.AgentMask{}, errors.New("postgres temporarily unavailable")
}
func (f failingMaskStore) UpdateAgentMask(context.Context, db.AgentMask) (db.AgentMask, error) {
	return db.AgentMask{}, errors.New("postgres temporarily unavailable")
}
func (f failingMaskStore) DeleteAgentMask(context.Context, string) error {
	return errors.New("postgres temporarily unavailable")
}
func (f failingMaskStore) UpsertSessionMask(context.Context, db.SessionMask) error {
	return errors.New("postgres temporarily unavailable")
}
func (f failingMaskStore) GetSessionMask(context.Context, string, string) (db.SessionMask, error) {
	return db.SessionMask{}, errors.New("postgres temporarily unavailable")
}
func (f failingMaskStore) DeleteSessionMask(context.Context, string, string) error {
	return errors.New("postgres temporarily unavailable")
}
func (f failingMaskStore) ListSessionMasks(context.Context) ([]db.SessionMask, error) {
	return nil, errors.New("postgres temporarily unavailable")
}

func TestExtensionAssemblyFailClosedOnStoreError(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub()
	s := newTestService(t, f)
	ext := &stubEqualExt{}
	s.SetExtensions(ext)

	s.masks.mu.Lock()
	s.masks.sessionMasksLoaded = false
	s.masks.mu.Unlock()
	origStore := s.store()
	failFn := func() Store { return failingMaskStore{origStore} }
	s.storeFn.Store(&failFn)

	tools := s.sessionMCPTools(ctx, "server", "agent-rel", false, false)
	for toolName := range stubEqualCatalog {
		if hasTool(tools, toolName) {
			t.Fatalf("extension tool %s leaked during store failure", toolName)
		}
	}
	res := s.mcpCall(ctx, "server", "agent-rel", "mail_search", json.RawMessage(`{}`), false)
	if !res.IsError || !strings.Contains(toolText(res), "unavailable") {
		t.Fatalf("expected fail-closed unavailable error, got %+v", res)
	}
	if ext.callCount("mail_search") != 0 {
		t.Fatalf("store failure call leaked into extmgr")
	}
}

func TestMailAttachmentRespectsExtensionAssembly(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub().withMachine()
	f.sessions["server"] = []proto.Session{{SessionID: "main-sess", Assistant: true}}
	s := newTestService(t, f)
	ext := &stubEqualExt{}
	s.SetExtensions(ext)
	setSettings(t, s, func(v *Settings) {
		v.MachineID = "server"
		v.Main = "main-sess"
		v.MainMachineID = "server"
	})

	// 1. 零面具实例平滑降级：允许读取附件。
	if _, err := s.mailAttachment(ctx, "server", proto.MailAttachmentRequest{SessionID: "agent-0"}); err != nil {
		t.Fatalf("zero-mask mailAttachment should succeed, got %v", err)
	}

	// 2. 有面具实例：创建无插件 qa-verifier 与配了 mail 的 mail-worker。
	if _, err := s.createAgentMask(ctx, db.AgentMask{
		ID: "qa-verifier", Name: "只读 QA", Description: "无插件", Plugins: []string{},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.createAgentMask(ctx, db.AgentMask{
		ID: "mail-worker", Name: "邮件专员", Description: "配 mail", Plugins: []string{"mail"},
	}); err != nil {
		t.Fatal(err)
	}
	s.recordSessionMask(ctx, "server", "sess-qa", "qa-verifier", "只读 QA")
	s.recordSessionMask(ctx, "server", "sess-mail", "mail-worker", "邮件专员")

	// 未装配 mail 的会话（qa-verifier 与未绑面具会话）必须被拦截，绝不能旁路到达 extmgr。
	beforeCalls := ext.mailAttachCalls
	for _, sid := range []string{"sess-qa", "sess-unbound"} {
		if _, err := s.mailAttachment(ctx, "server", proto.MailAttachmentRequest{SessionID: sid}); err == nil {
			t.Fatalf("mailAttachment bypassed extension assembly for %s", sid)
		}
	}
	if ext.mailAttachCalls != beforeCalls {
		t.Fatalf("unauthorized mailAttachment calls reached extmgr: %d -> %d", beforeCalls, ext.mailAttachCalls)
	}

	// 佩戴配了 mail 的面具：放行并透传 AssembledPlugin="mail"。
	att, err := s.mailAttachment(ctx, "server", proto.MailAttachmentRequest{SessionID: "sess-mail"})
	if err != nil || att.Filename != "report.pdf" {
		t.Fatalf("assembled mail-worker mailAttachment failed: att=%+v err=%v", att, err)
	}
	if ext.lastAssembledPlugin != "mail" {
		t.Fatalf("expected AssembledPlugin=mail, got %q", ext.lastAssembledPlugin)
	}
}
