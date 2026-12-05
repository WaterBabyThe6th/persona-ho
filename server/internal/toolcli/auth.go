package toolcli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/osproc"
	"github.com/nwverse/persona/server/internal/proto"
)

// runAuth 处理 `persona auth login [--ttl 30m] | status | logout`。
// 纯内存 Phone-Approved Operator Lease，绑定当前终端会话 SID + SO_PEERCRED，零磁盘持久化。
func runAuth(ctx context.Context, args []string, jsonOut bool, stdout, stderr io.Writer) int {
	_ = osproc.DisableCoreDump()
	lang := i18n.Terminal()
	out := failer{name: "persona auth", text: !jsonOut, stderr: stderr}
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprintln(stdout, i18n.T(lang, "toolcli.err_auth_usage"))
		return exitOK
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "login":
		ttl := 30 * time.Minute
		for i := 0; i < len(rest); i++ {
			a := rest[i]
			switch {
			case a == "--ttl" && i+1 < len(rest):
				d, err := time.ParseDuration(rest[i+1])
				if err != nil || d <= 0 {
					return out.fail(exitUsage, i18n.T(lang, "toolcli.err_auth_usage"), 0)
				}
				ttl = d
				i++
			case strings.HasPrefix(a, "--ttl="):
				d, err := time.ParseDuration(strings.TrimPrefix(a, "--ttl="))
				if err != nil || d <= 0 {
					return out.fail(exitUsage, i18n.T(lang, "toolcli.err_auth_usage"), 0)
				}
				ttl = d
			case a == "--json":
				jsonOut = true
				out.text = false
			default:
				return out.fail(exitUsage, i18n.T(lang, "toolcli.err_auth_usage"), 0)
			}
		}
		if !jsonOut {
			fmt.Fprintln(stderr, i18n.T(lang, "toolcli.auth_login_waiting"))
		}
		loginCtx, stop := context.WithTimeout(ctx, callTimeout)
		defer stop()
		tty := osproc.ProcessTTY(os.Getpid())
		line, err := dial(loginCtx, map[string]any{
			"kind":        "operator.auth.login",
			"ttl_seconds": int(ttl.Seconds()),
			"tty":         tty,
		})
		if err != nil {
			return out.unreachable(loginCtx, err)
		}
		var resp struct {
			OK         bool   `json:"ok"`
			LeaseID    string `json:"lease_id"`
			SID        int    `json:"sid"`
			TTY        string `json:"tty"`
			Hostname   string `json:"hostname"`
			ExpiresAt  string `json:"expires_at"`
			TTLSeconds int    `json:"ttl_seconds"`
			Kind       string `json:"kind"`
			Error      string `json:"error"`
		}
		if err := json.Unmarshal(line, &resp); err != nil {
			return out.fail(exitFailed, err.Error(), 0)
		}
		if !resp.OK {
			code := exitFailed
			if c, ok := byKind[resp.Kind]; ok {
				code = c
			} else if resp.Kind == "interrupted" {
				code = exitInterrupted
			}
			msg := resp.Error
			if msg == "" {
				msg = "operator login failed"
			}
			return out.fail(code, msg, 0)
		}
		if jsonOut {
			fmt.Fprintln(stdout, strings.TrimSpace(string(line)))
		} else {
			fmt.Fprintln(stdout, i18n.T(lang, "toolcli.auth_login_ok", i18n.Args{
				"id":      resp.LeaseID,
				"tty":     resp.TTY,
				"expires": resp.ExpiresAt,
			}))
		}
		return exitOK

	case "status":
		stCtx, stop := context.WithTimeout(ctx, readTimeout)
		defer stop()
		line, err := dial(stCtx, map[string]any{"kind": "operator.auth.status"})
		if err != nil {
			return out.unreachable(stCtx, err)
		}
		var resp struct {
			Authenticated    bool   `json:"authenticated"`
			LeaseID          string `json:"lease_id"`
			SID              int    `json:"sid"`
			TTY              string `json:"tty"`
			ExpiresAt        string `json:"expires_at"`
			RemainingSeconds int    `json:"remaining_seconds"`
			Error            string `json:"error"`
		}
		if err := json.Unmarshal(line, &resp); err != nil {
			return out.fail(exitFailed, err.Error(), 0)
		}
		if jsonOut {
			fmt.Fprintln(stdout, strings.TrimSpace(string(line)))
		} else if resp.Authenticated {
			fmt.Fprintln(stdout, i18n.T(lang, "toolcli.auth_status_active", i18n.Args{
				"id":        resp.LeaseID,
				"tty":       resp.TTY,
				"remaining": fmt.Sprint(resp.RemainingSeconds),
				"expires":   resp.ExpiresAt,
			}))
		} else {
			fmt.Fprintln(stdout, i18n.T(lang, "toolcli.auth_status_none", i18n.Args{
				"sid": fmt.Sprint(resp.SID),
			}))
		}
		if !resp.Authenticated {
			return exitUnavailable
		}
		return exitOK

	case "logout":
		loCtx, stop := context.WithTimeout(ctx, readTimeout)
		defer stop()
		line, err := dial(loCtx, map[string]any{"kind": "operator.auth.logout"})
		if err != nil {
			return out.unreachable(loCtx, err)
		}
		var resp struct {
			OK      bool   `json:"ok"`
			Revoked bool   `json:"revoked"`
			Error   string `json:"error"`
		}
		if err := json.Unmarshal(line, &resp); err != nil {
			return out.fail(exitFailed, err.Error(), 0)
		}
		if !resp.OK {
			return out.fail(exitFailed, resp.Error, 0)
		}
		if jsonOut {
			fmt.Fprintln(stdout, strings.TrimSpace(string(line)))
		} else if resp.Revoked {
			fmt.Fprintln(stdout, i18n.T(lang, "toolcli.auth_logout_ok"))
		} else {
			fmt.Fprintln(stdout, i18n.T(lang, "toolcli.auth_logout_none"))
		}
		return exitOK

	default:
		return out.fail(exitUsage, i18n.T(lang, "toolcli.err_auth_usage"), 0)
	}
}

var _ = proto.ToolErrorDeclined
