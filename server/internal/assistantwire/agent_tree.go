package assistantwire

import (
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

func init() {
	Routes = append(Routes, "GET /api/v1/agents/tree")
}

// AgentTreeNodeID identifies a node in the authoritative agent directory tree.
type AgentTreeNodeID string

// AgentTreeNodeKind classifies a node in the agent directory tree.
type AgentTreeNodeKind string

const (
	AgentTreeKindRoot         AgentTreeNodeKind = "root"
	AgentTreeKindConversation AgentTreeNodeKind = "conversation"
	AgentTreeKindAgent        AgentTreeNodeKind = "agent"
)

// Valid reports whether k is a known AgentTreeNodeKind.
func (k AgentTreeNodeKind) Valid() bool {
	switch k {
	case AgentTreeKindRoot, AgentTreeKindConversation, AgentTreeKindAgent:
		return true
	}
	return false
}

// AgentTreeNodeStatus is the normalized live status of a node in the agent directory tree.
type AgentTreeNodeStatus string

const (
	AgentTreeStatusWorking   AgentTreeNodeStatus = "working"
	AgentTreeStatusWaiting   AgentTreeNodeStatus = "waiting"
	AgentTreeStatusNeedsUser AgentTreeNodeStatus = "needs_user"
	AgentTreeStatusIdle      AgentTreeNodeStatus = "idle"
	AgentTreeStatusDone      AgentTreeNodeStatus = "done"
	AgentTreeStatusError     AgentTreeNodeStatus = "error"
	AgentTreeStatusOffline   AgentTreeNodeStatus = "offline"
)

// Valid reports whether s is a known AgentTreeNodeStatus.
func (s AgentTreeNodeStatus) Valid() bool {
	switch s {
	case AgentTreeStatusWorking, AgentTreeStatusWaiting, AgentTreeStatusNeedsUser,
		AgentTreeStatusIdle, AgentTreeStatusDone, AgentTreeStatusError, AgentTreeStatusOffline:
		return true
	}
	return false
}

// AgentTreeResponse is the authoritative response of GET /api/v1/agents/tree.
type AgentTreeResponse struct {
	Root        AgentTreeNode    `json:"root"`
	Summary     AgentTreeSummary `json:"summary"`
	GeneratedAt time.Time        `json:"generated_at"`
}

// AgentTreeSummary counts all non-root nodes in the returned agent directory tree by status.
// When include_done is false, HiddenDone records how many completed nodes were pruned from the tree.
type AgentTreeSummary struct {
	Total      int `json:"total"`
	Working    int `json:"working"`
	Waiting    int `json:"waiting"`
	NeedsUser  int `json:"needs_user"`
	Idle       int `json:"idle"`
	Done       int `json:"done"`
	HiddenDone int `json:"hidden_done,omitempty"`
	Error      int `json:"error,omitempty"`
	Offline    int `json:"offline,omitempty"`
}

// AgentTreeNode is a single node in the authoritative agent directory tree.
type AgentTreeNode struct {
	ID                    AgentTreeNodeID     `json:"id"`
	Kind                  AgentTreeNodeKind   `json:"kind"`
	MachineID             wireids.MachineID   `json:"machine_id,omitempty"`
	SessionID             wireids.SessionID   `json:"session_id,omitempty"`
	ParentID              AgentTreeNodeID     `json:"parent_id,omitempty"`
	Depth                 int                 `json:"depth"`
	Title                 string              `json:"title"`
	Cwd                   string              `json:"cwd,omitempty"`
	MaskID                proto.AgentMaskID   `json:"mask_id,omitempty"`
	MaskName              string              `json:"mask_name,omitempty"`
	MaskIcon              string              `json:"mask_icon,omitempty"`
	MaskColor             string              `json:"mask_color,omitempty"`
	Launcher              string              `json:"launcher,omitempty"`
	Model                 string              `json:"model,omitempty"`
	Effort                string              `json:"effort,omitempty"`
	Status                AgentTreeNodeStatus `json:"status"`
	CurrentActivity       string              `json:"current_activity,omitempty"`
	OutputPreview         string              `json:"output_preview,omitempty"`
	TodoID                wireids.TodoID      `json:"todo_id,omitempty"`
	TodoTitle             string              `json:"todo_title,omitempty"`
	UpdatedAt             time.Time           `json:"updated_at,omitzero"`
	ChildCount            int                 `json:"child_count"`
	ActiveChildCount      int                 `json:"active_child_count"`
	DescendantCount       int                 `json:"descendant_count"`
	ActiveDescendantCount int                 `json:"active_descendant_count"`
	Children              []AgentTreeNode     `json:"children"`
}
