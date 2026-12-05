package extmgr

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

// 发布作业状态机的阶段常量。
const (
	releaseStatusQueued      = "queued"
	releaseStatusBuilding    = "building"
	releaseStatusBackingUp   = "backing_up"
	releaseStatusSwitching   = "switching"
	releaseStatusRestarting  = "restarting"
	releaseStatusVerifying   = "verifying"
	releaseStatusRollingBack = "rolling_back"
	releaseStatusSucceeded   = "succeeded"
	releaseStatusRolledBack  = "rolled_back"
	releaseStatusFailed      = "failed"

	releaseActionDeploy   = "deploy"
	releaseActionRollback = "rollback"

	releaseStateSchemaVersion = 1
	defaultReleasePoll        = 3 * time.Second
	defaultReleaseOrphanAfter = 15 * time.Minute
	releaseScanWindow         = 24 * time.Hour
)

// releaseState 持有发布派发互斥锁、巡检唤醒通道及单测可注入的隔离探测钩子。
type releaseState struct {
	dispatchMu sync.Mutex

	wakeOnce sync.Once
	wakeCh   chan struct{}

	// 测试可覆盖钩子；生产环境留 nil 使用真实系统行为。
	now           func() time.Time
	readCgroup    func() ([]byte, error)
	runSystemdRun func(ctx context.Context, args []string) ([]byte, error)
	probeSystemd  func(ctx context.Context) error
	isUnitActive  func(ctx context.Context, unit string) (bool, error)
	pollInterval  time.Duration
	orphanTimeout time.Duration
}

func (r *releaseState) wake() chan struct{} {
	r.wakeOnce.Do(func() { r.wakeCh = make(chan struct{}, 1) })
	return r.wakeCh
}

func (r *releaseState) signalWake() {
	ch := r.wake()
	select {
	case ch <- struct{}{}:
	default:
	}
}

func (r *releaseState) clock() time.Time {
	if r != nil && r.now != nil {
		return r.now().UTC()
	}
	return time.Now().UTC()
}

func (r *releaseState) pollEvery() time.Duration {
	if r != nil && r.pollInterval > 0 {
		return r.pollInterval
	}
	return defaultReleasePoll
}

func (r *releaseState) orphanAfter() time.Duration {
	if r != nil && r.orphanTimeout > 0 {
		return r.orphanTimeout
	}
	return defaultReleaseOrphanAfter
}

// releasePhaseEvent 记录发布状态机每次阶段跃迁的时间戳与摘要。
type releasePhaseEvent struct {
	Phase   string `json:"phase"`
	At      string `json:"at"`
	Message string `json:"message,omitempty"`
}

// releaseJobState 是发布作业原子 JSON 状态文件的结构化落盘契约。
type releaseJobState struct {
	SchemaVersion   int                 `json:"schema_version"`
	JobID           string              `json:"job_id"`
	Action          string              `json:"action"` // deploy | rollback
	Status          string              `json:"status"`
	PhaseHistory    []releasePhaseEvent `json:"phase_history,omitempty"`
	Ref             string              `json:"ref,omitempty"`
	Commit          string              `json:"commit,omitempty"`
	PreviousVersion string              `json:"previous_version,omitempty"`
	TargetVersion   string              `json:"target_version,omitempty"`
	BackupID        string              `json:"backup_id,omitempty"`
	UnitName        string              `json:"unit_name,omitempty"`
	RunnerMode      string              `json:"runner_mode,omitempty"`
	OriginMachine   string              `json:"origin_machine,omitempty"`
	OriginSession   string              `json:"origin_session,omitempty"`
	OriginMaskID    string              `json:"origin_mask_id,omitempty"`
	ApprovalCardID  string              `json:"approval_card_id,omitempty"`
	LogFile         string              `json:"log_file,omitempty"`
	Error           string              `json:"error,omitempty"`
	CreatedAt       string              `json:"created_at"`
	UpdatedAt       string              `json:"updated_at"`
	FinishedAt      string              `json:"finished_at,omitempty"`
	NotifiedAt      string              `json:"notified_at,omitempty"`
}

func isReleaseTerminalStatus(status string) bool {
	switch status {
	case releaseStatusSucceeded, releaseStatusRolledBack, releaseStatusFailed:
		return true
	default:
		return false
	}
}

func releaseJobsDir(stateDir string) string {
	return stateDir
}

func releaseStateFilePath(stateDir, jobID string) string {
	return filepath.Join(releaseJobsDir(stateDir), jobID+".json")
}

func releaseLogFilePath(stateDir, jobID string) string {
	return filepath.Join(releaseJobsDir(stateDir), jobID+".log")
}

func releaseLockFilePath(stateDir string) string {
	return filepath.Join(stateDir, "active.lock")
}

// writeReleaseJobStateAtomic 采用 tmp -> fsync -> rename 原子写入作业状态 JSON，防止重启瞬间读到半截文件。
func writeReleaseJobStateAtomic(path string, st releaseJobState) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if st.SchemaVersion == 0 {
		st.SchemaVersion = releaseStateSchemaVersion
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(dir, ".release-job-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpPath, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func readReleaseJobState(path string) (releaseJobState, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return releaseJobState{}, err
	}
	var st releaseJobState
	if err := json.Unmarshal(raw, &st); err != nil {
		return releaseJobState{}, err
	}
	return st, nil
}

// listReleaseJobs 读取 stateDir 下的作业状态文件，按 CreatedAt 倒序返回（最多 limit 条，limit<=0 不截断）。
func listReleaseJobs(stateDir string, limit int) ([]releaseJobState, error) {
	entries, err := os.ReadDir(releaseJobsDir(stateDir))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	out := make([]releaseJobState, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		st, err := readReleaseJobState(filepath.Join(releaseJobsDir(stateDir), entry.Name()))
		if err != nil || st.JobID == "" {
			continue
		}
		out = append(out, st)
	}
	slices.SortFunc(out, func(a, b releaseJobState) int {
		if a.CreatedAt != b.CreatedAt {
			return strings.Compare(b.CreatedAt, a.CreatedAt)
		}
		return strings.Compare(b.JobID, a.JobID)
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// tailFileLines 读取日志文件的最后 maxLines 行（带字节上限保护，避免大日志撑爆上下文）。
func tailFileLines(path string, maxLines int) (string, error) {
	if maxLines <= 0 {
		maxLines = 40
	}
	if maxLines > 200 {
		maxLines = 200
	}
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return "", err
	}
	defer f.Close()
	const maxReadBytes = 256 << 10
	if fi, err := f.Stat(); err == nil && fi.Size() > maxReadBytes {
		_, _ = f.Seek(-maxReadBytes, io.SeekEnd)
	}
	lines := make([]string, 0, maxLines)
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 16<<10), 128<<10)
	for sc.Scan() {
		lines = append(lines, sc.Text())
		if len(lines) > maxLines {
			lines = lines[1:]
		}
	}
	if err := sc.Err(); err != nil {
		return "", err
	}
	return strings.Join(lines, "\n"), nil
}

// inSystemdServiceCgroup 解析 /proc/self/cgroup 内容，判断当前进程是否位于某个 *.service systemd cgroup 内。
// 注意排除仅停留在 user@<uid>.service 根会话层的情况（只匹配其下的具名服务单元，如 persona-manager-assistant.service）。
func inSystemdServiceCgroup(data []byte) bool {
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, ":", 3)
		if len(parts) != 3 {
			continue
		}
		cgPath := strings.TrimRight(parts[2], "/")
		if cgPath == "" || cgPath == "/" {
			continue
		}
		base := filepath.Base(cgPath)
		if strings.HasSuffix(base, ".service") && !strings.HasPrefix(base, "user@") {
			return true
		}
	}
	return false
}

func (h *Manager) currentInServiceCgroup() bool {
	readFn := func() ([]byte, error) { return os.ReadFile("/proc/self/cgroup") }
	if h != nil && h.release.readCgroup != nil {
		readFn = h.release.readCgroup
	}
	data, err := readFn()
	if err != nil {
		return false
	}
	return inSystemdServiceCgroup(data)
}

// probeReleaseLock 非阻塞探测 active.lock 是否正被外部发布进程持有。
func probeReleaseLock(lockPath string) (bool, error) {
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o700); err != nil {
		return false, err
	}
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return false, err
	}
	defer f.Close()
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return true, nil
		}
		return false, err
	}
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return false, nil
}

// activeReleaseJob 查找当前仍处于非终态且未超时的作业（辅助 active.lock 做双重防并发保护）。
func (h *Manager) activeReleaseJob(stateDir string) (*releaseJobState, error) {
	jobs, err := listReleaseJobs(stateDir, 20)
	if err != nil {
		return nil, err
	}
	now := h.release.clock()
	orphanAfter := h.release.orphanAfter()
	for i := range jobs {
		j := jobs[i]
		if isReleaseTerminalStatus(j.Status) {
			continue
		}
		updatedAt := parseReleaseTime(j.UpdatedAt, j.CreatedAt)
		if !updatedAt.IsZero() && now.Sub(updatedAt) > orphanAfter {
			continue
		}
		return &j, nil
	}
	return nil, nil
}

func parseReleaseTime(ts ...string) time.Time {
	for _, s := range ts {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			return t
		}
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

// probeSystemdUserEnv 检查 systemd-run --user 是否可用（供 preflight 与 auto 模式决策）。
func (h *Manager) probeSystemdUserEnv(ctx context.Context) error {
	if h != nil && h.release.probeSystemd != nil {
		return h.release.probeSystemd(ctx)
	}
	if _, err := exec.LookPath("systemd-run"); err != nil {
		return fmt.Errorf("systemd-run not found in PATH: %w", err)
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, "systemctl", "--user", "show-environment")
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("systemd user bus unavailable: %s", msg)
	}
	return nil
}

// checkSystemdUnitActive 检查瞬态 systemd unit 是否仍处于活跃状态（用于孤儿收敛）。
func (h *Manager) checkSystemdUnitActive(ctx context.Context, unit string) (bool, error) {
	if unit == "" {
		return false, nil
	}
	if h != nil && h.release.isUnitActive != nil {
		return h.release.isUnitActive(ctx, unit)
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, "systemctl", "--user", "is-active", unit).CombinedOutput()
	state := strings.TrimSpace(string(out))
	if err == nil && (state == "active" || state == "activating" || state == "reloading") {
		return true, nil
	}
	return false, nil
}

// dispatchReleaseJob 写入初始 queued 状态文件，并在独立进程树（systemd-run --user 或 setsid-detached）异步派发脚本。
// 关键 Fail-Closed 约束：当 runner_mode 为 systemd-user，或 runner_mode 为 auto 且当前进程位于 *.service cgroup 内时，
// systemd-run --user 启动失败必须直接返回错误并标记 failed，绝不静默降级为同 cgroup 的 setsid。
func (h *Manager) dispatchReleaseJob(ctx context.Context, cfg releaseSettings, job releaseJobState, scriptArgs []string) (releaseJobState, error) {
	stateFile := releaseStateFilePath(cfg.StateDir, job.JobID)
	logFile := releaseLogFilePath(cfg.StateDir, job.JobID)
	lockFile := releaseLockFilePath(cfg.StateDir)
	nowStr := h.release.clock().Format(time.RFC3339Nano)

	job.SchemaVersion = releaseStateSchemaVersion
	job.Status = releaseStatusQueued
	job.LogFile = logFile
	job.CreatedAt = nowStr
	job.UpdatedAt = nowStr
	job.PhaseHistory = []releasePhaseEvent{{Phase: releaseStatusQueued, At: nowStr, Message: "dispatched by persona release plugin"}}

	inService := h.currentInServiceCgroup()
	useSystemd := false
	failClosedSystemd := false
	switch cfg.RunnerMode {
	case releaseRunnerModeSystemdUser:
		useSystemd = true
		failClosedSystemd = true
	case releaseRunnerModeSetsidDetached:
		useSystemd = false
	default: // auto
		if inService {
			useSystemd = true
			failClosedSystemd = true
		} else if h.probeSystemdUserEnv(ctx) == nil {
			useSystemd = true
		}
	}

	if useSystemd {
		job.RunnerMode = releaseRunnerModeSystemdUser
		job.UnitName = "persona-release-" + job.JobID + ".service"
	} else {
		job.RunnerMode = releaseRunnerModeSetsidDetached
		job.UnitName = ""
	}

	if err := writeReleaseJobStateAtomic(stateFile, job); err != nil {
		return job, fmt.Errorf("write initial release state: %w", err)
	}

	envPairs := []string{
		"PERSONA_RELEASE_JOB_ID=" + job.JobID,
		"PERSONA_RELEASE_STATE_FILE=" + stateFile,
		"PERSONA_RELEASE_LOG_FILE=" + logFile,
		"PERSONA_RELEASE_LOCK_FILE=" + lockFile,
		"PERSONA_RELEASE_HEALTH_URL=" + cfg.HealthURL,
		"PERSONA_RELEASE_REPO_DIR=" + cfg.RepoDir,
		"PERSONA_RELEASE_BACKUPS_DIR=" + cfg.BackupsDir,
		"PERSONA_RELEASE_APPROVAL_ID=" + job.ApprovalCardID,
	}

	var startErr error
	if useSystemd {
		args := []string{
			"--user",
			"--unit=persona-release-" + job.JobID,
			"--description=Persona controlled release job " + job.JobID,
			"--service-type=simple",
			"--no-block",
			"--collect",
			"--property=KillMode=control-group",
			"--property=TimeoutStopSec=60",
			"--property=StandardOutput=append:" + logFile,
			"--property=StandardError=append:" + logFile,
		}
		for _, kv := range envPairs {
			args = append(args, "--setenv="+kv)
		}
		args = append(args, "--", cfg.DeployScript)
		args = append(args, scriptArgs...)

		startErr = h.execSystemdRun(ctx, args)
		if startErr != nil && !failClosedSystemd {
			// 仅在非 *.service cgroup 且 auto 模式下才允许降级到 setsid-detached。
			job.RunnerMode = releaseRunnerModeSetsidDetached
			job.UnitName = ""
			_ = writeReleaseJobStateAtomic(stateFile, job)
			startErr = startSetsidDetached(cfg.DeployScript, scriptArgs, logFile, envPairs)
		}
	} else {
		startErr = startSetsidDetached(cfg.DeployScript, scriptArgs, logFile, envPairs)
	}

	if startErr != nil {
		failAt := h.release.clock().Format(time.RFC3339Nano)
		job.Status = releaseStatusFailed
		job.Error = startErr.Error()
		job.UpdatedAt = failAt
		job.FinishedAt = failAt
		job.PhaseHistory = append(job.PhaseHistory, releasePhaseEvent{Phase: releaseStatusFailed, At: failAt, Message: startErr.Error()})
		_ = writeReleaseJobStateAtomic(stateFile, job)
		if failClosedSystemd {
			return job, fmt.Errorf("fail-closed: systemd-run --user failed inside service cgroup (refused to downgrade to same-cgroup setsid): %w", startErr)
		}
		return job, fmt.Errorf("failed to start detached release runner: %w", startErr)
	}

	h.release.signalWake()
	return job, nil
}

func (h *Manager) execSystemdRun(ctx context.Context, args []string) error {
	if h != nil && h.release.runSystemdRun != nil {
		out, err := h.release.runSystemdRun(ctx, args)
		if err != nil {
			msg := strings.TrimSpace(string(out))
			if msg != "" {
				return fmt.Errorf("%w: %s", err, msg)
			}
			return err
		}
		return nil
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, "systemd-run", args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("%w: %s", err, msg)
		}
		return err
	}
	return nil
}

// startSetsidDetached 在新会话进程组（setsid）中启动脚本，并将 stdout/stderr 重定向到独立日志文件。
// 仅在显式配置 setsid-detached（如 PPE 泳道/无 systemd 容器）或确认不在 systemd service cgroup 时使用。
func startSetsidDetached(scriptPath string, scriptArgs []string, logFile string, envPairs []string) error {
	if err := os.MkdirAll(filepath.Dir(logFile), 0o700); err != nil {
		return err
	}
	lf, err := os.OpenFile(logFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	devNull, err := os.OpenFile(os.DevNull, os.O_RDONLY, 0)
	if err != nil {
		_ = lf.Close()
		return err
	}
	cmd := exec.Command(scriptPath, scriptArgs...)
	cmd.Stdin = devNull
	cmd.Stdout = lf
	cmd.Stderr = lf
	cmd.Env = append(os.Environ(), envPairs...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	err = cmd.Start()
	_ = lf.Close()
	_ = devNull.Close()
	if err != nil {
		return err
	}
	// 后台回收子进程，避免僵尸进程；子进程脱离父会话不受当前请求 ctx 取消影响。
	go func() {
		_ = cmd.Wait()
	}()
	return nil
}
