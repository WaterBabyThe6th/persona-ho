Dispatch a controlled rollback to a verified backup in a detached process tree after mandatory Owner confirmation. Leave `backup_id` empty to roll back to the latest backup in `backups_dir`. Returns `job_id` immediately and reports back after restart.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": ["reason"],
  "properties": {
    "backup_id": {
      "type": "string",
      "description": "Optional backup directory name (backup-*) in backups_dir; omit to use the latest backup"
    },
    "reason": {
      "type": "string",
      "maxLength": 1000,
      "description": "Reason for rollback shown on the Owner confirmation card"
    }
  },
  "additionalProperties": false
}
```
