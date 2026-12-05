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

// stubGatedExt 模拟同时提供普通扩展工具与 MaskGated 受控工具的 extmgr 实现。
type stubGatedExt struct {
	mu             sync.Mutex
	calls          []string
	lastCallerMask string
}

func (e *stubGatedExt) AgentTools(_ context.Context, _ bool) (agents, assistantOnly []proto.Tool) {
	return []proto.Tool{
		{Name: "ordinary_ext_tool", Description: "普通扩展工具"},
		{Name: "release_status", Description: "受控发布状态"},
		{Name: "release_deploy", Description: "受控发布部署"},
	}, nil
}

func (e *stubGatedExt) CallTool(ctx context.Context, _, _, name string, _ json.RawMessage, _ bool) (proto.ToolResult, bool) {
	if name != "ordinary_ext_tool" && name != "release_status" && name != "release_deploy" {
		return proto.ToolResult{}, false
	}
	e.mu.Lock()
	e.calls = append(e.calls, name)
	e.lastCallerMask = extmgr.CallerMaskID(ctx)
	e.mu.Unlock()
	return proto.TextResult("ok:"+name, false), true
}

func (e *stubGatedExt) ToolPluginGate(name string) (string, bool) {
	if name == "release_status" || name == "release_deploy" {
		return "release", true
	}
	return "", false
}

func (e *stubGatedExt) ConnectorTool(string) bool      { return false }
func (e *stubGatedExt) ToolAccess(string) (bool, bool) { return false, false }
func (e *stubGatedExt) AssistantSummary(context.Context, string, string) (string, bool) {
	return "", false
}
func (e *stubGatedExt) AssistantLark(context.Context) (proto.AssistantLark, error) {
	return proto.AssistantLark{}, nil
}
func (e *stubGatedExt) AnswerComputerElicit(context.Context, string, json.RawMessage) (map[string]any, error) {
	return nil, nil
}
func (e *stubGatedExt) RecordNodeSent(context.Context, string, json.RawMessage) (any, error) {
	return nil, nil
}
func (e *stubGatedExt) MailAttachment(context.Context, proto.MailAttachmentRequest) (proto.MailAttachment, error) {
	return proto.MailAttachment{}, nil
}

func (e *stubGatedExt) callCount(name string) int {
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

func TestMaskPluginDualGateAndMainSessionUnification(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub().withMachine()
	f.sessions["server"] = []proto.Session{{SessionID: "main-sess", Assistant: true}}
	s := newTestService(t, f)
	ext := &stubGatedExt{}
	s.SetExtensions(ext)

	// 创建两个面具：普通开发面具（无 release 插件）与发布面具（含 release 插件）。
	if _, err := s.createAgentMask(ctx, db.AgentMask{
		ID: "dev-worker", Name: "开发工", Description: "普通开发", Plugins: []string{"other"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.createAgentMask(ctx, db.AgentMask{
		ID: "release-manager", Name: "发布负责人", Description: "受控发布", Plugins: []string{"release"},
	}); err != nil {
		t.Fatal(err)
	}

	// 绑定主会话与两个普通 Agent 会话。
	setSettings(t, s, func(v *Settings) {
		v.MachineID = "server"
		v.Main = "main-sess"
		v.MainMachineID = "server"
	})
	s.recordSessionMask(ctx, "server", "agent-dev", "dev-worker", "开发工")
	s.recordSessionMask(ctx, "server", "agent-rel", "release-manager", "发布负责人")

	// 1. 未归属发现（session==""）、无面具会话、普通 dev-worker 会话、未佩戴发布面具的主会话：均不可见 release_*，普通工具保持可见。
	for _, tc := range []struct {
		label     string
		machine   string
		session   string
		assistant bool
	}{
		{"unattributed", "server", "", false},
		{"no-mask-agent", "server", "agent-none", false},
		{"dev-worker-agent", "server", "agent-dev", false},
		{"main-without-mask", "server", "main-sess", true},
	} {
		tools := s.sessionMCPTools(ctx, tc.machine, tc.session, tc.assistant, false)
		if !hasTool(tools, "ordinary_ext_tool") {
			t.Fatalf("%s: ordinary_ext_tool should remain visible (backward compatibility)", tc.label)
		}
		if hasTool(tools, "release_status") || hasTool(tools, "release_deploy") {
			t.Fatalf("%s: mask-gated release tools leaked in discovery", tc.label)
		}
		res := s.mcpCall(ctx, tc.machine, tc.session, "release_status", json.RawMessage(`{}`), tc.assistant)
		if !res.IsError {
			t.Fatalf("%s: expected call refusal for release_status, got %+v", tc.label, res)
		}
	}
	if ext.callCount("release_status") != 0 {
		t.Fatalf("unauthorized calls reached extmgr: count=%d", ext.callCount("release_status"))
	}

	// 2. 佩戴 release-manager 的普通 Agent：可见且可调用，并向 extmgr 传递经鉴权的 CallerMaskID。
	relTools := s.sessionMCPTools(ctx, "server", "agent-rel", false, false)
	if !hasTool(relTools, "release_status") || !hasTool(relTools, "release_deploy") {
		t.Fatalf("release-manager agent should see release_* tools")
	}
	res := s.mcpCall(ctx, "server", "agent-rel", "release_status", json.RawMessage(`{}`), false)
	if res.IsError || !strings.Contains(toolText(res), "ok:release_status") {
		t.Fatalf("release-manager call failed: %+v", res)
	}
	if ext.lastCallerMask != "release-manager" {
		t.Fatalf("CallerMaskID = %q, want release-manager", ext.lastCallerMask)
	}

	// 3. Inbox origin 即使伪装成授权会话也必须被硬拦截。
	inboxRes := s.mcpCallWithOrigin(ctx, "server", "agent-rel", "release_status", json.RawMessage(`{}`), false, OriginInbox)
	if !inboxRes.IsError {
		t.Fatalf("inbox origin must be denied mask-gated tools")
	}

	// 4. 主会话同构控制：绑定 MainMask=release-manager 后主会话立即可见可调用，且 cursor revision 改变。
	beforeCursor := s.mcpVisibilityCursor(ctx, "server", "main-sess", true, "base", s.toolVisibilityDecision(ctx, "server", "main-sess", true))
	setSettings(t, s, func(v *Settings) { v.MainMask = "release-manager" })
	afterCursor := s.mcpVisibilityCursor(ctx, "server", "main-sess", true, "base", s.toolVisibilityDecision(ctx, "server", "main-sess", true))
	if beforeCursor == afterCursor {
		t.Fatalf("mcpVisibilityCursor did not change after binding MainMask with plugin: %q", afterCursor)
	}
	mainTools := s.sessionMCPTools(ctx, "server", "main-sess", true, false)
	if !hasTool(mainTools, "release_status") || !hasTool(mainTools, "release_deploy") {
		t.Fatalf("main session bound to release-manager should see release_* tools")
	}
	mainCall := s.mcpCall(ctx, "server", "main-sess", "release_deploy", json.RawMessage(`{}`), true)
	if mainCall.IsError || !strings.Contains(toolText(mainCall), "ok:release_deploy") {
		t.Fatalf("main session bound to release-manager call failed: %+v", mainCall)
	}

	// 5. 动态从面具移除 release 插件后，游标变更且再次不可见、不可调用。
	if _, err := s.updateAgentMask(ctx, "release-manager", db.AgentMask{
		ID: "release-manager", Name: "发布负责人", Description: "已撤权", Plugins: []string{},
	}); err != nil {
		t.Fatal(err)
	}
	revokedCursor := s.mcpVisibilityCursor(ctx, "server", "main-sess", true, "base", s.toolVisibilityDecision(ctx, "server", "main-sess", true))
	if revokedCursor == afterCursor {
		t.Fatalf("mcpVisibilityCursor did not change after revoking plugin")
	}
	if hasTool(s.sessionMCPTools(ctx, "server", "agent-rel", false, false), "release_status") {
		t.Fatalf("agent-rel still sees release_status after plugin revoked")
	}
	if call := s.mcpCall(ctx, "server", "agent-rel", "release_status", json.RawMessage(`{}`), false); !call.IsError {
		t.Fatalf("agent-rel call succeeded after plugin revoked")
	}
}

// failingMaskStore 模拟 DB 读取故障（实现完整 agentMaskStore 接口），验证双闸门严格 Fail-Closed。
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

func TestMaskPluginGateFailClosedOnStoreError(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub()
	s := newTestService(t, f)
	ext := &stubGatedExt{}
	s.SetExtensions(ext)

	// 强制重置加载标志并挂载故障 Store。
	s.masks.mu.Lock()
	s.masks.sessionMasksLoaded = false
	s.masks.mu.Unlock()
	origStore := s.store()
	failFn := func() Store { return failingMaskStore{origStore} }
	s.storeFn.Store(&failFn)

	tools := s.sessionMCPTools(ctx, "server", "agent-rel", false, false)
	if hasTool(tools, "release_status") {
		t.Fatalf("mask-gated tool leaked during store failure")
	}
	if !hasTool(tools, "ordinary_ext_tool") {
		t.Fatalf("ordinary tool should remain available during mask store failure")
	}
	res := s.mcpCall(ctx, "server", "agent-rel", "release_status", json.RawMessage(`{}`), false)
	if !res.IsError || !strings.Contains(toolText(res), "unavailable") {
		t.Fatalf("expected fail-closed unavailable error, got %+v", res)
	}
	if ext.callCount("release_status") != 0 {
		t.Fatalf("fail-closed call should never reach extmgr")
	}
	cursor := s.mcpVisibilityCursor(ctx, "server", "agent-rel", false, "base", s.toolVisibilityDecision(ctx, "server", "agent-rel", false))
	if !strings.Contains(cursor, ":plugins=err") {
		t.Fatalf("cursor during store error = %q, want :plugins=err marker", cursor)
	}
}

func TestMaskPluginGateCrossChecksAssistantFlagForMainSession(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub().withMachine()
	s := newTestService(t, f)
	ext := &stubGatedExt{}
	s.SetExtensions(ext)

	// 创建带 release 插件的面具并绑定为主会话面具。
	if _, err := s.createAgentMask(ctx, db.AgentMask{
		ID:      "main-release",
		Name:    "Main Release",
		Plugins: []string{"release"},
	}); err != nil {
		t.Fatal(err)
	}
	setSettings(t, s, func(v *Settings) {
		v.MachineID = "server"
		v.Main = "main-sess-01"
		v.MainMask = "main-release"
	})

	// 1. 真正的助手调用方（assistant=true）允许看到并调用 release_status。
	asstTools := s.sessionMCPTools(ctx, "server", "main-sess-01", true, false)
	if !hasTool(asstTools, "release_status") {
		t.Fatalf("assistant main session should see release_status")
	}
	if res := s.mcpCall(ctx, "server", "main-sess-01", "release_status", json.RawMessage(`{}`), true); res.IsError {
		t.Fatalf("assistant main session call failed: %+v", res)
	}

	// 2. 防线 4：普通 Agent（assistant=false）借用主会话 ID 必须被双闸门硬拦截。
	spoofTools := s.sessionMCPTools(ctx, "server", "main-sess-01", false, false)
	if hasTool(spoofTools, "release_status") {
		t.Fatalf("non-assistant caller borrowing main session ID must not see release_status")
	}
	before := ext.callCount("release_status")
	if res := s.mcpCall(ctx, "server", "main-sess-01", "release_status", json.RawMessage(`{}`), false); !res.IsError {
		t.Fatalf("non-assistant caller borrowing main session ID was allowed to call release_status: %+v", res)
	}
	if ext.callCount("release_status") != before {
		t.Fatalf("spoofed non-assistant call reached extmgr")
	}

	// 3. 经手机确认授权的 Operator 允许通过门控（高危写操作由 extmgr 继续强制弹确认卡）。
	opCtx := withOperatorCaller(ctx, true)
	opTools := s.sessionMCPTools(opCtx, "server", "", true, false)
	if !hasTool(opTools, "release_status") {
		t.Fatalf("authorized operator should see release_status")
	}
	if res := s.mcpCall(opCtx, "server", "", "release_status", json.RawMessage(`{}`), true); res.IsError {
		t.Fatalf("authorized operator call failed: %+v", res)
	}
}
