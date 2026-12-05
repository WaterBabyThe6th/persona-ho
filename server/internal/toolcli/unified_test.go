package toolcli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func sampleUnifiedCatalog() catalogReply {
	return catalogReply{
		Caller:   "agent",
		Session:  "agy-test-01",
		Revision: "rev-1",
		Tools: []proto.Tool{
			{
				Name:        "agents_list",
				Description: "List all active Agents",
				InputSchema: json.RawMessage(`{"type":"object","properties":{"limit":{"type":"integer","description":"Max items"},"all":{"type":"boolean"}}}`),
			},
			{
				Name:        "report_to_supervisor",
				Description: "Report task progress or completion",
				InputSchema: json.RawMessage(`{"type":"object","required":["kind","text"],"properties":{"kind":{"type":"string","enum":["progress","done","blocked","question"]},"text":{"type":"string","description":"Report body"},"evidence":{"type":"array","items":{"type":"string"}}}}`),
			},
			{
				Name:        "task_plan",
				Description: "Delegate child tasks",
				InputSchema: json.RawMessage(`{"type":"object","properties":{"tasks":{"type":"array","items":{"type":"object"}}}}`),
			},
			{
				Name:        "todo_decisions",
				Description: "Read settled decisions on current todo",
				InputSchema: json.RawMessage(`{"type":"object","properties":{}}`),
			},
			{
				Name:        "release_status",
				Description: "Read current release status",
				InputSchema: json.RawMessage(`{"type":"object","properties":{}}`),
			},
			{
				Name:        "release_merge_dev",
				Description: "Controlled merge into dev with owner confirmation",
				InputSchema: json.RawMessage(`{"type":"object","required":["branch","expected_head","summary"],"properties":{"branch":{"type":"string"},"expected_head":{"type":"string"},"summary":{"type":"string"}}}`),
			},
			{
				Name:        "acme_widget_run",
				Description: "Dynamic third-party plugin command",
				InputSchema: json.RawMessage(`{"type":"object","properties":{"dry_run":{"type":"boolean"},"count":{"type":"integer"}}}`),
			},
			{
				Name:        "phone_clipboard_set",
				Description: "Set phone clipboard",
				InputSchema: json.RawMessage(`{"type":"object","properties":{"text":{"type":"string"}}}`),
			},
		},
	}
}

func TestUnifiedCLIRoutingAndDynamicPlugins(t *testing.T) {
	origFetch := fetchCatalog
	origCall := call
	t.Cleanup(func() {
		fetchCatalog = origFetch
		call = origCall
	})

	cat := sampleUnifiedCatalog()
	fetchCatalog = func(_ context.Context, _ bool) (catalogReply, error) {
		return cat, nil
	}

	var gotName string
	var gotArgs map[string]any
	call = func(_ context.Context, name string, args any) (proto.ToolResult, error) {
		gotName = name
		b, _ := json.Marshal(args)
		gotArgs = nil
		_ = json.Unmarshal(b, &gotArgs)
		return proto.TextResult(`{"ok":true,"tool":"`+name+`"}`, false), nil
	}

	run := func(args ...string) (int, string, string) {
		t.Helper()
		var out, errBuf bytes.Buffer
		code := RunUnified(context.Background(), args, strings.NewReader(""), &out, &errBuf)
		return code, out.String(), errBuf.String()
	}

	// 1. Top-level help lists dynamic release & acme groups
	code, out, errOut := run("help")
	if code != exitOK || errOut != "" {
		t.Fatalf("help: code=%d err=%q", code, errOut)
	}
	for _, want := range []string{"agent", "report", "task", "todo", "release", "acme"} {
		if !strings.Contains(out, want) {
			t.Fatalf("help missing group %q:\n%s", want, out)
		}
	}

	// 2. Group help (`persona release --help`)
	code, out, _ = run("release", "--help")
	if code != exitOK || !strings.Contains(out, "merge-dev") || !strings.Contains(out, "status") {
		t.Fatalf("release --help: code=%d out=%s", code, out)
	}

	// 3. Action help (`persona release merge-dev --help`) renders schema flags & required
	code, out, _ = run("release", "merge-dev", "--help")
	if code != exitOK || !strings.Contains(out, "--expected-head") || !strings.Contains(out, "--branch") {
		t.Fatalf("release merge-dev --help: code=%d out=%s", code, out)
	}

	// 4. Schema-driven flags with kebab-case -> snake_case conversion on dynamic release plugin
	code, out, errOut = run("release", "merge-dev", "--branch", "feat/x", "--expected-head", "abcdef1", "--summary", "test merge")
	if code != exitOK || gotName != "release_merge_dev" || gotArgs["expected_head"] != "abcdef1" || gotArgs["branch"] != "feat/x" {
		t.Fatalf("release merge-dev: code=%d err=%q name=%q args=%v out=%q", code, errOut, gotName, gotArgs, out)
	}

	// 5. Zero-hardcode arbitrary third-party plugin (`acme_widget_run` -> `persona acme widget-run`)
	code, _, errOut = run("acme", "widget-run", "--dry-run", "--count", "3")
	if code != exitOK || gotName != "acme_widget_run" || gotArgs["dry_run"] != true || gotArgs["count"] != float64(3) {
		t.Fatalf("acme widget-run: code=%d err=%q name=%q args=%v", code, errOut, gotName, gotArgs)
	}

	// 6. Top-level `report` shortcut with array flags & enum
	code, _, errOut = run("report", "--kind", "done", "--text", "all green", "--evidence", "ev1", "--evidence", "ev2")
	if code != exitOK || gotName != "report_to_supervisor" || gotArgs["kind"] != "done" {
		t.Fatalf("report: code=%d err=%q name=%q args=%v", code, errOut, gotName, gotArgs)
	}
	ev, _ := gotArgs["evidence"].([]any)
	if len(ev) != 2 || ev[0] != "ev1" || ev[1] != "ev2" {
		t.Fatalf("report evidence = %#v", gotArgs["evidence"])
	}

	// 7. Mixed `--json` + flag override + `@file`
	noteFile := filepath.Join(t.TempDir(), "body.txt")
	if err := os.WriteFile(noteFile, []byte("from-file-content"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, errOut = run("report", "--json", `{"kind":"progress","text":"old"}`, "--text", "@"+noteFile)
	if code != exitOK || gotArgs["kind"] != "progress" || gotArgs["text"] != "from-file-content" {
		t.Fatalf("mixed json+@file: code=%d err=%q args=%v", code, errOut, gotArgs)
	}

	// 8. `phone_clipboard_set --file` compatibility
	code, _, errOut = run("phone", "clipboard-set", "--file", noteFile)
	if code != exitOK || gotName != "phone_clipboard_set" || gotArgs["text"] != "from-file-content" {
		t.Fatalf("clipboard --file: code=%d err=%q name=%q args=%v", code, errOut, gotName, gotArgs)
	}

	// 9. Exact `call <tool>` fallback + stdin `-`
	var outBuf, errBuf bytes.Buffer
	code = RunUnified(context.Background(), []string{"call", "task_plan", "-"}, strings.NewReader(`{"tasks":[{"title":"a"}]}`), &outBuf, &errBuf)
	if code != exitOK || gotName != "task_plan" {
		t.Fatalf("call task_plan -: code=%d err=%q name=%q", code, errBuf.String(), gotName)
	}

	// 10. Unknown flag fails cleanly with exitUsage (2)
	code, _, errOut = run("agent", "list", "--nonexistent", "1")
	if code != exitUsage || !strings.Contains(errOut, "usage") {
		t.Fatalf("unknown flag: code=%d err=%q", code, errOut)
	}
}

func TestUnifiedCLIAuthCommandsAndCtrlC(t *testing.T) {
	origDial := dial
	t.Cleanup(func() { dial = origDial })

	var lastKind string
	dial = func(ctx context.Context, req any) ([]byte, error) {
		m := req.(map[string]any)
		lastKind, _ = m["kind"].(string)
		switch lastKind {
		case "operator.auth.login":
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return json.Marshal(map[string]any{
				"ok": true, "lease_id": "opl_123", "sid": 42, "tty": "/dev/pts/1", "expires_at": "2026-12-05T23:00:00Z",
			})
		case "operator.auth.status":
			return json.Marshal(map[string]any{
				"authenticated": true, "lease_id": "opl_123", "sid": 42, "tty": "/dev/pts/1", "remaining_seconds": 1500, "expires_at": "2026-12-05T23:00:00Z",
			})
		case "operator.auth.logout":
			return json.Marshal(map[string]any{"ok": true, "revoked": true})
		}
		return nil, context.Canceled
	}

	var out, errBuf bytes.Buffer
	if code := RunUnified(context.Background(), []string{"auth", "login", "--ttl", "15m"}, strings.NewReader(""), &out, &errBuf); code != exitOK || !strings.Contains(out.String(), "opl_123") {
		t.Fatalf("auth login: code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}
	out.Reset()
	if code := RunUnified(context.Background(), []string{"auth", "status"}, strings.NewReader(""), &out, &errBuf); code != exitOK || !strings.Contains(out.String(), `"authenticated":true`) {
		t.Fatalf("auth status: code=%d out=%q", code, out.String())
	}
	out.Reset()
	if code := RunUnified(context.Background(), []string{"auth", "logout"}, strings.NewReader(""), &out, &errBuf); code != exitOK || !strings.Contains(out.String(), `"revoked":true`) {
		t.Fatalf("auth logout: code=%d out=%q", code, out.String())
	}

	// Ctrl-C 中断应返回 exitInterrupted (130)
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	out.Reset()
	errBuf.Reset()
	if code := RunUnified(cctx, []string{"auth", "login"}, strings.NewReader(""), &out, &errBuf); code != exitInterrupted {
		t.Fatalf("cancelled auth login: code=%d want %d (err=%q)", code, exitInterrupted, errBuf.String())
	}
}

func TestExpandReportShortcutArgs(t *testing.T) {
	got := expandReportShortcutArgs([]string{"progress", "building", "--step", "1", "--steps", "3"})
	want := []string{"--kind", "progress", "--text", "building", "--step", "1", "--steps", "3"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("expand positional = %v, want %v", got, want)
	}
	flagsOnly := expandReportShortcutArgs([]string{"--kind", "done", "--text", "ok"})
	if strings.Join(flagsOnly, "|") != "--kind|done|--text|ok" {
		t.Fatalf("expand flag-only = %v, want unchanged", flagsOnly)
	}
}
