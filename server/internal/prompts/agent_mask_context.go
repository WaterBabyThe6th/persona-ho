package prompts

import "strings"

// AgentMaskSkill is one resolved skill attached to an agent mask.
// Source is "managed" for Postgres-backed skills (with Name, Description, and Content)
// or "filesystem" for references to skills installed on the target machine.
type AgentMaskSkill struct {
	ID          string
	Name        string
	Description string
	Content     string
	Source      string
}

// AgentMaskContext is the structured context rendered for an agent mask launch.
type AgentMaskContext struct {
	ID           string
	Name         string
	SystemPrompt string
	Skills       []AgentMaskSkill
	Plugins      []string
}

// RenderAgentMaskContext renders the structured <agent_mask> block injected into task_instructions.
// Returns an empty string when the mask carries no system prompt, skills, or plugins.
func RenderAgentMaskContext(data AgentMaskContext) string {
	data.SystemPrompt = strings.TrimSpace(data.SystemPrompt)
	if data.SystemPrompt == "" && len(data.Skills) == 0 && len(data.Plugins) == 0 {
		return ""
	}
	return render("agents/agent_mask_context", data)
}
