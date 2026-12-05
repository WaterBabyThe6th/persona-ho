package toolcli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// schemaDoc 解析工具的 JSON Schema（InputSchema）以支持零硬编码的参数解析与 --help 渲染。
type schemaDoc struct {
	Type       string                `json:"type"`
	Properties map[string]schemaProp `json:"properties"`
	Required   []string              `json:"required"`
	Additional any                   `json:"additionalProperties"`
}

type schemaProp struct {
	Type        any         `json:"type"`
	Description string      `json:"description"`
	Enum        []any       `json:"enum"`
	Items       *schemaProp `json:"items"`
	Default     any         `json:"default"`
}

func (p schemaProp) primaryType() string {
	switch v := p.Type.(type) {
	case string:
		return v
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok && s != "null" {
				return s
			}
		}
	}
	return "string"
}

func parseSchemaDoc(raw json.RawMessage) schemaDoc {
	var doc schemaDoc
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &doc)
	}
	if doc.Properties == nil {
		doc.Properties = map[string]schemaProp{}
	}
	return doc
}

// toolRoute 描述一个工具在统一 CLI 中的分组与操作名。
type toolRoute struct {
	Group  string
	Action string
	Tool   proto.Tool
}

// routeTool 将扁平工具名按确定性规则映射到 `persona <group> <action>`。
// 零插件硬编码：任何 `<plugin>_<action>`（如 `release_merge_dev`、`mail_search`、`github_issues`）自动路由到 `<plugin> <action>`。
func routeTool(t proto.Tool) toolRoute {
	name := strings.TrimSpace(t.Name)
	group, action := splitToolRoute(name)
	return toolRoute{Group: group, Action: action, Tool: t}
}

func splitToolRoute(name string) (group, action string) {
	switch name {
	case "agents_list":
		return "agent", "list"
	case "agents_switch":
		return "agent", "switch-all"
	case "machines_list":
		return "machine", "list"
	case "conversations_list":
		return "chat", "list"
	case "conversations_switch":
		return "chat", "switch"
	case "repositories_list":
		return "repo", "list"
	case "report_to_supervisor":
		return "report", "send"
	case "file_transfer":
		return "file", "transfer"
	case "list_followups":
		return "schedule", "followups"
	case "cancel_followup":
		return "schedule", "cancel-followup"
	case "delete_routine":
		return "schedule", "delete-routine"
	case "model_profiles_list":
		return "model", "profiles"
	case "persona_settings":
		return "settings", "manage"
	case "concern_report":
		return "todo", "concern-report"
	case "list_places":
		return "place", "list"
	case "save_place":
		return "place", "save"
	case "watch_source":
		return "source", "watch"
	case "decision_record":
		return "decision", "record"
	case "decisions_query":
		return "decision", "query"
	}

	// 多段语义归一化前缀（其余任意 <prefix>_<rest> 走下方通用动态规则，支持零硬编码扩展）
	prefixMap := []struct {
		prefix string
		group  string
	}{
		{"personal_todo_", "todo"},
		{"conversation_", "chat"},
		{"repository_", "repo"},
		{"external_sources_", "source"},
	}
	for _, pm := range prefixMap {
		if strings.HasPrefix(name, pm.prefix) {
			rest := strings.TrimPrefix(name, pm.prefix)
			if pm.prefix == "personal_todo_" {
				rest = "personal-" + rest
			}
			return pm.group, strings.ReplaceAll(rest, "_", "-")
		}
	}

	if idx := strings.IndexByte(name, '_'); idx > 0 && idx < len(name)-1 {
		return name[:idx], strings.ReplaceAll(name[idx+1:], "_", "-")
	}
	return "core", strings.ReplaceAll(name, "_", "-")
}

// normalizeAction 统一 `-` 与 `_`，允许用户混用 `merge-dev` 或 `merge_dev`。
func normalizeAction(s string) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimSpace(s)), "_", "-")
}

// parseSchemaArgs 解析混合的 `--json '{...}'` / stdin `-` / `--<field> <val>` / `--<field>-file <path>` / `@<path>` 参数。
func parseSchemaArgs(tool proto.Tool, args []string, stdin io.Reader, lang i18n.Lang) (json.RawMessage, error) {
	doc := parseSchemaDoc(tool.InputSchema)
	merged := map[string]any{}

	// 建立 kebab-case 与 snake_case 到真实 schema 字段名的映射表。
	fieldByFlag := make(map[string]string, len(doc.Properties)*2)
	for prop := range doc.Properties {
		fieldByFlag[prop] = prop
		fieldByFlag[strings.ReplaceAll(prop, "_", "-")] = prop
	}
	allowExtra := doc.Additional != false && len(doc.Properties) == 0
	if b, ok := doc.Additional.(bool); ok && b {
		allowExtra = true
	}

	mergeJSON := func(raw []byte) error {
		if mistake := argsMistake(raw); mistake != "" {
			return fmt.Errorf("%s", mistake)
		}
		var obj map[string]any
		if err := json.Unmarshal(raw, &obj); err != nil {
			return err
		}
		for k, v := range obj {
			merged[k] = v
		}
		return nil
	}

	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "-" {
			b, err := readStdin(stdin)
			if err != nil {
				return nil, err
			}
			if err := mergeJSON(b); err != nil {
				return nil, err
			}
			continue
		}
		if a == "--json" {
			if i+1 >= len(args) {
				return nil, fmt.Errorf("%s", i18n.T(lang, "toolcli.err_flag_value", i18n.Args{"flag": "--json"}))
			}
			i++
			raw := []byte(args[i])
			if args[i] == "-" {
				b, err := readStdin(stdin)
				if err != nil {
					return nil, err
				}
				raw = b
			}
			if err := mergeJSON(raw); err != nil {
				return nil, err
			}
			continue
		}
		if strings.HasPrefix(a, "--json=") {
			if err := mergeJSON([]byte(strings.TrimPrefix(a, "--json="))); err != nil {
				return nil, err
			}
			continue
		}
		if !strings.HasPrefix(a, "--") {
			// 支持位置 JSON 对象（向后兼容 `persona call <tool> '{"k":"v"}'`）
			if strings.HasPrefix(strings.TrimSpace(a), "{") {
				if err := mergeJSON([]byte(a)); err != nil {
					return nil, err
				}
				continue
			}
			return nil, fmt.Errorf("%s", i18n.T(lang, "toolcli.err_unknown_flag", i18n.Args{"flag": a}))
		}

		rawFlag := strings.TrimPrefix(a, "--")
		flagName, eqVal, hasEq := strings.Cut(rawFlag, "=")

		// 支持 `--<field>-file <path>` 读取大文本文件
		fromFile := false
		if strings.HasSuffix(flagName, "-file") {
			candidate := strings.TrimSuffix(flagName, "-file")
			if _, ok := fieldByFlag[candidate]; ok || allowExtra {
				flagName = candidate
				fromFile = true
			}
		}

		// phone_clipboard_set --file <path> 兼容原有文件读入语义
		if tool.Name == "phone_clipboard_set" && flagName == "file" {
			if !hasEq {
				if i+1 >= len(args) {
					return nil, fmt.Errorf("%s", i18n.T(lang, "toolcli.err_flag_value", i18n.Args{"flag": "--file"}))
				}
				i++
				eqVal = args[i]
			}
			b, err := os.ReadFile(eqVal)
			if err != nil {
				return nil, fmt.Errorf("%s", i18n.T(lang, "toolcli.err_read_file", i18n.Args{"flag": "--file", "err": err.Error()}))
			}
			merged["text"] = string(b)
			continue
		}

		schemaKey, known := fieldByFlag[flagName]
		if !known {
			if !allowExtra {
				return nil, fmt.Errorf("%s", i18n.T(lang, "toolcli.err_unknown_flag", i18n.Args{"flag": "--" + flagName}))
			}
			schemaKey = strings.ReplaceAll(flagName, "-", "_")
		}
		prop := doc.Properties[schemaKey]
		ptype := prop.primaryType()

		var valStr string
		if ptype == "boolean" && !fromFile {
			if hasEq {
				valStr = eqVal
			} else if i+1 < len(args) && (args[i+1] == "true" || args[i+1] == "false") {
				i++
				valStr = args[i]
			} else {
				merged[schemaKey] = true
				continue
			}
		} else {
			if hasEq {
				valStr = eqVal
			} else {
				if i+1 >= len(args) {
					return nil, fmt.Errorf("%s", i18n.T(lang, "toolcli.err_flag_value", i18n.Args{"flag": "--" + rawFlag}))
				}
				i++
				valStr = args[i]
			}
		}

		if fromFile || (ptype == "string" && strings.HasPrefix(valStr, "@") && len(valStr) > 1) {
			path := valStr
			if !fromFile {
				path = strings.TrimPrefix(valStr, "@")
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return nil, fmt.Errorf("%s", i18n.T(lang, "toolcli.err_read_file", i18n.Args{"flag": "--" + flagName, "err": err.Error()}))
			}
			valStr = string(b)
		}

		typed, err := coerceSchemaValue("--"+flagName, ptype, prop, valStr, merged[schemaKey], lang)
		if err != nil {
			return nil, err
		}
		merged[schemaKey] = typed
	}

	// file_transfer 辅助：将相对路径解析为绝对路径，避免工作目录歧义
	if tool.Name == "file_transfer" {
		if p, ok := merged["path"].(string); ok && p != "" && !filepath.IsAbs(p) && !strings.HasPrefix(p, "~/") {
			if abs, err := filepath.Abs(p); err == nil {
				merged["path"] = abs
			}
		}
	}

	out, err := json.Marshal(merged)
	if err != nil {
		return nil, err
	}
	return out, nil
}

func coerceSchemaValue(flag, ptype string, prop schemaProp, raw string, existing any, lang i18n.Lang) (any, error) {
	switch ptype {
	case "boolean":
		switch strings.ToLower(strings.TrimSpace(raw)) {
		case "true", "1", "yes":
			return true, nil
		case "false", "0", "no":
			return false, nil
		default:
			return nil, fmt.Errorf("%s", i18n.T(lang, "toolcli.err_invalid_bool", i18n.Args{"flag": flag, "value": raw}))
		}
	case "integer":
		v, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
		if err != nil {
			return nil, fmt.Errorf("%s", i18n.T(lang, "toolcli.err_invalid_number", i18n.Args{"flag": flag, "value": raw}))
		}
		return v, nil
	case "number":
		v, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
		if err != nil {
			return nil, fmt.Errorf("%s", i18n.T(lang, "toolcli.err_invalid_number", i18n.Args{"flag": flag, "value": raw}))
		}
		return v, nil
	case "array":
		trimmed := strings.TrimSpace(raw)
		if strings.HasPrefix(trimmed, "[") {
			var arr []any
			if err := json.Unmarshal([]byte(trimmed), &arr); err != nil {
				return nil, fmt.Errorf("%s", i18n.T(lang, "toolcli.err_invalid_json_flag", i18n.Args{"flag": flag, "err": err.Error()}))
			}
			return arr, nil
		}
		itemType := "string"
		if prop.Items != nil {
			itemType = prop.Items.primaryType()
		}
		itemVal, err := coerceSchemaValue(flag, itemType, schemaProp{}, raw, nil, lang)
		if err != nil {
			return nil, err
		}
		prev, _ := existing.([]any)
		return append(prev, itemVal), nil
	case "object":
		var obj map[string]any
		if err := json.Unmarshal([]byte(raw), &obj); err != nil {
			return nil, fmt.Errorf("%s", i18n.T(lang, "toolcli.err_invalid_json_flag", i18n.Args{"flag": flag, "err": err.Error()}))
		}
		return obj, nil
	default:
		return raw, nil
	}
}

// renderToolHelp 直接基于服务端下发的本地化 Description 与 InputSchema 渲染单命令帮助文档。
func renderToolHelp(w io.Writer, cmdDisplay string, tool proto.Tool, lang i18n.Lang) {
	fmt.Fprintf(w, "%s (%s)\n", cmdDisplay, tool.Name)
	if desc := strings.TrimSpace(tool.Description); desc != "" {
		fmt.Fprintf(w, "\n%s\n", desc)
	}
	fmt.Fprintf(w, "\n%s\n\n%s\n",
		i18n.T(lang, "toolcli.help_action_usage", i18n.Args{"cmd": cmdDisplay}),
		i18n.T(lang, "toolcli.help_flags"))

	doc := parseSchemaDoc(tool.InputSchema)
	if len(doc.Properties) == 0 {
		fmt.Fprintln(w, i18n.T(lang, "toolcli.help_no_params"))
		return
	}
	keys := make([]string, 0, len(doc.Properties))
	for k := range doc.Properties {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	reqLabel := i18n.T(lang, "toolcli.help_required")
	for _, k := range keys {
		p := doc.Properties[k]
		flagName := "--" + strings.ReplaceAll(k, "_", "-")
		meta := p.primaryType()
		if slices.Contains(doc.Required, k) {
			meta += ", " + reqLabel
		}
		if len(p.Enum) > 0 {
			vals := make([]string, 0, len(p.Enum))
			for _, e := range p.Enum {
				vals = append(vals, fmt.Sprint(e))
			}
			meta += ", enum: " + strings.Join(vals, "|")
		}
		desc := oneLineSummary(p.Description, 120)
		if desc != "" {
			fmt.Fprintf(w, "  %-24s [%s] %s\n", flagName, meta, desc)
		} else {
			fmt.Fprintf(w, "  %-24s [%s]\n", flagName, meta)
		}
	}
}

func oneLineSummary(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	if idx := strings.IndexByte(s, '\n'); idx >= 0 {
		s = strings.TrimSpace(s[:idx])
	}
	runes := []rune(s)
	if len(runes) > maxRunes {
		return string(runes[:maxRunes-1]) + "…"
	}
	return s
}

// formatHumanOutput 在交互式 TTY 且未传 --json 时将结构化 JSON 结果渲染为更易读的排版。
func formatHumanOutput(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || (trimmed[0] != '{' && trimmed[0] != '[') {
		return raw
	}
	var buf bytes.Buffer
	if err := json.Indent(&buf, []byte(trimmed), "", "  "); err != nil {
		return raw
	}
	return buf.String()
}
