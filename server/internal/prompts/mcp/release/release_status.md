Inspect the controlled release repository, running version, available rollback backups, active lock state, and recent release jobs. Pass `job_id` to inspect one job and its trailing log lines. Read-only; changes nothing.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "properties": {
    "job_id": {
      "type": "string",
      "description": "Optional release job id to inspect in detail with trailing log lines"
    },
    "log_lines": {
      "type": "integer",
      "minimum": 1,
      "maximum": 200,
      "description": "Number of trailing log lines to include when job_id is given (default 40)"
    }
  },
  "additionalProperties": false
}
```
