Open a chat; returns ID/preset. Reports via conversation_send (failure/silence notifies once). Respect read-only refusals.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": [
    "text"
  ],
  "properties": {
    "text": {
      "type": "string",
      "description": "Self-contained first message"
    },
    "machine_id": {
      "type": "string",
      "description": "Target computer"
    },
    "tags": {
      "type": "array",
      "items": {
        "type": "string"
      },
      "description": "If asked (<=10, <=32 chars)"
    },
    "tier": {
      "type": "string",
      "description": "Active preset (unknown refused)"
    },
    "mask": {
      "type": "string",
      "description": "Mask id (agent_masks)"
    },
    "pin": {
      "type": "boolean",
      "description": "Ask to pin after first turn"
    },
    "quote": {
      "type": "string",
      "description": "“latest”, message ID, or owner quote"
    }
  }
}
```
