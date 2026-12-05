Run read-only preflight checks for merging a feature branch into the integration branch and deploying: clean worktree, allowed branch prefix, conflict-free `git merge-tree` dry run, privacy scan, lock availability, deploy script permissions, and detached runner readiness. Changes nothing.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": ["branch"],
  "properties": {
    "branch": {
      "type": "string",
      "description": "Source branch name matching the configured allowed_branch_prefix"
    },
    "run_privacy_check": {
      "type": "boolean",
      "description": "Whether to run scripts/privacy_check.py over integration..branch when present (default true)"
    }
  },
  "additionalProperties": false
}
```
