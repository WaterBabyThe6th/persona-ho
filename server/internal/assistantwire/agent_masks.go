package assistantwire

import (
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

// EventSessionMaskRecorded carries the mask used to start a live session from POST /api/v1/sessions.
const EventSessionMaskRecorded = "session.mask_recorded"

// SessionMaskRecorded is session.mask_recorded's params: records the mask used for a session started through the hub.
type SessionMaskRecorded struct {
	MachineID wireids.MachineID `json:"machine_id"`
	SessionID wireids.SessionID `json:"session_id"`
	MaskID    proto.AgentMaskID `json:"mask_id"`
	MaskName  string            `json:"mask_name"`
}

var agentMaskRoutes = []string{
	"GET /api/v1/agent-skills",
	"POST /api/v1/agent-skills",
	"GET /api/v1/agent-skills/{id}",
	"PUT /api/v1/agent-skills/{id}",
	"DELETE /api/v1/agent-skills/{id}",
	"GET /api/v1/agent-masks",
	"POST /api/v1/agent-masks",
	"GET /api/v1/agent-masks/{id}",
	"PUT /api/v1/agent-masks/{id}",
	"DELETE /api/v1/agent-masks/{id}",
}

func init() { Routes = append(Routes, agentMaskRoutes...) }
