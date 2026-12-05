package extmgr

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func setupReleaseGitFixture(t *testing.T) (repoDir, scriptPath, backupsDir, stateDir string) {
	t.Helper()
	base := t.TempDir()
	repoDir = filepath.Join(base, "repo")
	backupsDir = filepath.Join(base, "backups")
	stateDir = filepath.Join(base, "state")
	scriptPath = filepath.Join(base, "mock-deploy.sh")

	for _, d := range []string{repoDir, backupsDir, stateDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(backupsDir, "backup-20261205-01"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(backupsDir, "backup-20261205-02"), 0o755); err != nil {
		t.Fatal(err)
	}
	// 让 backup-20261205-02 时间更晚，验证默认选择最新备份。
	older := time.Now().Add(-time.Hour)
	_ = os.Chtimes(filepath.Join(backupsDir, "backup-20261205-01"), older, older)

	script := `#!/usr/bin/env bash
set -euo pipefail
echo "mock deploy action=$1 arg=${2:-}"
`
	if err := os.WriteFile(scriptPath, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	git := func(args ...string) string {
		cmd := exec.Command("git", append([]string{"-C", repoDir}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	git("init")
	git("config", "user.email", "release-test@example.com")
	git("config", "user.name", "Release Test")
	if err := os.WriteFile(filepath.Join(repoDir, "app.txt"), []byte("line1\nline2\nline3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", ".")
	git("commit", "-m", "initial")
	git("checkout", "-b", "dev")

	// 分支 1：可干净合并的 feat/ok
	git("checkout", "-b", "feat/ok")
	if err := os.WriteFile(filepath.Join(repoDir, "feature.txt"), []byte("clean feature\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "feature.txt")
	git("commit", "-m", "add feature")

	// 分支 2：与 dev 修改同一行产生冲突的 feat/conflict
	git("checkout", "dev")
	if err := os.WriteFile(filepath.Join(repoDir, "app.txt"), []byte("dev-line1\nline2\nline3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("commit", "-am", "dev update")
	git("checkout", "-b", "feat/conflict", "HEAD~1")
	if err := os.WriteFile(filepath.Join(repoDir, "app.txt"), []byte("conflict-line1\nline2\nline3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("commit", "-am", "conflict update")
	git("checkout", "dev")
	return repoDir, scriptPath, backupsDir, stateDir
}

func newReleaseTestManager(t *testing.T, repoDir, scriptPath, backupsDir, stateDir string, enabled bool) *Manager {
	t.Helper()
	h := newTestManager(t)
	reg := extension.NewRegistry(t.TempDir(), nil, nil, 0)
	if err := reg.AddBuiltinTranslated(releaseManifest(h), "", false, releaseTranslations()); err != nil {
		t.Fatal(err)
	}
	if err := reg.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	h.extensions = newExtensions(t.TempDir(), nil, h.logf)
	h.extensions.h = h
	h.extensions.reg = reg
	reg.SettingsCheck = h.extensions.settingsCheck

	cfgBytes, _ := json.Marshal(map[string]any{
		"repo_dir":              repoDir,
		"integration_branch":    "dev",
		"allowed_branch_prefix": "feat/",
		"deploy_script":         scriptPath,
		"backups_dir":           backupsDir,
		"state_dir":             stateDir,
		"health_url":            "http://127.0.0.1:28660/api/v1/health",
		"runner_mode":           releaseRunnerModeSetsidDetached,
		"notify_target":         releaseNotifyOriginOrMain,
	})
	if err := reg.SetConfig(context.Background(), releaseExtensionID, cfgBytes, "test"); err != nil {
		t.Fatalf("SetConfig valid release config: %v", err)
	}
	if enabled {
		if err := reg.SetEnabled(context.Background(), releaseExtensionID, true, "test"); err != nil {
			t.Fatalf("SetEnabled release: %v", err)
		}
	}
	return h
}

func TestReleaseExtensionManifestDefaultsSettingsCheckAndPersonaSettingsProtection(t *testing.T) {
	repoDir, scriptPath, backupsDir, stateDir := setupReleaseGitFixture(t)
	h := newReleaseTestManager(t, repoDir, scriptPath, backupsDir, stateDir, false)
	ctx := context.Background()

	// 1. 默认关闭，且声明 MaskGated=true 与 SettingsCheck=true。
	p := h.extensions.reg.Snapshot(releaseExtensionID)
	if p == nil || p.Record.Enabled || !p.Manifest.MaskGated || !p.Manifest.SettingsCheck {
		t.Fatalf("unexpected release extension manifest/state: %+v", p)
	}
	if tools := h.releaseTools(); len(tools) != 0 {
		t.Fatalf("disabled release extension should expose 0 tools, got %d", len(tools))
	}
	if pluginID, gated := h.ToolPluginGate(toolReleaseDeploy); !gated || pluginID != releaseExtensionID {
		t.Fatalf("ToolPluginGate(release_deploy) = (%q, %v), want (release, true)", pluginID, gated)
	}
	if known, ro := h.ToolAccess(toolReleasePreflight); !known || !ro {
		t.Fatalf("ToolAccess(release_preflight) = (%v, %v), want (true, true)", known, ro)
	}
	if known, ro := h.ToolAccess(toolReleaseDeploy); !known || ro {
		t.Fatalf("ToolAccess(release_deploy) = (%v, %v), want (true, false)", known, ro)
	}

	// 2. 禁止通过 persona_settings 列出或修改 release 扩展配置与开关。
	listOut, err := h.hubCall(ctx, extwire.HubSettingsList, nil)
	if err != nil {
		t.Fatal(err)
	}
	listRaw, _ := json.Marshal(listOut)
	if strings.Contains(string(listRaw), "extension.release") {
		t.Fatalf("release extension must not be exposed in persona_settings: %s", string(listRaw))
	}
	if _, err := h.toolPersonaSettings(ctx, "server", "s1", json.RawMessage(`{"action":"get","key":"extension.release"}`)); err == nil {
		t.Fatal("persona_settings get extension.release should fail")
	}

	// 3. SettingsCheck 拒绝非法配置（非 loopback health_url、world-writable 脚本、非法分支名、非 Git 仓库）。
	badCases := []struct {
		name string
		cfg  map[string]any
	}{
		{"non_loopback_health_url", map[string]any{
			"repo_dir": repoDir, "deploy_script": scriptPath, "health_url": "http://example.com/health",
		}},
		{"bad_branch_name", map[string]any{
			"repo_dir": repoDir, "deploy_script": scriptPath, "integration_branch": "../evil",
		}},
		{"not_a_git_repo", map[string]any{
			"repo_dir": t.TempDir(), "deploy_script": scriptPath,
		}},
		{"bad_runner_mode", map[string]any{
			"repo_dir": repoDir, "deploy_script": scriptPath, "runner_mode": "shell-eval",
		}},
	}
	for _, tc := range badCases {
		raw, _ := json.Marshal(tc.cfg)
		if err := h.extensions.reg.SetConfig(ctx, releaseExtensionID, raw, "test"); err == nil {
			t.Errorf("%s: expected SettingsCheck to reject invalid config", tc.name)
		}
	}

	// world-writable 脚本必须被 SettingsCheck 拒绝。
	wwScript := filepath.Join(t.TempDir(), "ww.sh")
	_ = os.WriteFile(wwScript, []byte("#!/bin/sh\n"), 0o777)
	_ = os.Chmod(wwScript, 0o777)
	rawWW, _ := json.Marshal(map[string]any{"repo_dir": repoDir, "deploy_script": wwScript})
	if err := h.extensions.reg.SetConfig(ctx, releaseExtensionID, rawWW, "test"); err == nil {
		t.Fatal("expected SettingsCheck to reject world-writable deploy_script")
	}
}

func TestReleaseToolsPreflightMergeTOCTOUAndApprovalCard(t *testing.T) {
	repoDir, scriptPath, backupsDir, stateDir := setupReleaseGitFixture(t)
	h := newReleaseTestManager(t, repoDir, scriptPath, backupsDir, stateDir, true)
	ctx := context.Background()

	// 1. release_status 返回分支、备份列表与 clean 状态。
	statusRes, ok := h.CallTool(ctx, "server", "s1", toolReleaseStatus, json.RawMessage(`{}`), false)
	if !ok || statusRes.IsError {
		t.Fatalf("release_status failed: ok=%v res=%+v", ok, statusRes)
	}
	var statusBody map[string]any
	if err := json.Unmarshal([]byte(statusRes.Content[0].Text), &statusBody); err != nil {
		t.Fatal(err)
	}
	if statusBody["worktree_clean"] != true || statusBody["integration_branch"] != "dev" {
		t.Fatalf("unexpected status body: %+v", statusBody)
	}

	// 2. release_preflight：干净分支 ready=true，冲突分支 ready=false 且不弄脏工作区，非法前缀 ready=false。
	okPre, _ := h.CallTool(ctx, "server", "s1", toolReleasePreflight, json.RawMessage(`{"branch":"feat/ok"}`), false)
	if okPre.IsError || !strings.Contains(okPre.Content[0].Text, `"ready": true`) {
		t.Fatalf("preflight feat/ok = %+v, want ready=true", okPre)
	}
	conflictPre, _ := h.CallTool(ctx, "server", "s1", toolReleasePreflight, json.RawMessage(`{"branch":"feat/conflict"}`), false)
	if conflictPre.IsError || !strings.Contains(conflictPre.Content[0].Text, `"ready": false`) {
		t.Fatalf("preflight feat/conflict = %+v, want ready=false", conflictPre)
	}
	if porcelain, _ := runGit(ctx, repoDir, "status", "--porcelain"); porcelain != "" {
		t.Fatalf("preflight modified worktree: %q", porcelain)
	}

	// 3. release_merge_dev：传错 expected_head 直接拒绝（无需弹卡）。
	badSHA, _ := h.CallTool(ctx, "server", "s1", toolReleaseMergeDev,
		json.RawMessage(`{"branch":"feat/ok","expected_head":"deadbeef1234","summary":"P0 green"}`), false)
	if !badSHA.IsError || !strings.Contains(badSHA.Content[0].Text, "TOCTOU") {
		t.Fatalf("expected TOCTOU mismatch error, got %+v", badSHA)
	}

	// 4. release_merge_dev：验证审批卡为 DecisionIrreversible + AlwaysHonored=false，且拒绝 Remembered 复用。
	featHead, err := gitResolveCommit(ctx, repoDir, "feat/ok")
	if err != nil {
		t.Fatal(err)
	}
	allow := true
	var capturedIx proto.Interaction
	h.opts.Ask = func(_ context.Context, ix proto.Interaction) (proto.Resolution, error) {
		capturedIx = ix
		return proto.Resolution{Allow: &allow, Remembered: true}, nil
	}
	remRes, _ := h.CallTool(ctx, "server", "s1", toolReleaseMergeDev,
		json.RawMessage(`{"branch":"feat/ok","expected_head":"`+featHead+`","summary":"P0 green"}`), false)
	if !remRes.IsError {
		t.Fatalf("remembered approval must be rejected for release_merge_dev")
	}
	if capturedIx.DecisionClass != proto.DecisionIrreversible || capturedIx.AlwaysHonored == nil || *capturedIx.AlwaysHonored {
		t.Fatalf("card must be DecisionIrreversible with AlwaysHonored=false, got %+v", capturedIx)
	}

	// 5. 审批等待期间分支出现新提交（TOCTOU 漂移）-> 批准后二次校验必须中止合并！
	h.opts.Ask = func(_ context.Context, _ proto.Interaction) (proto.Resolution, error) {
		// 模拟审批期间 feat/ok 前进了新提交。
		_, _ = runGit(ctx, repoDir, "checkout", "feat/ok")
		_ = os.WriteFile(filepath.Join(repoDir, "drift.txt"), []byte("drift\n"), 0o644)
		_, _ = runGit(ctx, repoDir, "add", "drift.txt")
		_, _ = runGit(ctx, repoDir, "commit", "-m", "drift during approval")
		_, _ = runGit(ctx, repoDir, "checkout", "dev")
		return proto.Resolution{Allow: &allow}, nil
	}
	driftRes, _ := h.CallTool(ctx, "server", "s1", toolReleaseMergeDev,
		json.RawMessage(`{"branch":"feat/ok","expected_head":"`+featHead+`","summary":"P0 green"}`), false)
	if !driftRes.IsError || !strings.Contains(driftRes.Content[0].Text, "TOCTOU drift") {
		t.Fatalf("expected post-approval TOCTOU drift abort, got %+v", driftRes)
	}

	// 6. 使用最新 SHA + Owner 一次性确认 -> 成功执行 --no-ff 合入 dev。
	latestFeatHead, _ := gitResolveCommit(ctx, repoDir, "feat/ok")
	h.opts.Ask = func(_ context.Context, _ proto.Interaction) (proto.Resolution, error) {
		return proto.Resolution{Allow: &allow}, nil
	}
	mergeRes, _ := h.CallTool(ctx, "server", "s1", toolReleaseMergeDev,
		json.RawMessage(`{"branch":"feat/ok","expected_head":"`+latestFeatHead+`","summary":"P0 green"}`), false)
	if mergeRes.IsError || !strings.Contains(mergeRes.Content[0].Text, `"merged": true`) {
		t.Fatalf("expected clean merge, got %+v", mergeRes)
	}

	// 7. release_deploy 与 release_rollback：批准后立即返回 job_id 且生成状态文件。
	devHead, _ := gitResolveCommit(ctx, repoDir, "dev")
	deployRes, _ := h.CallTool(WithCallerMaskID(ctx, "release-manager"), "server", "s1", toolReleaseDeploy,
		json.RawMessage(`{"ref":"dev","expected_commit":"`+devHead+`","reason":"verified release"}`), false)
	if deployRes.IsError || !strings.Contains(deployRes.Content[0].Text, `"dispatched": true`) {
		t.Fatalf("release_deploy failed: %+v", deployRes)
	}
	var depOut struct {
		JobID     string `json:"job_id"`
		StateFile string `json:"state_file"`
	}
	if err := json.Unmarshal([]byte(deployRes.Content[0].Text), &depOut); err != nil {
		t.Fatal(err)
	}
	st, err := readReleaseJobState(depOut.StateFile)
	if err != nil || st.OriginMaskID != "release-manager" || st.Commit != devHead {
		t.Fatalf("unexpected dispatched job state: %+v err=%v", st, err)
	}

	// 清理活跃状态为终态后再测 release_rollback（防目录穿越 + 默认取最新 backup-20261205-02）。
	st.Status = releaseStatusSucceeded
	_ = writeReleaseJobStateAtomic(depOut.StateFile, st)

	badRb, _ := h.CallTool(ctx, "server", "s1", toolReleaseRollback,
		json.RawMessage(`{"backup_id":"../etc/passwd","reason":"bad"}`), false)
	if !badRb.IsError {
		t.Fatalf("path traversal backup_id should be rejected")
	}
	rbRes, _ := h.CallTool(ctx, "server", "s1", toolReleaseRollback,
		json.RawMessage(`{"reason":"rollback test"}`), false)
	if rbRes.IsError || !strings.Contains(rbRes.Content[0].Text, `"backup_id": "backup-20261205-02"`) {
		t.Fatalf("expected rollback to latest backup-20261205-02, got %+v", rbRes)
	}
}
