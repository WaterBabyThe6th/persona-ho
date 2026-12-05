Merge an allowed source branch into the configured integration branch with `--no-ff` after mandatory Owner confirmation. Verifies `expected_head` before and after approval to prevent TOCTOU drift. Never pushes to remotes.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": ["branch", "expected_head", "summary"],
  "properties": {
    "branch": {
      "type": "string",
      "description": "Source branch name matching the configured allowed_branch_prefix"
    },
    "expected_head": {
      "type": "string",
      "description": "Expected commit SHA (7 to 40 hex chars) of branch to prevent TOCTOU drift"
    },
    "summary": {
      "type": "string",
      "maxLength": 1000,
      "description": "Concise verification summary (P0 gate, PPE and QA evidence) shown on the Owner confirmation card"
    }
  },
  "additionalProperties": false
}
```
