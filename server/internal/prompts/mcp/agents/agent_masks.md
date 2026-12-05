List or inspect configured Agent Masks (launcher, model, effort, permission, skills, plugins, system prompt). When masks exist, pick the best mask id by its description for `agent_start`, `task_plan`, or `task_spawn`. Use `op: "list"` (default) to list all masks or `op: "get"` with `id` to inspect one.{{template "shared/mcp_language" .}}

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
