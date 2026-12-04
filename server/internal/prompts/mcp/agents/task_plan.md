Plan multi-step work. Main/lead, readonly, user_requested and preapproved tasks start now; others and owner_step wait for 开始. Queued = dispatched, not started. Reuse live Agents via agent_send; reminders aren't tasks. Writable needs done_when; readonly needs goal. Edits need readonly=false + write permission. Respect org read-only refusals; only owner closes terminals. Explicit repo URL/path wins; non-repo tasks need no lookup. Retry failed starts via task_retry. Field rules: persona-work references/task-plan.md.

`wait_seconds` observes up to 50 seconds after dispatch. Inline observation: `completed` (this input's `reply`), `question` (pending `interaction_id`), or `timeout`/`cancelled`/`unavailable`/`interrupted`/`failed`. It records known input and session ids and never answers questions, accepts tasks, resends or cancels work. Normal supervision and `task_review` apply. Older nodes may time out instead of an unrelated reply. Only an immediately dispatchable single task waits.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": [
    "tasks"
  ],
  "properties": {
    "wait_seconds": {
      "type": "integer",
      "minimum": 0,
      "description": "0/omitted: normal receipt"
    },
    "supervisor": {
      "type": "string",
      "description": "leader id; omit: planner"
    },
    "tasks": {
      "type": "array",
      "minItems": 1,
      "maxItems": 8,
      "items": {
        "type": "object",
        "required": [
          "title",
          "prompt",
          "role",
          "readonly",
          "user_requested",
          "why"
        ],
        "properties": {
          "title": {
            "type": "string",
            "description": "{{if eq .Lang "en"}}Card title in English, under 20 characters.{{else if eq .Lang "ja"}}カードに表示する日本語のタイトル（20文字未満）。{{else}}Chinese card title, <20 chars.{{end}}"
          },
          "context": {"type": "string", "description": "extra facts"},
          "prompt": {
            "type": "string",
            "description": "goal, bounds, facts"
          },
          "skip_project_memory": {
            "type": "boolean",
            "description": "default false; true skips project/direction memory in prompt"
          },
          "pool": {
            "type": "string",
            "description": "pool id/alias"
          },
          "machine": {
            "type": "string",
            "description": "machine id"
          },
          "machine_policy": {
            "type": "string",
            "enum": ["fixed", "flexible"],
            "description": "default fixed"
          },
          "placement_constraints": {
            "type": "object",
            "additionalProperties": false,
            "description": "when machine omitted",
            "properties": {
              "os": {"type": "string", "enum": ["linux", "darwin", "windows"]},
              "capabilities": {"type": "array", "maxItems": 16, "items": {"type": "string"}},
              "require_hub": {"type": "boolean", "description": "default false"},
              "workload": {"type": "string", "enum": ["light", "standard", "heavy"]},
              "candidate_machines": {"type": "array", "maxItems": 32, "items": {"type": "string"}}
            }
          },
          "cwd": {
            "type": "string",
            "description": "abs or ~/ dir"
          },
          "workspace": {
            "type": ["string", "object"],
            "description": "new/none/scratch or object",
            "oneOf": [
              { "type": "string", "enum": ["new", "none", "scratch"] },
              { "type": "object", "required": ["backend"], "additionalProperties": false, "properties": { "backend": { "type": "object", "required": ["operation_id"], "additionalProperties": false, "properties": { "operation_id": { "type": "string", "minLength": 1 }, "host": { "type": "string" } } } } },
              { "type": "object", "required": ["container"], "additionalProperties": false, "properties": { "container": { "type": "object", "additionalProperties": false, "properties": { "selected_repo_ids": { "type": "array", "minItems": 1, "items": { "type": "string", "minLength": 1 } }, "operation_id": { "type": "string", "minLength": 1 }, "host": { "type": "string" } } } } },
              { "type": "object", "required": ["existing"], "additionalProperties": false, "properties": { "existing": { "type": "string", "minLength": 1 }, "queue": { "type": "boolean" } } },
              { "type": "object", "required": ["new"], "additionalProperties": false, "properties": { "new": { "type": "object", "additionalProperties": false, "properties": { "branch": { "type": "string" } } } } }
            ]
          },
          "launcher": {
            "type": "string",
            "description": "listed launcher"
          },
          "host": {
            "type": "string",
            "description": "agy or engine"
          },
          "model": {
            "type": "string",
            "description": "model id/alias"
          },
          "model_aliases": {"type":"object","description":"Claude Code ids","additionalProperties":{"type":"string"}},
          "permission": {
            "type": "string",
            "enum": [
              "default",
              "acceptEdits",
              "plan",
              "auto",
              "bypassPermissions"
            ],
            "description": "empty: default"
          },
          "role": {
            "type": "string",
            "enum": ["worker", "leader"],
            "description": "leader starts/reviews workers"
          },
          "ultracode": {
            "type": "boolean",
            "description": "large tasks only; never in prompt/title"
          },
          "multi_issue_report": {"type":"boolean","description":"several-issue report; needs findings"},
          "readonly": {
            "type": "boolean",
            "description": "true: no edits, commits or outward writes"
          },
          "work_mode": {
            "type": "string",
            "enum": ["execute", "research", "coordinate"],
            "description": "new task; default by readonly"
          },
          "completion_mode": {
            "type": "string",
            "enum": ["inherit", "draft", "ready", "landed", "verified"],
            "description": "new task; inherit: settings"
          },
          "user_requested": {
            "type": "boolean",
            "description": "only if the latest user message asked"
          },
          "owner_step": {"type": "string", "enum": ["money", "outward", "irreversible"], "description": "needs owner Start"},
          "why": {
            "type": "string",
            "description": "{{if eq .Lang "en"}}One-line reason in English for machine, directory and model.{{else if eq .Lang "ja"}}コンピュータ・ディレクトリ・モデルの理由を日本語で一行。{{else}}One-line reason in Chinese for machine, directory and model.{{end}}"
          },
          "done_when": {
            "type": "array",
            "maxItems": 6,
            "items": {
              "type": "string"
            },
            "description": "{{if eq .Lang "en"}}Checkable results in English; required for writable tasks.{{else if eq .Lang "ja"}}確認可能な完了条件（日本語）。書き込みタスクは必須。{{else}}Checkable results in Chinese; required for writable tasks.{{end}}"
          },
          "goal": {
            "type": "string",
            "description": "{{if eq .Lang "en"}}One-line outcome in English; required for read-only tasks.{{else if eq .Lang "ja"}}得られる結果を日本語で一行。読み取り専用タスクは必須。{{else}}One-line outcome in Chinese; required for read-only tasks.{{end}}"
          },
          "out_of_bounds": {
            "type": "array",
            "maxItems": 6,
            "items": {
              "type": "string"
            },
            "description": "{{if eq .Lang "en"}}Forbidden actions or areas, in English.{{else if eq .Lang "ja"}}禁止事項・対象外（日本語）。{{else}}Forbidden actions or areas, in Chinese.{{end}}"
          },
          "due": {"type": "string", "description": "date, RFC3339 or 2h/3d"},
          "continues": {
            "type": "string",
            "description": "original todo id; needs continues_why"
          },
          "scope_revision": {
            "type": "string",
            "description": "exact task_scope revision"
          },
          "continues_why": {
            "type": "string",
            "description": "one-line reason"
          },
          "distinct_from": {
            "type": "array",
            "items": {
              "type": "object",
              "required": [
                "todo_id",
                "reason"
              ],
              "additionalProperties": false,
              "properties": {
                "todo_id": {
                  "type": "string"
                },
                "reason": {
                  "type": "string",
                  "minLength": 1
                }
              }
            },
            "description": "why each open todo differs"
          },
          "started_why": {
            "type": "string",
            "description": "why start unrequested"
          },
          "attachments": {
            "type": "array",
            "maxItems": 8,
            "items": {
              "type": "string"
            },
            "description": "abs file paths"
          },
          "expect_minutes": {
            "type": "integer",
            "minimum": 0,
            "description": "0: auto"
          },
          "project": {
            "type": "string",
            "description": "existing kb project"
          },
          "audience": {
            "type": "string",
            "enum": [
              "human",
              "autonomous"
            ],
            "description": "to-do audience"
          },
          "direction_id": {
            "type": "string",
            "description": "direction id"
          },
          "part_of": {
            "type": "string",
            "description": "parent request todo"
          },
          "after": {
            "type": "array",
            "items": {
              "type": "string"
            },
            "description": "prerequisite pieces"
          },
          "todo_id": {
            "type": "string",
            "description": "own todo without live Agent"
          },
          "inbox_item": {
            "type": "string",
            "description": "Inbox id or none"
          },
          "tier": {
            "type": "string",
            "description": "模型档位 preset; explicit fields override"
          },
          "mask": {
            "type": "string",
            "description": "agent mask id"
          },
          "speed": {
            "type": "string",
            "enum": ["standard", "fast", "ultrafast"],
            "description": "start speed; Codex fast/ultrafast, Claude fast"
          },
          "effort": {
            "type": "string",
            "description": "omit: default"
          }
        }
      }
    }
  }
}
```
