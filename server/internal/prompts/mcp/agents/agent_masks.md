List or inspect configured Agent Masks (reusable role presets with launcher, model, effort, permission mode, skills, plugins and system prompt) so you can pick a mask id when starting Agents with `agent_start`, `task_plan`, or `task_spawn`. Use `op: "list"` (default) to list all masks or `op: "get"` with `id` to read one mask in full.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "properties": {
    "op": {
      "type": "string",
      "enum": ["list", "get"],
      "description": "Operation: list (default) returns all masks; get returns one mask by id"
    },
    "id": {
      "type": "string",
      "description": "Agent mask id (required when op is get)"
    }
  },
  "additionalProperties": false
}
```
