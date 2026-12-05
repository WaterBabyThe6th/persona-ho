Dispatch a controlled deployment of `ref` (defaulting to the integration branch) in a detached process tree after mandatory Owner confirmation. Verifies `expected_commit` before and after approval, records an atomic job state file, and returns `job_id` immediately while the runner survives service restarts and reports back automatically.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": ["expected_commit", "reason"],
  "properties": {
    "ref": {
      "type": "string",
      "description": "Git ref to deploy (defaults to the configured integration_branch)"
    },
    "expected_commit": {
      "type": "string",
      "description": "Expected commit SHA (7 to 40 hex chars) resolved by ref to prevent TOCTOU drift"
    },
    "reason": {
      "type": "string",
      "maxLength": 1000,
      "description": "Release reason and verification highlights shown on the Owner confirmation card"
    }
  },
  "additionalProperties": false
}
```
