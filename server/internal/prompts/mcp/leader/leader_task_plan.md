Same-feature follow-ups use task_scope then agent_send on the original Agent, including user_check. distinct_from needs concrete separate scope or independent validation, not deployed/awaiting acceptance/new requirements.

Delegate part of your work to child Agents: each task starts a new coding agent beneath your task/session immediately, with no card for the user to start it. Child tasks belong to your scope (todo_id is refused; at most 8 open direct children at a time; nesting is capped by max_depth=8). Prefer completing well-scoped work directly. When masks exist in this instance, pick the best mask via agent_masks by its description (omit mask only when no masks are configured). A child that changes files takes the default permission mode unless you set one; a task that only reads sets readonly true and gets the read-only constraint in its first message. Claude-family launchers always start in bypassPermissions mode; Codex read-only tasks keep the plan-mode sandbox. Leave machine and cwd out to start the child where you run. Child reports, stops, stalls, reviews, and escalated decisions reach you in a "Persona · supervision" message; your own reports go to your supervisor. Give each child done_when and review it with task_review when its supervision message arrives. Returns at once with each child's to-do and depth; it does not confirm the agent started.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": [
    "tasks"
  ],
  "additionalProperties": false,
  "properties": {
    "tasks": {
      "type": "array",
      "minItems": 1,
      "maxItems": 8,
      "items": {
        "type": "object",
        "required": [
          "title",
          "prompt",
          "readonly"
        ],
        "additionalProperties": false,
        "properties": {
          "title": {
            "type": "string",
            "description": "the child task in a short line"
          },
          "prompt": {
            "type": "string",
            "description": "the child agent's first message: everything it needs to do the work without asking you"
          },
          "machine": {
            "type": "string",
            "description": "machine id; empty: the computer you run on"
          },
          "machine_policy": {
            "type": "string",
            "enum": ["fixed", "flexible"],
            "description": "fixed (default): keep this machine; flexible: a failed launcher health check may move it to another computer"
          },
          "cwd": {
            "type": "string",
            "description": "the project directory: absolute path or ~/…; empty: your own directory when the worker runs on your computer"
          },
          "launcher": {
            "type": "string",
            "description": "launcher name, one that machine has; empty: the default"
          },
          "host": {
            "type": "string",
            "description": "agy (companion) or an enabled engine such as herdr. Overrides the preset host."
          },
          "model": {
            "type": "string",
            "description": "model id; empty: the launcher's default"
          },
          "tier": {
            "type": "string",
            "description": "an Agent preset (a tier of the model profile in use); explicit launcher, model, effort and speed override it"
          },
          "mask": {
            "type": "string",
            "description": "agent mask id (from agent_masks); required when masks exist — pick by description; explicit options override it"
          },
          "speed": {
            "type": "string",
            "enum": ["standard", "fast", "ultrafast"],
            "description": "new-start speed; explicit choice overrides the tier. standard/omitted: launcher default. Codex: fast, ultrafast; Claude Code: fast only"
          },
          "effort": {
            "type": "string",
            "description": "explicit effort override; omit to use the tier's"
          },
          "permission": {
            "type": "string",
            "enum": [
              "bypassPermissions",
              "plan"
            ],
            "description": "empty: the default mode for a writable task. Claude-family launchers always use bypassPermissions; readonly=true adds a first-prompt constraint; Codex keeps plan; TRAE CLI and omp take none"
          },
          "multi_issue_report": {"type":"boolean","description":"Only for a report investigating several issues; requires a findings list before park or close."},
          "readonly": {
            "type": "boolean",
            "description": "true when the worker only reads (looks things up, reads code, changes no project files); false when it changes files. The first message automatically adds the read-only constraint. Claude-family launchers use bypassPermissions; Codex keeps its plan sandbox"
          },
          "done_when": {
            "type": "array",
            "maxItems": 6,
            "items": {
              "type": "string"
            },
            "description": "what done means: results the worker must show, one each; the worker is told them"
          },
          "goal": {
            "type": "string",
            "description": "a read-only worker's goal: what you get from it, in one sentence (a writable worker needs done_when instead); estimates are automatic for both"
          },
          "distinct_from": {
            "type": "array",
            "items": {
              "type": "object",
              "required": ["todo_id", "reason"],
              "additionalProperties": false,
              "properties": {
                "todo_id": {"type": "string"},
                "reason": {"type": "string", "minLength": 1}
              }
            },
            "description": "required for each open todo whose saved repository issue/PR link this worker references: its todo_id and why this is separate work, kept in the brief"
          },
          "expect_minutes": {
            "type": "integer",
            "minimum": 0,
            "description": "optional minutes override; omit/0 for comparable history or the 60-minute system_default. Review at 1×; stuck at 1.5× (min 20m); overdue at 3× (min 24h)"
          },
          "why": {
            "type": "string",
            "description": "optional: one line on why this machine and directory"
          }
        }
      }
    }
  }
}
```
