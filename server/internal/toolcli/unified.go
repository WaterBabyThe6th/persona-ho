package toolcli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"strings"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/nodeclient"
	"github.com/nwverse/persona/server/internal/proto"
)

type catalogReply struct {
	Tools    []proto.Tool `json:"tools"`
	Revision string       `json:"revision"`
	Caller   string       `json:"caller"`
	Session  string       `json:"session"`
	Error    string       `json:"error"`
	Kind     string       `json:"kind"`
}

// fetchCatalog 通过本地 node.sock 的 `cli.catalog` 获取当前内核认证身份可见的全部工具元数据（单测可替换）。
var fetchCatalog = func(ctx context.Context, operator bool) (catalogReply, error) {
	req := map[string]any{
		"kind":            "cli.catalog",
		"pane":            nodeclient.HookPane(os.Getenv),
		"codex_thread_id": os.Getenv("CODEX_THREAD_ID"),
	}
	if operator {
		req["operator"] = true
	}
	line, err := dial(ctx, req)
	if err != nil {
		return catalogReply{}, err
	}
	var rep catalogReply
	if err := json.Unmarshal(line, &rep); err != nil {
		return catalogReply{}, fmt.Errorf("bad catalog answer from Persona node: %w", err)
	}
	return rep, nil
}

// callWithOperator 向 node.sock 发送统一 `cli.call`（单测可复用既有 call 钩子）。
func invokeTool(ctx context.Context, name string, args any, operator bool) (proto.ToolResult, error) {
	if !operator {
		return call(ctx, name, args)
	}
	line, err := dial(ctx, map[string]any{
		"kind":            "cli.call",
		"name":            name,
		"args":            args,
		"operator":        true,
		"pane":            nodeclient.HookPane(os.Getenv),
		"codex_thread_id": os.Getenv("CODEX_THREAD_ID"),
	})
	if err != nil {
		return proto.ToolResult{}, err
	}
	var res proto.ToolResult
	if err := json.Unmarshal(line, &res); err != nil {
		return proto.ToolResult{}, fmt.Errorf("bad answer from the Persona node: %w", err)
	}
	return res, nil
}

func isStdoutTTY(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	fi, err := f.Stat()
	return err == nil && (fi.Mode()&os.ModeCharDevice) != 0
}

// RunUnified 是统一 `persona`（及 `personad cli`）入口：
// - 自动通过 `cli.catalog` 按当前内核身份自发现全部已授权工具（含动态插件如 `release_*`）；
// - 支持 `<group> <action> [--flag val ...] [--json '{...}' | -]`、顶层快捷 `report`、`call <exact>` 与 `auth login|status|logout`；
// - Agent / 非 TTY 默认 JSON 输出，交互式人类终端默认友好可读排版；
// - 退出码沿用 `0/1/2/3/4/5/6/130`（Ctrl-C 断连自动撤回手机确认卡）。
func RunUnified(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	lang := i18n.Terminal()

	// 解析前缀全局标志（--operator、--json、--format=json|text）
	operator := false
	format := ""
	rest := make([]string, 0, len(args))
	parsingGlobal := true
	for i := 0; i < len(args); i++ {
		a := args[i]
		if parsingGlobal {
			switch {
			case a == "--operator":
				operator = true
				continue
			case a == "--json":
				format = "json"
				continue
			case a == "--format" && i+1 < len(args):
				format = args[i+1]
				i++
				continue
			case strings.HasPrefix(a, "--format="):
				format = strings.TrimPrefix(a, "--format=")
				continue
			}
			if !strings.HasPrefix(a, "-") || a == "-h" || a == "--help" {
				parsingGlobal = false
			}
		}
		rest = append(rest, a)
	}
	// 也允许 --operator / --json 出现在尾部参数前（与子命令 flag 不冲突时提取，-- 之后原样保留）
	filtered := make([]string, 0, len(rest))
	for i := 0; i < len(rest); i++ {
		a := rest[i]
		if a == "--" {
			filtered = append(filtered, rest[i:]...)
			break
		}
		if a == "--operator" {
			operator = true
			continue
		}
		if a == "--format" && i+1 < len(rest) {
			format = rest[i+1]
			i++
			continue
		}
		if strings.HasPrefix(a, "--format=") {
			format = strings.TrimPrefix(a, "--format=")
			continue
		}
		filtered = append(filtered, a)
	}
	rest = filtered

	if format == "" {
		if isStdoutTTY(stdout) {
			format = "text"
		} else {
			format = "json"
		}
	}
	jsonOut := format == "json"
	out := failer{name: "persona", text: !jsonOut, stderr: stderr}
	if format != "json" && format != "text" {
		return out.fail(exitUsage, fmt.Sprintf("--format %s: json or text", format), 0)
	}

	// 内置特殊子命令：兼容旧入口与 auth
	if len(rest) > 0 {
		switch rest[0] {
		case "auth":
			return runAuth(ctx, rest[1:], jsonOut, stdout, stderr)
		case "tool":
			return Main(ctx, rest[1:], stdin, stdout, stderr)
		case "secret_store":
			return Main(ctx, rest, stdin, stdout, stderr)
		}
	}

	// 顶层 help / tools / 无参数：向节点拉取当前身份授权目录并分组展示
	if len(rest) == 0 || rest[0] == "help" || rest[0] == "tools" || rest[0] == "-h" || rest[0] == "--help" {
		cat, code := loadCatalog(ctx, operator, out)
		if code != exitOK {
			return code
		}
		if jsonOut && len(rest) > 0 && rest[0] == "tools" {
			enc := json.NewEncoder(stdout)
			enc.SetEscapeHTML(false)
			_ = enc.Encode(cat)
			return exitOK
		}
		renderTopHelp(stdout, cat, lang)
		return exitOK
	}

	// 精确直调：`persona call <exact_tool_name> [flags | --json | -]`
	if rest[0] == "call" {
		if len(rest) < 2 || rest[1] == "-h" || rest[1] == "--help" {
			return out.fail(exitUsage, i18n.T(lang, "toolcli.help_builtin_call"), 0)
		}
		toolName := rest[1]
		callArgs := rest[2:]
		cat, code := loadCatalog(ctx, operator, out)
		if code != exitOK {
			return code
		}
		var matched proto.Tool
		found := false
		for _, t := range cat.Tools {
			if t.Name == toolName {
				matched, found = t, true
				break
			}
		}
		if !found {
			// 允许继续传给服务端做最终错误裁决（若调用 --help 则直接报未知）
			if slices.Contains(callArgs, "-h") || slices.Contains(callArgs, "--help") {
				return out.fail(exitUsage, i18n.T(lang, "toolcli.err_unknown_group", i18n.Args{"name": toolName}), 0)
			}
			matched = proto.Tool{Name: toolName}
		}
		return execUnifiedTool(ctx, matched, "call "+toolName, callArgs, operator, jsonOut, stdin, stdout, stderr, lang)
	}

	// 顶层高频快捷方式：`persona report [...]` -> `report_to_supervisor`
	if rest[0] == "report" {
		cat, code := loadCatalog(ctx, operator, out)
		if code != exitOK {
			return code
		}
		var target proto.Tool
		for _, t := range cat.Tools {
			if t.Name == "report_to_supervisor" {
				target = t
				break
			}
		}
		if target.Name == "" {
			return out.fail(exitUnavailable, i18n.T(lang, "toolcli.err_unknown_group", i18n.Args{"name": "report"}), 0)
		}
		reportArgs := expandReportShortcutArgs(rest[1:])
		return execUnifiedTool(ctx, target, "report", reportArgs, operator, jsonOut, stdin, stdout, stderr, lang)
	}

	// 通用 Schema-Driven 路由：`<group> [<action>] [args...]`
	cat, code := loadCatalog(ctx, operator, out)
	if code != exitOK {
		return code
	}
	routes := buildRouteIndex(cat.Tools)
	first := normalizeAction(rest[0])

	// 1. 若第一词本身就是精确工具名（如 `persona release_status`）直接执行
	for _, t := range cat.Tools {
		if t.Name == rest[0] {
			return execUnifiedTool(ctx, t, t.Name, rest[1:], operator, jsonOut, stdin, stdout, stderr, lang)
		}
	}

	// 2. 查找分组
	groupRoutes, hasGroup := routes[first]
	if !hasGroup {
		return out.fail(exitUsage, i18n.T(lang, "toolcli.err_unknown_group", i18n.Args{"name": rest[0]}), 0)
	}

	// 仅输入分组名或 `<group> --help`：打印该分组下所有可见命令
	if len(rest) == 1 || rest[1] == "-h" || rest[1] == "--help" || rest[1] == "help" {
		renderGroupHelp(stdout, first, groupRoutes, lang)
		return exitOK
	}

	// 查找操作名（自动兼容 `-` 与 `_`）
	wantAction := normalizeAction(rest[1])
	for _, r := range groupRoutes {
		if normalizeAction(r.Action) == wantAction {
			return execUnifiedTool(ctx, r.Tool, first+" "+r.Action, rest[2:], operator, jsonOut, stdin, stdout, stderr, lang)
		}
	}

	// 若该分组只有 1 个工具（如 `persona settings --action list`），允许省略 action 直接传 flag
	if len(groupRoutes) == 1 && strings.HasPrefix(rest[1], "-") {
		return execUnifiedTool(ctx, groupRoutes[0].Tool, first, rest[1:], operator, jsonOut, stdin, stdout, stderr, lang)
	}

	return out.fail(exitUsage, i18n.T(lang, "toolcli.err_unknown_action", i18n.Args{"group": first, "action": rest[1]}), 0)
}

func loadCatalog(ctx context.Context, operator bool, out failer) (catalogReply, int) {
	catCtx, stop := context.WithTimeout(ctx, readTimeout)
	defer stop()
	cat, err := fetchCatalog(catCtx, operator)
	if err != nil {
		return catalogReply{}, out.unreachable(catCtx, err)
	}
	if cat.Error != "" {
		code := exitUnavailable
		if c, ok := byKind[cat.Kind]; ok {
			code = c
		}
		return catalogReply{}, out.fail(code, cat.Error, 0)
	}
	return cat, exitOK
}

func buildRouteIndex(tools []proto.Tool) map[string][]toolRoute {
	groups := map[string][]toolRoute{}
	for _, t := range tools {
		r := routeTool(t)
		groups[r.Group] = append(groups[r.Group], r)
	}
	for g := range groups {
		sort.Slice(groups[g], func(i, j int) bool {
			return groups[g][i].Action < groups[g][j].Action
		})
	}
	return groups
}

func renderTopHelp(w io.Writer, cat catalogReply, lang i18n.Lang) {
	caller := cat.Caller
	if caller == "" {
		caller = "unknown"
	}
	fmt.Fprintln(w, i18n.T(lang, "toolcli.help_header", i18n.Args{"caller": caller}))
	fmt.Fprintln(w, i18n.T(lang, "toolcli.help_usage"))
	fmt.Fprintln(w)
	fmt.Fprintln(w, i18n.T(lang, "toolcli.help_builtins"))
	fmt.Fprintln(w, i18n.T(lang, "toolcli.help_builtin_help"))
	fmt.Fprintln(w, i18n.T(lang, "toolcli.help_builtin_call"))
	fmt.Fprintln(w, i18n.T(lang, "toolcli.help_builtin_report"))
	fmt.Fprintln(w, i18n.T(lang, "toolcli.help_builtin_auth"))
	fmt.Fprintln(w)
	routes := buildRouteIndex(cat.Tools)
	if len(routes) == 0 {
		fmt.Fprintln(w, i18n.T(lang, "toolcli.err_no_tools"))
		return
	}
	fmt.Fprintln(w, i18n.T(lang, "toolcli.help_groups"))
	names := make([]string, 0, len(routes))
	for g := range routes {
		names = append(names, g)
	}
	sort.Strings(names)
	for _, g := range names {
		actions := make([]string, 0, len(routes[g]))
		for _, r := range routes[g] {
			actions = append(actions, r.Action)
		}
		summary := strings.Join(actions, ", ")
		if len(summary) > 84 {
			summary = summary[:81] + "..."
		}
		fmt.Fprintf(w, "  %-14s (%d) %s\n", g, len(routes[g]), summary)
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, i18n.T(lang, "toolcli.help_tip"))
}

func renderGroupHelp(w io.Writer, group string, list []toolRoute, lang i18n.Lang) {
	fmt.Fprintln(w, i18n.T(lang, "toolcli.help_group_header", i18n.Args{"group": group}))
	for _, r := range list {
		desc := oneLineSummary(r.Tool.Description, 90)
		fmt.Fprintf(w, "  %-22s %s\n", r.Action, desc)
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, i18n.T(lang, "toolcli.help_tip"))
}

func execUnifiedTool(
	ctx context.Context,
	tool proto.Tool,
	cmdDisplay string,
	args []string,
	operator bool,
	jsonOut bool,
	stdin io.Reader,
	stdout, stderr io.Writer,
	lang i18n.Lang,
) int {
	if slices.Contains(args, "-h") || slices.Contains(args, "--help") {
		renderToolHelp(stdout, cmdDisplay, tool, lang)
		return exitOK
	}
	out := failer{name: "persona " + cmdDisplay, text: !jsonOut, stderr: stderr}
	// 提取可能跟在参数里的 --json（不带值时表示输出格式，带值时交由 parseSchemaArgs 解析为 JSON payload）
	cleanArgs := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		if args[i] == "--json" {
			// 若后面没有参数，或者下一个参数是另一个 --flag（非 `-` 且非 `{...}`），视为输出格式切换
			if i+1 >= len(args) || (strings.HasPrefix(args[i+1], "--") && args[i+1] != "-") {
				jsonOut = true
				out.text = false
				continue
			}
		}
		cleanArgs = append(cleanArgs, args[i])
	}
	toolArgs, err := parseSchemaArgs(tool, cleanArgs, stdin, lang)
	if err != nil {
		return out.fail(exitUsage, err.Error(), 0)
	}
	wait, read := deadline(tool.Name)
	callCtx, stop := context.WithTimeout(ctx, wait)
	defer stop()
	res, err := invokeTool(callCtx, tool.Name, toolArgs, operator)
	if err != nil {
		if timedOut(callCtx, err) {
			return out.fail(exitUnavailable, noAnswer(tool.Name, wait, read), 0)
		}
		return out.unreachable(callCtx, err)
	}
	text := firstText(res)
	if res.IsError {
		code, retry := classify(res)
		return out.fail(code, text, retry)
	}
	if !jsonOut {
		fmt.Fprintln(stdout, formatHumanOutput(text))
	} else {
		fmt.Fprintln(stdout, text)
	}
	return exitOK
}

// expandReportShortcutArgs 将高频位置参数形式 `persona report <progress|done|blocked|question> [text] [flags...]`
// 展开为标准 `--kind <kind> [--text <text>] [flags...]`，同时保持原生 `--kind`/`--text`/`--json` 写法完全兼容。
func expandReportShortcutArgs(args []string) []string {
	if len(args) == 0 {
		return args
	}
	switch args[0] {
	case "progress", "done", "blocked", "question":
		out := make([]string, 0, len(args)+3)
		out = append(out, "--kind", args[0])
		rest := args[1:]
		if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
			out = append(out, "--text", rest[0])
			rest = rest[1:]
		}
		out = append(out, rest...)
		return out
	default:
		return args
	}
}
