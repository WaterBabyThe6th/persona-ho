package toolriskadapt

import "github.com/nwverse/persona/server/internal/toolrisk"

// BuiltinTool is the class of the built-in MCP tool name (server/internal/prompts/mcp/<scene>/<name>.md), unknown for
// a name that is none. A tool that does several things has the class of the riskiest. Every built-in tool is in the
// table, and every name in it is a tool (TestEveryBuiltinToolHasAClass).
func BuiltinTool(name string) toolrisk.Class {
	if c, ok := builtinTools[name]; ok {
		return c
	}
	return toolrisk.ClassUnknown()
}

// The classes, by short names for the tables.
var (
	readOnly     = toolrisk.ClassReadOnly()
	localWrite   = toolrisk.ClassLocalWrite()
	unknown      = toolrisk.ClassUnknown()
	outward      = toolrisk.ClassOutward()
	money        = toolrisk.ClassMoney()
	irreversible = toolrisk.ClassIrreversible()
	identityOnly = toolrisk.ClassIdentityOnly()
)

// builtinTools is every built-in MCP tool's class, by its mcp/ directory. Messages and work between Persona's own
// conversations, Agents and the owner's computers are local_write; outward is reserved for what reaches people outside
// Persona in the owner's name. Where the right class was unclear, the riskier one is chosen and the line says why.
var builtinTools = map[string]toolrisk.Class{
	// agents/
	"a2a_cancel":             localWrite,
	"a2a_get":                readOnly,
	"a2a_read":               readOnly,
	"a2a_report":             localWrite,
	"a2a_send":               localWrite,
	"a2a_sessions":           readOnly,
	"agent_archive":          irreversible, // with close it closes the Agent and its tab: an irreversible card (agent_archive_tools.go)
	"agent_autoname_receipt": readOnly,
	"agent_autoname":         localWrite,
	"agent_interrupt":        localWrite,
	"agent_modes":            identityOnly, // changes an Agent's permission mode: an owner action card (agent_modes.go)
	"agent_read":             readOnly,
	"agent_send":             localWrite,
	"agent_start":            identityOnly, // secret_env hands the owner's secrets over on the secret handoff card, as secret_run
	"agent_supervise":        localWrite,
	"agent_masks":            readOnly,   // lists or inspects configured agent masks
	"agent_switch":           localWrite, // moves Agents the owner named; the default launcher (money) is unchanged
	"agent_transfer":         localWrite,
	"agent_unarchive":        localWrite,
	"agents_list":            readOnly,
	"agents_switch":          localWrite, // as agent_switch
	"ask_escalate":           localWrite,
	"direction_name":         localWrite,
	"interaction_answer":     localWrite, // answers only cards routed to a supervisor; owner-only cards are refused
	"leader_progress":        localWrite,
	"machine_redeploy":       localWrite,
	"machines_list":          readOnly,
	"task_decided":           localWrite,
	"task_plan_withdraw":     localWrite,
	"task_plan":              localWrite,
	"task_retry":             localWrite,
	"task_review":            localWrite,
	"task_scope":             localWrite,
	"task_spawn":             localWrite,
	"task_start_keys":        unknown, // types into a raw shell, which can do anything
	"task_start_screen":      readOnly,

	// assistant/
	"ask_user_withdraw":        localWrite,
	"ask_user":                 localWrite,
	"conversation_archive":     localWrite,
	"conversation_new":         localWrite,
	"conversation_read":        readOnly,
	"conversation_rename":      localWrite,
	"conversation_send":        localWrite,
	"conversation_tags_set":    localWrite,
	"conversation_unarchive":   localWrite,
	"conversations_list":       readOnly,
	"conversations_switch":     localWrite, // as agent_switch
	"external_sources_read":    readOnly,
	"external_sources_write":   identityOnly, // changes Persona's own Inbox routing settings, as persona_settings does
	"launcher_import":          identityOnly, // adds launchers to Persona's own settings, as persona_settings does
	"model_probe":              money,        // sends paid requests to a model provider
	"model_profile_capture":    money,        // a model_profiles setting (proto.SettingDecisionClass: money)
	"model_profile_clear":      irreversible, // as its owner action card (owner_action_cards.go)
	"model_profile_deactivate": money,        // as its owner action card
	"model_profile_get":        readOnly,
	"model_profile_rollback":   money, // as its owner action card
	"model_profile_switch":     money, // as its owner action card
	"model_profiles_list":      readOnly,
	"notify_user":              localWrite,
	"owner_action_prepare":     identityOnly, // an owner action proposal: only the owner approves it
	"page":                     localWrite,
	"persona_settings":         identityOnly,
	"repositories_list":        readOnly,
	"repository_get":           readOnly,
	"secret_run":               identityOnly,
	"supervision_finish":       localWrite,
	"urgent_call":              localWrite, // rings the owner, no one else
	"view_get":                 readOnly,
	"view_show":                localWrite,
	"view_update":              localWrite,
	"watch_source":             localWrite, // manages Persona's own Inbox watch rules with verified consent or phone confirmation

	// bot/
	"bot_group_reply": outward,

	// browser/
	"browser_fetch_download": localWrite,
	"browser_look":           readOnly,
	"browser_run":            unknown, // drives a browser signed in as the owner: it can do anything there

	// cloud/
	"cloud_host_action": irreversible, // its host's actions include hard resets and custom ones that cannot be undone
	"cloud_hosts":       readOnly,

	// computer/
	"computer_run":   identityOnly, // drives any app on the owner's Mac; its confirmations are in_person cards (computer_lcu.go)
	"computer_state": readOnly,

	// dispatch/
	"dispatch_read":  readOnly,
	"dispatch_start": localWrite,

	// entries/
	"decision_record": localWrite,
	"decisions_query": readOnly,
	"rulebook_read":   readOnly,

	// files/
	"file_transfer": localWrite, // overwrite replaces files on the owner's own computer, as an Agent's Write does (no card)

	// github/
	"github_checks":  readOnly,
	"github_comment": outward,
	"github_diff":    readOnly,
	"github_read":    readOnly,
	"github_review":  outward,
	"github_search":  readOnly,

	// health/
	"health_intake":   irreversible, // its delete removes a logged entry for good, as todo_delete
	"health_strength": localWrite,

	// imessage/
	"imessage_chats":        readOnly,
	"imessage_inbox_things": readOnly,
	"imessage_read":         readOnly,
	"imessage_search":       readOnly,

	// inbox/
	"inbox_draft":   localWrite, // waits for the owner to send it
	"inbox_folders": readOnly,
	"inbox_move":    localWrite,
	"inbox_post":    localWrite, // a row in the owner's own Inbox; nothing leaves Persona
	"inbox_replay":  localWrite,
	"inbox_suggest": localWrite, // nothing goes out until the owner confirms it
	"message_send":  outward,

	// iphone/
	"iphone_do":     unknown, // drives any app on the owner's iPhone
	"iphone_look":   readOnly,
	"iphone_status": readOnly,

	// kb/
	"kb_agent_read":     readOnly,
	"kb_agent_search":   readOnly,
	"kb_folder_read":    readOnly,
	"kb_folder_search":  readOnly,
	"kb_get":            readOnly,
	"kb_history_plan":   localWrite,
	"kb_history_resume": localWrite,
	"kb_history_status": readOnly,
	"kb_history_stop":   localWrite,
	"kb_list":           readOnly,
	"kb_search":         readOnly,
	"kb_update":         localWrite,

	// larkcli/
	"larkcli_chats":    readOnly,
	"larkcli_messages": readOnly,
	"larkcli_search":   readOnly,

	// leader/
	"leader_task_plan":   localWrite,
	"leader_task_review": localWrite,

	// mail/
	"mail_accounts":        readOnly,
	"mail_move":            irreversible, // as the write gate classes its verb, move (proto.ConnectorVerbDecisionClass)
	"mail_read":            readOnly,
	"mail_save_attachment": localWrite,
	"mail_search":          readOnly,
	"mail_send":            outward,

	// meeting/
	"meeting_earlier":        readOnly,
	"meeting_highlights_set": localWrite,
	"meeting_lines":          readOnly,
	"meeting_photo_note":     localWrite,
	"meeting_topics_set":     localWrite,

	// messaging/
	"lark_image": readOnly,

	// orca/
	"orca_bot_list": readOnly,
	"orca_bot_read": readOnly,
	"orca_bot_send": localWrite, // to an agent on the owner's own computer, as agent_send

	// personal-todos/
	"personal_todo_complete": localWrite,
	"personal_todo_create":   localWrite,
	"personal_todo_delegate": localWrite,
	"personal_todo_list":     readOnly,
	"personal_todo_update":   localWrite,

	// phone/
	"phone_write_queue_cancel": localWrite,
	"phone_write_queue_list":   readOnly,

	// places/
	"list_places": readOnly,
	"save_place":  localWrite,

	// release/
	"release_deploy":    irreversible, // deploys and restarts the service via detached release runner
	"release_merge_dev": irreversible, // merges a feature branch into the integration branch
	"release_preflight": readOnly,     // read-only preflight checks
	"release_rollback":  irreversible, // rolls back the service to a backup release
	"release_status":    readOnly,     // read-only release repository and job status

	// repositories/
	"repository_add": localWrite,

	// resource/
	"resource_acquire": localWrite,
	"resource_cancel":  localWrite,
	"resource_get":     readOnly,
	"resource_release": localWrite,
	"resource_renew":   localWrite,
	"resource_status":  readOnly,

	// schedule/
	"cancel_followup":    irreversible, // deletes the scheduled task for good, in the same code as delete_routine
	"delete_routine":     irreversible, // deletes the routine and its approved run_if check for good; the delete verb's card is irreversible
	"list_followups":     readOnly,
	"schedule_followup":  localWrite,
	"schedule_routine":   localWrite, // a run_if command is approved on its own card (schedule_check.go) before it is stored
	"schedule_run_quiet": localWrite,
	"schedule_state_set": localWrite,

	// skills/
	"skill_import": irreversible, // as its card (skill_import_tool.go)

	// space/
	"space_state_update": localWrite,

	// subscriptions/
	"connector_inbox_things": readOnly,
	"subscription_dry_run":   readOnly,
	"subscription_get":       readOnly,
	"subscription_list":      readOnly,
	"subscription_run":       localWrite,
	"subscription_save":      irreversible, // delete (with delete_data) asks an irreversible card (subscription_tools.go)
	"subscription_sources":   readOnly,

	// supervisor/
	"report_to_supervisor": localWrite,

	// task/
	"task_complete":     localWrite,
	"task_create":       localWrite,
	"task_decisions":    localWrite,
	"task_delete":       irreversible, // as todo_delete
	"task_external_run": localWrite,
	"task_gates":        localWrite,
	"task_get":          readOnly,
	"task_links":        localWrite,
	"task_list":         readOnly,
	"task_reopen":       localWrite,
	"task_update":       localWrite,

	// task-workspace/
	"workspace_attention_prefs": localWrite, // reads, or changes a setting on the owner's own confirmation card
	"workspace_decision_groups": readOnly,
	"workspace_decisions_batch": localWrite, // submits answers the owner chose
	"workspace_directions":      localWrite, // reads, or changes a direction's notes on the owner's own confirmation card
	"workspace_hierarchy_get":   readOnly,
	"workspace_hierarchy_set":   localWrite,
	"workspace_merge":           localWrite,
	"workspace_merge_train":     readOnly,
	"workspace_profiles":        localWrite, // reads, or changes the naming rules on the owner's own confirmation card
	"workspace_reorganize":      localWrite,
	"workspace_repositories":    localWrite, // reads, or saves a repository on the owner's own confirmation card
	"workspace_retitle":         localWrite,
	"workspace_split":           localWrite,
	"workspace_task_trace":      readOnly,
	"workspace_write_conflicts": readOnly,

	// todo/
	"concern_report":            localWrite,
	"todo_bind_thread":          localWrite,
	"todo_complete":             localWrite,
	"todo_create":               localWrite,
	"todo_decision_add":         localWrite,
	"todo_decisions":            readOnly,
	"todo_delete":               irreversible,
	"todo_external_run":         localWrite,
	"todo_get":                  readOnly,
	"todo_list":                 readOnly,
	"todo_merge":                localWrite,
	"todo_reopen":               localWrite,
	"todo_repositories_get":     readOnly,
	"todo_repositories_set":     localWrite,
	"todo_repository_links_add": localWrite,
	"todo_repository_links_set": localWrite,
	"todo_split":                localWrite,
	"todo_update":               localWrite,
	"todo_workspace":            irreversible, // its cleanup can discard unsaved work and delete branches

	// voice/
	"ask_persona":           localWrite,
	"delegate_task":         localWrite,
	"list_agents":           readOnly,
	"meeting_delegate_task": localWrite,
	"search_knowledge":      readOnly,
	"send_to_agent":         localWrite,
}
