package extmgr

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/proto"
)

// 内置非连接器工具提供方的逻辑扩展 ID（无独立 Manifest 的内置聚合能力与有 Manifest 的内置扩展保持统一命名空间）。
const (
	cloudHostsExtensionID    = "cloud_hosts"
	subscriptionsExtensionID = "subscriptions"
	orcaBotExtensionID       = "orca_bot"
)

// builtinToolProvider 统一描述一个由 extmgr 管理的内置扩展工具族：
// 将工具发现、调用分发、扩展归属（ToolOwner）与只读声明（ToolAccess）收口到单一声明表，
// 消除 serve.go 中散落的硬编码特判。
type builtinToolProvider struct {
	id           string
	agentVisible bool // true 表示普通 Agent 与助手会话均可按面具装配；false 表示仅助手会话可用
	toolNames    []string
	readOnlySet  []string
	tools        func(h *Manager, ctx context.Context) []proto.Tool
	// owns 可选覆盖静态 id + toolNames 归属判定（例如动态绑定到具体 messaging 扩展的 lark_image）。
	owns func(h *Manager, name string) (extID string, ok bool)
	// access 可选覆盖静态 toolNames + readOnlySet 只读判定。
	access func(h *Manager, name string) (known, readOnly bool)
	call   func(h *Manager, ctx context.Context, machine, session, name string, args json.RawMessage) proto.ToolResult
}

func (p builtinToolProvider) matchOwner(h *Manager, name string) (string, bool) {
	if p.owns != nil {
		return p.owns(h, name)
	}
	if slices.Contains(p.toolNames, name) {
		return p.id, true
	}
	return "", false
}

func (p builtinToolProvider) matchAccess(h *Manager, name string) (known, readOnly bool) {
	if p.access != nil {
		return p.access(h, name)
	}
	if !slices.Contains(p.toolNames, name) {
		return false, false
	}
	return true, slices.Contains(p.readOnlySet, name)
}

// builtinToolProviders 按既有工具列举顺序声明全部内置扩展工具族。
var builtinToolProviders = []builtinToolProvider{
	{
		id:           releaseExtensionID,
		agentVisible: true,
		toolNames:    releaseToolNames,
		readOnlySet:  []string{toolReleaseStatus, toolReleasePreflight},
		tools: func(h *Manager, _ context.Context) []proto.Tool {
			return h.releaseTools()
		},
		call: func(h *Manager, ctx context.Context, machine, session, name string, args json.RawMessage) proto.ToolResult {
			return h.callReleaseTool(ctx, asker{machine, session}, name, args)
		},
	},
	{
		id:        cuaExtensionID,
		toolNames: []string{"computer_state", "computer_run"},
		tools: func(h *Manager, _ context.Context) []proto.Tool {
			return h.computerTools()
		},
		call: func(h *Manager, ctx context.Context, _, session, name string, args json.RawMessage) proto.ToolResult {
			return h.callComputerTool(ctx, session, name, args)
		},
	},
	{
		id:        egoExtensionID,
		toolNames: []string{"browser_run", "browser_look", "browser_fetch_download"},
		tools: func(h *Manager, _ context.Context) []proto.Tool {
			return h.browserTools()
		},
		call: func(h *Manager, ctx context.Context, machine, session, name string, args json.RawMessage) proto.ToolResult {
			return h.callBrowserTool(ctx, machine, session, name, args)
		},
	},
	{
		id:          cloudHostsExtensionID,
		toolNames:   []string{toolCloudHosts, toolCloudHostAction},
		readOnlySet: []string{toolCloudHosts},
		tools: func(h *Manager, _ context.Context) []proto.Tool {
			return h.cloudTools()
		},
		call: func(h *Manager, ctx context.Context, _, session, name string, args json.RawMessage) proto.ToolResult {
			return h.callCloudTool(ctx, session, name, args)
		},
	},
	{
		id:        iphoneExtensionID,
		toolNames: []string{"iphone_status", "iphone_look", "iphone_do"},
		tools: func(h *Manager, _ context.Context) []proto.Tool {
			return h.iphoneTools()
		},
		call: func(h *Manager, ctx context.Context, _, session, name string, args json.RawMessage) proto.ToolResult {
			return h.callIPhoneTool(ctx, session, name, args)
		},
	},
	{
		id:          subscriptionsExtensionID,
		toolNames:   subscriptionToolNames,
		readOnlySet: []string{"subscription_list", "subscription_get", "subscription_sources", "subscription_dry_run"},
		tools: func(h *Manager, _ context.Context) []proto.Tool {
			return h.subscriptionTools()
		},
		call: func(h *Manager, ctx context.Context, machine, session, name string, args json.RawMessage) proto.ToolResult {
			return h.callSubscriptionTool(ctx, asker{machine, session}, name, args)
		},
	},
	{
		id:          orcaBotExtensionID,
		toolNames:   orcaBotToolNames,
		readOnlySet: []string{orcaBotListTool, orcaBotReadTool},
		tools: func(h *Manager, _ context.Context) []proto.Tool {
			return h.orcaBotTools()
		},
		call: func(h *Manager, ctx context.Context, _, _, name string, args json.RawMessage) proto.ToolResult {
			return h.callOrcaBotTool(ctx, name, args)
		},
	},
	{
		id: connector.Lark,
		tools: func(h *Manager, ctx context.Context) []proto.Tool {
			if hp, _ := h.larkImageSource(); hp != nil && connector.StatusOf(ctx, h.connectors.Get(connector.Lark)).State == connector.StateOK {
				return []proto.Tool{mcpTool(larkImageTool)}
			}
			return nil
		},
		owns: func(h *Manager, name string) (string, bool) {
			if name != larkImageTool {
				return "", false
			}
			if hp, _ := h.larkImageSource(); hp != nil {
				if hp.id != "" {
					return hp.id, true
				}
				return connector.Lark, true
			}
			return "", false
		},
		access: func(h *Manager, name string) (bool, bool) {
			if name != larkImageTool {
				return false, false
			}
			hp, _ := h.larkImageSource()
			return hp != nil, hp != nil
		},
		call: func(h *Manager, ctx context.Context, _, _, _ string, args json.RawMessage) proto.ToolResult {
			return h.callLarkImage(ctx, args)
		},
	},
}

// connectorOwnerID 解析连接器工具所属的插件/扩展 ID：
// 优先返回承载该连接器的已安装扩展 ID（与 /api/v1/extensions 一致），内置连接器回退为连接器自身 ID。
func (h *Manager) connectorOwnerID(c connector.Connector) string {
	if c == nil {
		return ""
	}
	if h.extensions != nil {
		if owner := h.extensions.ownerOf(c); owner != nil && owner.id != "" {
			return owner.id
		}
	}
	if ic, ok := c.(connector.IdentifiedConnector); ok {
		if ident, has := ic.ExtensionIdentity(); has && ident.Extension != "" {
			return ident.Extension
		}
	}
	return c.ID()
}

// ToolOwner 统一返回任意扩展工具（连接器 + 内置扩展）所属的插件/扩展 ID，供上层按面具平等装配。
// 所有插件完全平等，无任何特殊闸门标志。
func (h *Manager) ToolOwner(name string) (string, bool) {
	if h == nil || name == "" {
		return "", false
	}
	if h.connectors != nil && h.connectors.Offers(name) {
		if c := h.connectors.Owner(name); c != nil {
			if id := h.connectorOwnerID(c); id != "" {
				return id, true
			}
		}
	}
	for _, p := range builtinToolProviders {
		if extID, ok := p.matchOwner(h, name); ok {
			return extID, true
		}
	}
	return "", false
}
