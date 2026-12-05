package extmgr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// callReleaseTool 路由并执行 5 个受控发布 MCP 工具（已由 assistant 双闸门鉴权）。
func (h *Manager) callReleaseTool(ctx context.Context, by asker, name string, args json.RawMessage) proto.ToolResult {
	cfg := h.releaseConfigNow()
	if !cfg.On {
		return proto.TextResult("release extension is disabled", true)
	}
	switch name {
	case toolReleaseStatus:
		return h.toolReleaseStatus(ctx, cfg, args)
	case toolReleasePreflight:
		return h.toolReleasePreflight(ctx, cfg, args)
	case toolReleaseMergeDev:
		return h.toolReleaseMergeDev(ctx, by, cfg, args)
	case toolReleaseDeploy:
		return h.toolReleaseDeploy(ctx, by, cfg, args)
	case toolReleaseRollback:
		return h.toolReleaseRollback(ctx, by, cfg, args)
	default:
		return proto.TextResult("unknown release tool "+name, true)
	}
}

func marshalToolJSON(v any) proto.ToolResult {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return proto.TextResult(err.Error(), true)
	}
	return proto.TextResult(string(b), false)
}

func decodeStrictArgs(raw json.RawMessage, out any) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		trimmed = []byte("{}")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		return fmt.Errorf("invalid arguments: %w", err)
	}
	return nil
}

func runGit(ctx context.Context, repoDir string, args ...string) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	full := append([]string{"-C", repoDir}, args...)
	cmd := exec.CommandContext(cctx, "git", full...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		if msg == "" {
			msg = err.Error()
		}
		return strings.TrimSpace(stdout.String()), fmt.Errorf("git %s: %s", strings.Join(args, " "), msg)
	}
	return strings.TrimSpace(stdout.String()), nil
}

func gitResolveCommit(ctx context.Context, repoDir, ref string) (string, error) {
	if !validGitRefName(ref) {
		return "", fmt.Errorf("invalid git ref %q", ref)
	}
	sha, err := runGit(ctx, repoDir, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	if err != nil || !releaseCommitPattern.MatchString(sha) {
		return "", fmt.Errorf("cannot resolve git ref %q to a commit", ref)
	}
	return strings.ToLower(sha), nil
}

func matchesExpectedCommit(actualSHA, expected string) bool {
	expected = strings.ToLower(strings.TrimSpace(expected))
	actualSHA = strings.ToLower(strings.TrimSpace(actualSHA))
	if !releaseCommitPattern.MatchString(expected) || !releaseCommitPattern.MatchString(actualSHA) {
		return false
	}
	return strings.HasPrefix(actualSHA, expected)
}

func shortSHA(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}

// gitCheckMergeClean 无副作用检测 source 合入 target 是否存在合并冲突。
// 优先使用 Git >= 2.38 的 `git merge-tree --write-tree`；在旧版 Git（如 2.20）上自动回退到
// 只读三路 `git merge-tree <merge-base> <target> <source>`，全程不修改工作区与索引。
func gitCheckMergeClean(ctx context.Context, repoDir, target, source string) error {
	_, err := runGit(ctx, repoDir, "merge-tree", "--write-tree", target, source)
	if err == nil {
		return nil
	}
	errMsg := strings.ToLower(err.Error())
	legacyMergeTree := strings.Contains(errMsg, "unknown rev --write-tree") ||
		strings.Contains(errMsg, "unknown option") ||
		strings.Contains(errMsg, "usage: git merge-tree")
	if !legacyMergeTree {
		return err
	}
	base, err := runGit(ctx, repoDir, "merge-base", target, source)
	if err != nil || base == "" {
		return fmt.Errorf("cannot determine merge-base between %s and %s: %v", target, source, err)
	}
	out, err := runGit(ctx, repoDir, "merge-tree", base, target, source)
	if err != nil {
		return err
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "+<<<<<<< ") || strings.HasPrefix(line, "<<<<<<< ") ||
			line == "removed in local" || line == "removed in remote" {
			return fmt.Errorf("merge conflict between %s and %s (%s)", source, target, strings.TrimSpace(line))
		}
	}
	return nil
}

type releaseBackupInfo struct {
	ID         string `json:"id"`
	ModifiedAt string `json:"modified_at"`
}

func listReleaseBackups(backupsDir string) ([]releaseBackupInfo, error) {
	if backupsDir == "" {
		return nil, nil
	}
	entries, err := os.ReadDir(backupsDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	type item struct {
		info releaseBackupInfo
		mod  time.Time
	}
	var items []item
	for _, entry := range entries {
		name := entry.Name()
		if !releaseBackupIDPattern.MatchString(name) {
			continue
		}
		fi, err := entry.Info()
		if err != nil {
			continue
		}
		items = append(items, item{
			info: releaseBackupInfo{
				ID:         name,
				ModifiedAt: fi.ModTime().UTC().Format(time.RFC3339),
			},
			mod: fi.ModTime(),
		})
	}
	slices.SortFunc(items, func(a, b item) int {
		if !a.mod.Equal(b.mod) {
			if a.mod.After(b.mod) {
				return -1
			}
			return 1
		}
		return strings.Compare(b.info.ID, a.info.ID)
	})
	out := make([]releaseBackupInfo, 0, len(items))
	for _, it := range items {
		out = append(out, it.info)
	}
	return out, nil
}

type releaseBranchStatus struct {
	Name   string `json:"name"`
	Head   string `json:"head"`
	Ahead  int    `json:"ahead"`
	Behind int    `json:"behind"`
}

// toolReleaseStatus 实现只读 release_status 工具。
func (h *Manager) toolReleaseStatus(ctx context.Context, cfg releaseSettings, rawArgs json.RawMessage) proto.ToolResult {
	var args struct {
		JobID    string `json:"job_id"`
		LogLines int    `json:"log_lines"`
	}
	if err := decodeStrictArgs(rawArgs, &args); err != nil {
		return proto.TextResult(err.Error(), true)
	}
	args.JobID = strings.TrimSpace(args.JobID)
	if args.JobID != "" && !releaseJobIDPattern.MatchString(args.JobID) {
		return proto.TextResult("invalid job_id format", true)
	}
	if err := validateReleaseSettings(cfg); err != nil {
		return proto.TextResult("release extension configuration invalid: "+err.Error(), true)
	}

	currentBranch, _ := runGit(ctx, cfg.RepoDir, "rev-parse", "--abbrev-ref", "HEAD")
	headCommit, _ := runGit(ctx, cfg.RepoDir, "rev-parse", "HEAD")
	integrationCommit, _ := gitResolveCommit(ctx, cfg.RepoDir, cfg.IntegrationBranch)
	porcelain, _ := runGit(ctx, cfg.RepoDir, "status", "--porcelain")
	worktreeClean := porcelain == ""

	// 列出匹配 allowed_branch_prefix 的本地分支及相对 integration_branch 的 ahead/behind。
	var featureBranches []releaseBranchStatus
	if branchOut, err := runGit(ctx, cfg.RepoDir, "for-each-ref", "--format=%(refname:short)\t%(objectname)", "refs/heads/"); err == nil && branchOut != "" {
		for _, line := range strings.Split(branchOut, "\n") {
			parts := strings.SplitN(line, "\t", 2)
			if len(parts) != 2 {
				continue
			}
			name, sha := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
			if !strings.HasPrefix(name, cfg.AllowedBranchPrefix) {
				continue
			}
			st := releaseBranchStatus{Name: name, Head: sha}
			if integrationCommit != "" {
				if lr, err := runGit(ctx, cfg.RepoDir, "rev-list", "--left-right", "--count", cfg.IntegrationBranch+"..."+name); err == nil {
					if f := strings.Fields(lr); len(f) == 2 {
						st.Behind, _ = strconv.Atoi(f[0])
						st.Ahead, _ = strconv.Atoi(f[1])
					}
				}
			}
			featureBranches = append(featureBranches, st)
		}
	}

	backups, _ := listReleaseBackups(cfg.BackupsDir)
	locked, _ := probeReleaseLock(releaseLockFilePath(cfg.StateDir))
	activeJob, _ := h.activeReleaseJob(cfg.StateDir)
	recentJobs, _ := listReleaseJobs(cfg.StateDir, 10)

	resp := map[string]any{
		"running_version":       h.version,
		"repo_dir":              cfg.RepoDir,
		"current_branch":        currentBranch,
		"head_commit":           headCommit,
		"worktree_clean":        worktreeClean,
		"integration_branch":    cfg.IntegrationBranch,
		"integration_commit":    integrationCommit,
		"allowed_branch_prefix": cfg.AllowedBranchPrefix,
		"runner_mode":           cfg.RunnerMode,
		"notify_target":         cfg.NotifyTarget,
		"in_service_cgroup":     h.currentInServiceCgroup(),
		"lock_held":             locked,
		"feature_branches":      featureBranches,
		"backups":               backups,
		"recent_jobs":           recentJobs,
	}
	if activeJob != nil {
		resp["active_job"] = activeJob
	}
	if args.JobID != "" {
		job, err := readReleaseJobState(releaseStateFilePath(cfg.StateDir, args.JobID))
		if err != nil {
			return proto.TextResult(fmt.Sprintf("release job %q not found: %v", args.JobID, err), true)
		}
		logLines := args.LogLines
		if logLines <= 0 {
			logLines = 40
		}
		logTail, _ := tailFileLines(releaseLogFilePath(cfg.StateDir, args.JobID), logLines)
		resp["job"] = job
		resp["job_log_tail"] = logTail
	}
	return marshalToolJSON(resp)
}

type preflightCheck struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
}

// toolReleasePreflight 实现纯只读、无副作用的 release_preflight 预检工具。
func (h *Manager) toolReleasePreflight(ctx context.Context, cfg releaseSettings, rawArgs json.RawMessage) proto.ToolResult {
	var args struct {
		Branch          string `json:"branch"`
		RunPrivacyCheck *bool  `json:"run_privacy_check"`
	}
	if err := decodeStrictArgs(rawArgs, &args); err != nil {
		return proto.TextResult(err.Error(), true)
	}
	args.Branch = strings.TrimSpace(args.Branch)
	if args.Branch == "" {
		return proto.TextResult("branch is required", true)
	}
	runPrivacy := true
	if args.RunPrivacyCheck != nil {
		runPrivacy = *args.RunPrivacyCheck
	}

	var checks []preflightCheck
	addCheck := func(name string, ok bool, detail string) {
		checks = append(checks, preflightCheck{Name: name, OK: ok, Detail: detail})
	}

	if err := validateReleaseSettings(cfg); err != nil {
		addCheck("config_valid", false, err.Error())
		return marshalToolJSON(map[string]any{"ready": false, "branch": args.Branch, "checks": checks})
	}
	addCheck("config_valid", true, "release extension configuration verified")

	// 1. 源分支前缀与存在性校验
	var branchHead, integrationHead string
	if !validGitRefName(args.Branch) {
		addCheck("branch_allowed", false, fmt.Sprintf("branch %q is not a safe git ref name", args.Branch))
	} else if !strings.HasPrefix(args.Branch, cfg.AllowedBranchPrefix) {
		addCheck("branch_allowed", false, fmt.Sprintf("branch %q does not match allowed_branch_prefix %q", args.Branch, cfg.AllowedBranchPrefix))
	} else if sha, err := gitResolveCommit(ctx, cfg.RepoDir, args.Branch); err != nil {
		addCheck("branch_allowed", false, err.Error())
	} else {
		branchHead = sha
		addCheck("branch_allowed", true, fmt.Sprintf("%s @ %s", args.Branch, shortSHA(branchHead)))
	}

	if sha, err := gitResolveCommit(ctx, cfg.RepoDir, cfg.IntegrationBranch); err != nil {
		addCheck("integration_branch", false, err.Error())
	} else {
		integrationHead = sha
		addCheck("integration_branch", true, fmt.Sprintf("%s @ %s", cfg.IntegrationBranch, shortSHA(integrationHead)))
	}

	// 2. 工作区 clean 校验
	if porcelain, err := runGit(ctx, cfg.RepoDir, "status", "--porcelain"); err != nil {
		addCheck("worktree_clean", false, err.Error())
	} else if porcelain != "" {
		addCheck("worktree_clean", false, "repository worktree has uncommitted changes")
	} else {
		addCheck("worktree_clean", true, "clean")
	}

	// 3. 无副作用 git merge-tree 冲突预检
	if branchHead != "" && integrationHead != "" {
		if err := gitCheckMergeClean(ctx, cfg.RepoDir, cfg.IntegrationBranch, args.Branch); err != nil {
			addCheck("merge_clean", false, "merge conflict detected: "+err.Error())
		} else {
			addCheck("merge_clean", true, fmt.Sprintf("clean merge %s -> %s", args.Branch, cfg.IntegrationBranch))
		}
	} else {
		addCheck("merge_clean", false, "skipped because branch or integration_branch could not be resolved")
	}

	// 4. 隐私扫描（若仓库内存在 scripts/privacy_check.py）
	if runPrivacy {
		scriptPath := filepath.Join(cfg.RepoDir, "scripts", "privacy_check.py")
		if _, err := os.Stat(scriptPath); err == nil {
			if branchHead != "" && integrationHead != "" {
				pyBin := findPythonBinary()
				if pyBin == "" {
					addCheck("privacy_check", false, "python3.13/python3 not found for scripts/privacy_check.py")
				} else {
					cctx, cancel := context.WithTimeout(ctx, 45*time.Second)
					cmd := exec.CommandContext(cctx, pyBin, scriptPath, "--range", cfg.IntegrationBranch+".."+args.Branch)
					cmd.Dir = cfg.RepoDir
					out, err := cmd.CombinedOutput()
					cancel()
					if err != nil {
						addCheck("privacy_check", false, strings.TrimSpace(string(out)))
					} else {
						addCheck("privacy_check", true, "clean")
					}
				}
			} else {
				addCheck("privacy_check", false, "skipped because git range is unavailable")
			}
		} else {
			addCheck("privacy_check", true, "scripts/privacy_check.py not present in repository (skipped)")
		}
	}

	// 5. 并发发布锁与活跃作业检测
	locked, lockErr := probeReleaseLock(releaseLockFilePath(cfg.StateDir))
	activeJob, _ := h.activeReleaseJob(cfg.StateDir)
	switch {
	case lockErr != nil:
		addCheck("no_active_lock", false, lockErr.Error())
	case locked:
		addCheck("no_active_lock", false, "release active.lock is currently held by another running job")
	case activeJob != nil:
		addCheck("no_active_lock", false, fmt.Sprintf("active release job %s is still in status %s", activeJob.JobID, activeJob.Status))
	default:
		addCheck("no_active_lock", true, "no active release job")
	}

	// 6. 发布脚本权限复检
	if err := validateDeployScriptPath(cfg.DeployScript); err != nil {
		addCheck("deploy_script_ready", false, err.Error())
	} else {
		addCheck("deploy_script_ready", true, cfg.DeployScript)
	}

	// 7. 独立 cgroup 启动器可用性探测
	inService := h.currentInServiceCgroup()
	switch cfg.RunnerMode {
	case releaseRunnerModeSystemdUser:
		if err := h.probeSystemdUserEnv(ctx); err != nil {
			addCheck("runner_ready", false, err.Error())
		} else {
			addCheck("runner_ready", true, "systemd-run --user available")
		}
	case releaseRunnerModeSetsidDetached:
		addCheck("runner_ready", true, "setsid-detached configured")
	default: // auto
		if err := h.probeSystemdUserEnv(ctx); err == nil {
			addCheck("runner_ready", true, "systemd-run --user available")
		} else if inService {
			addCheck("runner_ready", false, "inside systemd service cgroup but systemd-run --user is unavailable (fail-closed): "+err.Error())
		} else {
			addCheck("runner_ready", true, "non-systemd environment: will fall back to setsid-detached")
		}
	}

	ready := true
	for _, c := range checks {
		if !c.OK {
			ready = false
			break
		}
	}
	return marshalToolJSON(map[string]any{
		"ready":              ready,
		"branch":             args.Branch,
		"branch_head":        branchHead,
		"integration_branch": cfg.IntegrationBranch,
		"integration_head":   integrationHead,
		"checks":             checks,
	})
}

func findPythonBinary() string {
	for _, name := range []string{"python3.13", "python3"} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	return ""
}

// approveReleaseCard 弹出强制 Owner 确认卡（DecisionIrreversible + 禁用 Always/auto-confirm/remembered）。
func (h *Manager) approveReleaseCard(ctx context.Context, by asker, tool, summary string, cardInput map[string]any) (bool, string, proto.ToolResult) {
	rawInput, _ := json.Marshal(cardInput)
	no := false
	ix := proto.Interaction{
		ID:            "ix_" + randomHex(6),
		MachineID:     by.machine,
		SessionID:     by.session,
		Kind:          proto.IxPermission,
		ToolName:      tool,
		Summary:       summary,
		ToolInput:     rawInput,
		SessionTitle:  "Persona",
		Cwd:           h.askerCwd(by),
		DecisionClass: proto.DecisionIrreversible,
		Private:       true,
		AlwaysHonored: &no,
		CreatedAt:     h.release.clock(),
		ExpiresAt:     h.release.clock().Add(15 * time.Minute),
	}
	r, err := h.waitInteraction(ctx, ix)
	if err != nil || !r.UserAllowed() || r.Remembered || r.Always {
		outcome := r.Outcome()
		if r.Remembered || r.Always {
			return false, ix.ID, proto.TextResult("release actions require a fresh one-time Owner confirmation (Always/remembered grants are forbidden)", true)
		}
		return false, ix.ID, notApproved(outcome)
	}
	return true, ix.ID, proto.ToolResult{}
}

// toolReleaseMergeDev 实现受控合入集成分支工具（强制 Owner 确认 + 审批前后双次 TOCTOU SHA 校验，绝不 git push）。
func (h *Manager) toolReleaseMergeDev(ctx context.Context, by asker, cfg releaseSettings, rawArgs json.RawMessage) proto.ToolResult {
	var args struct {
		Branch       string `json:"branch"`
		ExpectedHead string `json:"expected_head"`
		Summary      string `json:"summary"`
	}
	if err := decodeStrictArgs(rawArgs, &args); err != nil {
		return proto.TextResult(err.Error(), true)
	}
	args.Branch = strings.TrimSpace(args.Branch)
	args.ExpectedHead = strings.TrimSpace(args.ExpectedHead)
	args.Summary = strings.TrimSpace(args.Summary)
	if args.Branch == "" || args.ExpectedHead == "" || args.Summary == "" {
		return proto.TextResult("branch, expected_head, and summary are all required", true)
	}
	if err := validateReleaseSettings(cfg); err != nil {
		return proto.TextResult("release extension configuration invalid: "+err.Error(), true)
	}
	if !validGitRefName(args.Branch) || !strings.HasPrefix(args.Branch, cfg.AllowedBranchPrefix) {
		return proto.TextResult(fmt.Sprintf("branch %q is not allowed (must match prefix %q)", args.Branch, cfg.AllowedBranchPrefix), true)
	}
	if !releaseCommitPattern.MatchString(args.ExpectedHead) {
		return proto.TextResult("expected_head must be a 7-40 character hex commit SHA", true)
	}

	pinnedHead, err := gitResolveCommit(ctx, cfg.RepoDir, args.Branch)
	if err != nil {
		return proto.TextResult(err.Error(), true)
	}
	if !matchesExpectedCommit(pinnedHead, args.ExpectedHead) {
		return proto.TextResult(fmt.Sprintf("TOCTOU mismatch: branch %s is at %s, not expected_head %s", args.Branch, pinnedHead, args.ExpectedHead), true)
	}
	pinnedIntegration, err := gitResolveCommit(ctx, cfg.RepoDir, cfg.IntegrationBranch)
	if err != nil {
		return proto.TextResult(err.Error(), true)
	}
	if porcelain, err := runGit(ctx, cfg.RepoDir, "status", "--porcelain"); err != nil || porcelain != "" {
		return proto.TextResult("repository worktree must be clean before merging", true)
	}
	if err := gitCheckMergeClean(ctx, cfg.RepoDir, cfg.IntegrationBranch, args.Branch); err != nil {
		return proto.TextResult("merge conflict detected during preflight: "+err.Error(), true)
	}
	diffStat, _ := runGit(ctx, cfg.RepoDir, "diff", "--stat", cfg.IntegrationBranch+".."+args.Branch)

	cardSummary := i18n.T(h.userLang(), "hub-release_extension.card_merge_summary", i18n.Args{
		"branch": args.Branch,
		"head":   shortSHA(pinnedHead),
		"target": cfg.IntegrationBranch,
	})
	cardInput := map[string]any{
		"branch":             args.Branch,
		"expected_head":      pinnedHead,
		"integration_branch": cfg.IntegrationBranch,
		"integration_head":   pinnedIntegration,
		"diff_stat":          diffStat,
		"summary":            args.Summary,
	}
	approved, cardID, refusal := h.approveReleaseCard(ctx, by, toolReleaseMergeDev, cardSummary, cardInput)
	if !approved {
		return refusal
	}

	// 批准后加锁并二次核验 TOCTOU，防止审批等待期间分支漂移。
	h.release.dispatchMu.Lock()
	defer h.release.dispatchMu.Unlock()

	if locked, err := probeReleaseLock(releaseLockFilePath(cfg.StateDir)); err != nil || locked {
		return proto.TextResult("cannot merge while another release job holds active.lock", true)
	}
	currentHead, err := gitResolveCommit(ctx, cfg.RepoDir, args.Branch)
	if err != nil {
		return proto.TextResult(err.Error(), true)
	}
	if currentHead != pinnedHead {
		return proto.TextResult(fmt.Sprintf("TOCTOU drift detected after approval: branch %s moved from %s to %s; merge aborted", args.Branch, pinnedHead, currentHead), true)
	}
	currentIntegration, err := gitResolveCommit(ctx, cfg.RepoDir, cfg.IntegrationBranch)
	if err != nil {
		return proto.TextResult(err.Error(), true)
	}
	if currentIntegration != pinnedIntegration {
		return proto.TextResult(fmt.Sprintf("TOCTOU drift detected after approval: %s moved from %s to %s; merge aborted", cfg.IntegrationBranch, pinnedIntegration, currentIntegration), true)
	}
	if porcelain, err := runGit(ctx, cfg.RepoDir, "status", "--porcelain"); err != nil || porcelain != "" {
		return proto.TextResult("repository worktree became dirty after approval; merge aborted", true)
	}

	curBranch, err := runGit(ctx, cfg.RepoDir, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return proto.TextResult(err.Error(), true)
	}
	if curBranch != cfg.IntegrationBranch {
		if _, err := runGit(ctx, cfg.RepoDir, "checkout", cfg.IntegrationBranch); err != nil {
			return proto.TextResult("failed to switch to integration branch: "+err.Error(), true)
		}
	}

	mergeMsg := fmt.Sprintf("Merge branch '%s' into %s\n\nApproval-Card: %s\nSummary: %s", args.Branch, cfg.IntegrationBranch, cardID, args.Summary)
	if _, err := runGit(ctx, cfg.RepoDir, "merge", "--no-ff", "-m", mergeMsg, args.Branch); err != nil {
		_, _ = runGit(ctx, cfg.RepoDir, "merge", "--abort")
		return proto.TextResult("git merge failed (aborted cleanly): "+err.Error(), true)
	}
	newHead, _ := gitResolveCommit(ctx, cfg.RepoDir, cfg.IntegrationBranch)
	return marshalToolJSON(map[string]any{
		"merged":               true,
		"branch":               args.Branch,
		"merged_head":          pinnedHead,
		"integration_branch":   cfg.IntegrationBranch,
		"new_integration_head": newHead,
		"approval_card_id":     cardID,
	})
}

// toolReleaseDeploy 实现受控发布工具（强制 Owner 确认 + TOCTOU 校验 + 独立进程树异步派发立即返回 job_id）。
func (h *Manager) toolReleaseDeploy(ctx context.Context, by asker, cfg releaseSettings, rawArgs json.RawMessage) proto.ToolResult {
	var args struct {
		Ref            string `json:"ref"`
		ExpectedCommit string `json:"expected_commit"`
		Reason         string `json:"reason"`
	}
	if err := decodeStrictArgs(rawArgs, &args); err != nil {
		return proto.TextResult(err.Error(), true)
	}
	args.Ref = strings.TrimSpace(args.Ref)
	if args.Ref == "" {
		args.Ref = cfg.IntegrationBranch
	}
	args.ExpectedCommit = strings.TrimSpace(args.ExpectedCommit)
	args.Reason = strings.TrimSpace(args.Reason)
	if args.ExpectedCommit == "" || args.Reason == "" {
		return proto.TextResult("expected_commit and reason are required", true)
	}
	if err := validateReleaseSettings(cfg); err != nil {
		return proto.TextResult("release extension configuration invalid: "+err.Error(), true)
	}
	if !validGitRefName(args.Ref) {
		return proto.TextResult(fmt.Sprintf("invalid git ref %q", args.Ref), true)
	}
	if !releaseCommitPattern.MatchString(args.ExpectedCommit) {
		return proto.TextResult("expected_commit must be a 7-40 character hex commit SHA", true)
	}

	pinnedCommit, err := gitResolveCommit(ctx, cfg.RepoDir, args.Ref)
	if err != nil {
		return proto.TextResult(err.Error(), true)
	}
	if !matchesExpectedCommit(pinnedCommit, args.ExpectedCommit) {
		return proto.TextResult(fmt.Sprintf("TOCTOU mismatch: ref %s is at %s, not expected_commit %s", args.Ref, pinnedCommit, args.ExpectedCommit), true)
	}
	if locked, err := probeReleaseLock(releaseLockFilePath(cfg.StateDir)); err != nil {
		return proto.TextResult("cannot inspect release lock: "+err.Error(), true)
	} else if locked {
		return proto.TextResult("another release job currently holds active.lock", true)
	}
	if active, _ := h.activeReleaseJob(cfg.StateDir); active != nil {
		return proto.TextResult(fmt.Sprintf("another release job %s is already active (status=%s)", active.JobID, active.Status), true)
	}

	cardSummary := i18n.T(h.userLang(), "hub-release_extension.card_deploy_summary", i18n.Args{
		"ref":    args.Ref,
		"commit": shortSHA(pinnedCommit),
	})
	cardInput := map[string]any{
		"ref":             args.Ref,
		"expected_commit": pinnedCommit,
		"current_version": h.version,
		"runner_mode":     cfg.RunnerMode,
		"reason":          args.Reason,
	}
	approved, cardID, refusal := h.approveReleaseCard(ctx, by, toolReleaseDeploy, cardSummary, cardInput)
	if !approved {
		return refusal
	}

	h.release.dispatchMu.Lock()
	defer h.release.dispatchMu.Unlock()

	if locked, err := probeReleaseLock(releaseLockFilePath(cfg.StateDir)); err != nil || locked {
		return proto.TextResult("another release job acquired active.lock while waiting for approval", true)
	}
	if active, _ := h.activeReleaseJob(cfg.StateDir); active != nil {
		return proto.TextResult(fmt.Sprintf("another release job %s became active while waiting for approval", active.JobID), true)
	}
	currentCommit, err := gitResolveCommit(ctx, cfg.RepoDir, args.Ref)
	if err != nil {
		return proto.TextResult(err.Error(), true)
	}
	if currentCommit != pinnedCommit {
		return proto.TextResult(fmt.Sprintf("TOCTOU drift detected after approval: ref %s moved from %s to %s; deploy aborted", args.Ref, pinnedCommit, currentCommit), true)
	}

	jobID := fmt.Sprintf("rel-%s-%s", h.release.clock().Format("20060102-150405"), randomHex(4))
	job := releaseJobState{
		JobID:           jobID,
		Action:          releaseActionDeploy,
		Ref:             args.Ref,
		Commit:          pinnedCommit,
		PreviousVersion: h.version,
		OriginMachine:   by.machine,
		OriginSession:   by.session,
		OriginMaskID:    CallerMaskID(ctx),
		ApprovalCardID:  cardID,
	}
	dispatched, err := h.dispatchReleaseJob(ctx, cfg, job, []string{releaseActionDeploy, args.Ref})
	if err != nil {
		return proto.TextResult(err.Error(), true)
	}
	return marshalToolJSON(map[string]any{
		"dispatched":       true,
		"job_id":           dispatched.JobID,
		"action":           dispatched.Action,
		"status":           dispatched.Status,
		"ref":              dispatched.Ref,
		"commit":           dispatched.Commit,
		"runner_mode":      dispatched.RunnerMode,
		"unit_name":        dispatched.UnitName,
		"state_file":       releaseStateFilePath(cfg.StateDir, dispatched.JobID),
		"log_file":         dispatched.LogFile,
		"approval_card_id": cardID,
	})
}

// toolReleaseRollback 实现受控回滚工具（强制 Owner 确认 + 备份存在性校验 + 独立进程树异步派发）。
func (h *Manager) toolReleaseRollback(ctx context.Context, by asker, cfg releaseSettings, rawArgs json.RawMessage) proto.ToolResult {
	var args struct {
		BackupID string `json:"backup_id"`
		Reason   string `json:"reason"`
	}
	if err := decodeStrictArgs(rawArgs, &args); err != nil {
		return proto.TextResult(err.Error(), true)
	}
	args.BackupID = strings.TrimSpace(args.BackupID)
	args.Reason = strings.TrimSpace(args.Reason)
	if args.Reason == "" {
		return proto.TextResult("reason is required", true)
	}
	if err := validateReleaseSettings(cfg); err != nil {
		return proto.TextResult("release extension configuration invalid: "+err.Error(), true)
	}
	if cfg.BackupsDir == "" {
		return proto.TextResult("backups_dir is not configured in release extension", true)
	}

	backups, err := listReleaseBackups(cfg.BackupsDir)
	if err != nil {
		return proto.TextResult("failed to list backups_dir: "+err.Error(), true)
	}
	if len(backups) == 0 {
		return proto.TextResult("no backups found in backups_dir", true)
	}
	targetBackup := args.BackupID
	if targetBackup == "" {
		targetBackup = backups[0].ID
	} else {
		if !releaseBackupIDPattern.MatchString(targetBackup) {
			return proto.TextResult("backup_id must match ^backup-[A-Za-z0-9._-]+$", true)
		}
		if !slices.ContainsFunc(backups, func(b releaseBackupInfo) bool { return b.ID == targetBackup }) {
			return proto.TextResult(fmt.Sprintf("backup_id %q does not exist in backups_dir", targetBackup), true)
		}
	}

	if locked, err := probeReleaseLock(releaseLockFilePath(cfg.StateDir)); err != nil {
		return proto.TextResult("cannot inspect release lock: "+err.Error(), true)
	} else if locked {
		return proto.TextResult("another release job currently holds active.lock", true)
	}
	if active, _ := h.activeReleaseJob(cfg.StateDir); active != nil {
		return proto.TextResult(fmt.Sprintf("another release job %s is already active (status=%s)", active.JobID, active.Status), true)
	}

	cardSummary := i18n.T(h.userLang(), "hub-release_extension.card_rollback_summary", i18n.Args{
		"backup": targetBackup,
	})
	cardInput := map[string]any{
		"backup_id":       targetBackup,
		"current_version": h.version,
		"runner_mode":     cfg.RunnerMode,
		"reason":          args.Reason,
	}
	approved, cardID, refusal := h.approveReleaseCard(ctx, by, toolReleaseRollback, cardSummary, cardInput)
	if !approved {
		return refusal
	}

	h.release.dispatchMu.Lock()
	defer h.release.dispatchMu.Unlock()

	if locked, err := probeReleaseLock(releaseLockFilePath(cfg.StateDir)); err != nil || locked {
		return proto.TextResult("another release job acquired active.lock while waiting for approval", true)
	}
	if active, _ := h.activeReleaseJob(cfg.StateDir); active != nil {
		return proto.TextResult(fmt.Sprintf("another release job %s became active while waiting for approval", active.JobID), true)
	}
	if _, err := os.Stat(filepath.Join(cfg.BackupsDir, targetBackup)); err != nil {
		return proto.TextResult(fmt.Sprintf("backup %q is no longer available after approval", targetBackup), true)
	}

	jobID := fmt.Sprintf("rb-%s-%s", h.release.clock().Format("20060102-150405"), randomHex(4))
	job := releaseJobState{
		JobID:           jobID,
		Action:          releaseActionRollback,
		BackupID:        targetBackup,
		PreviousVersion: h.version,
		OriginMachine:   by.machine,
		OriginSession:   by.session,
		OriginMaskID:    CallerMaskID(ctx),
		ApprovalCardID:  cardID,
	}
	dispatched, err := h.dispatchReleaseJob(ctx, cfg, job, []string{releaseActionRollback, targetBackup})
	if err != nil {
		return proto.TextResult(err.Error(), true)
	}
	return marshalToolJSON(map[string]any{
		"dispatched":       true,
		"job_id":           dispatched.JobID,
		"action":           dispatched.Action,
		"status":           dispatched.Status,
		"backup_id":        dispatched.BackupID,
		"runner_mode":      dispatched.RunnerMode,
		"unit_name":        dispatched.UnitName,
		"state_file":       releaseStateFilePath(cfg.StateDir, dispatched.JobID),
		"log_file":         dispatched.LogFile,
		"approval_card_id": cardID,
	})
}
