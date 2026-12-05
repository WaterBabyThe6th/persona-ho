package extmgr

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/proto"
)

type ownerTestConnector struct {
	id       string
	readTool string
}

func (c ownerTestConnector) ID() string   { return c.id }
func (c ownerTestConnector) Name() string { return c.id }
func (c ownerTestConnector) Manifest() connector.Manifest {
	return connector.Manifest{Capabilities: []connector.Capability{connector.CapStatus, connector.CapTools}}
}
func (c ownerTestConnector) Status(context.Context) connector.Status {
	return connector.Status{State: connector.StateOK}
}
func (c ownerTestConnector) Tools() []proto.Tool {
	return []proto.Tool{{Name: c.readTool}}
}
func (c ownerTestConnector) Call(context.Context, string, json.RawMessage) (string, error) {
	return "ok", nil
}

func TestUnifiedToolOwnerAndToolAccessRegistry(t *testing.T) {
	h := &Manager{connectors: connector.NewRegistry(nil)}
	if err := h.connectors.Add(ownerTestConnector{id: "mail", readTool: "mail_search"}); err != nil {
		t.Fatal(err)
	}
	if err := h.connectors.Add(ownerTestConnector{id: "github", readTool: "github_issues"}); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		tool      string
		wantOwner string
		wantOwned bool
		wantKnown bool
		wantRO    bool
	}{
		{"mail_search", "mail", true, true, true},
		{"github_issues", "github", true, true, true},
		{"release_status", releaseExtensionID, true, true, true},
		{"release_preflight", releaseExtensionID, true, true, true},
		{"release_deploy", releaseExtensionID, true, true, false},
		{"computer_state", cuaExtensionID, true, true, false},
		{"browser_run", egoExtensionID, true, true, false},
		{"cloud_hosts", cloudHostsExtensionID, true, true, true},
		{"cloud_host_action", cloudHostsExtensionID, true, true, false},
		{"iphone_look", iphoneExtensionID, true, true, false},
		{"subscription_list", subscriptionsExtensionID, true, true, true},
		{"subscription_save", subscriptionsExtensionID, true, true, false},
		{"orca_bot_list", orcaBotExtensionID, true, true, true},
		{"orca_bot_send", orcaBotExtensionID, true, true, false},
		{"todo_list", "", false, false, false},
	}

	for _, tc := range cases {
		owner, owned := h.ToolOwner(tc.tool)
		if owner != tc.wantOwner || owned != tc.wantOwned {
			t.Errorf("ToolOwner(%q) = (%q, %v), want (%q, %v)", tc.tool, owner, owned, tc.wantOwner, tc.wantOwned)
		}
		known, ro := h.ToolAccess(tc.tool)
		if known != tc.wantKnown || ro != tc.wantRO {
			t.Errorf("ToolAccess(%q) = (%v, %v), want (%v, %v)", tc.tool, known, ro, tc.wantKnown, tc.wantRO)
		}
	}
}

type nonAgentProbeConnector struct {
	id        string
	tool      string
	calls     int
	sawOwner  bool
	sawConvID string
}

func (c *nonAgentProbeConnector) ID() string   { return c.id }
func (c *nonAgentProbeConnector) Name() string { return c.id }
func (c *nonAgentProbeConnector) Manifest() connector.Manifest {
	// 注意：未声明 AgentTools，模拟真实的 github / larkcli 连接器。
	return connector.Manifest{Capabilities: []connector.Capability{connector.CapStatus, connector.CapTools}}
}
func (c *nonAgentProbeConnector) Status(context.Context) connector.Status {
	return connector.Status{State: connector.StateOK}
}
func (c *nonAgentProbeConnector) Tools() []proto.Tool { return []proto.Tool{{Name: c.tool}} }
func (c *nonAgentProbeConnector) Call(ctx context.Context, _ string, _ json.RawMessage) (string, error) {
	c.calls++
	c.sawOwner = connector.OwnerCallerOf(ctx)
	if cc, ok := connector.CallContextOf(ctx); ok {
		c.sawConvID = cc.ConversationID
	}
	return "ok:" + c.tool, nil
}

func TestRealExtmgrExplicitAssembledPluginForNonAssistantAgent(t *testing.T) {
	started := make(chan struct{})
	close(started)
	gh := &nonAgentProbeConnector{id: "github", tool: "github_issues"}
	h := &Manager{
		started:    started,
		connectors: connector.NewRegistry(nil),
	}
	if err := h.connectors.Add(gh); err != nil {
		t.Fatal(err)
	}

	// 1. 普通 Agent 未带显式装配标记时，不放行无 AgentTools 的 github 连接器（保持零面具默认边界）。
	if _, handled := h.CallTool(context.Background(), "m1", "s1", "github_issues", json.RawMessage(`{}`), false); handled {
		t.Fatal("expected assistant=false without AssembledPlugin to skip non-ForAgents connector")
	}

	// 2. 携带不匹配的装配标记（如 mail）时仍不可越权调用 github。
	wrongCtx := WithAssembledPlugin(context.Background(), "mail")
	if _, handled := h.CallTool(wrongCtx, "m1", "s1", "github_issues", json.RawMessage(`{}`), false); handled {
		t.Fatal("expected mismatched AssembledPlugin=mail to skip github connector")
	}

	// 3. 携带经上层面具鉴权注入的 WithAssembledPlugin(ctx, "github")：
	//    普通 Agent 可平等调用 github_issues，且依然保持 WithoutOwnerCaller 与 ConversationID=""。
	baseCtx := connector.WithOwnerCaller(connector.WithCallContext(context.Background(), connector.CallContext{ConversationID: "conv-1"}))
	okCtx := WithAssembledPlugin(baseCtx, "github")
	res, handled := h.CallTool(okCtx, "m1", "s1", "github_issues", json.RawMessage(`{}`), false)
	if !handled || res.IsError {
		t.Fatalf("expected explicitly assembled github call to succeed, got handled=%v res=%+v", handled, res)
	}
	if gh.calls != 1 || gh.sawOwner || gh.sawConvID != "" {
		t.Fatalf("unexpected connector call context: calls=%d owner=%v convID=%q", gh.calls, gh.sawOwner, gh.sawConvID)
	}
}
