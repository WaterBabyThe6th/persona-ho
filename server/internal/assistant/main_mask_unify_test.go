package assistant

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

func doAssistantSettingsReq(t *testing.T, s *Service, method, path string, body any, role, managerHeader string) *httptest.ResponseRecorder {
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
	if managerHeader != "" {
		req.Header.Set(assistantwire.ManagerHeader, managerHeader)
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

func TestMainMaskSettingsBindSwitchUnbindAndAuth(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub()
	s := newTestService(t, f)

	// 零面具实例：GET /api/v1/assistant 正常返回空 main_mask，不阻塞。
	rec := doAssistantSettingsReq(t, s, http.MethodGet, "/api/v1/assistant", nil, roleFull, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/assistant = %d %s", rec.Code, rec.Body.String())
	}
	var view map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if got, ok := view["main_mask"].(string); !ok || got != "" {
		t.Fatalf("zero-mask main_mask = %#v, want empty string", view["main_mask"])
	}

	// 创建两个面具并设置活跃主会话。
	m1, err := s.createAgentMask(ctx, db.AgentMask{
		ID:           "chief-of-staff",
		Name:         "幕僚长",
		Description:  "统筹主对话事务与调度",
		Icon:         "compass",
		Color:        "blue",
		Launcher:     "claude",
		Model:        "claude-sonnet-4-6",
		Effort:       "high",
		SystemPrompt: "你是用户的幕僚长，结论先行。",
		Plugins:      []string{"calendar", "mail"},
	})
	if err != nil {
		t.Fatal(err)
	}
	m2, err := s.createAgentMask(ctx, db.AgentMask{
		ID:           "minimal-assistant",
		Name:         "极简助手",
		Description:  "极简短答风格",
		Icon:         "spark",
		Color:        "green",
		SystemPrompt: "所有回复不超过三句话。",
	})
	if err != nil {
		t.Fatal(err)
	}
	setSettings(t, s, func(v *Settings) {
		v.Main = "main-sess-1"
		v.MainMachineID = "server"
	})

	// 只读角色禁止修改 main_mask -> 403。
	rec = doAssistantSettingsReq(t, s, http.MethodPut, "/api/v1/assistant", map[string]any{"main_mask": m1.ID}, "read", s.managerIdentity())
	if rec.Code != http.StatusForbidden {
		t.Fatalf("read-only PUT main_mask = %d, want 403", rec.Code)
	}

	// 缺少显式 X-Persona-Manager 目标 -> 400。
	rec = doAssistantSettingsReq(t, s, http.MethodPut, "/api/v1/assistant", map[string]any{"main_mask": m1.ID}, roleFull, "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("PUT main_mask without manager header = %d, want 400", rec.Code)
	}

	// 未知面具 ID -> 400 并附可用面具自愈清单。
	rec = doAssistantSettingsReq(t, s, http.MethodPut, "/api/v1/assistant", map[string]any{"main_mask": "missing-mask"}, roleFull, s.managerIdentity())
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "chief-of-staff") {
		t.Fatalf("PUT unknown main_mask = %d %s", rec.Code, rec.Body.String())
	}

	// 绑定 m1 -> 设置持久化、GET 视图带完整元数据且同步写入 session_masks。
	rec = doAssistantSettingsReq(t, s, http.MethodPut, "/api/v1/assistant", map[string]any{"main_mask": m1.ID}, roleFull, s.managerIdentity())
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT main_mask bind = %d %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view["main_mask"] != m1.ID || view["main_mask_name"] != m1.Name || view["main_mask_icon"] != m1.Icon || view["main_mask_color"] != m1.Color {
		t.Fatalf("bound view = %+v", view)
	}
	if gotID, gotName := s.sessionMask("server", "main-sess-1"); gotID != m1.ID || gotName != m1.Name {
		t.Fatalf("sessionMask after bind = (%q, %q), want (%q, %q)", gotID, gotName, m1.ID, m1.Name)
	}

	// 更新已绑定面具名称 -> 自动同步刷新主会话 session_masks.MaskName。
	m1.Name = "总幕僚长"
	if _, err := s.updateAgentMask(ctx, m1.ID, m1); err != nil {
		t.Fatal(err)
	}
	if _, gotName := s.sessionMask("server", "main-sess-1"); gotName != "总幕僚长" {
		t.Fatalf("sessionMask after mask rename = %q, want 总幕僚长", gotName)
	}

	// 切换为 m2 -> 同步更新 Settings 与 session_masks。
	rec = doAssistantSettingsReq(t, s, http.MethodPut, "/api/v1/assistant", map[string]any{"main_mask": m2.ID}, roleFull, s.managerIdentity())
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT main_mask switch = %d %s", rec.Code, rec.Body.String())
	}
	if gotID, gotName := s.sessionMask("server", "main-sess-1"); gotID != m2.ID || gotName != m2.Name {
		t.Fatalf("sessionMask after switch = (%q, %q), want (%q, %q)", gotID, gotName, m2.ID, m2.Name)
	}

	// 删除当前绑定面具 m2 -> 自动清理 Settings.MainMask 与主会话 session_masks。
	if err := s.deleteAgentMask(ctx, m2.ID); err != nil {
		t.Fatal(err)
	}
	if got := s.settings(ctx).MainMask; got != "" {
		t.Fatalf("MainMask after deleting bound mask = %q, want empty", got)
	}
	if gotID, _ := s.sessionMask("server", "main-sess-1"); gotID != "" {
		t.Fatalf("sessionMask after deleting bound mask = %q, want empty", gotID)
	}

	// 重新绑定 m1 后显式传空字符串解绑 -> 清空 Settings.MainMask 与 session_masks。
	rec = doAssistantSettingsReq(t, s, http.MethodPut, "/api/v1/assistant", map[string]any{"main_mask": m1.ID}, roleFull, s.managerIdentity())
	if rec.Code != http.StatusOK {
		t.Fatalf("rebind m1 = %d", rec.Code)
	}
	rec = doAssistantSettingsReq(t, s, http.MethodPut, "/api/v1/assistant", map[string]any{"main_mask": ""}, roleFull, s.managerIdentity())
	if rec.Code != http.StatusOK {
		t.Fatalf("unbind main_mask = %d %s", rec.Code, rec.Body.String())
	}
	if got := s.settings(ctx).MainMask; got != "" {
		t.Fatalf("MainMask after unbind = %q, want empty", got)
	}
	if gotID, _ := s.sessionMask("server", "main-sess-1"); gotID != "" {
		t.Fatalf("sessionMask after unbind = %q, want empty", gotID)
	}
}

func TestMainMaskStartPrecedenceAndSupervisionInstructions(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub().withMachine()
	f.launcherList = []proto.Launcher{
		{Name: "claude", Agent: "claude"},
		{Name: "fast", Agent: "claude"},
	}
	s := newTestService(t, f)

	// 1. 零面具实例：主会话正常启动，无 <agent_mask> 注入。
	zeroSess, err := s.Start(ctx, StartParams{Main: true, Text: "你好"})
	if err != nil {
		t.Fatalf("zero-mask startMain: %v", err)
	}
	if zeroSess.MaskID() != "" {
		t.Fatalf("zero-mask session mask = %q, want empty", zeroSess.MaskID())
	}
	f.mu.Lock()
	zeroSend := f.sends[len(f.sends)-1]
	f.mu.Unlock()
	if sup, _ := zeroSend["supervision_instructions"].(string); strings.Contains(sup, "<agent_mask") {
		t.Fatalf("zero-mask start unexpectedly injected <agent_mask>: %q", sup)
	}

	// 2. 创建托管技能与两个面具并绑定到主会话。
	if _, err := s.createAgentSkill(ctx, db.AgentSkill{
		ID:          "exec-brief",
		Name:        "高管简报规范",
		Description: "结构化结论输出",
		Content:     "每条汇报先给结论，再给关键指标。",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.createAgentMask(ctx, db.AgentMask{
		ID:             "lead-mask",
		Name:           "主控幕僚",
		Launcher:       "fast",
		Model:          "claude-haiku-4-5",
		Effort:         "medium",
		PermissionMode: "acceptEdits",
		Skills:         []string{"exec-brief", "local-check"},
		Plugins:        []string{"github", "feishu"},
		SystemPrompt:   "你是主控幕僚，负责全局统筹。",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.createAgentMask(ctx, db.AgentMask{
		ID:           "second-mask",
		Name:         "切换面具",
		SystemPrompt: "你是切换后的新主会话面具。",
	}); err != nil {
		t.Fatal(err)
	}
	setSettings(t, s, func(v *Settings) { v.MainMask = "lead-mask" })

	// 2b. 反向工作态防漂移验证：无面具启动的 zeroSess 在 working 期间新绑定 MainMask，
	// 当前轮次必须保持空快照（绝不中途注入 <agent_mask> 导致节点 409），待空闲后下一轮再自动生效。
	f.setSessions("server", proto.Session{
		SessionID: zeroSess.SessionID,
		MachineID: "server",
		Assistant: true,
		Launcher:  "claude",
		Agent:     "claude",
		Status:    proto.StatusWorking,
	})
	zeroWorkingParams, err := s.SendParams(ctx, SendParams{
		MachineID: "server",
		SessionID: zeroSess.SessionID,
		Params:    map[string]any{"text": "无面具主会话工作态中途绑定面具"},
	})
	if err != nil {
		t.Fatalf("SendParams on unmasked working main after bind: %v", err)
	}
	if zSup, _ := zeroWorkingParams["supervision_instructions"].(string); strings.Contains(zSup, "<agent_mask") {
		t.Fatalf("unmasked working turn must retain empty snapshot until idle, got: %q", zSup)
	}
	f.setSessions("server", proto.Session{
		SessionID: zeroSess.SessionID,
		MachineID: "server",
		Assistant: true,
		Launcher:  "claude",
		Agent:     "claude",
		Status:    proto.StatusIdle,
	})
	zeroIdleParams, err := s.SendParams(ctx, SendParams{
		MachineID: "server",
		SessionID: zeroSess.SessionID,
		Params:    map[string]any{"text": "空闲后应生效新绑定面具"},
	})
	if err != nil {
		t.Fatalf("SendParams on unmasked main after idle: %v", err)
	}
	if zSup, _ := zeroIdleParams["supervision_instructions"].(string); !strings.Contains(zSup, `id="lead-mask"`) {
		t.Fatalf("main turn after idle should adopt newly bound lead-mask, got: %q", zSup)
	}

	// mainLauncherNow 优先反映主会话面具启动器。
	if got := s.mainLauncherNow(ctx); got != "fast" {
		t.Fatalf("mainLauncherNow = %q, want fast", got)
	}

	// 3. 默认启动主会话：套用面具启动器、模型、思考强度、权限、托管技能和 <agent_mask>，并写入 session_masks。
	mainSess, err := s.Start(ctx, StartParams{Main: true, Text: "早安"})
	if err != nil {
		t.Fatalf("masked startMain: %v", err)
	}
	if mainSess.MaskID() != "lead-mask" || mainSess.MaskName() != "主控幕僚" {
		t.Fatalf("returned main session mask = (%q, %q)", mainSess.MaskID(), mainSess.MaskName())
	}
	f.mu.Lock()
	maskedSend := f.sends[len(f.sends)-1]
	f.mu.Unlock()
	if maskedSend["launcher"] != "fast" || maskedSend["model"] != "claude-haiku-4-5" ||
		maskedSend["effort"] != "medium" || maskedSend["permission_mode"] != "acceptEdits" {
		t.Fatalf("masked main start params = %+v", maskedSend)
	}
	sup, _ := maskedSend["supervision_instructions"].(string)
	for _, want := range []string{`<agent_mask id="lead-mask" name="主控幕僚">`, "你是主控幕僚，负责全局统筹。", "每条汇报先给结论，再给关键指标。", `<skill id="local-check" source="filesystem" />`, "<plugins>github, feishu</plugins>"} {
		if !strings.Contains(sup, want) {
			t.Fatalf("supervision_instructions missing %q:\n%s", want, sup)
		}
	}
	if gotID, gotName := s.sessionMask("server", mainSess.SessionID); gotID != "lead-mask" || gotName != "主控幕僚" {
		t.Fatalf("session_masks = (%q, %q)", gotID, gotName)
	}

	// 4. 优先级验证：显式参数 > 面具默认 > model_config > 系统默认。
	explicitSess, err := s.Start(ctx, StartParams{
		Main:           true,
		Text:           "显式覆盖",
		Launcher:       "claude",
		Model:          "claude-opus-4-6",
		Effort:         "max",
		PermissionMode: "plan",
	})
	if err != nil {
		t.Fatalf("explicit override startMain: %v", err)
	}
	f.mu.Lock()
	expSend := f.sends[len(f.sends)-1]
	f.mu.Unlock()
	if expSend["launcher"] != "claude" || expSend["model"] != "claude-opus-4-6" ||
		expSend["effort"] != "max" || expSend["permission_mode"] != "plan" {
		t.Fatalf("explicit override did not beat mask: %+v", expSend)
	}
	if expSup, _ := expSend["supervision_instructions"].(string); !strings.Contains(expSup, `<agent_mask id="lead-mask"`) {
		t.Fatalf("explicit model override must still keep mask instructions: %q", expSup)
	}

	// 5. 后续轮次跟随与工作态稳定保护：
	// 工作态中切换 MainMask -> 当轮消息保持旧快照不中途漂移；变为空闲后下一轮自动切换新面具。
	f.setSessions("server", proto.Session{
		SessionID: explicitSess.SessionID,
		MachineID: "server",
		Assistant: true,
		Launcher:  "claude",
		Agent:     "claude",
		Status:    proto.StatusWorking,
	})
	setSettings(t, s, func(v *Settings) { v.MainMask = "second-mask" })
	workingParams, err := s.SendParams(ctx, SendParams{
		MachineID: "server",
		SessionID: explicitSess.SessionID,
		Params:    map[string]any{"text": "工作中补充一句"},
	})
	if err != nil {
		t.Fatalf("SendParams while working: %v", err)
	}
	if wSup, _ := workingParams["supervision_instructions"].(string); !strings.Contains(wSup, `id="lead-mask"`) {
		t.Fatalf("working turn should retain previous mask snapshot until idle, got: %q", wSup)
	}

	// 变为空闲后，下一轮自动切到 second-mask，且应用面具/默认模型配置。
	f.setSessions("server", proto.Session{
		SessionID: explicitSess.SessionID,
		MachineID: "server",
		Assistant: true,
		Launcher:  "claude",
		Agent:     "claude",
		Status:    proto.StatusIdle,
	})
	idleParams, err := s.SendParams(ctx, SendParams{
		MachineID: "server",
		SessionID: explicitSess.SessionID,
		Params:    map[string]any{"text": "空闲后新轮次"},
	})
	if err != nil {
		t.Fatalf("SendParams while idle: %v", err)
	}
	if iSup, _ := idleParams["supervision_instructions"].(string); !strings.Contains(iSup, `id="second-mask"`) || strings.Contains(iSup, `id="lead-mask"`) {
		t.Fatalf("idle turn should switch to second-mask, got: %q", iSup)
	}

	// 6. 悬空 MainMask（面具已被外部删除）平滑降级，绝不阻塞主会话启动与对话。
	setSettings(t, s, func(v *Settings) { v.MainMask = "deleted-dangling-mask" })
	danglingView := s.view(ctx, false)
	if !danglingView.MainMaskMissing || danglingView.MainMask != "deleted-dangling-mask" {
		t.Fatalf("dangling view = %+v, want MainMaskMissing=true", danglingView)
	}
	if _, err := s.Start(ctx, StartParams{Main: true, Text: "悬空面具仍可启动"}); err != nil {
		t.Fatalf("dangling main_mask must degrade gracefully, got err: %v", err)
	}
	if paramsAfterDangling, err := s.SendParams(ctx, SendParams{
		MachineID: "server",
		SessionID: s.settings(ctx).Main,
		Params:    map[string]any{"text": "悬空面具后续轮次"},
	}); err != nil {
		t.Fatalf("SendParams with dangling main_mask failed: %v", err)
	} else if supAfter, _ := paramsAfterDangling["supervision_instructions"].(string); strings.Contains(supAfter, "<agent_mask") {
		t.Fatalf("dangling main_mask should drop <agent_mask>, got: %q", supAfter)
	}
}

func TestAssistantConversationExplicitMaskAndConversationNew(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub().withMachine()
	f.launcherList = []proto.Launcher{
		{Name: "claude", Agent: "claude"},
		{Name: "fast", Agent: "claude"},
	}
	s := newTestService(t, f)

	if _, err := s.createAgentMask(ctx, db.AgentMask{
		ID:           "researcher",
		Name:         "深度研究员",
		Launcher:     "fast",
		Model:        "claude-haiku-4-5",
		Effort:       "low",
		SystemPrompt: "请始终附带证据来源。",
		Plugins:      []string{"web-search"},
	}); err != nil {
		t.Fatal(err)
	}

	// 1. POST /api/v1/assistant/conversations 显式传未知 mask -> 400 + 自愈清单。
	rec := doAssistantSettingsReq(t, s, http.MethodPost, "/api/v1/assistant/conversations", map[string]any{
		"prompt": "帮我调研",
		"mask":   "nonexistent",
	}, roleFull, "")
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "researcher") {
		t.Fatalf("POST conversations unknown mask = %d %s", rec.Code, rec.Body.String())
	}

	// 2. POST /api/v1/assistant/conversations 显式传合法 mask -> 生效并记录 session_masks。
	rec = doAssistantSettingsReq(t, s, http.MethodPost, "/api/v1/assistant/conversations", map[string]any{
		"prompt": "帮我调研一下方案",
		"mask":   "researcher",
	}, roleFull, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("POST conversations valid mask = %d %s", rec.Code, rec.Body.String())
	}
	var started struct {
		Session proto.Session `json:"session"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &started); err != nil {
		t.Fatal(err)
	}
	if started.Session.MaskID() != "researcher" || started.Session.MaskName() != "深度研究员" {
		t.Fatalf("started conversation mask = (%q, %q)", started.Session.MaskID(), started.Session.MaskName())
	}
	f.setSessions("server", proto.Session{
		SessionID: started.Session.SessionID,
		MachineID: "server",
		Assistant: true,
		Launcher:  "fast",
		Agent:     "claude",
		Status:    proto.StatusIdle,
	})
	// 后续轮次仍保留该侧边助手对话的 <agent_mask>。
	turn2, err := s.SendParams(ctx, SendParams{
		MachineID: "server",
		SessionID: started.Session.SessionID,
		Params:    map[string]any{"text": "继续深挖"},
	})
	if err != nil {
		t.Fatalf("masked side conversation turn 2: %v", err)
	}
	if sup2, _ := turn2["supervision_instructions"].(string); !strings.Contains(sup2, `<agent_mask id="researcher"`) {
		t.Fatalf("masked side conversation turn 2 lost <agent_mask>: %q", sup2)
	}

	// 3. conversation_new 支持可选 mask，未知 mask 拒绝，合法 mask 正常绑定。
	setSettings(t, s, func(v *Settings) { v.Main = "parent-main"; v.MainMachineID = "server" })
	f.setSessions("server",
		proto.Session{SessionID: "parent-main", MachineID: "server", Assistant: true, Status: proto.StatusIdle},
		proto.Session{SessionID: started.Session.SessionID, MachineID: "server", Assistant: true, Status: proto.StatusIdle},
	)
	badRes := s.Tool(ctx, ToolCall{
		MachineID: "server",
		SessionID: "parent-main",
		Name:      "conversation_new",
		Arguments: json.RawMessage(`{"text":"开启新调研","mask":"missing"}`),
	})
	if !badRes.IsError || !strings.Contains(badRes.Content[0].Text, "researcher") {
		t.Fatalf("conversation_new unknown mask = %+v", badRes)
	}
	okRes := s.Tool(ctx, ToolCall{
		MachineID: "server",
		SessionID: "parent-main",
		Name:      "conversation_new",
		Arguments: json.RawMessage(`{"text":"开启新调研","mask":"researcher"}`),
	})
	if okRes.IsError {
		t.Fatalf("conversation_new valid mask failed: %+v", okRes)
	}
	f.mu.Lock()
	lastNewSend := f.sends[len(f.sends)-1]
	f.mu.Unlock()
	if sup, _ := lastNewSend["supervision_instructions"].(string); !strings.Contains(sup, `<agent_mask id="researcher"`) {
		t.Fatalf("conversation_new valid mask missing <agent_mask>: %q", sup)
	}

	// 4. conversation_new 同时传入 tier 与 mask：严格保持 mask > tier，tier 仅补齐 mask 未指定字段。
	if err := s.store().PutSetting(ctx, modelProfilesKey, modelProfiles{
		Revision: 1,
		Profiles: []ModelProfile{{
			ID:   "p1",
			Name: "Test Profile",
			Tiers: map[string]ModelTier{
				"dev": {Launcher: "claude", Model: "claude-sonnet-4-6", Effort: "high"},
			},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.store().PutSetting(ctx, modelProfileStateKey, modelProfileState{Active: "p1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.createAgentMask(ctx, db.AgentMask{
		ID:           "mask-no-effort",
		Name:         "无强度面具",
		Launcher:     "fast",
		Model:        "claude-haiku-4-5",
		SystemPrompt: "仅指定启动器与模型。",
	}); err != nil {
		t.Fatal(err)
	}
	tierMaskRes := s.Tool(ctx, ToolCall{
		MachineID: "server",
		SessionID: "parent-main",
		Name:      "conversation_new",
		Arguments: json.RawMessage(`{"text":"同时传 tier 与 mask","tier":"dev","mask":"mask-no-effort"}`),
	})
	if tierMaskRes.IsError {
		t.Fatalf("conversation_new tier+mask failed: %+v", tierMaskRes)
	}
	f.mu.Lock()
	tierMaskSend := f.sends[len(f.sends)-1]
	f.mu.Unlock()
	if tierMaskSend["launcher"] != "fast" || tierMaskSend["model"] != "claude-haiku-4-5" || tierMaskSend["effort"] != "high" {
		t.Fatalf("conversation_new tier+mask precedence = %+v, want launcher=fast model=claude-haiku-4-5 effort=high", tierMaskSend)
	}
	if sup, _ := tierMaskSend["supervision_instructions"].(string); !strings.Contains(sup, `<agent_mask id="mask-no-effort"`) {
		t.Fatalf("conversation_new tier+mask missing <agent_mask>: %q", sup)
	}
}

func TestMainMaskSecurityBoundaries(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub().withMachine()
	f.launcherList = []proto.Launcher{
		{Name: "claude", Agent: "claude"},
		{Name: "fast", Agent: "claude"},
	}
	s := newTestService(t, f)

	// 给主会话绑定一个高权限面具（bypassPermissions + 系统指令 + 插件），验证绝不泄露到 Guest / Inbox。
	if _, err := s.createAgentMask(ctx, db.AgentMask{
		ID:             "owner-super",
		Name:           "机密主控",
		Launcher:       "fast",
		Model:          "claude-haiku-4-5",
		PermissionMode: proto.ModeBypass,
		SystemPrompt:   "OWNER_SECRET_MASK_INSTRUCTIONS",
		Plugins:        []string{"owner-admin-plugin"},
	}); err != nil {
		t.Fatal(err)
	}
	setSettings(t, s, func(v *Settings) { v.MainMask = "owner-super" })

	// 1. Guest HTTP 请求传 mask -> 400 拒绝。
	rec := doAssistantSettingsReq(t, s, http.MethodPost, "/api/v1/assistant/conversations", map[string]any{
		"prompt": "访客提问",
		"mask":   "owner-super",
		"guest":  map[string]any{"tools": []string{"mail_search"}},
	}, roleFull, "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("guest POST with mask = %d %s, want 400", rec.Code, rec.Body.String())
	}

	// 2. Guest 启动：不继承 MainMask、无 permission_mode、无 <agent_mask>、无 session_masks、effectiveSessionMask=false。
	guestSess, err := s.Start(ctx, StartParams{
		Text:       "外部访客消息",
		GuestTools: []string{"mail_search"},
	})
	if err != nil {
		t.Fatalf("guest start: %v", err)
	}
	f.mu.Lock()
	guestSend := f.sends[len(f.sends)-1]
	f.mu.Unlock()
	if guestSend["permission_mode"] != "" {
		t.Fatalf("guest permission_mode = %#v, want empty", guestSend["permission_mode"])
	}
	if sup, _ := guestSend["supervision_instructions"].(string); strings.Contains(sup, "OWNER_SECRET_MASK_INSTRUCTIONS") || strings.Contains(sup, "<agent_mask") {
		t.Fatalf("guest leaked main mask instructions: %q", sup)
	}
	if mid, _ := s.sessionMask("server", guestSess.SessionID); mid != "" {
		t.Fatalf("guest recorded session_mask %q", mid)
	}
	if _, ok := s.effectiveSessionMask(ctx, "server", guestSess.SessionID); ok {
		t.Fatal("effectiveSessionMask must return false for guest session")
	}

	// 3. Inbox AI twin：不继承 MainMask，不被 MainMask.PermissionMode 提权，后续轮次亦无主会话面具注入。
	inboxSess, err := s.Start(ctx, StartParams{
		Text:           "陌生人邮件",
		Origin:         OriginInbox,
		Purpose:        purposeAgent,
		PermissionMode: proto.ModeBypass,
		Mask:           "owner-super",
	})
	if err != nil {
		t.Fatalf("inbox start: %v", err)
	}
	f.mu.Lock()
	inboxSend := f.sends[len(f.sends)-1]
	f.mu.Unlock()
	if inboxSend["permission_mode"] != proto.ModeDefault {
		t.Fatalf("inbox permission_mode = %#v, want default (must not elevate via mask)", inboxSend["permission_mode"])
	}
	if sup, _ := inboxSend["supervision_instructions"].(string); strings.Contains(sup, "OWNER_SECRET_MASK_INSTRUCTIONS") || strings.Contains(sup, "<agent_mask") {
		t.Fatalf("inbox leaked main mask instructions: %q", sup)
	}
	if mid, _ := s.sessionMask("server", inboxSess.SessionID); mid != "" {
		t.Fatalf("inbox recorded session_mask %q", mid)
	}
	if _, ok := s.effectiveSessionMask(ctx, "server", inboxSess.SessionID); ok {
		t.Fatal("effectiveSessionMask must return false for inbox session")
	}
	f.setSessions("server", proto.Session{
		SessionID: inboxSess.SessionID,
		MachineID: "server",
		Assistant: true,
		Status:    proto.StatusIdle,
	})
	inboxTurn2, err := s.SendParams(ctx, SendParams{
		MachineID: "server",
		SessionID: inboxSess.SessionID,
		Params:    map[string]any{"text": "陌生人追问"},
	})
	if err != nil {
		t.Fatalf("inbox turn 2 SendParams: %v", err)
	}
	if sup, _ := inboxTurn2["supervision_instructions"].(string); strings.Contains(sup, "OWNER_SECRET_MASK_INSTRUCTIONS") || strings.Contains(sup, "<agent_mask") {
		t.Fatalf("inbox turn 2 leaked mask instructions: %q", sup)
	}

	// 4. 佩戴面具的主会话依然受防归档与防 idle auto-archive 保护。
	mainSess, err := s.Start(ctx, StartParams{Main: true, Text: "主会话消息"})
	if err != nil {
		t.Fatalf("main start: %v", err)
	}
	if _, err := s.setArchived(ctx, "server", mainSess.SessionID, true, titleByUser); !errors.Is(err, errArchiveMain) {
		t.Fatalf("archiving masked main err = %v, want errArchiveMain", err)
	}
	oldTime := time.Now().UTC().Add(-30 * 24 * time.Hour)
	mainRow := proto.Session{
		SessionID: mainSess.SessionID,
		MachineID: "server",
		Assistant: true,
		Status:    proto.StatusOffline,
		UpdatedAt: oldTime,
	}
	mainRow.SetMask("owner-super", "机密主控")
	if autoArchivable(mainRow, time.Now().UTC(), 24*time.Hour, false, false, false, false, time.Time{}) {
		t.Fatal("masked main assistant session must never be auto-archivable")
	}
}

func TestMainMaskAgentTreeAndEffectiveSessionMask(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub()
	s := newTestService(t, f)

	if _, err := s.createAgentMask(ctx, db.AgentMask{
		ID:      "self-dev-lead",
		Name:    "自迭代负责人",
		Icon:    "compass",
		Color:   "blue",
		Plugins: []string{"github", "ci"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.createAgentMask(ctx, db.AgentMask{
		ID:      "backend-go",
		Name:    "Go 后端",
		Icon:    "server",
		Color:   "green",
		Plugins: []string{"postgres"},
	}); err != nil {
		t.Fatal(err)
	}
	setSettings(t, s, func(v *Settings) {
		v.Main = "conv-main"
		v.MainMachineID = "server"
		v.MainMask = "self-dev-lead"
	})
	s.recordSessionMask(ctx, "server", "agent-1", "backend-go", "Go 后端")
	f.setSessions("server",
		proto.Session{SessionID: "conv-main", MachineID: "server", Assistant: true, Title: "Persona", Status: proto.StatusIdle, UpdatedAt: time.Now().UTC()},
		proto.Session{SessionID: "agent-1", MachineID: "server", ParentSessionID: "conv-main", Title: "实现后端", Status: proto.StatusWorking, UpdatedAt: time.Now().UTC()},
	)

	// /agents/tree 中主会话与普通 Agent 节点均统一呈现面具元数据。
	tree := s.buildAgentTree(ctx, true, time.Now().UTC())
	if len(tree.Root.Children) != 1 {
		t.Fatalf("root children = %d, want 1", len(tree.Root.Children))
	}
	mainNode := tree.Root.Children[0]
	if mainNode.Kind != assistantwire.AgentTreeKindConversation || mainNode.MaskID != "self-dev-lead" || mainNode.MaskName != "自迭代负责人" || mainNode.MaskIcon != "compass" || mainNode.MaskColor != "blue" {
		t.Fatalf("main tree node mask = %+v", mainNode)
	}
	if len(mainNode.Children) != 1 || mainNode.Children[0].MaskID != "backend-go" || mainNode.Children[0].MaskName != "Go 后端" {
		t.Fatalf("child agent tree node mask = %+v", mainNode.Children)
	}

	// effectiveSessionMask 对主会话与普通 Agent 返回完全同构的 db.AgentMask（含 Plugins），为下一轮插件权限隔离打底。
	mainMask, ok := s.effectiveSessionMask(ctx, "server", "conv-main")
	if !ok || mainMask.ID != "self-dev-lead" || !slices.Equal(mainMask.Plugins, []string{"github", "ci"}) {
		t.Fatalf("effectiveSessionMask(main) = (%+v, %v)", mainMask, ok)
	}
	agentMask, ok := s.effectiveSessionMask(ctx, "server", "agent-1")
	if !ok || agentMask.ID != "backend-go" || !slices.Equal(agentMask.Plugins, []string{"postgres"}) {
		t.Fatalf("effectiveSessionMask(agent) = (%+v, %v)", agentMask, ok)
	}
}

func TestMainMaskPersonaSettingsApproval(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub()
	s := newTestService(t, f)
	if _, err := s.createAgentMask(ctx, db.AgentMask{
		ID:   "planner",
		Name: "规划官",
	}); err != nil {
		t.Fatal(err)
	}
	setSettings(t, s, func(v *Settings) {
		v.Main = "conv-main"
		v.MainMachineID = "server"
	})
	if settingTitles["assistant.main_mask"] != "title_main_mask" {
		t.Fatalf("settingTitles[assistant.main_mask] = %q", settingTitles["assistant.main_mask"])
	}

	getOut := s.Tool(ctx, ToolCall{
		MachineID: "server",
		SessionID: "conv-main",
		Name:      "persona_settings",
		Arguments: json.RawMessage(`{"action":"get","key":"assistant.main_mask"}`),
	})
	if getOut.IsError || !strings.Contains(getOut.Content[0].Text, "planner") {
		t.Fatalf("persona_settings get assistant.main_mask = %+v", getOut)
	}

	// Owner 拒绝时不生效。
	denyDone := make(chan string, 1)
	go func() {
		r := s.Tool(ctx, ToolCall{
			MachineID: "server",
			SessionID: "conv-main",
			Name:      "persona_settings",
			Arguments: json.RawMessage(`{"action":"set","key":"assistant.main_mask","value":"planner"}`),
		})
		denyDone <- r.Content[0].Text
	}()
	card, ok := awaitCard(s)
	if !ok {
		t.Fatal("expected approval card for assistant.main_mask deny test")
	}
	no := false
	if _, err := s.Action(ctx, Action{Op: "answer", InteractionID: card.ID, Answer: json.RawMessage(mustMarshal(proto.Resolution{Allow: &no}))}); err != nil {
		t.Fatal(err)
	}
	denyOut := resultOf(t, denyDone, 5*time.Second)
	if s.settings(ctx).MainMask != "" {
		t.Fatalf("denied set main_mask = %q, MainMask=%q", denyOut, s.settings(ctx).MainMask)
	}

	// Owner 同意后持久化并同步主会话 session_masks。
	allowDone := make(chan string, 1)
	go func() {
		r := s.Tool(ctx, ToolCall{
			MachineID: "server",
			SessionID: "conv-main",
			Name:      "persona_settings",
			Arguments: json.RawMessage(`{"action":"set","key":"assistant.main_mask","value":"planner"}`),
		})
		if r.IsError {
			allowDone <- "ERROR:" + r.Content[0].Text
			return
		}
		allowDone <- r.Content[0].Text
	}()
	card, ok = awaitCard(s)
	if !ok {
		t.Fatal("expected approval card for assistant.main_mask allow test")
	}
	yes := true
	if _, err := s.Action(ctx, Action{Op: "answer", InteractionID: card.ID, Answer: json.RawMessage(mustMarshal(proto.Resolution{Allow: &yes}))}); err != nil {
		t.Fatal(err)
	}
	allowOut := resultOf(t, allowDone, 5*time.Second)
	if strings.HasPrefix(allowOut, "ERROR:") || s.settings(ctx).MainMask != "planner" {
		t.Fatalf("approved set main_mask = %q, MainMask=%q", allowOut, s.settings(ctx).MainMask)
	}
	if mid, mname := s.sessionMask("server", "conv-main"); mid != "planner" || mname != "规划官" {
		t.Fatalf("sessionMask after persona_settings approval = (%q, %q)", mid, mname)
	}
}

func TestMainMaskPostgresPersistence(t *testing.T) {
	dsn := os.Getenv("PERSONA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("PERSONA_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	store, err := db.Open(ctx, dsn, db.ManagerSet)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer store.Close()

	// 每次测试使用唯一面具 ID 避免与同库其他测试冲突。
	maskID := fmt.Sprintf("pg-main-mask-%d", time.Now().UnixNano())
	f1 := newFakeHub().withMachine()
	s1 := New(Options{Hub: f1, Store: func() Store { return store }, Logf: testLogf(t)})
	t.Cleanup(func() { _ = store.DeleteAgentMask(context.Background(), maskID) })

	if _, err := s1.createAgentMask(ctx, db.AgentMask{
		ID:           maskID,
		Name:         "PG 主会话面具",
		SystemPrompt: "持久化测试指令",
		Plugins:      []string{"pg-plugin"},
	}); err != nil {
		t.Fatalf("createAgentMask: %v", err)
	}

	// 绑定主会话面具并启动主会话，验证写入 Postgres settings 与 session_masks。
	rec := doAssistantSettingsReq(t, s1, http.MethodPut, "/api/v1/assistant", map[string]any{"main_mask": maskID}, roleFull, s1.managerIdentity())
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT main_mask on PG = %d %s", rec.Code, rec.Body.String())
	}
	mainSess, err := s1.Start(ctx, StartParams{Main: true, Text: "PG 主会话首句"})
	if err != nil {
		t.Fatalf("startMain on PG: %v", err)
	}
	row, err := store.GetSessionMask(ctx, "server", mainSess.SessionID)
	if err != nil || row.MaskID != maskID || row.MaskName != "PG 主会话面具" {
		t.Fatalf("PG GetSessionMask = (%+v, %v)", row, err)
	}

	// 模拟 manager 重启：新 Service 实例从 Postgres 恢复 MainMask 与 session_masks。
	f2 := newFakeHub().withMachine()
	s2 := New(Options{Hub: f2, Store: func() Store { return store }, Logf: testLogf(t)})
	if got := s2.settings(ctx).MainMask; got != maskID {
		t.Fatalf("restarted MainMask = %q, want %q", got, maskID)
	}
	eff, ok := s2.effectiveSessionMask(ctx, "server", mainSess.SessionID)
	if !ok || eff.ID != maskID || !slices.Equal(eff.Plugins, []string{"pg-plugin"}) {
		t.Fatalf("restarted effectiveSessionMask = (%+v, %v)", eff, ok)
	}

	// 解绑后 Postgres 中的 session_masks 记录也被同步清除。
	rec = doAssistantSettingsReq(t, s2, http.MethodPut, "/api/v1/assistant", map[string]any{"main_mask": ""}, roleFull, s2.managerIdentity())
	if rec.Code != http.StatusOK {
		t.Fatalf("unbind main_mask on PG = %d %s", rec.Code, rec.Body.String())
	}
	if _, err := store.GetSessionMask(ctx, "server", mainSess.SessionID); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("PG GetSessionMask after unbind = %v, want ErrNotFound", err)
	}
}
