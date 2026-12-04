Close, send back or escalate one of the child tasks you delegated with task_plan (or a descendant escalated to you via a decision; any unrelated task is refused). accepted: the work meets its done_when (you checked the evidence): the task closes. With a nonempty current done_when, accepted requires exactly one check per current criterion, each met=true with nonblank evidence. Missing, duplicate, unknown or unmet checks and blank evidence are refused before any review or completion is written. cancelled and tasks without done_when keep their existing behavior. rework: say what is missing (note, or checks that are not met): stalled/low-ROI churn (repeated_error, low_roi_edge, or omitted rework_kind) caps at 2 rounds, while external_input/substantive_new cap at 10 total, after which it escalates up as a decision; prefer accepted with a brief note over low-ROI edge cases once core criteria are met. needs_user: only for a decision that is not yours: reason says what to decide and recommend what you would pick; it escalates up to your supervisor (parent Agent or root conversation), and no card goes to the user directly from here. cancelled: not to be done: the task closes and its agent is closed. A child's supervision message tells you when one needs this.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": [
    "todo_id",
    "verdict"
  ],
  "additionalProperties": false,
  "properties": {
    "todo_id": {
      "type": "string",
      "description": "the worker's task id, as the supervision message and task_plan's answer give it"
    },
    "verdict": {
      "type": "string",
      "enum": ["accepted", "rework", "needs_user", "cancelled", "findings"]
    },
    "findings_review": {
      "type": "object",
      "description": "verdict=findings: omit to read; supply the displayed version to confirm and record dispositions without moving task state.",
      "required": ["version"],
      "properties": {
        "version": {"type":"integer","minimum":1},
        "dispositions": {
          "type":"array",
          "items": {
            "type":"object",
            "required":["id"],
            "properties": {
              "id":{"type":"string"},
              "follow_up_todo_id":{"type":"string","description":"Single supervised to-do for the exact next action in done_when (legacy)."},
              "follow_up_todo_ids":{"type":"array","items":{"type":"string"},"description":"Supervised to-dos splitting the next action; bind via part_of, done_when, or explicit next-action reference in title/notes. Exclusive with follow_up_todo_id."},
              "needs_user_todo_id":{"type":"string","description":"Child to-do whose needs_user card reason is the exact next action."},
              "wait_target":{"type":"string","description":"May match one park evidence target."},
              "done_evidence":{"type":"string","description":"Resolution evidence; the exact next action must be in done_when or a completed bound follow-up. Becomes the supervisor check."},
              "owner_drop_decision_id":{"type":"string","description":"Owner's manual 'Drop investigation finding <id>?' decision with reason."}
            }
          }
        }
      }
    },
    "rework_kind": {
      "type": "string",
      "enum": ["external_input", "substantive_new", "repeated_error", "low_roi_edge"],
      "description": "rework, optional: external_input (external review/conflict/owner input; skips 2-round stalled cap), substantive_new (prior gap fixed, new defect found; resets stalled cap), repeated_error/low_roi_edge (default when omitted; cap 2 stalled, 10 total)"
    },
    "note": {
      "type": "string",
      "description": "rework: what is missing, written to the worker; accepted and cancelled: one line of why"
    },
    "checks": {
      "type": "array",
      "maxItems": 6,
      "items": {
        "type": "object",
        "required": ["criterion", "met"],
        "additionalProperties": false,
        "properties": {
          "criterion": {"type": "string", "description": "one of the task's done_when"},
          "met": {"type": "boolean"},
          "evidence": {"type": "string", "description": "what shows it, or what is missing"}
        }
      },
      "description": "each done_when with whether it is met, and the evidence"
    },
    "reason": {
      "type": "string",
      "description": "needs_user: one sentence on what is to be decided"
    },
    "recommend": {
      "type": "string",
      "description": "needs_user: the option you recommend"
    }
  }
}
```
